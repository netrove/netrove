package apiserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/netrove/netrove/internal/apigen"
	"github.com/netrove/netrove/internal/auth"
)

// access is who may call an operation.
type access struct {
	public bool      // no authentication needed
	role   auth.Role // minimum role otherwise
}

// operationAccess lists every operation. An operation missing from this map
// is denied to everyone, so forgetting an entry fails closed; a test checks
// that every operation in the spec is listed.
var operationAccess = map[string]access{
	"GetVersion":     {public: true},
	"GetSetupStatus": {public: true},
	"CompleteSetup":  {public: true},
	"Login":          {public: true},
	"Logout":         {role: auth.Viewer},
	"Whoami":         {role: auth.Viewer},
	"ListTokens":     {role: auth.Viewer},
	"CreateToken":    {role: auth.Viewer},
	"DeleteToken":    {role: auth.Viewer},
	"ListUsers":      {role: auth.Admin},
	"CreateUser":     {role: auth.Admin},
	"GetUser":        {role: auth.Admin},
	"UpdateUser":     {role: auth.Viewer}, // self-service password change; the service checks the rest
	"DeleteUser":     {role: auth.Admin},
}

var (
	errAuthRequired = errors.New("authentication required")
	errCSRF         = errors.New("requests authenticated with the session cookie must send the " + CSRFHeader + " header")
)

func (s *Server) authorize(next apigen.StrictHandlerFunc, operationID string) apigen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
		a, ok := operationAccess[operationID]
		if !ok {
			s.Log.ErrorContext(ctx, "operation has no access rule; denying", "operation", operationID)
			return nil, auth.ErrForbidden
		}
		if a.public {
			return next(ctx, w, r, req)
		}
		p, ok := PrincipalFrom(ctx)
		if !ok {
			if err := infoFrom(ctx).authErr; err != nil && !errors.Is(err, auth.ErrUnauthenticated) {
				return nil, err // e.g. the database is down
			}
			return nil, errAuthRequired
		}
		info := infoFrom(ctx)
		if info.viaCookie && info.unsafe && !info.csrfHeader {
			return nil, errCSRF
		}
		if !p.User.Role.Includes(a.role) {
			return nil, auth.ErrForbidden
		}
		return next(ctx, w, r, req)
	}
}

func mustPrincipal(ctx context.Context) auth.Principal {
	p, ok := PrincipalFrom(ctx)
	if !ok {
		panic("apiserver: handler reached without a principal; check operationAccess")
	}
	return p
}
