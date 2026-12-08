package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/netrove/netrove/internal/templates"
	"github.com/netrove/netrove/internal/validate"
)

const tblTemplates = "templates"

// ErrReadOnly is returned when changing a built-in template.
var ErrReadOnly = errors.New("is built in and cannot be changed or deleted; save a copy under another name instead")

// templateCache keeps parsed custom templates by name and resource version,
// so the scheduler does not compile regular expressions on every lease. The
// database stays the source of truth: every lookup reads the current
// version, and a changed version is parsed again.
type templateCache struct {
	mu sync.Mutex
	m  map[string]*templates.Template
}

func (c *templateCache) parse(name, raw string, version int64, updated time.Time) (*templates.Template, error) {
	c.mu.Lock()
	t, ok := c.m[name]
	c.mu.Unlock()
	if ok && t.Version == version && t.Raw == raw {
		return t, invalidErr(t)
	}
	t, err := templates.Check([]byte(raw), templates.SourceCustom)
	if t == nil {
		// The stored document no longer decodes, for example after an
		// upgrade removed a field. Keep it listed so it can be fixed.
		t = &templates.Template{Raw: raw, Source: templates.SourceCustom}
		t.Metadata.Name = name
	}
	t.Version, t.UpdatedAt = version, updated
	t.Problem = ""
	if err != nil {
		t.Problem = err.Error()
	}
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]*templates.Template{}
	}
	c.m[name] = t
	c.mu.Unlock()
	return t, invalidErr(t)
}

func invalidErr(t *templates.Template) error {
	if t.Valid() {
		return nil
	}
	return fmt.Errorf("template %q is invalid and cannot be used until it is fixed: %s", t.Name(), t.Problem)
}

// Template returns a built-in or custom template. A custom template that
// no longer validates is returned with an error that says why.
func (s *Service) Template(ctx context.Context, name string) (*templates.Template, error) {
	if t, ok := s.templates.Get(name); ok {
		return t, nil
	}
	var raw string
	var version, updated int64
	err := s.db.QueryRowContext(ctx, s.db.Rebind("SELECT yaml, resource_version, updated_at FROM templates WHERE name = ?"), name).Scan(&raw, &version, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("template %q: %w", name, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	return s.tcache.parse(name, raw, version, time.Unix(updated, 0).UTC())
}

// ListTemplates returns built-in and custom templates sorted by name.
// Custom templates that no longer validate are included; their Problem
// says what is wrong.
func (s *Service) ListTemplates(ctx context.Context) ([]*templates.Template, error) {
	out := s.templates.List()
	rows, err := s.db.QueryContext(ctx, "SELECT name, yaml, resource_version, updated_at FROM templates ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, raw string
		var version, updated int64
		if err := rows.Scan(&name, &raw, &version, &updated); err != nil {
			return nil, err
		}
		t, _ := s.tcache.parse(name, raw, version, time.Unix(updated, 0).UTC())
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out, nil
}

// templateNames returns every template name, for "pick one of" advice.
func templateNames(ts []*templates.Template) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Name())
	}
	return out
}

// CheckTemplate validates a template document as PutTemplate would,
// without storing it. The decoded template is returned whenever the
// document could be decoded, even when it is invalid.
func (s *Service) CheckTemplate(raw []byte) (*templates.Template, error) {
	t, err := templates.Check(raw, templates.SourceCustom)
	if t == nil {
		return nil, err
	}
	if _, builtin := s.templates.Get(t.Name()); builtin {
		var v *validate.Errors
		if !errors.As(err, &v) {
			v = &validate.Errors{}
		}
		v.Fields = append([]validate.FieldError{{
			Field:   "metadata.name",
			Message: fmt.Sprintf("%q is a built-in template; save your copy under another name, such as %s-custom", t.Name(), t.Name()),
			Line:    templateNameLine(raw),
		}}, v.Fields...)
		err = v
	}
	return t, err
}

func templateNameLine(raw []byte) int {
	for i, l := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "name:") {
			return i + 1
		}
	}
	return 0
}

// PutTemplate validates and stores a custom template. name, when set, is
// the name the caller addressed and must match metadata.name. version,
// when not zero, must be the stored resource version.
func (s *Service) PutTemplate(ctx context.Context, raw []byte, name string, version int64, mode WriteMode) (*templates.Template, bool, error) {
	t, err := s.CheckTemplate(raw)
	if err != nil {
		return nil, false, err
	}
	if name != "" && t.Name() != name {
		v := &validate.Errors{}
		v.Fields = append(v.Fields, validate.FieldError{Field: "metadata.name", Message: fmt.Sprintf("must be %q, the name being saved; templates cannot be renamed, so save a new one instead", name), Line: templateNameLine(raw)})
		return nil, false, v
	}
	var created bool
	now := s.now().Unix()
	err = s.db.InTx(ctx, func(tx *sql.Tx) error {
		var cur int64
		err := tx.QueryRowContext(ctx, s.db.Rebind("SELECT resource_version FROM templates WHERE name = ?"), t.Name()).Scan(&cur)
		exists := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		switch {
		case exists && mode == CreateOnly:
			return fmt.Errorf("template %q %w", t.Name(), ErrExists)
		case exists:
			if version != 0 && version != cur {
				return fmt.Errorf("template %q %w", t.Name(), ErrConflict)
			}
			t.Version = cur + 1
			_, err = tx.ExecContext(ctx, s.db.Rebind("UPDATE templates SET yaml = ?, updated_at = ?, resource_version = ? WHERE name = ?"), string(raw), now, t.Version, t.Name())
		default:
			created, t.Version = true, 1
			_, err = tx.ExecContext(ctx, s.db.Rebind("INSERT INTO templates (name, yaml, created_at, updated_at, resource_version) VALUES (?, ?, ?, ?, ?)"), t.Name(), string(raw), now, now, int64(1))
		}
		return err
	})
	if err != nil {
		return nil, false, err
	}
	t.UpdatedAt = time.Unix(now, 0).UTC()
	return t, created, nil
}

// DeleteTemplate deletes a custom template no device uses.
func (s *Service) DeleteTemplate(ctx context.Context, name string) error {
	if _, builtin := s.templates.Get(name); builtin {
		return fmt.Errorf("template %q %w", name, ErrReadOnly)
	}
	return s.deleteUnused(ctx, tblTemplates, "template", name)
}

// templateExists reports whether name is a built-in or stored template.
func (s *Service) templateExists(ctx context.Context, q queryer, name string) (bool, error) {
	if _, ok := s.templates.Get(name); ok {
		return true, nil
	}
	return s.exists(ctx, q, tblTemplates, name)
}
