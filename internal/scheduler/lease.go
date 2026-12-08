package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"github.com/netrove/netrove/internal/collect"
	"github.com/netrove/netrove/internal/failure"
	"github.com/netrove/netrove/internal/inventory"
	"github.com/netrove/netrove/internal/runlog"
	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/versions"
	"github.com/netrove/netrove/internal/worker"
)

// ErrLeaseLost is returned when a collector renews or completes a run it no
// longer holds, because the lease expired and the run was reaped or claimed
// again.
var ErrLeaseLost = worker.ErrLeaseLost

// Lease is a claimed run with the job to execute.
type Lease struct {
	Run   *Run
	Epoch int64
	Job   collect.Job
	// Expires is when the lease ends unless renewed.
	Expires time.Time
}

// Claim leases up to max queued runs from the given node pools to
// collector, respecting each backup group's concurrency limit.
func (s *Scheduler) Claim(ctx context.Context, collector string, pools []string, max int) ([]Lease, error) {
	if max <= 0 || len(pools) == 0 {
		return nil, nil
	}
	groups, err := s.backupGroups(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	expires := now.Add(s.LeaseTTL)
	var claimed []*Run
	err = s.db.InTx(ctx, func(tx *sqlTx) error {
		claimed = claimed[:0]
		running := map[string]int{}
		rows, err := tx.QueryContext(ctx, "SELECT backup_group, COUNT(*) FROM runs WHERE state = 'running' GROUP BY backup_group")
		if err != nil {
			return err
		}
		for rows.Next() {
			var g string
			var n int
			if err := rows.Scan(&g, &n); err != nil {
				_ = rows.Close()
				return err
			}
			running[g] = n
		}
		if err := rows.Close(); err != nil {
			return err
		}

		args := []any{now.Unix()}
		for _, p := range pools {
			args = append(args, p)
		}
		args = append(args, max*4+20)
		rows, err = tx.QueryContext(ctx, s.db.Rebind("SELECT "+runCols+
			" FROM runs WHERE state = 'queued' AND not_before <= ? AND node_pool IN ("+
			strings.TrimSuffix(strings.Repeat("?, ", len(pools)), ", ")+
			") ORDER BY priority DESC, queued_at, id LIMIT ?"), args...)
		if err != nil {
			return err
		}
		var candidates []*Run
		for rows.Next() {
			r, err := scanRun(rows)
			if err != nil {
				_ = rows.Close()
				return err
			}
			candidates = append(candidates, r)
		}
		if err := rows.Close(); err != nil {
			return err
		}

		for _, r := range candidates {
			if len(claimed) == max {
				break
			}
			limit := 1
			if g, ok := groups[r.BackupGroup]; ok {
				limit = g.Spec.Concurrency
			}
			if running[r.BackupGroup] >= limit {
				continue
			}
			res, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE runs SET state = 'running', collector = ?,
				lease_epoch = lease_epoch + 1, lease_expires_at = ?, started_at = ?
				WHERE id = ? AND state = 'queued'`), collector, expires.Unix(), now.Unix(), r.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			running[r.BackupGroup]++
			r.State, r.Collector, r.LeaseEpoch, r.LeaseExpiry, r.StartedAt = StateRunning, collector, r.LeaseEpoch+1, expires, now
			claimed = append(claimed, r)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	leases := make([]Lease, 0, len(claimed))
	for _, r := range claimed {
		s.logf(ctx, r.ID, runlog.Info, "claimed by collector %s from node pool %s (attempt %d); the lease lasts %s unless renewed",
			collector, r.NodePool, r.Attempt, s.LeaseTTL)
		job, problem, err := s.buildJob(ctx, r)
		if err != nil || problem != "" {
			msg := problem
			class := failure.Class("")
			if err != nil {
				msg, class = "could not prepare the backup: "+err.Error(), failure.Internal
			}
			s.logf(ctx, r.ID, runlog.Error, "not started: %s", msg)
			if ferr := s.finish(ctx, r, r.LeaseEpoch, outcome{state: StateSkipped, class: class, message: msg}, nil); ferr != nil {
				s.log.Error("could not record a run that was not started", "run", r.ID, "err", ferr)
			}
			continue
		}
		leases = append(leases, Lease{Run: r, Epoch: r.LeaseEpoch, Job: job, Expires: expires})
	}
	return leases, nil
}

// buildJob gathers what a collector needs. A non-empty problem means the
// device can no longer be backed up as configured.
func (s *Scheduler) buildJob(ctx context.Context, r *Run) (collect.Job, string, error) {
	dev, err := s.inv.GetDevice(ctx, r.Device)
	if errors.Is(notFound(err), ErrNotFound) {
		return collect.Job{}, "the device was deleted before the backup started", nil
	}
	if err != nil {
		return collect.Job{}, "", err
	}
	if !dev.Ready {
		return collect.Job{}, "the device is no longer ready: " + strings.Join(dev.Problems, "; "), nil
	}
	tmpl, err := s.inv.Template(ctx, dev.Spec.Template)
	if errors.Is(err, inventory.ErrNotFound) {
		return collect.Job{}, fmt.Sprintf("template %q no longer exists", dev.Spec.Template), nil
	}
	if err != nil && tmpl != nil {
		return collect.Job{}, err.Error(), nil // stored but invalid
	}
	if err != nil {
		return collect.Job{}, "", err
	}
	ap, err := s.inv.GetAccessProfile(ctx, dev.Spec.AccessProfile)
	if err != nil {
		return collect.Job{}, "", fmt.Errorf("access profile %s: %w", dev.Spec.AccessProfile, err)
	}
	job := collect.Job{
		RunID: r.ID, Device: dev.Meta.Name, Address: dev.Spec.Address, Port: ap.Spec.Port,
		Template: tmpl.Name(), TemplateYAML: tmpl.Raw,
		LegacyAlgorithms: ap.Spec.LegacyAlgorithms,
		ConnectTimeout:   collect.Duration(time.Duration(ap.Spec.ConnectTimeoutSeconds) * time.Second),
		CommandTimeout:   collect.Duration(time.Duration(ap.Spec.CommandTimeoutSeconds) * time.Second),
	}
	if dev.Spec.Port != 0 {
		job.Port = dev.Spec.Port
	}
	switch ap.Spec.Protocol {
	case inventory.ProtocolTelnet:
		if s.DisableTelnet {
			return collect.Job{}, fmt.Sprintf("access profile %s uses Telnet, which is disabled on this controller", ap.Meta.Name), nil
		}
		job.Protocols = []string{collect.ProtocolTelnet}
	case inventory.ProtocolSSHThenTelnet:
		job.Protocols = []string{collect.ProtocolSSH, collect.ProtocolTelnet}
		job.TelnetPort = ap.Spec.TelnetPort
		if s.DisableTelnet {
			job.Protocols = job.Protocols[:1]
		}
	default:
		job.Protocols = []string{collect.ProtocolSSH}
	}
	for _, name := range ap.Spec.Credentials {
		spec, sec, err := s.inv.CredentialSecrets(ctx, name)
		if err != nil {
			return collect.Job{}, "", fmt.Errorf("credential %s: %w", name, err)
		}
		c := collect.Credential{Name: name, Username: spec.Username}
		for dst, src := range map[*string]*string{
			&c.Password: sec.Password, &c.PrivateKey: sec.PrivateKey,
			&c.PrivateKeyPassphrase: sec.PrivateKeyPassphrase, &c.EnablePassword: sec.EnablePassword,
		} {
			if src != nil {
				*dst = *src
			}
		}
		job.Credentials = append(job.Credentials, c)
	}
	if st, err := s.deviceState(ctx, s.db, r.Device); err == nil {
		job.HostKey = st.HostKey
	}
	return job, "", nil
}

// Renew extends a lease. It returns ErrLeaseLost if the collector no
// longer holds the run, or never did.
func (s *Scheduler) Renew(ctx context.Context, collector, runID string, epoch int64) (time.Time, error) {
	expires := s.now().Add(s.LeaseTTL)
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		"UPDATE runs SET lease_expires_at = ? WHERE id = ? AND state = 'running' AND lease_epoch = ? AND collector = ?"),
		expires.Unix(), runID, epoch, collector)
	if err != nil {
		return time.Time{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return time.Time{}, ErrLeaseLost
	}
	return expires, nil
}

// Report records a running backup's progress and extends its lease.
func (s *Scheduler) Report(ctx context.Context, collector, runID string, epoch int64, p collect.Progress) (time.Time, error) {
	expires := s.now().Add(s.LeaseTTL)
	steps := p.Steps
	if steps == nil {
		steps = []collect.Step{}
	}
	stepsJSON, _ := json.Marshal(steps)
	current := p.Current
	if len(current) > 255 {
		current = current[:255]
	}
	res, err := s.db.ExecContext(ctx, s.db.Rebind(`UPDATE runs SET lease_expires_at = ?, current_step = ?, steps = ?
		WHERE id = ? AND state = 'running' AND lease_epoch = ? AND collector = ?`),
		expires.Unix(), current, string(stepsJSON), runID, epoch, collector)
	if err != nil {
		return time.Time{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return time.Time{}, ErrLeaseLost
	}
	if err := s.storeCollectorLog(ctx, runID, p.Log); err != nil {
		s.log.Warn("could not store a run's log", "run", runID, "err", err)
	}
	return expires, nil
}

// storeCollectorLog stores the collector's log lines not stored yet. The
// collector always sends its whole log, so a dropped report loses nothing.
func (s *Scheduler) storeCollectorLog(ctx context.Context, runID string, lines []collect.LogLine) error {
	if len(lines) == 0 {
		return nil
	}
	return s.db.InTx(ctx, func(tx *sqlTx) error {
		var stored int
		if err := tx.QueryRowContext(ctx, s.db.Rebind("SELECT log_lines FROM runs WHERE id = ?"), runID).Scan(&stored); err != nil {
			return err
		}
		if stored >= len(lines) {
			return nil
		}
		if err := runlog.Append(ctx, s.db, tx, runID, runlog.FromCollector(lines[stored:])...); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.db.Rebind("UPDATE runs SET log_lines = ? WHERE id = ?"), len(lines), runID)
		return err
	})
}

// logf adds a control plane line to a run's log; failures are only logged.
func (s *Scheduler) logf(ctx context.Context, runID, level, format string, args ...any) {
	if err := runlog.Printf(ctx, s.db, s.db, runID, runlog.Controller, level, format, args...); err != nil {
		s.log.Warn("could not write a run's log", "run", runID, "err", err)
	}
}

// Release gives a claimed run back to the queue without counting an
// attempt, for a collector that is shutting down.
func (s *Scheduler) Release(ctx context.Context, collector, runID string, epoch int64) error {
	res, err := s.db.ExecContext(ctx, s.db.Rebind(`UPDATE runs SET state = 'queued', collector = '',
		started_at = 0, lease_expires_at = 0, current_step = '', steps = '[]' WHERE id = ? AND state = 'running' AND lease_epoch = ? AND collector = ?`),
		runID, epoch, collector)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLeaseLost
	}
	s.notify()
	return nil
}

type outcome struct {
	state   string
	class   failure.Class
	message string
	version *versions.Version
	changed bool
	// retryable overrides the class's own retry behavior when set.
	retryable *bool
	// log holds the control plane's lines about processing the result.
	log []string
}

// Complete records a collector's result: it renders and validates the
// configuration, stores a version, and schedules a retry or opens the
// circuit breaker on failure.
func (s *Scheduler) Complete(ctx context.Context, collector, runID string, epoch int64, res *collect.Result) (*Run, error) {
	r, err := s.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if r.State != StateRunning || r.LeaseEpoch != epoch || r.Collector != collector {
		return nil, ErrLeaseLost
	}
	if res != nil {
		if err := s.storeCollectorLog(ctx, r.ID, res.Log); err != nil {
			s.log.Warn("could not store a run's log", "run", r.ID, "err", err)
		}
	}
	out := s.evaluate(ctx, r, res)
	if err := s.finish(ctx, r, epoch, out, res); err != nil {
		return nil, err
	}
	if out.changed && s.OnVersion != nil {
		s.OnVersion(ctx, r, out.version)
	}
	return s.GetRun(ctx, runID)
}

// evaluate turns a collector result into an outcome. A panic while
// rendering or storing fails only this run.
func (s *Scheduler) evaluate(ctx context.Context, r *Run, res *collect.Result) (out outcome) {
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("panic while processing a backup result", "run", r.ID, "device", r.Device, "panic", p, "stack", string(debug.Stack()))
			out = outcome{state: StateFailed, class: failure.Internal, message: fmt.Sprintf("internal error while processing the result: %v", p)}
		}
	}()
	if res == nil {
		return outcome{state: StateFailed, class: failure.Internal, message: "the collector returned no result"}
	}
	if !res.OK() {
		class := res.FailureClass
		if !failure.Valid(class) {
			class = failure.Internal
		}
		return outcome{state: StateFailed, class: class, message: res.Message}
	}
	dev, err := s.inv.GetDevice(ctx, r.Device)
	if err != nil {
		return outcome{state: StateSkipped, message: "the device was deleted while it was being backed up"}
	}
	tmpl, err := s.inv.Template(ctx, dev.Spec.Template)
	if err != nil {
		msg := err.Error()
		if errors.Is(err, inventory.ErrNotFound) {
			msg = fmt.Sprintf("template %q no longer exists", dev.Spec.Template)
		}
		return outcome{state: StateFailed, class: failure.Internal, message: msg}
	}
	var notes []string
	cfg, err := tmpl.Render(res.Outputs)
	if err != nil {
		return outcome{state: StateFailed, class: failure.OutputInvalid, message: err.Error()}
	}
	raw := 0
	for _, o := range res.Outputs {
		raw += len(o)
	}
	notes = append(notes, fmt.Sprintf("rendered the configuration with template %s: %d bytes of command output became %d bytes, %d lines, after filters and secret masking",
		tmpl.Name(), raw, len(cfg), versions.CountLines(cfg)))
	if err := tmpl.Validate(cfg); err != nil {
		return outcome{state: StateFailed, class: failure.OutputInvalid, message: err.Error(), log: notes}
	}
	notes = append(notes, "the configuration passed the template's completeness checks")
	saved, err := s.versions.Save(ctx, versions.SaveRequest{
		Device: r.Device, Template: tmpl.Name(), RunID: r.ID, Config: cfg, Force: r.Force,
	})
	var shrink *versions.ShrinkError
	if errors.As(err, &shrink) {
		no := false // the device will return the same output on retry
		return outcome{state: StateFailed, class: failure.OutputInvalid, message: shrink.Error(), retryable: &no, log: notes}
	}
	if err != nil {
		return outcome{state: StateFailed, class: failure.Internal, message: "could not store the configuration: " + err.Error(), log: notes}
	}
	msg := "no change since version " + fmt.Sprint(saved.Version.Number)
	if saved.Changed {
		msg = fmt.Sprintf("saved version %d (+%d -%d lines)", saved.Version.Number, saved.Version.LinesAdded, saved.Version.LinesRemoved)
		notes = append(notes, fmt.Sprintf("%s; sha256 %s", msg, saved.Version.Hash[:12]))
	} else {
		notes = append(notes, fmt.Sprintf("the configuration is identical to version %d (sha256 %s), so no version was created", saved.Version.Number, saved.Version.Hash[:12]))
	}
	v := saved.Version
	return outcome{state: StateSucceeded, message: msg, version: &v, changed: saved.Changed, log: notes}
}

// finish writes the outcome of a run held at epoch, updates the device's
// state and queues a retry when the failure allows one.
func (s *Scheduler) finish(ctx context.Context, r *Run, epoch int64, out outcome, res *collect.Result) error {
	now := s.now()
	g, gerr := s.inv.GetBackupGroup(ctx, r.BackupGroup)
	steps := []collect.Step{}
	if res == nil && r.Steps != nil {
		steps = r.Steps // keep what was reported live, e.g. for a reaped run
	}
	credUsed, hostKey := "", ""
	if res != nil {
		if res.Steps != nil {
			steps = res.Steps
		}
		credUsed, hostKey = res.CredentialUsed, res.HostKey
	}
	stepsJSON, _ := json.Marshal(steps)
	versionID := ""
	if out.version != nil {
		versionID = out.version.ID
	}

	retry := false
	if out.state == StateFailed && gerr == nil {
		retryable := false
		if info, ok := failure.Lookup(out.class); ok {
			retryable = info.Retryable
		}
		if out.retryable != nil {
			retryable = *out.retryable
		}
		retry = retryable && r.Attempt < g.Spec.Retry.Attempts
	}

	err := s.db.InTx(ctx, func(tx *sqlTx) error {
		res, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE runs SET state = ?, finished_at = ?, failure_class = ?,
			message = ?, credential_used = ?, version_id = ?, changed = ?, steps = ?, lease_expires_at = 0, current_step = ''
			WHERE id = ? AND state = 'running' AND lease_epoch = ?`),
			out.state, now.Unix(), string(out.class), out.message, credUsed, versionID, out.changed, string(stepsJSON),
			r.ID, epoch)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrLeaseLost
		}
		switch {
		case out.state == StateSucceeded:
			_, err = tx.ExecContext(ctx, s.db.Rebind(`UPDATE device_state SET last_run_id = ?, last_success_at = ?,
				consecutive_failures = 0, breaker_open_until = 0,
				host_key = CASE WHEN host_key = '' THEN ? ELSE host_key END WHERE device = ?`),
				r.ID, now.Unix(), hostKey, r.Device)
		case out.state == StateFailed && retry:
			_, err = tx.ExecContext(ctx, s.db.Rebind(`UPDATE device_state SET last_run_id = ?, last_failure_at = ?,
				last_failure_class = ? WHERE device = ?`), r.ID, now.Unix(), string(out.class), r.Device)
			if err != nil {
				return err
			}
			next := &Run{
				ID: store.NewSortableID(now), Device: r.Device, BackupGroup: r.BackupGroup, NodePool: r.NodePool,
				Reason: ReasonRetry, Attempt: r.Attempt + 1, State: StateQueued,
				Priority: max(r.Priority, priorityRetry), Force: r.Force, RequestedBy: r.RequestedBy,
				NotBefore: now.Add(backoff(g.Spec.Retry, r.Attempt)), QueuedAt: now,
			}
			err = s.insertRun(ctx, tx, next)
		case out.state == StateFailed:
			breakerUntil := int64(0)
			if gerr == nil {
				if d, perr := time.ParseDuration(g.Spec.Breaker.OpenFor); perr == nil {
					breakerUntil = now.Add(d).Unix()
				}
			}
			threshold := 5
			if gerr == nil {
				threshold = g.Spec.Breaker.ConsecutiveFailures
			}
			_, err = tx.ExecContext(ctx, s.db.Rebind(`UPDATE device_state SET last_run_id = ?, last_failure_at = ?,
				last_failure_class = ?,
				breaker_open_until = CASE WHEN consecutive_failures + 1 >= ? THEN ? ELSE breaker_open_until END,
				consecutive_failures = consecutive_failures + 1
				WHERE device = ?`), r.ID, now.Unix(), string(out.class), threshold, breakerUntil, r.Device)
			// breaker_open_until is assigned first because MySQL evaluates
			// SET clauses in order, using values already assigned.
		}
		return err
	})
	if err != nil {
		return err
	}
	s.logOutcome(ctx, r, out, retry, g, gerr == nil, now)
	switch out.state {
	case StateSucceeded:
		s.log.Info("backup finished", "run", r.ID, "device", r.Device, "changed", out.changed, "message", out.message)
	case StateFailed:
		s.log.Warn("backup failed", "run", r.ID, "device", r.Device, "attempt", r.Attempt,
			"class", out.class, "retry", retry, "message", out.message)
	}
	return nil
}

// Reap fails runs whose collector stopped renewing the lease. They are
// retried like any retryable failure.
func (s *Scheduler) Reap(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		"SELECT "+runCols+" FROM runs WHERE state = 'running' AND lease_expires_at < ?"), s.now().Unix())
	if err != nil {
		return err
	}
	var expired []*Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			_ = rows.Close()
			return err
		}
		expired = append(expired, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	yes := true
	for _, r := range expired {
		out := outcome{
			state: StateFailed, class: failure.Internal, retryable: &yes,
			message: fmt.Sprintf("collector %s stopped responding%s and its lease expired; the backup will be retried", r.Collector, during(r.CurrentStep)),
		}
		if err := s.finish(ctx, r, r.LeaseEpoch, out, nil); err != nil && !errors.Is(err, ErrLeaseLost) {
			return err
		}
	}
	return nil
}

func during(step string) string {
	if step == "" {
		return ""
	}
	return fmt.Sprintf(" during step %q", step)
}

// logOutcome writes the end of a run's story to its log.
func (s *Scheduler) logOutcome(ctx context.Context, r *Run, out outcome, retry bool,
	g inventory.Object[inventory.BackupGroupSpec], haveGroup bool, now time.Time) {
	for _, n := range out.log {
		s.logf(ctx, r.ID, runlog.Info, "%s", n)
	}
	took := ""
	if !r.StartedAt.IsZero() {
		took = " after " + now.Sub(r.StartedAt).Round(time.Second).String()
	}
	switch out.state {
	case StateSucceeded:
		s.logf(ctx, r.ID, runlog.Info, "backup succeeded%s: %s", took, out.message)
	case StateSkipped:
		s.logf(ctx, r.ID, runlog.Warn, "backup skipped: %s", out.message)
	case StateFailed:
		s.logf(ctx, r.ID, runlog.Error, "backup failed%s: %s: %s", took, out.class, out.message)
		if info, ok := failure.Lookup(out.class); ok {
			s.logf(ctx, r.ID, runlog.Info, "advice: %s", info.Advice)
		}
		if !haveGroup {
			return
		}
		switch {
		case retry:
			wait := backoff(g.Spec.Retry, r.Attempt)
			s.logf(ctx, r.ID, runlog.Info, "will retry as attempt %d of %d in %s", r.Attempt+1, g.Spec.Retry.Attempts, wait)
		case r.Attempt >= g.Spec.Retry.Attempts:
			s.logf(ctx, r.ID, runlog.Info, "no retry: this was attempt %d of %d allowed by backup group %s", r.Attempt, g.Spec.Retry.Attempts, g.Meta.Name)
		default:
			s.logf(ctx, r.ID, runlog.Info, "no retry: %s failures do not go away by retrying", out.class)
		}
		if !retry {
			if st, err := s.DeviceState(ctx, r.Device); err == nil {
				if st.BreakerOpen(now) {
					s.logf(ctx, r.ID, runlog.Warn, "circuit breaker open after %d consecutive failed backups: scheduled backups of %s pause until %s",
						st.ConsecutiveFailures, r.Device, st.BreakerOpenUntil.Format(time.RFC3339))
				} else {
					s.logf(ctx, r.ID, runlog.Info, "%d consecutive failed backups; the circuit breaker opens at %d",
						st.ConsecutiveFailures, g.Spec.Breaker.ConsecutiveFailures)
				}
			}
		}
	}
}
