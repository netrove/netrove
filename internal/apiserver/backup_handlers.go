package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/netrove/netrove/internal/apigen"
	"github.com/netrove/netrove/internal/failure"
	"github.com/netrove/netrove/internal/output"
	"github.com/netrove/netrove/internal/scheduler"
	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/versions"
)

var errBackupsUnavailable = problem{status: http.StatusServiceUnavailable, title: "Unavailable", detail: "the backup engine is not running"}

func optTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func notFoundf(format string, args ...any) error {
	return problem{status: http.StatusNotFound, title: "Not found", detail: fmt.Sprintf(format, args...)}
}

// backupStatus is the backup part of device statuses, loaded once per
// request for all devices.
type backupStatus struct {
	states map[string]*scheduler.DeviceState
	latest map[string]int64
	now    time.Time
}

func (s *Server) backupStatuses(ctx context.Context) (*backupStatus, error) {
	bs := &backupStatus{now: time.Now()}
	if s.Scheduler == nil || s.Versions == nil {
		return bs, nil
	}
	var err error
	if bs.states, err = s.Scheduler.DeviceStates(ctx); err != nil {
		return nil, err
	}
	if bs.latest, err = s.Versions.LatestNumbers(ctx); err != nil {
		return nil, err
	}
	return bs, nil
}

func (bs *backupStatus) apply(d *apigen.Device) {
	st := d.Status
	if st == nil {
		return
	}
	if n, ok := bs.latest[d.Metadata.Name]; ok {
		st.LatestVersion = &n
	}
	ds, ok := bs.states[d.Metadata.Name]
	if !ok {
		return
	}
	st.NextRunAt = optTime(ds.NextRunAt)
	st.LastRunId = optString(ds.LastRunID)
	st.LastSuccessAt = optTime(ds.LastSuccessAt)
	st.LastFailureAt = optTime(ds.LastFailureAt)
	if ds.LastFailureClass != "" {
		c := apigen.FailureClassName(ds.LastFailureClass)
		st.LastFailureClass = &c
	}
	n := ds.ConsecutiveFailures
	st.ConsecutiveFailures = &n
	if ds.BreakerOpen(bs.now) {
		st.BreakerOpenUntil = optTime(ds.BreakerOpenUntil)
	}
}

func (s *Server) toRun(ctx context.Context, r *scheduler.Run, withDeliveries bool) apigen.Run {
	out := apigen.Run{
		Id: r.ID, Device: r.Device, BackupGroup: r.BackupGroup, NodePool: r.NodePool,
		Reason: apigen.RunReason(r.Reason), Attempt: r.Attempt, State: apigen.RunState(r.State),
		QueuedAt: r.QueuedAt.UTC(), StartedAt: optTime(r.StartedAt), FinishedAt: optTime(r.FinishedAt),
		Collector: optString(r.Collector), Message: optString(r.Message), CredentialUsed: optString(r.CredentialUsed),
		RequestedBy: optString(r.RequestedBy), Steps: make([]apigen.RunStep, 0, len(r.Steps)),
	}
	if r.Force {
		out.Force = ptr(true)
	}
	if r.Reason == scheduler.ReasonRetry && r.State == scheduler.StateQueued {
		out.NotBefore = optTime(r.NotBefore)
	}
	switch {
	case !r.StartedAt.IsZero() && !r.FinishedAt.IsZero():
		out.DurationMs = ptr(r.FinishedAt.Sub(r.StartedAt).Milliseconds())
	case r.State == scheduler.StateRunning && !r.StartedAt.IsZero():
		out.DurationMs = ptr(time.Since(r.StartedAt).Milliseconds())
		out.CurrentStep = optString(r.CurrentStep)
	}
	if r.FailureClass != "" {
		c := apigen.FailureClassName(r.FailureClass)
		out.FailureClass = &c
		if info, ok := failure.Lookup(r.FailureClass); ok {
			out.Advice = &info.Advice
		}
	}
	if r.State == scheduler.StateSucceeded {
		out.Changed = ptr(r.Changed)
	}
	for _, st := range r.Steps {
		step := apigen.RunStep{Name: st.Name, DurationMs: time.Duration(st.Duration).Milliseconds(), Ok: st.OK}
		step.Detail = optString(st.Detail)
		out.Steps = append(out.Steps, step)
	}
	if r.VersionID != "" && s.Versions != nil {
		if v, err := s.Versions.GetByID(ctx, r.VersionID); err == nil {
			out.VersionNumber = &v.Number
		}
	}
	if withDeliveries && r.Changed && s.Outputs != nil {
		ds, err := s.Outputs.ListDeliveries(ctx, output.DeliveryFilter{VersionID: r.VersionID})
		if err == nil {
			list := make([]apigen.Delivery, 0, len(ds))
			for _, d := range ds {
				ad := apigen.Delivery{
					Id: d.ID, OutputGroup: d.OutputGroup, Target: d.Target, State: apigen.DeliveryState(d.State),
					Attempts: d.Attempts, LastError: optString(d.LastError), DeliveredAt: optTime(d.DeliveredAt),
				}
				if d.State == output.StatePending {
					ad.NextAttemptAt = optTime(d.NextAttemptAt)
				}
				list = append(list, ad)
			}
			out.Deliveries = &list
		}
	}
	return out
}

// BackupDevice implements POST /devices/{name}/backup.
func (s *Server) BackupDevice(ctx context.Context, r apigen.BackupDeviceRequestObject) (apigen.BackupDeviceResponseObject, error) {
	if s.Scheduler == nil {
		return nil, errBackupsUnavailable
	}
	if err := s.checkDevice(ctx, r.Name); err != nil {
		return nil, err
	}
	opt := scheduler.BackupOptions{RequestedBy: mustPrincipal(ctx).User.Username}
	if r.Body != nil && r.Body.Force != nil {
		opt.Force = *r.Body.Force
	}
	run, created, err := s.Scheduler.BackupNow(ctx, r.Name, opt)
	if errors.Is(err, scheduler.ErrNotFound) {
		return nil, notFoundf("device %q does not exist", r.Name)
	}
	if err != nil {
		return nil, err
	}
	out := s.toRun(ctx, run, false)
	if created {
		return apigen.BackupDevice202JSONResponse(out), nil
	}
	return apigen.BackupDevice200JSONResponse(out), nil
}

// ResetDeviceBreaker implements POST /devices/{name}/reset-breaker.
func (s *Server) ResetDeviceBreaker(ctx context.Context, r apigen.ResetDeviceBreakerRequestObject) (apigen.ResetDeviceBreakerResponseObject, error) {
	if s.Scheduler == nil {
		return nil, errBackupsUnavailable
	}
	if err := s.checkDevice(ctx, r.Name); err != nil {
		return nil, err
	}
	if err := s.Scheduler.ResetBreaker(ctx, r.Name); errors.Is(err, scheduler.ErrNotFound) {
		return nil, notFoundf("device %q does not exist", r.Name)
	} else if err != nil {
		return nil, err
	}
	return apigen.ResetDeviceBreaker204Response{}, nil
}

// ForgetDeviceHostKey implements POST /devices/{name}/forget-host-key.
func (s *Server) ForgetDeviceHostKey(ctx context.Context, r apigen.ForgetDeviceHostKeyRequestObject) (apigen.ForgetDeviceHostKeyResponseObject, error) {
	if s.Scheduler == nil {
		return nil, errBackupsUnavailable
	}
	if err := s.checkDevice(ctx, r.Name); err != nil {
		return nil, err
	}
	if err := s.Scheduler.ForgetHostKey(ctx, r.Name); errors.Is(err, scheduler.ErrNotFound) {
		return nil, notFoundf("device %q does not exist", r.Name)
	} else if err != nil {
		return nil, err
	}
	return apigen.ForgetDeviceHostKey204Response{}, nil
}

func toVersion(v *versions.Version) apigen.ConfigVersion {
	return apigen.ConfigVersion{
		Device: v.Device, Number: v.Number, Hash: v.Hash, Template: v.Template, RunId: optString(v.RunID),
		Size: v.Size, Lines: v.Lines, LinesAdded: v.LinesAdded, LinesRemoved: v.LinesRemoved, CreatedAt: v.CreatedAt.UTC(),
	}
}

// ListDeviceVersions implements GET /devices/{name}/versions.
func (s *Server) ListDeviceVersions(ctx context.Context, r apigen.ListDeviceVersionsRequestObject) (apigen.ListDeviceVersionsResponseObject, error) {
	if s.Versions == nil {
		return nil, errBackupsUnavailable
	}
	if err := s.checkDevice(ctx, r.Name); err != nil {
		return nil, err
	}
	opt := versions.ListOptions{}
	if r.Params.Limit != nil {
		opt.Limit = *r.Params.Limit
	}
	if r.Params.Before != nil {
		opt.Before = *r.Params.Before
	}
	list, err := s.Versions.List(ctx, r.Name, opt)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		if _, err := s.Inventory.GetDevice(ctx, r.Name); errors.Is(err, store.ErrNotFound) && opt.Before == 0 {
			return nil, notFoundf("device %q does not exist and has no history", r.Name)
		}
	}
	items := make([]apigen.ConfigVersion, 0, len(list))
	for i := range list {
		items = append(items, toVersion(&list[i]))
	}
	return apigen.ListDeviceVersions200JSONResponse{Items: items}, nil
}

func (s *Server) version(ctx context.Context, device string, number int64) (*versions.Version, error) {
	v, err := s.Versions.Get(ctx, device, number)
	if errors.Is(err, versions.ErrNotFound) {
		if number < 0 {
			return nil, notFoundf("device %q has fewer than %d versions", device, -number)
		}
		return nil, notFoundf("device %q has no version %d", device, number)
	}
	return v, err
}

// GetDeviceVersion implements GET /devices/{name}/versions/{number}.
func (s *Server) GetDeviceVersion(ctx context.Context, r apigen.GetDeviceVersionRequestObject) (apigen.GetDeviceVersionResponseObject, error) {
	if s.Versions == nil {
		return nil, errBackupsUnavailable
	}
	if err := s.checkDevice(ctx, r.Name); err != nil {
		return nil, err
	}
	v, err := s.version(ctx, r.Name, r.Number)
	if err != nil {
		return nil, err
	}
	cfg, err := s.Versions.Content(ctx, v)
	if err != nil {
		return nil, err
	}
	base := toVersion(v)
	return apigen.GetDeviceVersion200JSONResponse{
		Device: base.Device, Number: base.Number, Hash: base.Hash, Template: base.Template, RunId: base.RunId,
		Size: base.Size, Lines: base.Lines, LinesAdded: base.LinesAdded, LinesRemoved: base.LinesRemoved,
		CreatedAt: base.CreatedAt, Config: cfg,
	}, nil
}

// DiffDeviceVersions implements GET /devices/{name}/diff.
func (s *Server) DiffDeviceVersions(ctx context.Context, r apigen.DiffDeviceVersionsRequestObject) (apigen.DiffDeviceVersionsResponseObject, error) {
	if s.Versions == nil {
		return nil, errBackupsUnavailable
	}
	if err := s.checkDevice(ctx, r.Name); err != nil {
		return nil, err
	}
	from, to := int64(-2), int64(-1)
	if r.Params.From != nil {
		from = *r.Params.From
	}
	if r.Params.To != nil {
		to = *r.Params.To
	}
	if _, err := s.version(ctx, r.Name, from); err != nil {
		return nil, err
	}
	if _, err := s.version(ctx, r.Name, to); err != nil {
		return nil, err
	}
	d, err := s.Versions.Diff(ctx, r.Name, from, to)
	if err != nil {
		return nil, err
	}
	return apigen.DiffDeviceVersions200JSONResponse{
		From: toVersion(d.From), To: toVersion(d.To), Unified: d.Unified,
		LinesAdded: d.LinesAdded, LinesRemoved: d.LinesRemoved,
	}, nil
}

// ListRuns implements GET /runs.
func (s *Server) ListRuns(ctx context.Context, r apigen.ListRunsRequestObject) (apigen.ListRunsResponseObject, error) {
	if s.Scheduler == nil {
		return nil, errBackupsUnavailable
	}
	f := scheduler.RunFilter{}
	p := r.Params
	if p.Device != nil {
		f.Device = *p.Device
	}
	if p.BackupGroup != nil {
		f.BackupGroup = *p.BackupGroup
	}
	if p.State != nil {
		if !p.State.Valid() {
			return nil, problem{status: http.StatusBadRequest, title: "Invalid request",
				detail: "state must be one of queued, running, succeeded, failed or skipped"}
		}
		f.State = string(*p.State)
	}
	if p.FailureClass != nil {
		if !p.FailureClass.Valid() {
			return nil, problem{status: http.StatusBadRequest, title: "Invalid request",
				detail: "failureClass must be one of the names listed by GET /failure-classes"}
		}
		f.FailureClass = string(*p.FailureClass)
	}
	if p.Before != nil {
		f.Before = *p.Before
	}
	f.Limit = 100
	if p.Limit != nil {
		f.Limit = *p.Limit
	}
	v, err := s.view(ctx)
	if err != nil {
		return nil, err
	}
	if f.Devices, err = s.visibleDeviceNames(ctx, v); err != nil {
		return nil, err
	}
	runs, err := s.Scheduler.ListRuns(ctx, f)
	if err != nil {
		return nil, err
	}
	out := apigen.ListRuns200JSONResponse{Items: make([]apigen.Run, 0, len(runs))}
	for i := range runs {
		out.Items = append(out.Items, s.toRun(ctx, &runs[i], false))
	}
	if len(runs) == f.Limit {
		out.Next = &runs[len(runs)-1].ID
	}
	return out, nil
}

// GetRun implements GET /runs/{id}.
func (s *Server) GetRun(ctx context.Context, r apigen.GetRunRequestObject) (apigen.GetRunResponseObject, error) {
	if s.Scheduler == nil {
		return nil, errBackupsUnavailable
	}
	run, err := s.Scheduler.GetRun(ctx, r.Id)
	if errors.Is(err, scheduler.ErrNotFound) {
		return nil, notFoundf("run %q does not exist", r.Id)
	}
	if err != nil {
		return nil, err
	}
	if err := s.checkDevice(ctx, run.Device); isNotFound(err) {
		return nil, notFoundf("run %q does not exist", r.Id)
	} else if err != nil {
		return nil, err
	}
	return apigen.GetRun200JSONResponse(s.toRun(ctx, run, true)), nil
}

// ListFailureClasses implements GET /failure-classes.
func (s *Server) ListFailureClasses(context.Context, apigen.ListFailureClassesRequestObject) (apigen.ListFailureClassesResponseObject, error) {
	out := apigen.ListFailureClasses200JSONResponse{}
	for _, c := range failure.All() {
		info, _ := failure.Lookup(c)
		out.Items = append(out.Items, apigen.FailureClass{Name: apigen.FailureClassName(c), Retryable: info.Retryable, Advice: info.Advice})
	}
	return out, nil
}

// GetRunLog implements GET /runs/{id}/log.
func (s *Server) GetRunLog(ctx context.Context, r apigen.GetRunLogRequestObject) (apigen.GetRunLogResponseObject, error) {
	if s.Scheduler == nil {
		return nil, errBackupsUnavailable
	}
	run, err := s.Scheduler.GetRun(ctx, r.Id)
	if errors.Is(err, scheduler.ErrNotFound) {
		return nil, notFoundf("run %q does not exist", r.Id)
	}
	if err != nil {
		return nil, err
	}
	if err := s.checkDevice(ctx, run.Device); isNotFound(err) {
		return nil, notFoundf("run %q does not exist", r.Id)
	} else if err != nil {
		return nil, err
	}
	after := 0
	if r.Params.After != nil {
		after = *r.Params.After
	}
	lines, err := s.Scheduler.Log(ctx, r.Id, after)
	if err != nil {
		return nil, err
	}
	out := apigen.GetRunLog200JSONResponse{State: apigen.RunState(run.State), Items: make([]apigen.RunLogLine, 0, len(lines))}
	for _, l := range lines {
		out.Items = append(out.Items, apigen.RunLogLine{Seq: l.Seq, At: l.At, Level: apigen.RunLogLineLevel(l.Level),
			Source: apigen.RunLogLineSource(l.Source), Message: l.Message})
	}
	return out, nil
}
