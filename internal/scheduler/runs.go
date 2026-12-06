package scheduler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/netrove/netrove/internal/collect"
	"github.com/netrove/netrove/internal/failure"
	"github.com/netrove/netrove/internal/runlog"
	"github.com/netrove/netrove/internal/store"
)

// ErrNotFound is returned for unknown runs and devices.
var ErrNotFound = store.ErrNotFound

// Run states.
const (
	StateQueued    = "queued"
	StateRunning   = "running"
	StateSucceeded = "succeeded"
	StateFailed    = "failed"
	StateSkipped   = "skipped"
)

// Run reasons.
const (
	ReasonSchedule = "schedule"
	ReasonManual   = "manual"
	ReasonRetry    = "retry"
)

// Priorities: manual runs go ahead of scheduled ones.
const (
	priorityScheduled = 0
	priorityRetry     = 10
	priorityManual    = 100
)

// Run is one backup attempt of one device.
type Run struct {
	ID          string
	Device      string
	BackupGroup string
	NodePool    string
	Reason      string
	Attempt     int
	State       string
	Priority    int
	Force       bool
	RequestedBy string
	NotBefore   time.Time
	QueuedAt    time.Time
	StartedAt   time.Time // zero until claimed
	FinishedAt  time.Time // zero until finished
	Collector   string
	LeaseEpoch  int64
	LeaseExpiry time.Time

	FailureClass   failure.Class
	Message        string
	CredentialUsed string
	VersionID      string
	// Changed is true when the run created a new version.
	Changed bool
	// CurrentStep is the step a running backup is in, as last reported.
	CurrentStep string
	Steps       []collect.Step
}

// Active reports whether the run is waiting or in progress.
func (r *Run) Active() bool { return r.State == StateQueued || r.State == StateRunning }

const runCols = `id, device, backup_group, node_pool, reason, attempt, state, priority, force_save, requested_by,
	not_before, queued_at, started_at, finished_at, collector, lease_epoch, lease_expires_at,
	failure_class, message, credential_used, version_id, changed, current_step, steps`

func unixOrZero(s int64) time.Time {
	if s == 0 {
		return time.Time{}
	}
	return time.Unix(s, 0).UTC()
}

func unixOf(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func scanRun(sc interface{ Scan(...any) error }) (*Run, error) {
	var r Run
	var notBefore, queued, started, finished, expiry int64
	var class, steps string
	err := sc.Scan(&r.ID, &r.Device, &r.BackupGroup, &r.NodePool, &r.Reason, &r.Attempt, &r.State, &r.Priority,
		&r.Force, &r.RequestedBy, &notBefore, &queued, &started, &finished, &r.Collector, &r.LeaseEpoch, &expiry,
		&class, &r.Message, &r.CredentialUsed, &r.VersionID, &r.Changed, &r.CurrentStep, &steps)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.NotBefore, r.QueuedAt = unixOrZero(notBefore), unixOrZero(queued)
	r.StartedAt, r.FinishedAt, r.LeaseExpiry = unixOrZero(started), unixOrZero(finished), unixOrZero(expiry)
	r.FailureClass = failure.Class(class)
	r.Steps = []collect.Step{}
	if steps != "" {
		if err := json.Unmarshal([]byte(steps), &r.Steps); err != nil {
			return nil, err
		}
	}
	return &r, nil
}

type queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Scheduler) getRun(ctx context.Context, q queryer, id string) (*Run, error) {
	return scanRun(q.QueryRowContext(ctx, s.db.Rebind("SELECT "+runCols+" FROM runs WHERE id = ?"), id))
}

// GetRun returns a run by ID.
func (s *Scheduler) GetRun(ctx context.Context, id string) (*Run, error) {
	return s.getRun(ctx, s.db, id)
}

// RunFilter narrows ListRuns. Empty fields match everything.
type RunFilter struct {
	Device      string
	BackupGroup string
	State       string
	// FailureClass matches failed and skipped runs of that class.
	FailureClass string
	// Limit caps the result; 0 means 100, at most 1000.
	Limit int
	// Before returns runs created before the run with this ID, for paging.
	// Run IDs sort by creation time.
	Before string
	// Devices, when not nil, limits runs to these devices; an empty slice
	// matches nothing.
	Devices []string
}

// ListRuns returns runs, newest first.
func (s *Scheduler) ListRuns(ctx context.Context, f RunFilter) ([]Run, error) {
	var where []string
	var args []any
	add := func(col, val string) {
		if val != "" {
			where = append(where, col+" = ?")
			args = append(args, val)
		}
	}
	add("device", f.Device)
	add("backup_group", f.BackupGroup)
	add("state", f.State)
	add("failure_class", f.FailureClass)
	if f.Before != "" {
		where = append(where, "id < ?")
		args = append(args, f.Before)
	}
	if f.Devices != nil {
		if len(f.Devices) == 0 {
			return []Run{}, nil
		}
		where = append(where, "device IN (?"+strings.Repeat(", ?", len(f.Devices)-1)+")")
		for _, d := range f.Devices {
			args = append(args, d)
		}
	}
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	q := "SELECT " + runCols + " FROM runs"
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// activeRun returns the device's queued or running run, if any.
func (s *Scheduler) activeRun(ctx context.Context, q queryer, device string) (*Run, error) {
	r, err := scanRun(q.QueryRowContext(ctx, s.db.Rebind(
		"SELECT "+runCols+" FROM runs WHERE device = ? AND state IN ('queued', 'running') ORDER BY id LIMIT 1"), device))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return r, err
}

func (s *Scheduler) insertRun(ctx context.Context, q queryer, r *Run) error {
	if err := s.insertRunRow(ctx, q, r); err != nil {
		return err
	}
	if r.State != StateQueued {
		return nil
	}
	msg := fmt.Sprintf("queued for %s: %s backup", r.Device, r.Reason)
	switch r.Reason {
	case ReasonManual:
		if r.RequestedBy != "" {
			msg += " requested by " + r.RequestedBy
		}
		if r.Force {
			msg += ", forced past the shrink guard"
		}
	case ReasonRetry:
		msg += fmt.Sprintf(", attempt %d, not before %s", r.Attempt, r.NotBefore.UTC().Format(time.RFC3339))
	}
	msg += fmt.Sprintf(" (backup group %s, node pool %s)", r.BackupGroup, r.NodePool)
	return runlog.Append(ctx, s.db, q, r.ID, runlog.Entry{At: r.QueuedAt, Level: runlog.Info, Source: runlog.Controller, Message: msg})
}

func (s *Scheduler) insertRunRow(ctx context.Context, q queryer, r *Run) error {
	steps, _ := json.Marshal(r.Steps)
	if r.Steps == nil {
		steps = []byte("[]")
	}
	_, err := q.ExecContext(ctx, s.db.Rebind(`INSERT INTO runs (`+runCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, r.Device, r.BackupGroup, r.NodePool, r.Reason, r.Attempt, r.State, r.Priority, r.Force, r.RequestedBy,
		unixOf(r.NotBefore), unixOf(r.QueuedAt), unixOf(r.StartedAt), unixOf(r.FinishedAt), r.Collector, r.LeaseEpoch,
		unixOf(r.LeaseExpiry), string(r.FailureClass), r.Message, r.CredentialUsed, r.VersionID, r.Changed,
		r.CurrentStep, string(steps))
	return err
}

type sqlTx = sql.Tx

var sqlErrNoRows = sql.ErrNoRows

// Log returns a run's log lines after seq.
func (s *Scheduler) Log(ctx context.Context, runID string, after int) ([]runlog.Line, error) {
	return runlog.List(ctx, s.db, runID, after)
}

// RunningByCollector counts running runs per collector.
func (s *Scheduler) RunningByCollector(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT collector, COUNT(*) FROM runs WHERE state = 'running' GROUP BY collector")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var c string
		var n int
		if err := rows.Scan(&c, &n); err != nil {
			return nil, err
		}
		out[c] = n
	}
	return out, rows.Err()
}
