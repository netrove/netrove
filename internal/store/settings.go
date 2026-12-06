package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// GetSetting returns a control plane setting, or ErrNotFound.
func (db *DB) GetSetting(ctx context.Context, name string) (string, error) {
	var v string
	err := db.QueryRowContext(ctx, db.Rebind("SELECT value FROM settings WHERE name = ?"), name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return v, err
}

// SetSetting creates or replaces a control plane setting.
func (db *DB) SetSetting(ctx context.Context, name, value string) error {
	_, err := db.ExecContext(ctx, db.upsert("settings", "name", "value", "updated_at"), name, value, time.Now().Unix())
	return err
}

// SetSettingIfAbsent stores value only when the setting does not exist yet,
// and returns the value that is stored afterwards. Concurrent callers all get
// the same winner, which makes it suitable for generating instance IDs.
func (db *DB) SetSettingIfAbsent(ctx context.Context, name, value string) (string, error) {
	var q string
	switch db.dialect {
	case MySQL:
		q = "INSERT IGNORE INTO settings (name, value, updated_at) VALUES (?, ?, ?)"
	default:
		q = "INSERT INTO settings (name, value, updated_at) VALUES (?, ?, ?) ON CONFLICT (name) DO NOTHING"
	}
	if _, err := db.ExecContext(ctx, db.Rebind(q), name, value, time.Now().Unix()); err != nil {
		return "", err
	}
	return db.GetSetting(ctx, name)
}

// upsert builds an insert-or-update statement keyed on key that sets cols.
// Arguments are passed in the order key, cols....
func (db *DB) upsert(table, key string, cols ...string) string {
	all := append([]string{key}, cols...)
	q := "INSERT INTO " + table + " (" + join(all, ", ") + ") VALUES (" + placeholders(len(all)) + ")"
	var sets []string
	for _, c := range cols {
		switch db.dialect {
		case MySQL:
			// VALUES() is deprecated in 8.0.20 but still the only form that
			// MySQL 8.0 and MariaDB both accept.
			sets = append(sets, c+" = VALUES("+c+")")
		default:
			sets = append(sets, c+" = excluded."+c)
		}
	}
	if db.dialect == MySQL {
		q += " ON DUPLICATE KEY UPDATE " + join(sets, ", ")
	} else {
		q += " ON CONFLICT (" + key + ") DO UPDATE SET " + join(sets, ", ")
	}
	return db.Rebind(q)
}

func placeholders(n int) string {
	b := make([]byte, 0, n*3)
	for i := range n {
		if i > 0 {
			b = append(b, ", "...)
		}
		b = append(b, '?')
	}
	return string(b)
}

func join(s []string, sep string) string { return strings.Join(s, sep) }
