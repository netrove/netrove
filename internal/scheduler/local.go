package scheduler

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/netrove/netrove/internal/collect"
)

// LocalCollector is the collector built into the control plane. It claims
// runs from the scheduler directly instead of over the API, but otherwise
// follows the same lease protocol as remote collectors.
type LocalCollector struct {
	Scheduler *Scheduler
	// Name identifies the collector in runs.
	Name string
	// Pools are the node pools it serves.
	Pools []string
	// Concurrency is how many devices it backs up at once.
	Concurrency int
	// Collect runs a job; collect.Run unless a test replaces it.
	Collect func(ctx context.Context, job collect.Job) *collect.Result
	// PollInterval bounds how long queued work waits without a wake-up.
	PollInterval time.Duration
}

// Run claims and executes runs until ctx ends. Runs in progress at
// shutdown are released back to the queue.
func (c *LocalCollector) Run(ctx context.Context) error {
	s := c.Scheduler
	run := c.Collect
	if run == nil {
		run = collect.Run
	}
	conc := max(c.Concurrency, 1)
	poll := c.PollInterval
	if poll <= 0 {
		poll = time.Second
	}
	slots := make(chan struct{}, conc)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		free := conc - len(slots)
		if free > 0 {
			leases, err := s.Claim(ctx, c.Name, c.Pools, free)
			if err != nil && ctx.Err() == nil {
				s.log.Error("claiming runs failed", "collector", c.Name, "err", err)
			}
			for _, l := range leases {
				slots <- struct{}{}
				wg.Add(1)
				go func() {
					defer func() { <-slots; wg.Done() }()
					c.execute(ctx, l, run)
				}()
			}
			if len(leases) == free {
				continue // there may be more work
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.Wake():
		case <-time.After(poll):
		}
	}
}

func (c *LocalCollector) execute(ctx context.Context, l Lease, run func(context.Context, collect.Job) *collect.Result) {
	s := c.Scheduler
	jobCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	lost := make(chan struct{})
	go func() {
		t := time.NewTicker(max(s.LeaseTTL/3, 10*time.Millisecond))
		defer t.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-t.C:
				if _, err := s.Renew(jobCtx, l.Run.ID, l.Epoch); errors.Is(err, ErrLeaseLost) {
					close(lost)
					cancel()
					return
				}
			}
		}
	}()
	res := run(jobCtx, l.Job)

	// Finish even when shutting down, but not forever.
	bg, done := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer done()
	select {
	case <-lost:
		s.log.Warn("lost the lease while backing up; dropping the result", "run", l.Run.ID, "device", l.Run.Device)
		return
	default:
	}
	if ctx.Err() != nil {
		if err := s.Release(bg, l.Run.ID, l.Epoch); err != nil && !errors.Is(err, ErrLeaseLost) {
			s.log.Error("could not release a run at shutdown", "run", l.Run.ID, "err", err)
		}
		return
	}
	if _, err := s.Complete(bg, l.Run.ID, l.Epoch, res); err != nil && !errors.Is(err, ErrLeaseLost) {
		s.log.Error("could not record a backup result", "run", l.Run.ID, "device", l.Run.Device, "err", err)
	}
}
