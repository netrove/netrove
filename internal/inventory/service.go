package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/netrove/netrove/internal/secrets"
	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/templates"
	"github.com/netrove/netrove/internal/validate"
)

// Errors returned by the service.
var (
	ErrNotFound = store.ErrNotFound
	ErrExists   = errors.New("already exists")
	ErrConflict = errors.New("was changed by someone else since you read it; read it again and reapply your change")
	// ErrNotOwner is returned when a write would change an object's owner.
	ErrNotOwner = errors.New("belongs to another user; only its owner can change it")
)

// owned lists the tables whose rows have an owner column.
var owned = map[string]bool{tblCredentials: true, tblAccessProfiles: true}

// InUseError is returned when deleting an object that others still use.
type InUseError struct {
	Kind, Name string
	UsedBy     []string // "device core-sw01", ...
	Total      int
}

func (e *InUseError) Error() string {
	more := ""
	if e.Total > len(e.UsedBy) {
		more = fmt.Sprintf(" and %d more", e.Total-len(e.UsedBy))
	}
	return fmt.Sprintf("%s %q is still used by %s%s; reassign them first", e.Kind, e.Name, strings.Join(e.UsedBy, ", "), more)
}

// Service manages inventory objects.
type Service struct {
	db        *store.DB
	box       *secrets.Box
	templates *templates.Registry // built-in templates
	tcache    templateCache
	now       func() time.Time
}

// NewService returns an inventory service.
func NewService(db *store.DB, box *secrets.Box, reg *templates.Registry) *Service {
	return &Service{db: db, box: box, templates: reg, now: time.Now}
}

// Builtins returns the built-in templates. Use Template and ListTemplates
// to include custom ones.
func (s *Service) Builtins() *templates.Registry { return s.templates }

const (
	tblCredentials    = "credentials"
	tblAccessProfiles = "access_profiles"
	tblBackupGroups   = "backup_groups"
	tblOutputGroups   = "output_groups"
	tblDevices        = "devices"
)

var kindOf = map[string]string{
	tblCredentials:    "credential",
	tblAccessProfiles: "access profile",
	tblBackupGroups:   "backup group",
	tblOutputGroups:   "output group",
	tblDevices:        "device",
	tblTemplates:      "template",
	tblScopes:         "scope",
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

const metaCols = "name, description, labels, spec, created_at, updated_at, resource_version"

func scanMeta(sc interface{ Scan(...any) error }, extra ...any) (Meta, string, error) {
	var m Meta
	var labels, spec string
	var created, updated int64
	dest := append([]any{&m.Name, &m.Description, &labels, &spec, &created, &updated, &m.Version}, extra...)
	if err := sc.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Meta{}, "", ErrNotFound
		}
		return Meta{}, "", err
	}
	if labels != "" && labels != "{}" {
		if err := json.Unmarshal([]byte(labels), &m.Labels); err != nil {
			return Meta{}, "", err
		}
	}
	m.CreatedAt, m.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return m, spec, nil
}

func colsFor(table string) string {
	if owned[table] {
		return metaCols + ", owner"
	}
	return metaCols
}

func getObject[S any](ctx context.Context, s *Service, q queryer, table, name string) (Object[S], error) {
	var owner string
	var extra []any
	if owned[table] {
		extra = append(extra, &owner)
	}
	m, spec, err := scanMeta(q.QueryRowContext(ctx, s.db.Rebind("SELECT "+colsFor(table)+" FROM "+table+" WHERE name = ?"), name), extra...)
	m.Owner = owner
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Object[S]{}, fmt.Errorf("%s %q: %w", kindOf[table], name, ErrNotFound)
		}
		return Object[S]{}, err
	}
	var o Object[S]
	o.Meta = m
	return o, json.Unmarshal([]byte(spec), &o.Spec)
}

func listObjects[S any](ctx context.Context, s *Service, table, where string, args ...any) ([]Object[S], error) {
	q := "SELECT " + colsFor(table) + " FROM " + table
	if where != "" {
		q += " WHERE " + where
	}
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(q+" ORDER BY name"), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Object[S]{}
	for rows.Next() {
		var owner string
		var extra []any
		if owned[table] {
			extra = append(extra, &owner)
		}
		m, spec, err := scanMeta(rows, extra...)
		if err != nil {
			return nil, err
		}
		m.Owner = owner
		o := Object[S]{Meta: m}
		if err := json.Unmarshal([]byte(spec), &o.Spec); err != nil {
			return nil, fmt.Errorf("%s %q has an unreadable spec: %w", kindOf[table], m.Name, err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// WriteMode selects create-only or create-or-replace.
type WriteMode int

const (
	// CreateOnly fails with ErrExists when the object exists.
	CreateOnly WriteMode = iota
	// Upsert creates the object or replaces it.
	Upsert
)

// write inserts or updates a row inside tx and returns the stored metadata
// and whether the row was created. extra holds kind-specific columns.
func (s *Service) write(ctx context.Context, tx *sql.Tx, table string, m Meta, spec any, extra map[string]any, mode WriteMode) (Meta, bool, error) {
	specJSON, err := json.Marshal(spec)
	if err != nil {
		return Meta{}, false, err
	}
	labels := "{}"
	if len(m.Labels) > 0 {
		b, _ := json.Marshal(m.Labels)
		labels = string(b)
	}
	var curVersion, created int64
	err = tx.QueryRowContext(ctx, s.db.Rebind("SELECT resource_version, created_at FROM "+table+" WHERE name = ?"), m.Name).Scan(&curVersion, &created)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Meta{}, false, err
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	now := s.now().Unix()

	switch {
	case exists && mode == CreateOnly:
		return Meta{}, false, fmt.Errorf("%s %q %w", kindOf[table], m.Name, ErrExists)
	case exists:
		if m.Version != 0 && m.Version != curVersion {
			return Meta{}, false, fmt.Errorf("%s %q %w", kindOf[table], m.Name, ErrConflict)
		}
		sets := "description = ?, labels = ?, spec = ?, updated_at = ?, resource_version = ?"
		args := []any{m.Description, labels, string(specJSON), now, curVersion + 1}
		for _, k := range keys {
			sets += ", " + k + " = ?"
			args = append(args, extra[k])
		}
		args = append(args, m.Name)
		if _, err := tx.ExecContext(ctx, s.db.Rebind("UPDATE "+table+" SET "+sets+" WHERE name = ?"), args...); err != nil {
			return Meta{}, false, err
		}
		m.Version, m.CreatedAt = curVersion+1, time.Unix(created, 0).UTC()
	default:
		cols := "name, description, labels, spec, created_at, updated_at, resource_version"
		args := []any{m.Name, m.Description, labels, string(specJSON), now, now, int64(1)}
		for _, k := range keys {
			cols += ", " + k
			args = append(args, extra[k])
		}
		q := "INSERT INTO " + table + " (" + cols + ") VALUES (" + strings.TrimSuffix(strings.Repeat("?, ", len(args)), ", ") + ")"
		if _, err := tx.ExecContext(ctx, s.db.Rebind(q), args...); err != nil {
			return Meta{}, false, err
		}
		m.Version, m.CreatedAt = 1, time.Unix(now, 0).UTC()
	}
	m.UpdatedAt = time.Unix(now, 0).UTC()
	return m, !exists, nil
}

func (s *Service) deleteRow(ctx context.Context, q queryer, table, name string) error {
	res, err := q.ExecContext(ctx, s.db.Rebind("DELETE FROM "+table+" WHERE name = ?"), name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%s %q: %w", kindOf[table], name, ErrNotFound)
	}
	return nil
}

// names lists the names in table, for "pick one of" advice.
func (s *Service) names(ctx context.Context, q queryer, table string) []string {
	rows, err := q.QueryContext(ctx, "SELECT name FROM "+table+" ORDER BY name")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, n)
		}
	}
	return out
}

func (s *Service) exists(ctx context.Context, q queryer, table, name string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, s.db.Rebind("SELECT COUNT(*) FROM "+table+" WHERE name = ?"), name).Scan(&n)
	return n > 0, err
}

// checkRef adds a validation error when name is missing from table.
func (s *Service) checkRef(ctx context.Context, q queryer, v *validate.Errors, field, table, name string) error {
	ok, err := s.exists(ctx, q, table, name)
	if err != nil || ok {
		return err
	}
	v.Add(field, refAdviceFmt, kindOf[table], name, choices(s.names(ctx, q, table)))
	return nil
}

func choices(names []string) string {
	if len(names) == 0 {
		return "(none yet)"
	}
	if len(names) > 10 {
		return strings.Join(names[:10], ", ") + ", ..."
	}
	return strings.Join(names, ", ")
}

// devicesUsing returns up to 5 device names whose column equals name, and
// the total count.
func (s *Service) devicesUsing(ctx context.Context, q queryer, column, name string) ([]string, int, error) {
	var total int
	if err := q.QueryRowContext(ctx, s.db.Rebind("SELECT COUNT(*) FROM devices WHERE "+column+" = ?"), name).Scan(&total); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return nil, 0, nil
	}
	rows, err := q.QueryContext(ctx, s.db.Rebind("SELECT name FROM devices WHERE "+column+" = ? ORDER BY name LIMIT 5"), name)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, 0, err
		}
		out = append(out, "device "+n)
	}
	return out, total, rows.Err()
}

// DeviceCounts returns how many devices use each value of column.
func (s *Service) deviceCounts(ctx context.Context, column string) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+column+", COUNT(*) FROM devices GROUP BY "+column)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// EnsureDefaults creates the default access profile, backup group and
// output group when they do not exist, so devices work out of the box.
func (s *Service) EnsureDefaults(ctx context.Context) error {
	ap := Object[AccessProfileSpec]{Meta: Meta{Name: DefaultAccessProfile, Description: "Used by devices that name no access profile. Add credentials to it."}}
	if _, _, err := s.PutAccessProfile(ctx, ap, CreateOnly); err != nil && !errors.Is(err, ErrExists) {
		return err
	}
	bg := Object[BackupGroupSpec]{Meta: Meta{Name: DefaultBackupGroup, Description: "Daily backups for devices that name no backup group."}}
	if _, _, err := s.PutBackupGroup(ctx, bg, CreateOnly); err != nil && !errors.Is(err, ErrExists) {
		return err
	}
	og := Object[OutputGroupSpec]{
		Meta: Meta{Name: DefaultOutputGroup, Description: "Local git repository for devices that name no output group."},
		Spec: OutputGroupSpec{Targets: []OutputTarget{{Name: "git", Git: &GitTarget{Repository: "default"}}}},
	}
	if _, _, err := s.PutOutputGroup(ctx, og, CreateOnly); err != nil && !errors.Is(err, ErrExists) {
		return err
	}
	return nil
}
