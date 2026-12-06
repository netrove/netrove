// Package store is Netrove's database layer. The control plane is the only
// component that talks to the database, and the database is the single
// source of truth, including the configuration history.
//
// SQLite (default), PostgreSQL and MySQL 8.0+ are supported through one set
// of hand-written SQL with no ORM. Each schema migration is written once per
// dialect under migrations/.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	// Database drivers, all pure Go so the binary stays CGO-free.
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// DB is an open database with its dialect.
type DB struct {
	*sql.DB
	dialect  Dialect
	redacted string
	log      *slog.Logger
}

// Open connects to the database at url and verifies the connection. It does
// not run migrations; call Migrate for that.
func Open(ctx context.Context, url string, log *slog.Logger) (*DB, error) {
	t, err := parseURL(url)
	if err != nil {
		return nil, err
	}
	if t.dialect == SQLite {
		path := t.redacted[len("sqlite:"):]
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("create database directory: %w", err)
		}
	}
	sqlDB, err := sql.Open(t.driverName, t.dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", t.redacted, err)
	}
	switch t.dialect {
	case SQLite:
		// One writer at a time is SQLite's model; a small pool still lets
		// reads proceed in parallel under WAL.
		sqlDB.SetMaxOpenConns(8)
	default:
		sqlDB.SetMaxOpenConns(32)
		sqlDB.SetConnMaxIdleTime(5 * time.Minute)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("connect to %s: %w", t.redacted, err)
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &DB{DB: sqlDB, dialect: t.dialect, redacted: t.redacted, log: log}, nil
}

// Dialect reports which database this is.
func (db *DB) Dialect() Dialect { return db.dialect }

// String returns the database URL with any password removed.
func (db *DB) String() string { return db.redacted }

// Rebind converts ? placeholders for this database.
func (db *DB) Rebind(query string) string { return db.dialect.Rebind(query) }

// InTx runs fn in a transaction, committing when fn returns nil and rolling
// back otherwise. On SQLite the transaction takes the write lock up front.
func (db *DB) InTx(ctx context.Context, fn func(tx *sql.Tx) error) (err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				err = errors.Join(err, rbErr)
			}
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
