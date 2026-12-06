// Package apiserver implements the /api/v1 handlers defined in
// api/openapi.yaml. Handlers satisfy apigen.StrictServerInterface so that
// request and response types always match the published contract.
package apiserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/netrove/netrove/api"
	"github.com/netrove/netrove/internal/apigen"
	"github.com/netrove/netrove/internal/buildinfo"
)

// Server implements apigen.StrictServerInterface.
type Server struct {
	log *slog.Logger
}

var _ apigen.StrictServerInterface = (*Server)(nil)

// New returns the API server.
func New(log *slog.Logger) *Server {
	return &Server{log: log}
}

// Handler returns the http.Handler for everything under /api/v1.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(api.Spec)
	})
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		WriteProblem(w, http.StatusNotFound, "Not found", "no API endpoint at "+r.Method+" "+r.URL.Path)
	})
	strict := apigen.NewStrictHandlerWithOptions(s, nil, apigen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteProblem(w, http.StatusBadRequest, "Invalid request", err.Error())
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			s.log.ErrorContext(r.Context(), "api handler failed", "path", r.URL.Path, "err", err)
			WriteProblem(w, http.StatusInternalServerError, "Internal error", "")
		},
	})
	return apigen.HandlerWithOptions(strict, apigen.StdHTTPServerOptions{
		BaseURL:    "/api/v1",
		BaseRouter: mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteProblem(w, http.StatusBadRequest, "Invalid request", err.Error())
		},
	})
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

// WriteProblem writes an RFC 9457 Problem Details response.
func WriteProblem(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	p := apigen.Problem{Title: title, Status: status}
	if detail != "" {
		p.Detail = &detail
	}
	_ = json.NewEncoder(w).Encode(p)
}
