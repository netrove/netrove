// Package versions keeps the configuration history of every device.
//
// The database is the source of truth for history; outputs such as git are
// copies. Each distinct configuration is stored once, zstd-compressed and
// keyed by its SHA-256, and a version row points at it. A backup whose
// configuration matches the device's latest version creates no version.
package versions

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/netrove/netrove/internal/store"
)

// ErrNotFound is returned when a device has no such version.
var ErrNotFound = store.ErrNotFound

// DefaultShrinkGuard is the fraction of the previous version's lines that a
// new configuration must keep before it is accepted without Force.
const DefaultShrinkGuard = 0.5

// shrinkMinLines is the smallest previous configuration the shrink guard
// applies to; tiny configurations legitimately change size a lot.
const shrinkMinLines = 20

// Version is one stored configuration of a device.
type Version struct {
	ID       string
	Device   string
	Number   int64
	Hash     string
	Template string
	RunID    string
	Size     int64
	Lines    int64
	// LinesAdded and LinesRemoved compare with the previous version.
	LinesAdded   int64
	LinesRemoved int64
	CreatedAt    time.Time
}

// ShrinkError reports a configuration that lost too many lines compared
// with the previous version, which usually means truncated output rather
// than a real change. The collector maps it to OUTPUT_INVALID.
type ShrinkError struct {
	Previous  int64 // lines in the latest version
	New       int64 // lines in the rejected configuration
	Threshold float64
}

func (e *ShrinkError) Error() string {
	return fmt.Sprintf("the configuration has %d lines, down from %d in the previous version (below %.0f%%); "+
		"it was not saved because the output is probably truncated. "+
		"If the change is real, run the backup again with force",
		e.New, e.Previous, e.Threshold*100)
}

// SaveRequest is a rendered configuration to store.
type SaveRequest struct {
	Device   string
	Template string
	RunID    string
	Config   string
	// ShrinkGuard overrides DefaultShrinkGuard; a negative value disables
	// the check.
	ShrinkGuard float64
	// Force stores the configuration even if the shrink guard rejects it.
	Force bool
}

// SaveResult says what Save did.
type SaveResult struct {
	// Version is the new version, or the unchanged latest one.
	Version Version
	// Changed is false when the configuration matched the latest version.
	Changed bool
	// Previous is the version before this one, if any.
	Previous *Version
}

// Store reads and writes configuration versions.
type Store struct {
	db  *store.DB
	enc *zstd.Encoder
	dec *zstd.Decoder
	now func() time.Time
}

// New returns a version store backed by db.
func New(db *store.DB) *Store {
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBetterCompression), zstd.WithEncoderConcurrency(1))
	if err != nil {
		panic(err) // only fails on invalid options
	}
	dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecoderMaxMemory(256<<20))
	if err != nil {
		panic(err)
	}
	return &Store{db: db, enc: enc, dec: dec, now: time.Now}
}

// Hash returns the content hash used to deduplicate configurations.
func Hash(config string) string {
	sum := sha256.Sum256([]byte(config))
	return hex.EncodeToString(sum[:])
}

// CountLines counts lines the way diffs do: a final line without a newline
// still counts.
func CountLines(s string) int64 {
	if s == "" {
		return 0
	}
	n := int64(strings.Count(s, "\n"))
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// Save stores cfg as the device's next version unless it is unchanged.
func (s *Store) Save(ctx context.Context, req SaveRequest) (*SaveResult, error) {
	if req.Device == "" {
		return nil, errors.New("versions: device is required")
	}
	hash := Hash(req.Config)
	lines := CountLines(req.Config)
	var res *SaveResult
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		res = nil
		prev, err := s.latest(ctx, tx, req.Device)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if prev != nil && prev.Hash == hash {
			res = &SaveResult{Version: *prev, Changed: false}
			return nil
		}
		var added, removed int64
		if prev != nil {
			guard := req.ShrinkGuard
			if guard == 0 {
				guard = DefaultShrinkGuard
			}
			if guard > 0 && !req.Force && prev.Lines >= shrinkMinLines && float64(lines) < float64(prev.Lines)*guard {
				return &ShrinkError{Previous: prev.Lines, New: lines, Threshold: guard}
			}
			old, err := s.content(ctx, tx, prev.Hash)
			if err != nil {
				return err
			}
			_, added, removed = diffText(old, req.Config, "", "", 0)
		} else {
			added = lines
		}
		now := s.now().Truncate(time.Second)
		if err := s.putBlob(ctx, tx, hash, req.Config, now); err != nil {
			return err
		}
		v := Version{
			ID: store.NewID(), Device: req.Device, Number: 1, Hash: hash,
			Template: req.Template, RunID: req.RunID,
			Size: int64(len(req.Config)), Lines: lines,
			LinesAdded: added, LinesRemoved: removed, CreatedAt: now,
		}
		if prev != nil {
			v.Number = prev.Number + 1
		}
		_, err = tx.ExecContext(ctx, s.db.Rebind(`INSERT INTO config_versions
			(id, device, number, blob_hash, template, run_id, size, line_count, lines_added, lines_removed, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			v.ID, v.Device, v.Number, v.Hash, v.Template, v.RunID, v.Size, v.Lines, v.LinesAdded, v.LinesRemoved, now.Unix())
		if err != nil {
			return fmt.Errorf("insert version: %w", err)
		}
		res = &SaveResult{Version: v, Changed: true, Previous: prev}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Store) putBlob(ctx context.Context, tx *sql.Tx, hash, cfg string, now time.Time) error {
	var exists int
	err := tx.QueryRowContext(ctx, s.db.Rebind("SELECT 1 FROM config_blobs WHERE hash = ?"), hash).Scan(&exists)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	compressed := s.enc.EncodeAll([]byte(cfg), nil)
	var q string
	if s.db.Dialect() == store.MySQL {
		q = "INSERT IGNORE INTO config_blobs (hash, size, content, created_at) VALUES (?, ?, ?, ?)"
	} else {
		q = "INSERT INTO config_blobs (hash, size, content, created_at) VALUES (?, ?, ?, ?) ON CONFLICT (hash) DO NOTHING"
	}
	if _, err := tx.ExecContext(ctx, s.db.Rebind(q), hash, len(cfg), compressed, now.Unix()); err != nil {
		return fmt.Errorf("insert configuration blob: %w", err)
	}
	return nil
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

const versionCols = "id, device, number, blob_hash, template, run_id, size, line_count, lines_added, lines_removed, created_at"

type scanner interface{ Scan(dest ...any) error }

func scanVersion(r scanner) (*Version, error) {
	var v Version
	var created int64
	if err := r.Scan(&v.ID, &v.Device, &v.Number, &v.Hash, &v.Template, &v.RunID,
		&v.Size, &v.Lines, &v.LinesAdded, &v.LinesRemoved, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	v.CreatedAt = time.Unix(created, 0).UTC()
	return &v, nil
}

func (s *Store) latest(ctx context.Context, q querier, device string) (*Version, error) {
	return scanVersion(q.QueryRowContext(ctx, s.db.Rebind(
		"SELECT "+versionCols+" FROM config_versions WHERE device = ? ORDER BY number DESC LIMIT 1"), device))
}

// Latest returns the device's newest version.
func (s *Store) Latest(ctx context.Context, device string) (*Version, error) {
	return s.latest(ctx, s.db, device)
}

// Get returns version number of device. Negative numbers count back from
// the latest: -1 is the latest, -2 the one before.
func (s *Store) Get(ctx context.Context, device string, number int64) (*Version, error) {
	if number < 0 {
		return scanVersion(s.db.QueryRowContext(ctx, s.db.Rebind(
			"SELECT "+versionCols+" FROM config_versions WHERE device = ? ORDER BY number DESC LIMIT 1 OFFSET ?"),
			device, -number-1))
	}
	return scanVersion(s.db.QueryRowContext(ctx, s.db.Rebind(
		"SELECT "+versionCols+" FROM config_versions WHERE device = ? AND number = ?"), device, number))
}

// ListOptions pages through a device's history, newest first.
type ListOptions struct {
	// Limit caps the result; 0 means 100.
	Limit int
	// Before returns only versions with a smaller number, for paging.
	Before int64
}

// List returns a device's versions, newest first.
func (s *Store) List(ctx context.Context, device string, opt ListOptions) ([]Version, error) {
	limit := opt.Limit
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	q := "SELECT " + versionCols + " FROM config_versions WHERE device = ?"
	args := []any{device}
	if opt.Before > 0 {
		q += " AND number < ?"
		args = append(args, opt.Before)
	}
	q += " ORDER BY number DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

// Content returns the configuration a version stores.
func (s *Store) Content(ctx context.Context, v *Version) (string, error) {
	return s.content(ctx, s.db, v.Hash)
}

func (s *Store) content(ctx context.Context, q querier, hash string) (string, error) {
	var compressed []byte
	err := q.QueryRowContext(ctx, s.db.Rebind("SELECT content FROM config_blobs WHERE hash = ?"), hash).Scan(&compressed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("configuration %s is missing from the database", hash)
	}
	if err != nil {
		return "", err
	}
	raw, err := s.dec.DecodeAll(compressed, nil)
	if err != nil {
		return "", fmt.Errorf("decompress configuration %s: %w", hash, err)
	}
	if Hash(string(raw)) != hash {
		return "", fmt.Errorf("configuration %s is corrupt: its content does not match its hash", hash)
	}
	return string(raw), nil
}

// LatestNumbers returns each device's latest version number.
func (s *Store) LatestNumbers(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT device, MAX(number) FROM config_versions GROUP BY device")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var d string
		var n int64
		if err := rows.Scan(&d, &n); err != nil {
			return nil, err
		}
		out[d] = n
	}
	return out, rows.Err()
}

// GetByID returns a version by its ID.
func (s *Store) GetByID(ctx context.Context, id string) (*Version, error) {
	return scanVersion(s.db.QueryRowContext(ctx, s.db.Rebind(
		"SELECT "+versionCols+" FROM config_versions WHERE id = ?"), id))
}
