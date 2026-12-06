// Package runlog stores the line-by-line log of each backup run: what the
// collector did on the device (connect, log in, each command), then what
// the control plane did with the result (validation, the stored version,
// git commits and pushes). It is the first place to look when a backup
// misbehaves, so every step says what happened in plain words.
package runlog

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/netrove/netrove/internal/collect"
	"github.com/netrove/netrove/internal/store"
)

// Sources of log lines.
const (
	Collector  = "collector"
	Controller = "controller"
	Output     = "output"
)

// Levels.
const (
	Info  = "info"
	Warn  = "warn"
	Error = "error"
)

// Line is one stored log line.
type Line struct {
	Seq     int
	At      time.Time
	Level   string
	Source  string
	Message string
}

// Execer is a database handle or transaction.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Entry is a line to append.
type Entry struct {
	At      time.Time
	Level   string
	Source  string
	Message string
}

// Append adds lines to a run's log, after the lines already there. Two
// writers racing for the same sequence numbers retry.
func Append(ctx context.Context, db *store.DB, q Execer, runID string, entries ...Entry) error {
	if len(entries) == 0 {
		return nil
	}
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		if err = appendOnce(ctx, db, q, runID, entries); err == nil {
			return nil
		}
		if _, isTx := q.(*sql.Tx); isTx {
			return err // a failed statement may have aborted the transaction
		}
	}
	return err
}

func appendOnce(ctx context.Context, db *store.DB, q Execer, runID string, entries []Entry) error {
	var last sql.NullInt64
	if err := q.QueryRowContext(ctx, db.Rebind("SELECT MAX(seq) FROM run_log WHERE run_id = ?"), runID).Scan(&last); err != nil {
		return err
	}
	seq := int(last.Int64)
	for _, e := range entries {
		seq++
		at := e.At
		if at.IsZero() {
			at = time.Now()
		}
		msg := e.Message
		if len(msg) > 8000 {
			msg = msg[:8000] + "…"
		}
		if _, err := q.ExecContext(ctx, db.Rebind(
			"INSERT INTO run_log (run_id, seq, at_ms, level, source, message) VALUES (?, ?, ?, ?, ?, ?)"),
			runID, seq, at.UnixMilli(), e.Level, e.Source, msg); err != nil {
			return err
		}
	}
	return nil
}

// Printf appends one line.
func Printf(ctx context.Context, db *store.DB, q Execer, runID, source, level, format string, args ...any) error {
	return Append(ctx, db, q, runID, Entry{At: time.Now(), Level: level, Source: source, Message: fmt.Sprintf(format, args...)})
}

// FromCollector converts collector log lines.
func FromCollector(lines []collect.LogLine) []Entry {
	out := make([]Entry, len(lines))
	for i, l := range lines {
		lvl := l.Level
		if lvl != Warn && lvl != Error {
			lvl = Info
		}
		out[i] = Entry{At: l.At, Level: lvl, Source: Collector, Message: l.Message}
	}
	return out
}

// List returns a run's log lines with seq greater than after.
func List(ctx context.Context, db *store.DB, runID string, after int) ([]Line, error) {
	rows, err := db.QueryContext(ctx, db.Rebind(
		"SELECT seq, at_ms, level, source, message FROM run_log WHERE run_id = ? AND seq > ? ORDER BY seq LIMIT 5000"), runID, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Line{}
	for rows.Next() {
		var l Line
		var ms int64
		if err := rows.Scan(&l.Seq, &ms, &l.Level, &l.Source, &l.Message); err != nil {
			return nil, err
		}
		l.At = time.UnixMilli(ms).UTC()
		out = append(out, l)
	}
	return out, rows.Err()
}
