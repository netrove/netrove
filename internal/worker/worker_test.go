package worker

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/netrove/netrove/internal/collect"
	"github.com/netrove/netrove/internal/failure"
)

type fakeSource struct {
	mu        sync.Mutex
	queue     []Lease
	results   map[string]*collect.Result
	reports   map[string][]collect.Progress
	lostAfter map[string]bool
}

func (f *fakeSource) Claim(_ context.Context, max int) ([]Lease, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := min(max, len(f.queue))
	out := f.queue[:n]
	f.queue = f.queue[n:]
	return out, nil
}

func (f *fakeSource) Renew(context.Context, string, int64) error { return nil }

func (f *fakeSource) Report(_ context.Context, id string, _ int64, p collect.Progress) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reports[id] = append(f.reports[id], p)
	if f.lostAfter[id] {
		return ErrLeaseLost
	}
	return nil
}

func (f *fakeSource) Complete(_ context.Context, id string, _ int64, res *collect.Result) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results[id] = res
	return nil
}

func (f *fakeSource) Release(context.Context, string, int64) error { return nil }

func (f *fakeSource) result(id string) *collect.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.results[id]
}

func TestPanicFailsOnlyThatJobAndProgressIsReported(t *testing.T) {
	src := &fakeSource{
		queue: []Lease{
			{RunID: "boom", Job: collect.Job{Device: "bad"}},
			{RunID: "ok", Job: collect.Job{Device: "good"}},
			{RunID: "stolen", Job: collect.Job{Device: "slow"}},
		},
		results:   map[string]*collect.Result{},
		reports:   map[string][]collect.Progress{},
		lostAfter: map[string]bool{"stolen": true},
	}
	w := &Worker{
		Source: src, Concurrency: 3, PollInterval: 10 * time.Millisecond, RenewEvery: time.Hour,
		Collect: func(ctx context.Context, j collect.Job, progress func(collect.Progress)) *collect.Result {
			switch j.Device {
			case "bad":
				panic("template bug")
			case "slow":
				progress(collect.Progress{Current: "connect"})
				<-ctx.Done() // cancelled once the lease is lost
				return &collect.Result{FailureClass: failure.ConnectTimeout}
			}
			progress(collect.Progress{Current: "connect"})
			progress(collect.Progress{Steps: []collect.Step{{Name: "connect", OK: true}}})
			time.Sleep(50 * time.Millisecond) // a real session takes a while
			return &collect.Result{Outputs: []string{"cfg"}}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for src.result("boom") == nil || src.result("ok") == nil {
		if time.Now().After(deadline) {
			t.Fatal("jobs did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done

	if r := src.result("boom"); r.FailureClass != failure.Internal || r.Message == "" {
		t.Fatalf("panicking job: %+v", r)
	}
	if r := src.result("ok"); !r.OK() {
		t.Fatalf("healthy job was affected: %+v", r)
	}
	if src.result("stolen") != nil {
		t.Fatal("a job that lost its lease reported a result")
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if len(src.reports["ok"]) == 0 {
		t.Fatal("no progress was reported")
	}
}
