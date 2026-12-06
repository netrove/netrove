// Package scheduler decides when devices are backed up and hands the work
// to collectors.
//
// The design favors a database that is the single source of truth over
// in-memory queues, so the schedule survives restarts and every decision
// can be inspected:
//
//   - device_state holds each device's next run time, computed from its
//     backup group's schedule with a stable per-device spread.
//   - The planner turns due devices into queued runs, at most one active
//     run per device. A device whose circuit breaker is open gets a skipped
//     run instead, so the gap is visible.
//   - Collectors (the built-in one, and remote nodes later) claim queued
//     runs under a renewable lease, respecting each backup group's
//     concurrency. A collector that stops renewing loses the run to the
//     reaper, which fails and retries it.
//   - Completing a run renders and validates the configuration, stores a
//     version, and applies retries with exponential backoff and the
//     per-device circuit breaker.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/netrove/netrove/internal/failure"
	"github.com/netrove/netrove/internal/inventory"
	"github.com/netrove/netrove/internal/runlog"
	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/versions"
)

// DefaultLeaseTTL is how long a claim lasts without renewal.
const DefaultLeaseTTL = 90 * time.Second

// Intervals of the control loops.
const (
	tickInterval = 2 * time.Second
	syncInterval = time.Minute
)

// Scheduler plans runs and leases them to collectors.
type Scheduler struct {
	db       *store.DB
	inv      *inventory.Service
	versions *versions.Store
	log      *slog.Logger
	now      func() time.Time

	// LeaseTTL is how long a claim lasts without renewal.
	LeaseTTL time.Duration
	// OnVersion, if set, is called after a run stores a new version, for
	// delivering it to outputs. It must not block for long.
	OnVersion func(ctx context.Context, run *Run, v *versions.Version)
	// DisableTelnet refuses Telnet logins: runs of Telnet-only profiles
	// fail, and ssh-then-telnet profiles use SSH alone.
	DisableTelnet bool

	wake chan struct{}
}

// New returns a scheduler. Call Run to start its loops.
func New(db *store.DB, inv *inventory.Service, vs *versions.Store, log *slog.Logger) *Scheduler {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Scheduler{
		db: db, inv: inv, versions: vs, log: log, now: time.Now,
		LeaseTTL: DefaultLeaseTTL,
		wake:     make(chan struct{}, 1),
	}
}

// Wake returns a channel that receives when new work may be available.
func (s *Scheduler) Wake() <-chan struct{} { return s.wake }

func (s *Scheduler) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run runs the planner and reaper until ctx ends.
func (s *Scheduler) Run(ctx context.Context) error {
	lastSync := time.Time{}
	t := time.NewTicker(tickInterval)
	defer t.Stop()
	for {
		if time.Since(lastSync) >= syncInterval {
			if err := s.Sync(ctx); err != nil && ctx.Err() == nil {
				s.log.Error("scheduler sync failed", "err", err)
			}
			lastSync = time.Now()
		}
		if err := s.syncNew(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("scheduling new devices failed", "err", err)
		}
		if err := s.Reap(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("reaping expired leases failed", "err", err)
		}
		if n, err := s.PlanDue(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("planning due backups failed", "err", err)
		} else if n > 0 {
			s.notify()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// DeviceState is the scheduling state of one device.
type DeviceState struct {
	Device              string
	NextRunAt           time.Time
	LastRunID           string
	LastSuccessAt       time.Time
	LastFailureAt       time.Time
	LastFailureClass    string
	ConsecutiveFailures int
	BreakerOpenUntil    time.Time
	HostKey             string
}

// BreakerOpen reports whether the device's circuit breaker is open at t.
func (d *DeviceState) BreakerOpen(t time.Time) bool { return d.BreakerOpenUntil.After(t) }

const stateCols = `device, next_run_at, last_run_id, last_success_at, last_failure_at, last_failure_class,
	consecutive_failures, breaker_open_until, host_key`

func scanState(sc interface{ Scan(...any) error }) (*DeviceState, error) {
	var d DeviceState
	var next, success, fail, breaker int64
	err := sc.Scan(&d.Device, &next, &d.LastRunID, &success, &fail, &d.LastFailureClass,
		&d.ConsecutiveFailures, &breaker, &d.HostKey)
	if err != nil {
		return nil, notFound(err)
	}
	d.NextRunAt, d.LastSuccessAt, d.LastFailureAt = unixOrZero(next), unixOrZero(success), unixOrZero(fail)
	d.BreakerOpenUntil = unixOrZero(breaker)
	return &d, nil
}

// DeviceState returns a device's scheduling state.
func (s *Scheduler) DeviceState(ctx context.Context, device string) (*DeviceState, error) {
	return s.deviceState(ctx, s.db, device)
}

func (s *Scheduler) deviceState(ctx context.Context, q queryer, device string) (*DeviceState, error) {
	return scanState(q.QueryRowContext(ctx, s.db.Rebind("SELECT "+stateCols+" FROM device_state WHERE device = ?"), device))
}

// DeviceStates returns the scheduling state of every device, by name.
func (s *Scheduler) DeviceStates(ctx context.Context) (map[string]*DeviceState, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+stateCols+" FROM device_state")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*DeviceState{}
	for rows.Next() {
		d, err := scanState(rows)
		if err != nil {
			return nil, err
		}
		out[d.Device] = d
	}
	return out, rows.Err()
}

// ensureState creates a device's state row if it is missing. A new device
// is due immediately, so it is backed up as soon as it is added.
func (s *Scheduler) ensureState(ctx context.Context, q queryer, device, key string, next time.Time) error {
	var stmt string
	if s.db.Dialect() == store.MySQL {
		stmt = "INSERT IGNORE INTO device_state (device, schedule_key, next_run_at, last_run_id, last_success_at, last_failure_at, last_failure_class, consecutive_failures, breaker_open_until, host_key) VALUES (?, ?, ?, '', 0, 0, '', 0, 0, '')"
	} else {
		stmt = "INSERT INTO device_state (device, schedule_key, next_run_at, last_run_id, last_success_at, last_failure_at, last_failure_class, consecutive_failures, breaker_open_until, host_key) VALUES (?, ?, ?, '', 0, 0, '', 0, 0, '') ON CONFLICT (device) DO NOTHING"
	}
	_, err := q.ExecContext(ctx, s.db.Rebind(stmt), device, key, next.Unix())
	return err
}

// Sync creates state for new devices and recomputes next run times for
// devices whose backup group schedule changed.
func (s *Scheduler) Sync(ctx context.Context) error {
	now := s.now()
	groups, err := s.backupGroups(ctx)
	if err != nil {
		return err
	}
	devices, err := s.inv.ListDevices(ctx, inventory.DeviceFilter{})
	if err != nil {
		return err
	}
	keys := map[string]string{}
	rows, err := s.db.QueryContext(ctx, "SELECT device, schedule_key FROM device_state")
	if err != nil {
		return err
	}
	for rows.Next() {
		var d, k string
		if err := rows.Scan(&d, &k); err != nil {
			_ = rows.Close()
			return err
		}
		keys[d] = k
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, d := range devices {
		g, ok := groups[d.Spec.BackupGroup]
		if !ok {
			continue
		}
		key := scheduleKey(g.Spec.Schedule)
		old, exists := keys[d.Meta.Name]
		switch {
		case !exists:
			err = s.ensureState(ctx, s.db, d.Meta.Name, key, now)
		case old != key:
			next := nextRun(g.Spec.Schedule, d.Meta.Name, now)
			_, err = s.db.ExecContext(ctx, s.db.Rebind(
				"UPDATE device_state SET schedule_key = ?, next_run_at = ? WHERE device = ?"), key, next.Unix(), d.Meta.Name)
		}
		if err != nil {
			return fmt.Errorf("sync device %s: %w", d.Meta.Name, err)
		}
	}
	return nil
}

// syncNew creates state for devices added since the last sync, so they are
// backed up within seconds instead of at the next full sync.
func (s *Scheduler) syncNew(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx,
		"SELECT d.name, d.backup_group FROM devices d LEFT JOIN device_state ds ON ds.device = d.name WHERE ds.device IS NULL")
	if err != nil {
		return err
	}
	type dev struct{ name, group string }
	var fresh []dev
	for rows.Next() {
		var d dev
		if err := rows.Scan(&d.name, &d.group); err != nil {
			_ = rows.Close()
			return err
		}
		fresh = append(fresh, d)
	}
	if err := rows.Close(); err != nil || len(fresh) == 0 {
		return err
	}
	groups, err := s.backupGroups(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, d := range fresh {
		if g, ok := groups[d.group]; ok {
			if err := s.ensureState(ctx, s.db, d.name, scheduleKey(g.Spec.Schedule), now); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Scheduler) backupGroups(ctx context.Context) (map[string]inventory.Object[inventory.BackupGroupSpec], error) {
	list, err := s.inv.ListBackupGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]inventory.Object[inventory.BackupGroupSpec], len(list))
	for _, g := range list {
		out[g.Meta.Name] = g
	}
	return out, nil
}

// PlanDue queues runs for devices whose next run time has passed and
// returns how many it queued.
func (s *Scheduler) PlanDue(ctx context.Context) (int, error) {
	now := s.now()
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		"SELECT device, next_run_at FROM device_state WHERE next_run_at <= ? ORDER BY next_run_at LIMIT 1000"), now.Unix())
	if err != nil {
		return 0, err
	}
	type due struct {
		device string
		at     int64
	}
	var dues []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.device, &d.at); err != nil {
			_ = rows.Close()
			return 0, err
		}
		dues = append(dues, d)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if len(dues) == 0 {
		return 0, nil
	}
	groups, err := s.backupGroups(ctx)
	if err != nil {
		return 0, err
	}
	queued := 0
	for _, d := range dues {
		ok, err := s.planDevice(ctx, d.device, d.at, groups, now)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue // deleted meanwhile; the cascade removes its state
			}
			return queued, fmt.Errorf("plan %s: %w", d.device, err)
		}
		if ok {
			queued++
		}
	}
	return queued, nil
}

func (s *Scheduler) planDevice(ctx context.Context, name string, dueAt int64,
	groups map[string]inventory.Object[inventory.BackupGroupSpec], now time.Time) (bool, error) {
	dev, err := s.inv.GetDevice(ctx, name)
	if err != nil {
		return false, notFound(err)
	}
	g, ok := groups[dev.Spec.BackupGroup]
	if !ok {
		return false, nil
	}
	next := nextRun(g.Spec.Schedule, name, now)
	queued := false
	var skipped *Run
	err = s.db.InTx(ctx, func(tx *sqlTx) error {
		queued, skipped = false, nil
		// Advancing next_run_at conditionally makes planning idempotent
		// if two control planes ever plan the same device.
		res, err := tx.ExecContext(ctx, s.db.Rebind(
			"UPDATE device_state SET next_run_at = ?, schedule_key = ? WHERE device = ? AND next_run_at = ?"),
			next.Unix(), scheduleKey(g.Spec.Schedule), name, dueAt)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		if !dev.Spec.IsEnabled() || !dev.Ready || g.Spec.Paused {
			return nil
		}
		if active, err := s.activeRun(ctx, tx, name); err != nil || active != nil {
			return err
		}
		st, err := s.deviceState(ctx, tx, name)
		if err != nil {
			return err
		}
		r := s.newRun(dev, ReasonSchedule, priorityScheduled+g.Spec.Priority, now)
		if st.BreakerOpen(now) {
			r.State = StateSkipped
			r.FinishedAt = now
			r.FailureClass = failure.CircuitOpen
			skipped = r
			r.Message = fmt.Sprintf("skipped: the circuit breaker opened after %d consecutive failures and stays open until %s; "+
				"run a backup now to try earlier", st.ConsecutiveFailures, st.BreakerOpenUntil.Format(time.RFC3339))
			return s.insertRun(ctx, tx, r)
		}
		queued = true
		return s.insertRun(ctx, tx, r)
	})
	if err == nil && skipped != nil {
		s.logf(ctx, skipped.ID, runlog.Warn, "%s", skipped.Message)
	}
	return queued, err
}

func (s *Scheduler) newRun(dev inventory.Device, reason string, priority int, now time.Time) *Run {
	pool := "default"
	if ap, err := s.inv.GetAccessProfile(context.Background(), dev.Spec.AccessProfile); err == nil {
		pool = ap.Spec.NodePool
	}
	return &Run{
		ID: store.NewSortableID(now), Device: dev.Meta.Name, BackupGroup: dev.Spec.BackupGroup, NodePool: pool,
		Reason: reason, Attempt: 1, State: StateQueued, Priority: priority,
		NotBefore: now, QueuedAt: now,
	}
}

// NotReadyError is returned when a device cannot be backed up yet.
type NotReadyError struct {
	Device   string
	Problems []string
}

func (e *NotReadyError) Error() string {
	return fmt.Sprintf("device %s is not ready to back up: %s", e.Device, strings.Join(e.Problems, "; "))
}

// BackupOptions tune a manual backup.
type BackupOptions struct {
	// Force stores the configuration even if it shrank suspiciously.
	Force       bool
	RequestedBy string
}

// BackupNow queues a manual backup of device, ahead of scheduled work and
// regardless of its circuit breaker. If the device already has a queued or
// running backup, that run is returned with created false.
func (s *Scheduler) BackupNow(ctx context.Context, device string, opt BackupOptions) (*Run, bool, error) {
	dev, err := s.inv.GetDevice(ctx, device)
	if err != nil {
		return nil, false, notFound(err)
	}
	if !dev.Ready {
		return nil, false, &NotReadyError{Device: device, Problems: dev.Problems}
	}
	g, err := s.inv.GetBackupGroup(ctx, dev.Spec.BackupGroup)
	if err != nil {
		return nil, false, err
	}
	now := s.now()
	var run *Run
	created := false
	err = s.db.InTx(ctx, func(tx *sqlTx) error {
		active, err := s.activeRun(ctx, tx, device)
		if err != nil {
			return err
		}
		if active != nil {
			run, created = active, false
			if opt.Force && !active.Force && active.State == StateQueued {
				active.Force = true
				_, err = tx.ExecContext(ctx, s.db.Rebind("UPDATE runs SET force_save = ? WHERE id = ?"), true, active.ID)
			}
			return err
		}
		next := nextRun(g.Spec.Schedule, device, now)
		if err := s.ensureState(ctx, tx, device, scheduleKey(g.Spec.Schedule), next); err != nil {
			return err
		}
		run = s.newRun(dev, ReasonManual, priorityManual, now)
		run.Force, run.RequestedBy = opt.Force, opt.RequestedBy
		created = true
		return s.insertRun(ctx, tx, run)
	})
	if err != nil {
		return nil, false, err
	}
	if created {
		s.notify()
	}
	return run, created, nil
}

// ResetBreaker closes a device's circuit breaker.
func (s *Scheduler) ResetBreaker(ctx context.Context, device string) error {
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		"UPDATE device_state SET breaker_open_until = 0, consecutive_failures = 0 WHERE device = ?"), device)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.inv.GetDevice(ctx, device); err != nil {
			return notFound(err)
		}
	}
	return nil
}

// ForgetHostKey clears the SSH host key trusted for a device, so the next
// backup trusts whatever key the device presents. Use it after replacing
// a device or regenerating its keys.
func (s *Scheduler) ForgetHostKey(ctx context.Context, device string) error {
	if _, err := s.inv.GetDevice(ctx, device); err != nil {
		return notFound(err)
	}
	_, err := s.db.ExecContext(ctx, s.db.Rebind("UPDATE device_state SET host_key = '' WHERE device = ?"), device)
	return err
}

func notFound(err error) error {
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, sqlErrNoRows) {
		return ErrNotFound
	}
	return err
}
