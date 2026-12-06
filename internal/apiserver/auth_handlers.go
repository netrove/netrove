package apiserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/netrove/netrove/internal/apigen"
	"github.com/netrove/netrove/internal/auth"
	"github.com/netrove/netrove/internal/validate"
)

func toAPIUser(u auth.User, scopes []string) apigen.User {
	if scopes == nil {
		scopes = []string{}
	}
	all := u.SeesAllDevices()
	return apigen.User{
		AllDevices:  &all,
		Username:    u.Username,
		Role:        apigen.Role(u.Role),
		Disabled:    u.Disabled,
		CreatedAt:   u.CreatedAt,
		LastLoginAt: u.LastLoginAt,
		Scopes:      &scopes,
	}
}

// apiUser returns a user with their scopes.
func (s *Server) apiUser(ctx context.Context, u auth.User) (apigen.User, error) {
	scopes, err := s.userScopes(ctx, u)
	if err != nil {
		return apigen.User{}, err
	}
	return toAPIUser(u, scopes), nil
}

func toAPIToken(t auth.Token) apigen.Token {
	return apigen.Token{Id: t.ID, Name: t.Name, Prefix: t.Prefix, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt}
}

func sessionCookie(ctx context.Context, value string, expires time.Time) *string {
	c := &http.Cookie{ //nolint:gosec // Secure is set whenever the client connection is HTTPS; plain HTTP is for local development
		Name:     SessionCookie,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   infoFrom(ctx).secure,
		SameSite: http.SameSiteStrictMode,
	}
	if value == "" {
		c.MaxAge = -1
	} else {
		c.Expires = expires
	}
	s := c.String()
	return &s
}

var errNoBody = problem{status: http.StatusBadRequest, title: "Invalid request", detail: "a JSON request body is required"}

// throttle rejects a client with too many recent failed attempts.
func (s *Server) throttle(ctx context.Context) error {
	if blocked, wait := s.loginLimiter.Blocked(infoFrom(ctx).clientIP); blocked {
		return problem{status: http.StatusTooManyRequests, title: "Too many failed attempts",
			detail: "wait before trying again", retryAfter: wait}
	}
	return nil
}

func (s *Server) recordAttempt(ctx context.Context, err error) {
	ip := infoFrom(ctx).clientIP
	if errors.Is(err, auth.ErrInvalidCredentials) || errors.Is(err, auth.ErrBadSetupCode) {
		s.loginLimiter.Fail(ip)
		s.Log.WarnContext(ctx, "failed login or setup attempt", "client_ip", ip)
	} else if err == nil {
		s.loginLimiter.Succeed(ip)
	}
}

// GetSetupStatus implements GET /setup.
func (s *Server) GetSetupStatus(ctx context.Context, _ apigen.GetSetupStatusRequestObject) (apigen.GetSetupStatusResponseObject, error) {
	req, err := s.Auth.SetupRequired(ctx)
	if err != nil {
		return nil, err
	}
	return apigen.GetSetupStatus200JSONResponse{Required: req}, nil
}

// CompleteSetup implements POST /setup.
func (s *Server) CompleteSetup(ctx context.Context, r apigen.CompleteSetupRequestObject) (apigen.CompleteSetupResponseObject, error) {
	if r.Body == nil {
		return nil, errNoBody
	}
	if err := s.throttle(ctx); err != nil {
		return nil, err
	}
	u, tok, exp, err := s.Auth.CompleteSetup(ctx, r.Body.SetupCode, r.Body.Username, r.Body.Password)
	s.recordAttempt(ctx, err)
	if err != nil {
		return nil, err
	}
	s.Log.InfoContext(ctx, "first-time setup completed", "admin", u.Username)
	return apigen.CompleteSetup201JSONResponse{
		Body:    apigen.Session{Token: tok, ExpiresAt: exp, User: toAPIUser(u, nil)},
		Headers: apigen.CompleteSetup201ResponseHeaders{SetCookie: sessionCookie(ctx, tok, exp)},
	}, nil
}

// Login implements POST /login.
func (s *Server) Login(ctx context.Context, r apigen.LoginRequestObject) (apigen.LoginResponseObject, error) {
	if r.Body == nil {
		return nil, errNoBody
	}
	if err := s.throttle(ctx); err != nil {
		return nil, err
	}
	u, tok, exp, err := s.Auth.Login(ctx, r.Body.Username, r.Body.Password)
	s.recordAttempt(ctx, err)
	if err != nil {
		return nil, err
	}
	user, err := s.apiUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return apigen.Login200JSONResponse{
		Body:    apigen.Session{Token: tok, ExpiresAt: exp, User: user},
		Headers: apigen.Login200ResponseHeaders{SetCookie: sessionCookie(ctx, tok, exp)},
	}, nil
}

// Logout implements POST /logout.
func (s *Server) Logout(ctx context.Context, _ apigen.LogoutRequestObject) (apigen.LogoutResponseObject, error) {
	p := mustPrincipal(ctx)
	if err := s.Auth.Revoke(ctx, p.User.ID, p.TokenID); err != nil && !errors.Is(err, auth.ErrNotFound) {
		return nil, err
	}
	return apigen.Logout204Response{Headers: apigen.Logout204ResponseHeaders{SetCookie: sessionCookie(ctx, "", time.Time{})}}, nil
}

// Whoami implements GET /whoami.
func (s *Server) Whoami(ctx context.Context, _ apigen.WhoamiRequestObject) (apigen.WhoamiResponseObject, error) {
	out, err := s.apiUser(ctx, mustPrincipal(ctx).User)
	if err != nil {
		return nil, err
	}
	return apigen.Whoami200JSONResponse(out), nil
}

// ListTokens implements GET /tokens.
func (s *Server) ListTokens(ctx context.Context, _ apigen.ListTokensRequestObject) (apigen.ListTokensResponseObject, error) {
	toks, err := s.Auth.ListAPITokens(ctx, mustPrincipal(ctx).User.ID)
	if err != nil {
		return nil, err
	}
	items := make([]apigen.Token, 0, len(toks))
	for _, t := range toks {
		items = append(items, toAPIToken(t))
	}
	return apigen.ListTokens200JSONResponse{Items: items}, nil
}

// CreateToken implements POST /tokens.
func (s *Server) CreateToken(ctx context.Context, r apigen.CreateTokenRequestObject) (apigen.CreateTokenResponseObject, error) {
	if r.Body == nil {
		return nil, errNoBody
	}
	days := 0
	if r.Body.ExpiresInDays != nil {
		days = *r.Body.ExpiresInDays
		if days <= 0 {
			return nil, &validate.Errors{Fields: []validate.FieldError{{Field: "expiresInDays", Message: "use a positive number of days, or omit it"}}}
		}
	}
	secret, t, err := s.Auth.CreateAPIToken(ctx, mustPrincipal(ctx).User.ID, r.Body.Name, days)
	if err != nil {
		return nil, err
	}
	return apigen.CreateToken201JSONResponse{
		Id: t.ID, Name: t.Name, Prefix: t.Prefix, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, Token: secret,
	}, nil
}

// DeleteToken implements DELETE /tokens/{id}.
func (s *Server) DeleteToken(ctx context.Context, r apigen.DeleteTokenRequestObject) (apigen.DeleteTokenResponseObject, error) {
	if err := s.Auth.Revoke(ctx, mustPrincipal(ctx).User.ID, r.Id); err != nil {
		return nil, err
	}
	return apigen.DeleteToken204Response{}, nil
}

// ListUsers implements GET /users.
func (s *Server) ListUsers(ctx context.Context, _ apigen.ListUsersRequestObject) (apigen.ListUsersResponseObject, error) {
	users, err := s.Auth.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	scopes, err := s.Auth.AllUserScopes(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]apigen.User, 0, len(users))
	for _, u := range users {
		items = append(items, toAPIUser(u, scopes[u.ID]))
	}
	return apigen.ListUsers200JSONResponse{Items: items}, nil
}

// CreateUser implements POST /users.
func (s *Server) CreateUser(ctx context.Context, r apigen.CreateUserRequestObject) (apigen.CreateUserResponseObject, error) {
	if r.Body == nil {
		return nil, errNoBody
	}
	var scopes []string
	if r.Body.Scopes != nil {
		scopes = sortedCopy(*r.Body.Scopes)
	}
	all := r.Body.AllDevices != nil && *r.Body.AllDevices
	if err := s.checkDeviceAccess(ctx, auth.Role(r.Body.Role), all, scopes); err != nil {
		return nil, err
	}
	u, err := s.Auth.CreateUser(ctx, r.Body.Username, r.Body.Password, auth.Role(r.Body.Role))
	if err != nil {
		return nil, err
	}
	if all || len(scopes) > 0 {
		if err := s.Auth.SetDeviceAccess(ctx, u.Username, all, scopes); err != nil {
			return nil, err
		}
		u.AllDevices = all
	}
	out, err := s.apiUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return apigen.CreateUser201JSONResponse(out), nil
}

// GetUser implements GET /users/{username}.
func (s *Server) GetUser(ctx context.Context, r apigen.GetUserRequestObject) (apigen.GetUserResponseObject, error) {
	u, err := s.Auth.GetUser(ctx, r.Username)
	if err != nil {
		return nil, err
	}
	out, err := s.apiUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return apigen.GetUser200JSONResponse(out), nil
}

// UpdateUser implements PATCH /users/{username}.
func (s *Server) UpdateUser(ctx context.Context, r apigen.UpdateUserRequestObject) (apigen.UpdateUserResponseObject, error) {
	if r.Body == nil {
		return nil, errNoBody
	}
	upd := auth.UserUpdate{Password: r.Body.Password, CurrentPassword: r.Body.CurrentPassword, Disabled: r.Body.Disabled}
	if r.Body.Role != nil {
		role := auth.Role(*r.Body.Role)
		upd.Role = &role
	}
	// Work out the device access the user will have, and check it against
	// the role they will have.
	accessChange := r.Body.Scopes != nil || r.Body.AllDevices != nil
	var all bool
	var scopes []string
	if accessChange || upd.Role != nil {
		if accessChange && !mustPrincipal(ctx).User.Role.Includes(auth.Admin) {
			return nil, errScopesAdminOnly
		}
		target, err := s.Auth.GetUser(ctx, r.Username)
		if err != nil {
			return nil, err
		}
		role := target.Role
		if upd.Role != nil {
			role = *upd.Role
		}
		all = target.AllDevices
		if scopes, err = s.userScopes(ctx, target); err != nil {
			return nil, err
		}
		switch {
		case r.Body.AllDevices != nil && *r.Body.AllDevices && r.Body.Scopes != nil && len(*r.Body.Scopes) > 0:
			return nil, problem{status: http.StatusUnprocessableEntity, title: "Invalid request",
				detail: "give allDevices or scopes, not both"}
		case r.Body.Scopes != nil:
			all, scopes = false, sortedCopy(*r.Body.Scopes)
		case r.Body.AllDevices != nil && *r.Body.AllDevices:
			all, scopes = true, nil
		case r.Body.AllDevices != nil:
			all = false
		}
		if err := s.checkDeviceAccess(ctx, role, all, scopes); err != nil {
			return nil, err
		}
	}
	u, err := s.Auth.UpdateUser(ctx, mustPrincipal(ctx), r.Username, upd)
	if err != nil {
		return nil, err
	}
	if accessChange {
		if err := s.Auth.SetDeviceAccess(ctx, u.Username, all, scopes); err != nil {
			return nil, err
		}
		u.AllDevices = all
	}
	out, err := s.apiUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return apigen.UpdateUser200JSONResponse(out), nil
}

// DeleteUser implements DELETE /users/{username}.
func (s *Server) DeleteUser(ctx context.Context, r apigen.DeleteUserRequestObject) (apigen.DeleteUserResponseObject, error) {
	if err := s.Auth.DeleteUser(ctx, r.Username); err != nil {
		return nil, err
	}
	return apigen.DeleteUser204Response{}, nil
}
