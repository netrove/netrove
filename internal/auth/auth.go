// Package auth implements local users, sessions, API tokens and the
// built-in roles. Every API request is authenticated here; Enterprise adds
// SSO on top through the extension points.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/netrove/netrove/internal/store"
)

// Role is a built-in role. Higher roles include everything lower roles can do.
type Role string

// Built-in roles.
const (
	Viewer   Role = "viewer"
	Operator Role = "operator"
	Admin    Role = "admin"
)

func (r Role) level() int {
	switch r {
	case Viewer:
		return 1
	case Operator:
		return 2
	case Admin:
		return 3
	}
	return 0
}

// Valid reports whether r is a known role.
func (r Role) Valid() bool { return r.level() > 0 }

// Includes reports whether r grants at least the permissions of min.
func (r Role) Includes(min Role) bool { return r.Valid() && r.level() >= min.level() }

// User is a local account.
type User struct {
	ID          string
	Username    string
	Role        Role
	Disabled    bool
	CreatedAt   time.Time
	LastLoginAt *time.Time
}

// Token describes an API token or session. The secret is never stored.
type Token struct {
	ID         string
	UserID     string
	Kind       string // "api" or "session"
	Name       string
	Prefix     string
	CreatedAt  time.Time
	ExpiresAt  *time.Time
	LastUsedAt *time.Time
}

// Principal is the authenticated caller of a request.
type Principal struct {
	User    User
	TokenID string
	Kind    string // "api" or "session"
}

// Errors returned by the service. The API maps them to HTTP statuses.
var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrUnauthenticated    = errors.New("missing, invalid or expired token")
	ErrSetupDone          = errors.New("setup has already been completed")
	ErrBadSetupCode       = errors.New("the setup code is not correct; use the code printed in the controller's log at its most recent start")
	ErrNotFound           = store.ErrNotFound
	ErrExists             = errors.New("already exists")
	ErrLastAdmin          = errors.New("cannot remove or demote the last enabled admin")
)

// ValidationError lists every problem with an input at once.
type ValidationError struct {
	Fields []FieldError
}

// FieldError is one invalid field.
type FieldError struct {
	Field, Message string
}

func (e *ValidationError) Error() string {
	var parts []string
	for _, f := range e.Fields {
		parts = append(parts, f.Field+": "+f.Message)
	}
	return "invalid input: " + strings.Join(parts, "; ")
}

func (e *ValidationError) add(field, msg string) { e.Fields = append(e.Fields, FieldError{field, msg}) }

func (e *ValidationError) orNil() error {
	if len(e.Fields) == 0 {
		return nil
	}
	return e
}

const (
	// SessionTTL is how long a login lasts.
	SessionTTL = 12 * time.Hour
	// TokenPrefix starts every token so that secret scanners can find them.
	TokenPrefix = "nrv_"

	settingSetupCode = "setup_code_hash"
	// lastUsedGranularity limits last_used_at writes to one per token per minute.
	lastUsedGranularity = time.Minute
)

var usernameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._@-]{0,63}$`)

// Service manages users and tokens.
type Service struct {
	db  *store.DB
	now func() time.Time

	mu       sync.Mutex
	lastUsed map[string]time.Time
}

// NewService returns the auth service backed by db.
func NewService(db *store.DB) *Service {
	return &Service{db: db, now: time.Now, lastUsed: map[string]time.Time{}}
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func newTokenSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return TokenPrefix + hex.EncodeToString(b)
}

// SetupRequired reports whether no user exists yet.
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n); err != nil {
		return false, err
	}
	return n == 0, nil
}

// NewSetupCode creates a fresh one-time setup code when no user exists, and
// returns it so the controller can print it. It returns "" when setup is done.
// Each controller start replaces the previous code.
func (s *Service) NewSetupCode(ctx context.Context) (string, error) {
	required, err := s.SetupRequired(ctx)
	if err != nil || !required {
		return "", err
	}
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no 0/O or 1/I
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	var code strings.Builder
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			code.WriteByte('-')
		}
		code.WriteByte(alphabet[int(c)%len(alphabet)])
	}
	if err := s.db.SetSetting(ctx, settingSetupCode, hashToken(normalizeCode(code.String()))); err != nil {
		return "", err
	}
	return code.String(), nil
}

func normalizeCode(c string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(c)))
}

// CompleteSetup creates the first admin with the one-time setup code and
// logs them in.
func (s *Service) CompleteSetup(ctx context.Context, code, username, password string) (User, string, time.Time, error) {
	var user User
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrSetupDone
		}
		var want string
		err := tx.QueryRowContext(ctx, s.db.Rebind("SELECT value FROM settings WHERE name = ?"), settingSetupCode).Scan(&want)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && hashToken(normalizeCode(code)) != want) {
			return ErrBadSetupCode
		}
		if err != nil {
			return err
		}
		user, err = s.insertUser(ctx, tx, username, password, Admin)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.db.Rebind("DELETE FROM settings WHERE name = ?"), settingSetupCode)
		return err
	})
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	tok, exp, err := s.newSession(ctx, user)
	return user, tok, exp, err
}

func validateNewUser(username, password string, role Role) error {
	v := &ValidationError{}
	if !usernameRE.MatchString(username) {
		v.add("username", "use 1 to 64 lowercase letters, digits, '.', '_', '-' or '@', starting with a letter or digit")
	}
	if len(password) < MinPasswordLength {
		v.add("password", fmt.Sprintf("use at least %d characters", MinPasswordLength))
	}
	if !role.Valid() {
		v.add("role", "use viewer, operator or admin")
	}
	return v.orNil()
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Service) insertUser(ctx context.Context, q execer, username, password string, role Role) (User, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if err := validateNewUser(username, password, role); err != nil {
		return User{}, err
	}
	var exists int
	if err := q.QueryRowContext(ctx, s.db.Rebind("SELECT COUNT(*) FROM users WHERE username = ?"), username).Scan(&exists); err != nil {
		return User{}, err
	}
	if exists > 0 {
		return User{}, fmt.Errorf("user %q %w", username, ErrExists)
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	u := User{ID: newID(), Username: username, Role: role, CreatedAt: s.now().Truncate(time.Second)}
	_, err = q.ExecContext(ctx, s.db.Rebind(
		"INSERT INTO users (id, username, password_hash, role, disabled, created_at) VALUES (?, ?, ?, ?, ?, ?)"),
		u.ID, u.Username, hash, string(u.Role), false, u.CreatedAt.Unix())
	return u, err
}

// CreateUser adds a local user.
func (s *Service) CreateUser(ctx context.Context, username, password string, role Role) (User, error) {
	return s.insertUser(ctx, s.db, username, password, role)
}

const userCols = "id, username, role, disabled, created_at, last_login_at"

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	var role string
	var created int64
	var lastLogin sql.NullInt64
	if err := row.Scan(&u.ID, &u.Username, &role, &u.Disabled, &created, &lastLogin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}
	u.Role = Role(role)
	u.CreatedAt = time.Unix(created, 0).UTC()
	if lastLogin.Valid {
		t := time.Unix(lastLogin.Int64, 0).UTC()
		u.LastLoginAt = &t
	}
	return u, nil
}

// GetUser returns a user by username.
func (s *Service) GetUser(ctx context.Context, username string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, s.db.Rebind("SELECT "+userCols+" FROM users WHERE username = ?"), strings.ToLower(username)))
}

// ListUsers returns all users ordered by username.
func (s *Service) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+userCols+" FROM users ORDER BY username")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UserUpdate holds optional changes to a user.
type UserUpdate struct {
	Password        *string
	CurrentPassword *string
	Role            *Role
	Disabled        *bool
}

// UpdateUser applies changes requested by actor to the user named username.
// Admins may change anything; other users may only change their own
// password and must give their current one.
func (s *Service) UpdateUser(ctx context.Context, actor Principal, username string, upd UserUpdate) (User, error) {
	var out User
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		target, err := scanUser(tx.QueryRowContext(ctx, s.db.Rebind("SELECT "+userCols+" FROM users WHERE username = ?"), strings.ToLower(username)))
		if err != nil {
			return err
		}
		self := target.ID == actor.User.ID
		isAdmin := actor.User.Role.Includes(Admin)
		if !isAdmin && (!self || upd.Role != nil || upd.Disabled != nil) {
			return ErrForbidden
		}
		v := &ValidationError{}
		if upd.Role != nil && !upd.Role.Valid() {
			v.add("role", "use viewer, operator or admin")
		}
		if upd.Password != nil && len(*upd.Password) < MinPasswordLength {
			v.add("password", fmt.Sprintf("use at least %d characters", MinPasswordLength))
		}
		if upd.Password != nil && self {
			var hash string
			if err := tx.QueryRowContext(ctx, s.db.Rebind("SELECT password_hash FROM users WHERE id = ?"), target.ID).Scan(&hash); err != nil {
				return err
			}
			ok := false
			if upd.CurrentPassword != nil {
				ok, _ = CheckPassword(hash, *upd.CurrentPassword)
			}
			if !ok {
				v.add("currentPassword", "give your current password to change it")
			}
		}
		if err := v.orNil(); err != nil {
			return err
		}
		demoting := (upd.Role != nil && *upd.Role != Admin) || (upd.Disabled != nil && *upd.Disabled)
		if target.Role == Admin && !target.Disabled && demoting {
			if err := s.ensureAnotherAdmin(ctx, tx, target.ID); err != nil {
				return err
			}
		}
		if upd.Role != nil {
			target.Role = *upd.Role
		}
		if upd.Disabled != nil {
			target.Disabled = *upd.Disabled
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind("UPDATE users SET role = ?, disabled = ? WHERE id = ?"),
			string(target.Role), target.Disabled, target.ID); err != nil {
			return err
		}
		if upd.Password != nil {
			hash, err := HashPassword(*upd.Password)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.db.Rebind("UPDATE users SET password_hash = ? WHERE id = ?"), hash, target.ID); err != nil {
				return err
			}
			// A new password ends every other session of that user.
			if _, err := tx.ExecContext(ctx, s.db.Rebind("DELETE FROM tokens WHERE user_id = ? AND kind = 'session' AND id <> ?"), target.ID, actor.TokenID); err != nil {
				return err
			}
		}
		if target.Disabled {
			if _, err := tx.ExecContext(ctx, s.db.Rebind("DELETE FROM tokens WHERE user_id = ? AND kind = 'session'"), target.ID); err != nil {
				return err
			}
		}
		out = target
		return nil
	})
	return out, err
}

// ErrForbidden is returned when the caller lacks the needed role.
var ErrForbidden = errors.New("your role does not allow this")

func (s *Service) ensureAnotherAdmin(ctx context.Context, tx *sql.Tx, exceptID string) error {
	var n int
	if err := tx.QueryRowContext(ctx, s.db.Rebind("SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = ? AND id <> ?"), false, exceptID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrLastAdmin
	}
	return nil
}

// DeleteUser removes a user and, through the foreign key, their tokens.
func (s *Service) DeleteUser(ctx context.Context, username string) error {
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		target, err := scanUser(tx.QueryRowContext(ctx, s.db.Rebind("SELECT "+userCols+" FROM users WHERE username = ?"), strings.ToLower(username)))
		if err != nil {
			return err
		}
		if target.Role == Admin && !target.Disabled {
			if err := s.ensureAnotherAdmin(ctx, tx, target.ID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, s.db.Rebind("DELETE FROM users WHERE id = ?"), target.ID)
		return err
	})
}

// Login checks a username and password and starts a session.
func (s *Service) Login(ctx context.Context, username, password string) (User, string, time.Time, error) {
	var hash string
	row := s.db.QueryRowContext(ctx, s.db.Rebind("SELECT password_hash, "+userCols+" FROM users WHERE username = ?"), strings.ToLower(strings.TrimSpace(username)))
	var u User
	var role string
	var created int64
	var lastLogin sql.NullInt64
	err := row.Scan(&hash, &u.ID, &u.Username, &role, &u.Disabled, &created, &lastLogin)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = CheckPassword(dummyHash, password)
		return User{}, "", time.Time{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	ok, err := CheckPassword(hash, password)
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	if !ok || u.Disabled {
		return User{}, "", time.Time{}, ErrInvalidCredentials
	}
	u.Role = Role(role)
	u.CreatedAt = time.Unix(created, 0).UTC()
	now := s.now()
	u.LastLoginAt = &now
	if _, err := s.db.ExecContext(ctx, s.db.Rebind("UPDATE users SET last_login_at = ? WHERE id = ?"), now.Unix(), u.ID); err != nil {
		return User{}, "", time.Time{}, err
	}
	tok, exp, err := s.newSession(ctx, u)
	return u, tok, exp, err
}

func (s *Service) newSession(ctx context.Context, u User) (string, time.Time, error) {
	exp := s.now().Add(SessionTTL).Truncate(time.Second)
	secret, _, err := s.insertToken(ctx, u.ID, "session", "login", &exp)
	return secret, exp, err
}

func (s *Service) insertToken(ctx context.Context, userID, kind, name string, exp *time.Time) (string, Token, error) {
	secret := newTokenSecret()
	t := Token{
		ID: newID(), UserID: userID, Kind: kind, Name: name,
		Prefix: secret[:len(TokenPrefix)+6], CreatedAt: s.now().Truncate(time.Second), ExpiresAt: exp,
	}
	var expUnix sql.NullInt64
	if exp != nil {
		expUnix = sql.NullInt64{Int64: exp.Unix(), Valid: true}
	}
	_, err := s.db.ExecContext(ctx, s.db.Rebind(
		"INSERT INTO tokens (id, user_id, kind, name, token_hash, prefix, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)"),
		t.ID, t.UserID, t.Kind, t.Name, hashToken(secret), t.Prefix, t.CreatedAt.Unix(), expUnix)
	return secret, t, err
}

// Authenticate resolves a bearer token or session cookie value.
func (s *Service) Authenticate(ctx context.Context, secret string) (Principal, error) {
	if !strings.HasPrefix(secret, TokenPrefix) {
		return Principal{}, ErrUnauthenticated
	}
	row := s.db.QueryRowContext(ctx, s.db.Rebind(
		"SELECT t.id, t.kind, t.expires_at, u.id, u.username, u.role, u.disabled, u.created_at, u.last_login_at "+
			"FROM tokens t JOIN users u ON u.id = t.user_id WHERE t.token_hash = ?"), hashToken(secret))
	var p Principal
	var exp sql.NullInt64
	var role string
	var created int64
	var lastLogin sql.NullInt64
	err := row.Scan(&p.TokenID, &p.Kind, &exp, &p.User.ID, &p.User.Username, &role, &p.User.Disabled, &created, &lastLogin)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, ErrUnauthenticated
	}
	if err != nil {
		return Principal{}, err
	}
	now := s.now()
	if p.User.Disabled || (exp.Valid && now.Unix() >= exp.Int64) {
		return Principal{}, ErrUnauthenticated
	}
	p.User.Role = Role(role)
	p.User.CreatedAt = time.Unix(created, 0).UTC()
	if lastLogin.Valid {
		t := time.Unix(lastLogin.Int64, 0).UTC()
		p.User.LastLoginAt = &t
	}
	s.touch(ctx, p.TokenID, now)
	return p, nil
}

// touch records token use, at most once per token per minute.
func (s *Service) touch(ctx context.Context, tokenID string, now time.Time) {
	s.mu.Lock()
	last := s.lastUsed[tokenID]
	if now.Sub(last) < lastUsedGranularity {
		s.mu.Unlock()
		return
	}
	s.lastUsed[tokenID] = now
	if len(s.lastUsed) > 10_000 {
		clear(s.lastUsed)
	}
	s.mu.Unlock()
	_, _ = s.db.ExecContext(ctx, s.db.Rebind("UPDATE tokens SET last_used_at = ? WHERE id = ?"), now.Unix(), tokenID)
}

// Revoke deletes the token with id if it belongs to userID.
func (s *Service) Revoke(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx, s.db.Rebind("DELETE FROM tokens WHERE id = ? AND user_id = ?"), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateAPIToken creates a long-lived API token for the user.
func (s *Service) CreateAPIToken(ctx context.Context, userID, name string, expiresInDays int) (string, Token, error) {
	v := &ValidationError{}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 200 {
		v.add("name", "give the token a name of 1 to 200 characters, such as where it is used")
	}
	if expiresInDays < 0 {
		v.add("expiresInDays", "use a positive number of days, or omit it")
	}
	if err := v.orNil(); err != nil {
		return "", Token{}, err
	}
	var exp *time.Time
	if expiresInDays > 0 {
		t := s.now().AddDate(0, 0, expiresInDays).Truncate(time.Second)
		exp = &t
	}
	return s.insertToken(ctx, userID, "api", name, exp)
}

// ListAPITokens lists the user's API tokens (not sessions).
func (s *Service) ListAPITokens(ctx context.Context, userID string) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		"SELECT id, user_id, kind, name, prefix, created_at, expires_at, last_used_at FROM tokens WHERE user_id = ? AND kind = 'api' ORDER BY created_at, id"), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		var t Token
		var created int64
		var exp, used sql.NullInt64
		if err := rows.Scan(&t.ID, &t.UserID, &t.Kind, &t.Name, &t.Prefix, &created, &exp, &used); err != nil {
			return nil, err
		}
		t.CreatedAt = time.Unix(created, 0).UTC()
		t.ExpiresAt = optTime(exp)
		t.LastUsedAt = optTime(used)
		out = append(out, t)
	}
	return out, rows.Err()
}

func optTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0).UTC()
	return &t
}

// PurgeExpired deletes expired tokens and sessions.
func (s *Service) PurgeExpired(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, s.db.Rebind("DELETE FROM tokens WHERE expires_at IS NOT NULL AND expires_at <= ?"), s.now().Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
