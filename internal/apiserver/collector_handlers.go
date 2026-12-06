package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/netrove/netrove/internal/apigen"
	"github.com/netrove/netrove/internal/collect"
	"github.com/netrove/netrove/internal/nodes"
	"github.com/netrove/netrove/internal/scheduler"
	"github.com/netrove/netrove/internal/validate"
)

const collectorKey ctxKey = 100

var errLeaseLost = problem{status: http.StatusConflict, title: "Lease lost",
	detail: "this collector no longer holds the run; it was reaped after the lease expired or claimed by another collector"}

func (s *Server) authenticateCollector(ctx context.Context, r *http.Request) (nodes.Collector, error) {
	if s.Nodes == nil {
		return nodes.Collector{}, errBackupsUnavailable
	}
	info := infoFrom(ctx)
	if info.bearer == "" {
		return nodes.Collector{}, problem{status: http.StatusUnauthorized, title: "Authentication required",
			detail: "collectors send their collector token as 'Authorization: Bearer nrvc_...'"}
	}
	c, err := s.Nodes.Authenticate(ctx, info.bearer, r.Header.Get("X-Netrove-Collector-Version"), info.clientIP)
	if errors.Is(err, nodes.ErrUnauthenticated) {
		return nodes.Collector{}, problem{status: http.StatusUnauthorized, title: "Unknown collector", detail: err.Error()}
	}
	return c, err
}

func collectorFrom(ctx context.Context) nodes.Collector {
	c, _ := ctx.Value(collectorKey).(nodes.Collector)
	return c
}

func roundTrip(src, dst any) error {
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func leaseErr(err error) error {
	if errors.Is(err, scheduler.ErrLeaseLost) {
		return errLeaseLost
	}
	return err
}

// CreateJoinToken implements POST /join-tokens.
func (s *Server) CreateJoinToken(ctx context.Context, r apigen.CreateJoinTokenRequestObject) (apigen.CreateJoinTokenResponseObject, error) {
	if s.Nodes == nil {
		return nil, errBackupsUnavailable
	}
	if r.Body == nil {
		return nil, errNoBody
	}
	ttl := time.Hour
	if r.Body.ExpiresInSeconds != nil {
		ttl = time.Duration(*r.Body.ExpiresInSeconds) * time.Second
	}
	tok, jt, err := s.Nodes.CreateJoinToken(ctx, r.Body.NodePool, ttl, mustPrincipal(ctx).User.Username)
	if err != nil {
		return nil, err
	}
	out := apigen.CreateJoinToken201JSONResponse{Token: tok, NodePool: jt.NodePool, ExpiresAt: jt.ExpiresAt.UTC()}
	if s.CertSHA256 != nil {
		out.CaCertSha256 = optString(s.CertSHA256())
	}
	out.ServerUrl, out.ServerUrlConfigured = s.collectorURL(ctx)
	if w := unreachableHint(out.ServerUrl, out.ServerUrlConfigured); w != "" {
		out.Warning = &w
	}
	return out, nil
}

// collectorURL returns the URL a collector should use to reach the
// controller: the configured external URL, or the one this request used.
func (s *Server) collectorURL(ctx context.Context) (string, bool) {
	if s.ExternalURL != "" {
		return s.ExternalURL, true
	}
	info := infoFrom(ctx)
	scheme := "http"
	if info.secure {
		scheme = "https"
	}
	return scheme + "://" + info.host, false
}

// unreachableHint explains why a collector on another host probably cannot
// use u, or returns "".
func unreachableHint(u string, configured bool) string {
	parsed, err := url.Parse(u)
	if err != nil || parsed.Hostname() == "" {
		return "the controller's address is unknown; set NETROVE_EXTERNAL_URL on the controller"
	}
	if configured || !isLocalHost(parsed.Hostname()) {
		return ""
	}
	return parsed.Host + " only works on this host. Use an address other hosts can reach, " +
		"and set NETROVE_EXTERNAL_URL on the controller so join commands use it"
}

func isLocalHost(h string) bool {
	if strings.EqualFold(h, "localhost") || strings.HasSuffix(strings.ToLower(h), ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// requestHost returns the host and port the client used.
func requestHost(r *http.Request) string {
	if h := r.Header.Get("X-Forwarded-Host"); h != "" {
		h, _, _ = strings.Cut(h, ",")
		return strings.TrimSpace(h)
	}
	return r.Host
}

// ListCollectors implements GET /collectors.
func (s *Server) ListCollectors(ctx context.Context, _ apigen.ListCollectorsRequestObject) (apigen.ListCollectorsResponseObject, error) {
	if s.Nodes == nil || s.Scheduler == nil {
		return nil, errBackupsUnavailable
	}
	list, err := s.Nodes.List(ctx)
	if err != nil {
		return nil, err
	}
	running, err := s.Scheduler.RunningByCollector(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := apigen.ListCollectors200JSONResponse{Items: make([]apigen.Collector, 0, len(list))}
	for _, c := range list {
		n := running[c.Name]
		out.Items = append(out.Items, apigen.Collector{
			Name: c.Name, NodePool: c.NodePool, Version: optString(c.Version), Address: optString(c.Address),
			Online: c.Online(now), RunningRuns: &n, CreatedAt: c.CreatedAt, LastSeenAt: c.LastSeenAt,
		})
	}
	return out, nil
}

// DeleteCollector implements DELETE /collectors/{name}.
func (s *Server) DeleteCollector(ctx context.Context, r apigen.DeleteCollectorRequestObject) (apigen.DeleteCollectorResponseObject, error) {
	if s.Nodes == nil {
		return nil, errBackupsUnavailable
	}
	if err := s.Nodes.Delete(ctx, r.Name); errors.Is(err, nodes.ErrNotFound) {
		return nil, notFoundf("collector %q does not exist", r.Name)
	} else if err != nil {
		return nil, err
	}
	return apigen.DeleteCollector204Response{}, nil
}

// RegisterCollector implements POST /collector/register.
func (s *Server) RegisterCollector(ctx context.Context, r apigen.RegisterCollectorRequestObject) (apigen.RegisterCollectorResponseObject, error) {
	if s.Nodes == nil {
		return nil, errBackupsUnavailable
	}
	if r.Body == nil {
		return nil, errNoBody
	}
	if err := s.throttle(ctx); err != nil {
		return nil, err
	}
	version := ""
	if r.Body.Version != nil {
		version = *r.Body.Version
	}
	ip := infoFrom(ctx).clientIP
	c, tok, err := s.Nodes.Register(ctx, r.Body.JoinToken, r.Body.Name, version, ip)
	var v *validate.Errors
	switch {
	case errors.Is(err, nodes.ErrBadJoinToken):
		s.loginLimiter.Fail(ip)
		s.Log.WarnContext(ctx, "collector registration with a bad join token", "client_ip", ip)
		return nil, problem{status: http.StatusUnauthorized, title: "Invalid join token", detail: err.Error()}
	case errors.Is(err, nodes.ErrExists):
		return nil, problem{status: http.StatusConflict, title: "Already exists", detail: err.Error()}
	case errors.As(err, &v):
		return nil, err
	case err != nil:
		return nil, err
	}
	s.Log.InfoContext(ctx, "collector registered", "collector", c.Name, "node_pool", c.NodePool, "client_ip", ip)
	return apigen.RegisterCollector201JSONResponse{Name: c.Name, NodePool: c.NodePool, Token: tok}, nil
}

// CollectorClaim implements POST /collector/claim. It long-polls: with no
// work it waits up to waitSeconds, so idle collectors make few requests.
func (s *Server) CollectorClaim(ctx context.Context, r apigen.CollectorClaimRequestObject) (apigen.CollectorClaimResponseObject, error) {
	if s.Scheduler == nil {
		return nil, errBackupsUnavailable
	}
	if r.Body == nil {
		return nil, errNoBody
	}
	c := collectorFrom(ctx)
	wait := 20 * time.Second
	if r.Body.WaitSeconds != nil {
		wait = time.Duration(min(max(*r.Body.WaitSeconds, 0), 30)) * time.Second
	}
	maxN := min(max(r.Body.Max, 1), 1000)
	deadline := time.Now().Add(wait)
	out := apigen.CollectorClaim200JSONResponse{Leases: []apigen.CollectorLease{}, LeaseSeconds: int(s.Scheduler.LeaseTTL / time.Second)}
	for {
		leases, err := s.Scheduler.Claim(ctx, c.Name, []string{c.NodePool}, maxN)
		if err != nil {
			return nil, err
		}
		for _, l := range leases {
			var job map[string]any
			if err := roundTrip(l.Job, &job); err != nil {
				return nil, err
			}
			out.Leases = append(out.Leases, apigen.CollectorLease{RunId: l.Run.ID, Epoch: l.Epoch, Job: job})
		}
		if len(out.Leases) > 0 || !time.Now().Before(deadline) {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return out, nil
		case <-time.After(time.Second):
		}
	}
}

// CollectorRenew implements POST /collector/runs/{id}/renew.
func (s *Server) CollectorRenew(ctx context.Context, r apigen.CollectorRenewRequestObject) (apigen.CollectorRenewResponseObject, error) {
	if r.Body == nil {
		return nil, errNoBody
	}
	if _, err := s.Scheduler.Renew(ctx, collectorFrom(ctx).Name, r.Id, r.Body.Epoch); err != nil {
		return nil, leaseErr(err)
	}
	return apigen.CollectorRenew204Response{}, nil
}

// CollectorProgress implements POST /collector/runs/{id}/progress.
func (s *Server) CollectorProgress(ctx context.Context, r apigen.CollectorProgressRequestObject) (apigen.CollectorProgressResponseObject, error) {
	if r.Body == nil {
		return nil, errNoBody
	}
	var p collect.Progress
	if err := roundTrip(r.Body.Progress, &p); err != nil {
		return nil, problem{status: http.StatusBadRequest, title: "Invalid request", detail: "progress: " + err.Error()}
	}
	if _, err := s.Scheduler.Report(ctx, collectorFrom(ctx).Name, r.Id, r.Body.Epoch, p); err != nil {
		return nil, leaseErr(err)
	}
	return apigen.CollectorProgress204Response{}, nil
}

// CollectorComplete implements POST /collector/runs/{id}/complete.
func (s *Server) CollectorComplete(ctx context.Context, r apigen.CollectorCompleteRequestObject) (apigen.CollectorCompleteResponseObject, error) {
	if r.Body == nil {
		return nil, errNoBody
	}
	var res collect.Result
	if err := roundTrip(r.Body.Result, &res); err != nil {
		return nil, problem{status: http.StatusBadRequest, title: "Invalid request", detail: "result: " + err.Error()}
	}
	if _, err := s.Scheduler.Complete(ctx, collectorFrom(ctx).Name, r.Id, r.Body.Epoch, &res); err != nil {
		return nil, leaseErr(err)
	}
	return apigen.CollectorComplete204Response{}, nil
}

// CollectorRelease implements POST /collector/runs/{id}/release.
func (s *Server) CollectorRelease(ctx context.Context, r apigen.CollectorReleaseRequestObject) (apigen.CollectorReleaseResponseObject, error) {
	if r.Body == nil {
		return nil, errNoBody
	}
	if err := s.Scheduler.Release(ctx, collectorFrom(ctx).Name, r.Id, r.Body.Epoch); err != nil {
		return nil, leaseErr(err)
	}
	return apigen.CollectorRelease204Response{}, nil
}
