package scheduler

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netrove/netrove/internal/collect"
	"github.com/netrove/netrove/internal/collect/fakedevice"
	"github.com/netrove/netrove/internal/failure"
	"github.com/netrove/netrove/internal/inventory"
	"github.com/netrove/netrove/internal/metrics"
	"github.com/netrove/netrove/internal/secrets"
	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/store/storetest"
	"github.com/netrove/netrove/internal/templates"
	"github.com/netrove/netrove/internal/versions"
)

func TestNextRun(t *testing.T) {
	at := time.Date(2026, 3, 7, 10, 17, 0, 0, time.UTC)
	every := inventory.Schedule{Every: "4h", Timezone: "UTC"}
	n1 := nextRun(every, "core1", at)
	if !n1.After(at) || n1.Sub(at) > 4*time.Hour {
		t.Fatalf("every 4h: %v", n1)
	}
	if n2 := nextRun(every, "core1", n1); n2.Sub(n1) != 4*time.Hour {
		t.Fatalf("phase not stable: %v then %v", n1, n2)
	}

	daily := inventory.Schedule{DailyAt: "02:00", Timezone: "America/Chicago"}
	june := time.Date(2026, 6, 10, 10, 17, 0, 0, time.UTC) // 05:17 in Chicago
	local := nextRun(daily, "core1", june).In(daily.Location())
	if local.Day() != 11 || local.Hour() != 2 || local.Minute() >= 30 {
		t.Fatalf("daily: %v", local)
	}
	// 2026-03-08 02:00 does not exist in Chicago; the run still happens
	// that night rather than being skipped.
	n := nextRun(daily, "core1", at)
	if d := n.Sub(at); d < 12*time.Hour || d > 24*time.Hour {
		t.Fatalf("daily across DST: %v (%v later)", n, d)
	}

	p := inventory.RetryPolicy{InitialBackoff: "30s", MaxBackoff: "2m"}
	for attempt, want := range map[int]time.Duration{1: 30 * time.Second, 2: time.Minute, 3: 2 * time.Minute, 6: 2 * time.Minute} {
		if got := backoff(p, attempt); got != want {
			t.Errorf("backoff(%d) = %v, want %v", attempt, got, want)
		}
	}
}

func TestNextRunCron(t *testing.T) {
	// Weekdays at 02:00 and 14:00 in Chicago.
	s := inventory.Schedule{Cron: "0 2,14 * * 1-5", Timezone: "America/Chicago"}
	loc := s.Location()
	fri := time.Date(2026, 6, 12, 15, 0, 0, 0, loc) // Friday 15:00
	n := nextRun(s, "core1", fri).In(loc)
	if n.Weekday() != time.Monday || n.Hour() != 2 || n.Minute() >= 30 {
		t.Fatalf("weekend skipped: %v", n)
	}
	n2 := nextRun(s, "core1", n).In(loc)
	if n2.Weekday() != time.Monday || n2.Hour() != 14 || n2.Sub(n) != 12*time.Hour {
		t.Fatalf("second run of the day: %v", n2)
	}
	// Just after a match, a device whose spread has not elapsed yet still
	// runs for that match.
	if m := nextRun(s, "core1", n.Add(-time.Second)); !m.Equal(n) {
		t.Fatalf("due run lost: %v, want %v", m, n)
	}

	// Devices are spread over at most the gap between matches.
	every10 := inventory.Schedule{Cron: "*/10 * * * *", Timezone: "UTC"}
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	for _, dev := range []string{"a", "b", "c", "d", "e", "f"} {
		r := nextRun(every10, dev, at)
		if !r.After(at) || r.Sub(at) > 10*time.Minute {
			t.Fatalf("%s: %v", dev, r)
		}
		if r2 := nextRun(every10, dev, r); r2.Sub(r) != 10*time.Minute {
			t.Fatalf("%s: phase not stable: %v then %v", dev, r, r2)
		}
	}

	// 02:30 does not exist in Chicago on 2026-03-08. Like Kubernetes
	// CronJobs, the match is skipped that day.
	dst := inventory.Schedule{Cron: "30 2 * * *", Timezone: "America/Chicago"}
	sat := time.Date(2026, 3, 7, 12, 0, 0, 0, loc)
	if r := nextRun(dst, "core1", sat).In(loc); r.Day() != 9 || r.Hour() != 2 {
		t.Fatalf("cron across DST: %v", r)
	}

	if scheduleKey(s) == scheduleKey(inventory.Schedule{Cron: "0 2 * * *", Timezone: "America/Chicago"}) {
		t.Fatal("schedule key ignores cron")
	}
}

type env struct {
	s   *Scheduler
	inv *inventory.Service
	vs  *versions.Store
	db  *store.DB

	mu    sync.Mutex
	clock time.Time
}

func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	e.clock = e.clock.Add(d)
	e.mu.Unlock()
}

func newEnv(t *testing.T, db *store.DB) *env {
	t.Helper()
	ctx := context.Background()
	box, _ := secrets.New(bytes.Repeat([]byte{1}, secrets.KeyLen))
	reg, err := templates.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	inv := inventory.NewService(db, box, reg)
	if err := inv.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	pw, en := "pw-good", "en-good"
	if _, _, err := inv.PutCredential(ctx, inventory.Object[inventory.CredentialSpec]{
		Meta: inventory.Meta{Name: "tacacs"}, Spec: inventory.CredentialSpec{Username: "backup"},
	}, inventory.CredentialSecrets{Password: &pw, EnablePassword: &en}, inventory.CreateOnly); err != nil {
		t.Fatal(err)
	}
	ap, _ := inv.GetAccessProfile(ctx, "default")
	ap.Spec.Credentials = []string{"tacacs"}
	ap.Spec.ConnectTimeoutSeconds, ap.Spec.CommandTimeoutSeconds = 5, 5
	if _, _, err := inv.PutAccessProfile(ctx, ap, inventory.Upsert); err != nil {
		t.Fatal(err)
	}
	vs := versions.New(db)
	e := &env{inv: inv, vs: vs, db: db, clock: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)}
	e.s = New(db, inv, vs, nil)
	e.s.now = func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.clock }
	return e
}

func (e *env) addDevice(t *testing.T, name, addr string, port int) {
	t.Helper()
	if _, _, err := e.inv.PutDevice(context.Background(), inventory.Object[inventory.DeviceSpec]{
		Meta: inventory.Meta{Name: name},
		Spec: inventory.DeviceSpec{Address: addr, Port: port, Template: "cisco-ios"},
	}, inventory.CreateOnly); err != nil {
		t.Fatal(err)
	}
}

func (e *env) setGroup(t *testing.T, fn func(*inventory.BackupGroupSpec)) {
	t.Helper()
	g, err := e.inv.GetBackupGroup(context.Background(), "daily")
	if err != nil {
		t.Fatal(err)
	}
	fn(&g.Spec)
	if _, _, err := e.inv.PutBackupGroup(context.Background(), g, inventory.Upsert); err != nil {
		t.Fatal(err)
	}
}

func iosDevice(t *testing.T) *fakedevice.Server {
	return fakedevice.Start(t, iosSpec(t))
}

func iosSpec(t *testing.T) fakedevice.Device {
	run, err := os.ReadFile("../templates/testdata/cisco-ios.raw.txt")
	if err != nil {
		t.Fatal(err)
	}
	return fakedevice.Device{
		Hostname:       "core-sw01",
		Users:          map[string]string{"backup": "pw-good"},
		EnablePassword: "en-good",
		Commands: map[string]string{
			"terminal width 0":    "",
			"show version":        "Cisco IOS XE Software, Version 17.09.04a\ncore-sw01 uptime is 3 weeks",
			"show inventory":      `NAME: "Chassis", DESCR: "C9300-48P"`,
			"show running-config": strings.ReplaceAll(string(run), "\r", ""),
		},
	}
}

func TestEndToEndWithLocalCollector(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		e := newEnv(t, db)
		e.s.now = time.Now // real time: the collector really connects
		dev := iosDevice(t)
		e.addDevice(t, "core-sw01", dev.Addr, dev.Port)

		var versionsSeen []int64
		var mu sync.Mutex
		e.s.OnVersion = func(_ context.Context, _ *Run, v *versions.Version) {
			mu.Lock()
			versionsSeen = append(versionsSeen, v.Number)
			mu.Unlock()
		}

		// A new device is due at once.
		if err := e.s.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		if n, err := e.s.PlanDue(ctx); err != nil || n != 1 {
			t.Fatalf("PlanDue = %d, %v", n, err)
		}
		lc := e.s.LocalWorker("builtin", []string{"default"}, 4)
		lc.PollInterval = 20 * time.Millisecond
		go func() { _ = lc.Run(ctx) }()

		first := waitFinished(t, e.s, "core-sw01", 1)
		if first.State != StateSucceeded || !first.Changed || first.CredentialUsed != "tacacs" || len(first.Steps) == 0 {
			t.Fatalf("first run: %+v", first)
		}
		st, err := e.s.DeviceState(ctx, "core-sw01")
		if err != nil || st.HostKey == "" || st.LastRunID != first.ID || !st.NextRunAt.After(time.Now()) {
			t.Fatalf("state: %+v %v", st, err)
		}
		v, err := e.vs.Latest(ctx, "core-sw01")
		if err != nil || v.RunID != first.ID {
			t.Fatalf("version: %+v %v", v, err)
		}
		cfg, _ := e.vs.Content(ctx, v)
		if !strings.Contains(cfg, "hostname core-sw01") || strings.Contains(cfg, "uptime is") {
			t.Fatalf("stored config:\n%s", cfg)
		}

		// A manual run with no change creates no version.
		r, created, err := e.s.BackupNow(ctx, "core-sw01", BackupOptions{RequestedBy: "alice"})
		if err != nil || !created || r.Reason != ReasonManual {
			t.Fatalf("BackupNow: %+v %v %v", r, created, err)
		}
		second := waitFinished(t, e.s, "core-sw01", 2)
		if second.State != StateSucceeded || second.Changed || second.VersionID != v.ID ||
			!strings.Contains(second.Message, "no change") || second.RequestedBy != "alice" {
			t.Fatalf("second run: %+v", second)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(versionsSeen) != 1 || versionsSeen[0] != 1 {
			t.Fatalf("OnVersion calls: %v", versionsSeen)
		}

		var buf bytes.Buffer
		if err := metrics.Write(ctx, db, &buf, time.Now(), true); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			`netrove_devices{backup_group="daily",enabled="true"} 1`,
			`netrove_runs_finished_24h{backup_group="daily",failure_class="",state="succeeded"} 2`,
			`netrove_device_last_success_timestamp_seconds{device="core-sw01"}`,
			`netrove_devices_breaker_open 0`,
			`netrove_config_versions 1`,
			`# TYPE netrove_collectors gauge`,
		} {
			if !strings.Contains(buf.String(), want) {
				t.Errorf("metrics lack %q:\n%s", want, buf.String())
			}
		}
	})
}

func waitFinished(t *testing.T, s *Scheduler, device string, n int) *Run {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		runs, err := s.ListRuns(context.Background(), RunFilter{Device: device})
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) >= n && !runs[0].Active() {
			return &runs[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("run %d of %s did not finish", n, device)
	return nil
}

func failWith(class failure.Class) func(context.Context, collect.Job) *collect.Result {
	return func(_ context.Context, j collect.Job) *collect.Result {
		return &collect.Result{RunID: j.RunID, FailureClass: class, Message: "boom",
			Steps: []collect.Step{{Name: "connect", OK: false}}}
	}
}

// claimOne claims and completes one run with fn.
func (e *env) claimOne(t *testing.T, fn func(context.Context, collect.Job) *collect.Result) *Run {
	t.Helper()
	ctx := context.Background()
	leases, err := e.s.Claim(ctx, "test", []string{"default"}, 1)
	if err != nil || len(leases) != 1 {
		t.Fatalf("Claim = %d leases, %v", len(leases), err)
	}
	l := leases[0]
	r, err := e.s.Complete(ctx, "test", l.Run.ID, l.Epoch, fn(ctx, l.Job))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRetryBackoffAndCircuitBreaker(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		e := newEnv(t, db)
		e.setGroup(t, func(g *inventory.BackupGroupSpec) {
			g.Retry = inventory.RetryPolicy{Attempts: 2, InitialBackoff: "30s", MaxBackoff: "5m"}
			g.Breaker = inventory.BreakerPolicy{ConsecutiveFailures: 2, OpenFor: "1h"}
			g.Schedule = inventory.Schedule{Every: "10m", Timezone: "UTC"}
		})
		e.addDevice(t, "edge1", "192.0.2.1", 0)
		if err := e.s.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		if n, _ := e.s.PlanDue(ctx); n != 1 {
			t.Fatalf("planned %d", n)
		}

		// Attempt 1 fails retryably: a retry is queued 30s later.
		r := e.claimOne(t, failWith(failure.Unreachable))
		if r.State != StateFailed || r.FailureClass != failure.Unreachable {
			t.Fatalf("attempt 1: %+v", r)
		}
		if leases, _ := e.s.Claim(ctx, "test", []string{"default"}, 5); len(leases) != 0 {
			t.Fatal("retry was claimable before its backoff")
		}
		e.advance(31 * time.Second)
		// Attempt 2 is the last one; the failure now counts toward the breaker.
		r = e.claimOne(t, failWith(failure.Unreachable))
		if r.Reason != ReasonRetry || r.Attempt != 2 {
			t.Fatalf("attempt 2: %+v", r)
		}
		st, _ := e.s.DeviceState(ctx, "edge1")
		if st.ConsecutiveFailures != 1 || st.BreakerOpen(e.s.now()) {
			t.Fatalf("after one failed run: %+v", st)
		}
		if runs, _ := e.s.ListRuns(ctx, RunFilter{Device: "edge1", State: StateQueued}); len(runs) != 0 {
			t.Fatalf("retried past the attempt limit: %+v", runs)
		}

		// A non-retryable failure is not retried, and opens the breaker.
		e.advance(10 * time.Minute)
		if n, _ := e.s.PlanDue(ctx); n != 1 {
			t.Fatalf("planned %d", n)
		}
		e.claimOne(t, failWith(failure.AuthFailed))
		st, _ = e.s.DeviceState(ctx, "edge1")
		if st.ConsecutiveFailures != 2 || !st.BreakerOpen(e.s.now()) || st.LastFailureClass != "AUTH_FAILED" {
			t.Fatalf("breaker should be open: %+v", st)
		}

		// While open, scheduled runs are recorded as skipped.
		e.advance(10 * time.Minute)
		if n, _ := e.s.PlanDue(ctx); n != 0 {
			t.Fatalf("planned %d with the breaker open", n)
		}
		runs, _ := e.s.ListRuns(ctx, RunFilter{Device: "edge1", Limit: 1})
		if runs[0].State != StateSkipped || runs[0].FailureClass != failure.CircuitOpen {
			t.Fatalf("skipped run: %+v", runs[0])
		}
		// A manual backup ignores the breaker, and success resets it.
		if _, created, err := e.s.BackupNow(ctx, "edge1", BackupOptions{}); err != nil || !created {
			t.Fatal(err)
		}
		r = e.claimOne(t, okResult(t, e))
		if r.State != StateSucceeded || !r.Changed {
			t.Fatalf("manual run: %+v", r)
		}
		st, _ = e.s.DeviceState(ctx, "edge1")
		if st.BreakerOpen(e.s.now()) || st.ConsecutiveFailures != 0 {
			t.Fatalf("success did not reset the breaker: %+v", st)
		}
		// Reset also works on demand.
		e.claimOneAfterFailures(t, 2)
		if err := e.s.ResetBreaker(ctx, "edge1"); err != nil {
			t.Fatal(err)
		}
		st, _ = e.s.DeviceState(ctx, "edge1")
		if st.BreakerOpen(e.s.now()) || st.ConsecutiveFailures != 0 {
			t.Fatalf("after reset: %+v", st)
		}
	})
}

func TestLeaseExpiryAndStaleCompletion(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		e := newEnv(t, db)
		e.addDevice(t, "edge1", "192.0.2.1", 0)
		if _, _, err := e.s.BackupNow(ctx, "edge1", BackupOptions{}); err != nil {
			t.Fatal(err)
		}
		leases, err := e.s.Claim(ctx, "node-a", []string{"default"}, 1)
		if err != nil || len(leases) != 1 {
			t.Fatal(leases, err)
		}
		l := leases[0]
		if l.Job.Address != "192.0.2.1" || l.Job.Port != 22 || len(l.Job.Credentials) != 1 ||
			l.Job.Credentials[0].Password != "pw-good" || l.Job.TemplateYAML == "" {
			t.Fatalf("job: %+v", l.Job)
		}
		if _, err := e.s.Renew(ctx, "node-a", l.Run.ID, l.Epoch); err != nil {
			t.Fatal(err)
		}
		if _, err := e.s.Renew(ctx, "intruder", l.Run.ID, l.Epoch); !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("another collector renewed the lease: %v", err)
		}
		prog := collect.Progress{Current: "show running-config", Steps: []collect.Step{{Name: "connect", OK: true}}}
		if _, err := e.s.Report(ctx, "node-a", l.Run.ID, l.Epoch, prog); err != nil {
			t.Fatal(err)
		}
		if r, _ := e.s.GetRun(ctx, l.Run.ID); r.CurrentStep != "show running-config" || len(r.Steps) != 1 {
			t.Fatalf("live progress: %+v", r)
		}
		e.advance(DefaultLeaseTTL + time.Second)
		if err := e.s.Reap(ctx); err != nil {
			t.Fatal(err)
		}
		r, _ := e.s.GetRun(ctx, l.Run.ID)
		if r.State != StateFailed || !strings.Contains(r.Message, `node-a stopped responding during step "show running-config"`) ||
			len(r.Steps) != 1 || r.CurrentStep != "" {
			t.Fatalf("reaped run: %+v", r)
		}
		if _, err := e.s.Complete(ctx, "node-a", l.Run.ID, l.Epoch, failWith(failure.Unreachable)(ctx, l.Job)); !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("stale Complete: %v", err)
		}
		if _, err := e.s.Renew(ctx, "node-a", l.Run.ID, l.Epoch); !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("stale Renew: %v", err)
		}
		// The reaped run is retried.
		e.advance(time.Minute)
		leases, _ = e.s.Claim(ctx, "node-b", []string{"default"}, 1)
		if len(leases) != 1 || leases[0].Run.Attempt != 2 || leases[0].Run.Collector != "node-b" {
			t.Fatalf("retry lease: %+v", leases)
		}
		// Releasing puts it back without an attempt.
		if err := e.s.Release(ctx, "node-b", leases[0].Run.ID, leases[0].Epoch); err != nil {
			t.Fatal(err)
		}
		again, _ := e.s.Claim(ctx, "node-c", []string{"default"}, 1)
		if len(again) != 1 || again[0].Run.ID != leases[0].Run.ID || again[0].Epoch != leases[0].Epoch+1 {
			t.Fatalf("after release: %+v", again)
		}
	})
}

func TestConcurrencyPoolsAndNotReady(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		e := newEnv(t, db)
		e.setGroup(t, func(g *inventory.BackupGroupSpec) { g.Concurrency = 2 })
		for _, n := range []string{"a1", "a2", "a3", "a4"} {
			e.addDevice(t, n, "192.0.2.1", 0)
			if _, _, err := e.s.BackupNow(ctx, n, BackupOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		// A second request for a busy device returns the active run.
		if _, created, _ := e.s.BackupNow(ctx, "a1", BackupOptions{}); created {
			t.Fatal("queued a second run for a1")
		}
		if leases, _ := e.s.Claim(ctx, "x", []string{"other-pool"}, 10); len(leases) != 0 {
			t.Fatal("claimed from the wrong pool")
		}
		leases, err := e.s.Claim(ctx, "x", []string{"default"}, 10)
		if err != nil || len(leases) != 2 {
			t.Fatalf("claimed %d with concurrency 2: %v", len(leases), err)
		}
		if more, _ := e.s.Claim(ctx, "y", []string{"default"}, 10); len(more) != 0 {
			t.Fatalf("claimed %d over the limit", len(more))
		}

		// A device that is not ready cannot be backed up.
		if _, _, err := e.inv.PutDevice(ctx, inventory.Object[inventory.DeviceSpec]{
			Meta: inventory.Meta{Name: "broken"},
			Spec: inventory.DeviceSpec{Address: "192.0.2.9", Template: "cisco-ios", AccessProfile: "empty"},
		}, inventory.CreateOnly); err == nil {
			t.Fatal("device with a missing access profile was accepted")
		}
		var nre *NotReadyError
		if _, _, err := e.inv.PutAccessProfile(ctx, inventory.Object[inventory.AccessProfileSpec]{Meta: inventory.Meta{Name: "empty"}}, inventory.CreateOnly); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.inv.PutDevice(ctx, inventory.Object[inventory.DeviceSpec]{
			Meta: inventory.Meta{Name: "broken"},
			Spec: inventory.DeviceSpec{Address: "192.0.2.9", Template: "cisco-ios", AccessProfile: "empty"},
		}, inventory.CreateOnly); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.s.BackupNow(ctx, "broken", BackupOptions{}); !errors.As(err, &nre) {
			t.Fatalf("want NotReadyError, got %v", err)
		}
		if _, _, err := e.s.BackupNow(ctx, "nope", BackupOptions{}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unknown device: %v", err)
		}
	})
}

// okResult returns a collector that reports the cisco-ios test config.
func okResult(t *testing.T, e *env) func(context.Context, collect.Job) *collect.Result {
	t.Helper()
	tpl, _ := e.inv.Templates().Get("cisco-ios")
	raw, err := os.ReadFile("../templates/testdata/cisco-ios.raw.txt")
	if err != nil {
		t.Fatal(err)
	}
	return func(_ context.Context, j collect.Job) *collect.Result {
		outs := make([]string, len(tpl.Spec.Commands))
		for i, c := range tpl.Spec.Commands {
			if strings.Contains(c.Run, "running-config") {
				outs[i] = strings.ReplaceAll(string(raw), "\r", "")
			}
		}
		return &collect.Result{RunID: j.RunID, Outputs: outs, CredentialUsed: "tacacs", HostKey: "ssh-ed25519 AAAA"}
	}
}

// claimOneAfterFailures fails n manual runs in a row.
func (e *env) claimOneAfterFailures(t *testing.T, n int) {
	t.Helper()
	for range n {
		if _, _, err := e.s.BackupNow(context.Background(), "edge1", BackupOptions{}); err != nil {
			t.Fatal(err)
		}
		e.claimOne(t, failWith(failure.AuthFailed))
	}
}

func TestTelnetAccessProfile(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		e := newEnv(t, db)
		e.s.now = time.Now
		dev := fakedevice.StartTelnet(t, iosSpec(t))
		ap, _ := e.inv.GetAccessProfile(ctx, "default")
		ap.Spec.Protocol, ap.Spec.Port = inventory.ProtocolTelnet, 0
		ap.Spec.Default()
		if ap.Spec.Port != 23 {
			t.Fatalf("telnet default port = %d", ap.Spec.Port)
		}
		if _, _, err := e.inv.PutAccessProfile(ctx, ap, inventory.Upsert); err != nil {
			t.Fatal(err)
		}
		e.addDevice(t, "old-sw01", dev.Addr, dev.Port)
		if err := e.s.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := e.s.PlanDue(ctx); err != nil {
			t.Fatal(err)
		}
		lc := e.s.LocalWorker("builtin", []string{"default"}, 4)
		lc.PollInterval = 20 * time.Millisecond
		go func() { _ = lc.Run(ctx) }()
		r := waitFinished(t, e.s, "old-sw01", 1)
		if r.State != StateSucceeded || !r.Changed {
			t.Fatalf("telnet run: %+v", r)
		}
		lines, err := e.s.Log(ctx, r.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		var all strings.Builder
		for _, l := range lines {
			all.WriteString(l.Message + "\n")
		}
		if !strings.Contains(all.String(), "unencrypted") || !strings.Contains(all.String(), "logged in over Telnet") {
			t.Fatalf("run log:\n%s", all.String())
		}

		// With Telnet disabled, the next run is not started.
		e.s.DisableTelnet = true
		if _, _, err := e.s.BackupNow(ctx, "old-sw01", BackupOptions{RequestedBy: "alice"}); err != nil {
			t.Fatal(err)
		}
		r = waitFinished(t, e.s, "old-sw01", 2)
		if r.State != StateSkipped || !strings.Contains(r.Message, "Telnet, which is disabled") {
			t.Fatalf("run with telnet disabled: %+v", r)
		}
	})
}
