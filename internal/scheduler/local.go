package scheduler

import (
	"context"
	"time"

	"github.com/netrove/netrove/internal/collect"
	"github.com/netrove/netrove/internal/worker"
)

// LocalSource lets a worker claim runs from the scheduler directly, as the
// controller's built-in collector does. Remote collectors reach the same
// methods over the API.
type LocalSource struct {
	Scheduler *Scheduler
	// Name identifies the collector in runs.
	Name string
	// Pools are the node pools it serves.
	Pools []string
}

var _ worker.Source = (*LocalSource)(nil)

// Claim implements worker.Source.
func (l *LocalSource) Claim(ctx context.Context, max int) ([]worker.Lease, error) {
	leases, err := l.Scheduler.Claim(ctx, l.Name, l.Pools, max)
	if err != nil {
		return nil, err
	}
	out := make([]worker.Lease, len(leases))
	for i, le := range leases {
		out[i] = worker.Lease{RunID: le.Run.ID, Epoch: le.Epoch, Job: le.Job}
	}
	return out, nil
}

// Renew implements worker.Source.
func (l *LocalSource) Renew(ctx context.Context, runID string, epoch int64) error {
	_, err := l.Scheduler.Renew(ctx, l.Name, runID, epoch)
	return err
}

// Complete implements worker.Source.
func (l *LocalSource) Complete(ctx context.Context, runID string, epoch int64, res *collect.Result) error {
	_, err := l.Scheduler.Complete(ctx, l.Name, runID, epoch, res)
	return err
}

// Release implements worker.Source.
func (l *LocalSource) Release(ctx context.Context, runID string, epoch int64) error {
	return l.Scheduler.Release(ctx, l.Name, runID, epoch)
}

// LocalWorker returns the built-in collector for pools.
func (s *Scheduler) LocalWorker(name string, pools []string, concurrency int) *worker.Worker {
	return &worker.Worker{
		Source:      &LocalSource{Scheduler: s, Name: name, Pools: pools},
		Concurrency: concurrency,
		Log:         s.log,
		Wake:        s.wake,
		RenewEvery:  max(s.LeaseTTL/3, 10*time.Millisecond),
	}
}

// Report implements worker.Source.
func (l *LocalSource) Report(ctx context.Context, runID string, epoch int64, p collect.Progress) error {
	_, err := l.Scheduler.Report(ctx, l.Name, runID, epoch, p)
	return err
}
