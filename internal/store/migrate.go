package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations
var migrationFS embed.FS

// Migration is one schema change.
type Migration struct {
	Version int
	Name    string
	SQL     string
}

var migrationName = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.sql$`)

// migrations returns the dialect's migrations in order.
func migrations(d Dialect) ([]Migration, error) {
	dir := path.Join("migrations", string(d))
	entries, err := fs.ReadDir(migrationFS, dir)
	if err != nil {
		return nil, err
	}
	var out []Migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("migration file %s/%s does not match NNNN_name.sql", dir, e.Name())
		}
		v, _ := strconv.Atoi(m[1])
		body, err := fs.ReadFile(migrationFS, path.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, Migration{Version: v, Name: m[2], SQL: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	for i, m := range out {
		if m.Version != i+1 {
			return nil, fmt.Errorf("%s migrations must be numbered 1..n without gaps; found %04d at position %d", d, m.Version, i+1)
		}
	}
	return out, nil
}

// statements splits a migration into statements. A statement ends with a
// semicolon at the end of a line; this keeps the splitter trivial, so
// migrations must not contain semicolons at line ends inside strings.
func statements(sqlText string) []string {
	var out []string
	var cur strings.Builder
	for _, line := range strings.Split(sqlText, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") || (trimmed == "" && cur.Len() == 0) {
			continue
		}
		cur.WriteString(line)
		cur.WriteByte('\n')
		if strings.HasSuffix(trimmed, ";") {
			if s := strings.TrimSpace(cur.String()); s != ";" {
				out = append(out, strings.TrimSuffix(s, ";"))
			}
			cur.Reset()
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

const createMigrationsTable = `CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER NOT NULL PRIMARY KEY,
	name VARCHAR(200) NOT NULL,
	applied_at BIGINT NOT NULL
)`

// MigrationStatus lists applied and pending migrations.
type MigrationStatus struct {
	Applied []Migration
	Pending []Migration
}

// MigrationStatus reports which migrations have been applied.
func (db *DB) MigrationStatus(ctx context.Context) (MigrationStatus, error) {
	all, err := migrations(db.dialect)
	if err != nil {
		return MigrationStatus{}, err
	}
	exists, err := db.tableExists(ctx, "schema_migrations")
	if err != nil {
		return MigrationStatus{}, err
	}
	applied := map[int]bool{}
	if exists {
		if applied, err = appliedVersions(ctx, db.DB); err != nil {
			return MigrationStatus{}, err
		}
	}
	return splitStatus(db.dialect, all, applied)
}

func (db *DB) tableExists(ctx context.Context, name string) (bool, error) {
	var q string
	switch db.dialect {
	case SQLite:
		q = "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?"
	case Postgres:
		q = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = ?"
	case MySQL:
		q = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?"
	}
	var n int
	if err := db.QueryRowContext(ctx, db.Rebind(q), name).Scan(&n); err != nil {
		return false, fmt.Errorf("check for table %s: %w", name, err)
	}
	return n > 0, nil
}

func splitStatus(d Dialect, all []Migration, applied map[int]bool) (MigrationStatus, error) {
	var st MigrationStatus
	for _, m := range all {
		if applied[m.Version] {
			st.Applied = append(st.Applied, m)
			delete(applied, m.Version)
		} else {
			st.Pending = append(st.Pending, m)
		}
	}
	if len(applied) > 0 {
		var newer []int
		for v := range applied {
			newer = append(newer, v)
		}
		sort.Ints(newer)
		return st, fmt.Errorf("the %s database has schema versions %v that this Netrove release does not know; it was used by a newer release, so upgrade Netrove instead of downgrading", d, newer)
	}
	return st, nil
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func appliedVersions(ctx context.Context, q querier) (map[int]bool, error) {
	rows, err := q.QueryContext(ctx, "SELECT version FROM schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out[v] = true
	}
	return out, rows.Err()
}

// Migrate applies all pending migrations and returns the ones it applied.
// It is safe to call from several control plane instances at once: a
// database-level lock serializes them.
func (db *DB) Migrate(ctx context.Context) ([]Migration, error) {
	all, err := migrations(db.dialect)
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	// Lock before touching schema_migrations: concurrent CREATE TABLE IF NOT
	// EXISTS is not safe on PostgreSQL.
	unlock, err := db.lockMigrations(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if _, err := conn.ExecContext(ctx, createMigrationsTable); err != nil {
		return nil, fmt.Errorf("create schema_migrations: %w", err)
	}

	applied, err := appliedVersions(ctx, conn)
	if err != nil {
		return nil, err
	}
	st, err := splitStatus(db.dialect, all, applied)
	if err != nil {
		return nil, err
	}
	for _, m := range st.Pending {
		if err := db.apply(ctx, conn, m); err != nil {
			return nil, fmt.Errorf("migration %04d_%s failed: %w", m.Version, m.Name, err)
		}
		db.log.Info("applied database migration", "version", m.Version, "name", m.Name, "database", db.redacted)
	}
	return st.Pending, nil
}

// apply runs one migration. PostgreSQL and SQLite run DDL transactionally;
// MySQL commits each DDL statement implicitly, so a failed MySQL migration
// may be partly applied and has to be fixed by hand.
func (db *DB) apply(ctx context.Context, conn *sql.Conn, m Migration) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range statements(m.SQL) {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("%w\nstatement:\n%s", err, stmt)
		}
	}
	if _, err := tx.ExecContext(ctx, db.Rebind("INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)"),
		m.Version, m.Name, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// lockMigrations takes a database-wide lock so that only one process
// migrates at a time.
func (db *DB) lockMigrations(ctx context.Context, conn *sql.Conn) (func(), error) {
	const key = 7_311_029_541 // arbitrary, fixed advisory lock id
	switch db.dialect {
	case Postgres:
		if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", key); err != nil {
			return nil, fmt.Errorf("lock for migration: %w", err)
		}
		return func() { _, _ = conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", key) }, nil
	case MySQL:
		var got sql.NullInt64
		if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK('netrove_migrate', 300)").Scan(&got); err != nil {
			return nil, fmt.Errorf("lock for migration: %w", err)
		}
		if got.Int64 != 1 {
			return nil, fmt.Errorf("another process held the migration lock for 5 minutes")
		}
		return func() { _, _ = conn.ExecContext(context.Background(), "SELECT RELEASE_LOCK('netrove_migrate')") }, nil
	default:
		// SQLite serves a single control plane, and each migration runs in
		// an IMMEDIATE transaction that excludes other writers.
		return func() {}, nil
	}
}
