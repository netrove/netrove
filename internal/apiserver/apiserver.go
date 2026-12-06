// Package apiserver implements the /api/v1 handlers defined in
// api/openapi.yaml. Handlers satisfy apigen.StrictServerInterface so that
// request and response types always match the published contract.
package apiserver

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/netrove/netrove/api"
	"github.com/netrove/netrove/internal/apigen"
	"github.com/netrove/netrove/internal/auth"
	"github.com/netrove/netrove/internal/buildinfo"
	"github.com/netrove/netrove/internal/inventory"
	"github.com/netrove/netrove/internal/nodes"
	"github.com/netrove/netrove/internal/output"
	"github.com/netrove/netrove/internal/scheduler"
	"github.com/netrove/netrove/internal/versions"
)

// SessionCookie is the name of the web UI's session cookie.
const SessionCookie = "netrove_session"

// CSRFHeader must be present on state-changing requests authenticated by
// the session cookie. Browsers do not let other sites set custom headers,
// which makes it a simple and robust CSRF defense; API tokens don't need it.
const CSRFHeader = "X-Netrove-Request"

// Deps are the services the API is built on.
type Deps struct {
	Log       *slog.Logger
	Auth      *auth.Service
	Inventory *inventory.Service
	Scheduler *scheduler.Scheduler
	Versions  *versions.Store
	Outputs   *output.Service
	Nodes     *nodes.Service
	// CertSHA256 returns the SHA-256 of the serving TLS certificate, or ""
	// when the controller serves plain HTTP.
	CertSHA256 func() string
	// ExternalURL is the URL collectors and links should use to reach the
	// controller, when the operator configured one.
	ExternalURL string
}

// Server implements apigen.StrictServerInterface.
type Server struct {
	Deps
	loginLimiter *auth.FailureLimiter
}

var _ apigen.StrictServerInterface = (*Server)(nil)

// New returns the API server.
func New(d Deps) *Server {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	return &Server{Deps: d, loginLimiter: auth.NewFailureLimiter(10, 5*time.Minute)}
}

// Handler returns the http.Handler for everything under /api/v1.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(api.Spec)
	})
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, problem{status: http.StatusNotFound, title: "Not found", detail: "no API endpoint at " + r.Method + " " + r.URL.Path})
	})
	strict := apigen.NewStrictHandlerWithOptions(s, []apigen.StrictMiddlewareFunc{s.authorize}, apigen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			writeProblem(w, problem{status: http.StatusBadRequest, title: "Invalid request", detail: err.Error()})
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			p := toProblem(err)
			if p.status >= 500 {
				s.Log.ErrorContext(r.Context(), "api request failed", "method", r.Method, "path", r.URL.Path, "err", err)
			}
			writeProblem(w, p)
		},
	})
	h := apigen.HandlerWithOptions(strict, apigen.StdHTTPServerOptions{
		BaseURL:    "/api/v1",
		BaseRouter: mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			writeProblem(w, problem{status: http.StatusBadRequest, title: "Invalid request", detail: err.Error()})
		},
	})
	return s.authenticate(h)
}

type ctxKey int

const (
	principalKey ctxKey = iota
	requestInfoKey
)

type requestInfo struct {
	clientIP   string
	host       string // the Host the client used, or X-Forwarded-Host
	secure     bool
	viaCookie  bool
	csrfHeader bool
	unsafe     bool
	authErr    error
	// bearer is the bearer token, kept for collector authentication.
	bearer string
}

// authenticate resolves the caller from a bearer token or the session
// cookie. It never rejects; authorize decides per operation.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := &requestInfo{
			clientIP:   clientIP(r),
			host:       requestHost(r),
			secure:     r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
			csrfHeader: r.Header.Get(CSRFHeader) != "",
			unsafe:     r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions,
		}
		ctx := context.WithValue(r.Context(), requestInfoKey, info)
		secret := ""
		if h := r.Header.Get("Authorization"); h != "" {
			scheme, tok, _ := strings.Cut(h, " ")
			if strings.EqualFold(scheme, "Bearer") {
				secret = strings.TrimSpace(tok)
				info.bearer = secret
			}
		} else if c, err := r.Cookie(SessionCookie); err == nil {
			secret, info.viaCookie = c.Value, true
		}
		if secret != "" && s.Auth != nil && !strings.HasPrefix(secret, nodes.CollectorTokenPrefix) {
			p, err := s.Auth.Authenticate(ctx, secret)
			if err == nil {
				ctx = context.WithValue(ctx, principalKey, p)
			} else {
				info.authErr = err
			}
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func infoFrom(ctx context.Context) *requestInfo {
	if i, ok := ctx.Value(requestInfoKey).(*requestInfo); ok {
		return i
	}
	return &requestInfo{}
}

// PrincipalFrom returns the authenticated caller, if any.
func PrincipalFrom(ctx context.Context) (auth.Principal, bool) {
	p, ok := ctx.Value(principalKey).(auth.Principal)
	return p, ok
}

// GetVersion implements GET /api/v1/version.
func (s *Server) GetVersion(_ context.Context, _ apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error) {
	bi := buildinfo.Get()
	return apigen.GetVersion200JSONResponse{
		Version:   bi.Version,
		Commit:    bi.Commit,
		BuildDate: bi.BuildDate,
		GoVersion: bi.GoVersion,
	}, nil
}
