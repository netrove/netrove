package apiserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/netrove/netrove/internal/apigen"
	"github.com/netrove/netrove/internal/auth"
	"github.com/netrove/netrove/internal/inventory"
	"github.com/netrove/netrove/internal/scheduler"
	"github.com/netrove/netrove/internal/validate"
)

// problem is an RFC 9457 response before encoding.
type problem struct {
	status     int
	title      string
	detail     string
	fields     []apigen.FieldError
	retryAfter time.Duration
}

func (p problem) Error() string { return p.title + ": " + p.detail }

// toProblem maps service errors to HTTP problems. Unknown errors become a
// 500 whose detail does not leak internals.
func toProblem(err error) problem {
	var p problem
	if errors.As(err, &p) {
		return p
	}
	var v *validate.Errors
	if errors.As(err, &v) {
		p := problem{status: http.StatusUnprocessableEntity, title: "Invalid input", detail: "fix the fields listed in errors and try again"}
		for _, f := range v.Fields {
			fe := apigen.FieldError{Field: f.Field, Message: f.Message}
			if f.Line > 0 {
				line := f.Line
				fe.Line = &line
			}
			p.fields = append(p.fields, fe)
		}
		return p
	}
	var notReady *scheduler.NotReadyError
	if errors.As(err, &notReady) {
		return problem{status: http.StatusConflict, title: "Device not ready", detail: err.Error()}
	}
	var inUse *inventory.InUseError
	if errors.As(err, &inUse) {
		return problem{status: http.StatusConflict, title: "In use", detail: err.Error()}
	}
	switch {
	case errors.Is(err, inventory.ErrNotOwner):
		return problem{status: http.StatusForbidden, title: "Not yours", detail: err.Error()}
	case errors.Is(err, inventory.ErrReadOnly):
		return problem{status: http.StatusConflict, title: "Built-in template", detail: err.Error()}
	case errors.Is(err, inventory.ErrConflict):
		return problem{status: http.StatusConflict, title: "Conflict", detail: err.Error()}
	case errors.Is(err, errAuthRequired), errors.Is(err, auth.ErrUnauthenticated):
		return problem{status: http.StatusUnauthorized, title: "Authentication required", detail: "send an API token as 'Authorization: Bearer <token>' or log in"}
	case errors.Is(err, auth.ErrInvalidCredentials):
		return problem{status: http.StatusUnauthorized, title: "Login failed", detail: err.Error()}
	case errors.Is(err, errCSRF):
		return problem{status: http.StatusForbidden, title: "Missing CSRF header", detail: err.Error()}
	case errors.Is(err, auth.ErrForbidden):
		return problem{status: http.StatusForbidden, title: "Forbidden", detail: err.Error()}
	case errors.Is(err, auth.ErrNotFound):
		return problem{status: http.StatusNotFound, title: "Not found", detail: err.Error()}
	case errors.Is(err, auth.ErrExists), errors.Is(err, inventory.ErrExists):
		return problem{status: http.StatusConflict, title: "Already exists", detail: err.Error()}
	case errors.Is(err, auth.ErrSetupDone), errors.Is(err, auth.ErrLastAdmin):
		return problem{status: http.StatusConflict, title: "Conflict", detail: err.Error()}
	case errors.Is(err, auth.ErrBadSetupCode):
		return problem{status: http.StatusUnauthorized, title: "Wrong setup code", detail: err.Error()}
	}
	return problem{status: http.StatusInternalServerError, title: "Internal error", detail: "the server logged the details"}
}

func writeProblem(w http.ResponseWriter, p problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	if p.retryAfter > 0 {
		w.Header().Set("Retry-After", fmt.Sprint(int(p.retryAfter.Seconds())+1))
	}
	if p.status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="netrove"`)
	}
	w.WriteHeader(p.status)
	body := apigen.Problem{Title: p.title, Status: p.status}
	if p.detail != "" {
		body.Detail = &p.detail
	}
	if len(p.fields) > 0 {
		body.Errors = &p.fields
	}
	_ = json.NewEncoder(w).Encode(body)
}
