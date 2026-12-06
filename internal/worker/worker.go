// Package worker runs backup jobs leased from a source: the scheduler
// directly for the controller's built-in collector, or the controller's
// API for remote collectors. Both follow the same lease protocol.
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/netrove/netrove/internal/collect"
	"github.com/netrove/netrove/internal/failure"
)

// ErrLeaseLost means the run was reaped or claimed by someone else, so
// its result must be dropped.
var ErrLeaseLost = errors.New("the lease on this run was lost; it was reaped or claimed by another collector")

// Lease is a claimed run.
type Lease struct {
	RunID string      `json:"runId"`
	Epoch int64       `json:"epoch"`
	Job   collect.Job `json:"job"`
}

// Source hands out and accepts work.
type Source interface {
	// Claim returns up to max leases. It may block for a while when there
	// is no work, and returns early when ctx ends.
	Claim(ctx context.Context, max int) ([]Lease, error)
	Renew(ctx context.Context, runID string, epoch int64) error
	// Report sends live progress; it also extends the lease.
	Report(ctx context.Context, runID string, epoch int64, p collect.Progress) error
	Complete(ctx context.Context, runID string, epoch int64, res *collect.Result) error
	// Release returns a run to the queue without counting an attempt.
	Release(ctx context.Context, runID string, epoch int64) error
}

// Worker executes leased jobs with bounded concurrency.
type Worker struct {
	Source      Source
	Concurrency int
	// Collect runs a job; collect.RunWithProgress unless a test replaces it.
	Collect func(ctx context.Context, job collect.Job, progress func(collect.Progress)) *collect.Result
	Log     *slog.Logger
	// Wake, if set, signals that new work may be available.
	Wake <-chan struct{}
	// PollInterval is the pause after a claim that found nothing.
	PollInterval time.Duration
	// RenewEvery is how often leases are renewed; keep it well under the
	// lease TTL.
	RenewEvery time.Duration
}

// Run claims and executes jobs until ctx ends. Jobs in progress at
// shutdown are released back to the queue.
func (w *Worker) Run(ctx context.Context) error {
	run := w.Collect
	if run == nil {
		run = collect.RunWithProgress
	}
	log := w.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	conc := max(w.Concurrency, 1)
	poll := w.PollInterval
	if poll <= 0 {
		poll = time.Second
	}
	slots := make(chan struct{}, conc)
	var wg sync.WaitGroup
	defer wg.Wait()
	backoff := poll
	for {
		free := conc - len(slots)
		if free > 0 {
			leases, err := w.Source.Claim(ctx, free)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				log.Error("claiming backup jobs failed", "err", err, "retry_in", backoff.String())
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(backoff):
				}
				backoff = min(backoff*2, time.Minute)
				continue
			}
			backoff = poll
			for _, l := range leases {
				slots <- struct{}{}
				wg.Add(1)
				go func() {
					defer func() { <-slots; wg.Done() }()
					w.execute(ctx, log, l, run)
				}()
			}
			if len(leases) == free {
				continue // there may be more work
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-w.Wake:
		case <-time.After(poll):
		}
	}
}

type collectFunc = func(context.Context, collect.Job, func(collect.Progress)) *collect.Result

func (w *Worker) execute(ctx context.Context, log *slog.Logger, l Lease, run collectFunc) {
	jobCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	every := w.RenewEvery
	if every <= 0 {
		every = 30 * time.Second
	}
	lost := make(chan struct{})
	// The latest progress waits in a one-slot mailbox, so a slow control
	// plane never blocks the device session; older snapshots are dropped.
	progress := make(chan collect.Progress, 1)
	report := func(p collect.Progress) {
		select {
		case <-progress:
		default:
		}
		progress <- p
	}
	var reporter sync.WaitGroup
	reporter.Go(func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			var err error
			select {
			case <-jobCtx.Done():
				return
			case p := <-progress:
				err = w.Source.Report(jobCtx, l.RunID, l.Epoch, p)
			case <-t.C:
				err = w.Source.Renew(jobCtx, l.RunID, l.Epoch)
			}
			if errors.Is(err, ErrLeaseLost) {
				close(lost)
				cancel()
				return
			}
			if err != nil && jobCtx.Err() == nil {
				log.Warn("reporting to the control plane failed; will retry", "run", l.RunID, "err", err)
			}
		}
	})
	res := safeRun(jobCtx, log, l, run, report)
	cancel()
	reporter.Wait()

	// Finish even when shutting down, but not forever.
	bg, done := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer done()
	select {
	case <-lost:
		log.Warn("lost the lease while backing up; dropping the result", "run", l.RunID, "device", l.Job.Device)
		return
	default:
	}
	if ctx.Err() != nil {
		if err := w.Source.Release(bg, l.RunID, l.Epoch); err != nil && !errors.Is(err, ErrLeaseLost) {
			log.Error("could not release a run at shutdown", "run", l.RunID, "err", err)
		}
		return
	}
	if err := w.Source.Complete(bg, l.RunID, l.Epoch, res); err != nil && !errors.Is(err, ErrLeaseLost) {
		log.Error("could not report a backup result", "run", l.RunID, "device", l.Job.Device, "err", err)
	}
}

// safeRun runs one job so that a panic fails only that job.
func safeRun(ctx context.Context, log *slog.Logger, l Lease, run collectFunc, report func(collect.Progress)) (res *collect.Result) {
	defer func() {
		if p := recover(); p != nil {
			log.Error("panic while backing up a device", "run", l.RunID, "device", l.Job.Device, "panic", p, "stack", string(debug.Stack()))
			now := time.Now().UTC()
			res = &collect.Result{RunID: l.RunID, FailureClass: failure.Internal, StartedAt: now, FinishedAt: now,
				Message: fmt.Sprintf("the collector hit an internal error and stopped this backup: %v", p)}
		}
	}()
	return run(ctx, l.Job, report)
}
