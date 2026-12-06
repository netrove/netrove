// Package nodes registers remote collectors.
//
// An admin creates a one-time join token for a node pool. A collector
// started with that token registers once, receives its own long-lived
// collector token, and from then on only makes outbound HTTPS requests to
// the control plane: it never needs inbound connections or database access.
package nodes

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
	"github.com/netrove/netrove/internal/validate"
)

// Token prefixes make leaked tokens easy to recognize and scan for.
const (
	JoinTokenPrefix      = "nrvj_"
	CollectorTokenPrefix = "nrvc_"
)

// BuiltinName is the name runs carry when the controller's built-in
// collector ran them; remote collectors cannot use it.
const BuiltinName = "builtin"

// OnlineWithin is how recently a collector must have been seen to count as
// online. Collectors poll for work every few seconds.
const OnlineWithin = time.Minute

var (
	// ErrNotFound is returned for unknown collectors.
	ErrNotFound = store.ErrNotFound
	// ErrBadJoinToken is returned for unknown, used or expired join tokens.
	ErrBadJoinToken = errors.New("the join token is not valid: it is unknown, already used or expired; create a new one with 'netrove create join-token'")
	// ErrUnauthenticated is returned for unknown collector tokens.
	ErrUnauthenticated = errors.New("unknown collector token; the collector may have been deleted, so join it again")
	// ErrExists is returned when the collector name is taken.
	ErrExists = errors.New("a collector with this name already exists; delete it first or choose another name")
)

var nameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]{0,61}[a-z0-9])?$`)

// Collector is a registered remote collector.
type Collector struct {
	ID         string
	Name       string
	NodePool   string
	Version    string
	Address    string
	CreatedAt  time.Time
	LastSeenAt time.Time
}

// Online reports whether the collector was seen recently.
func (c *Collector) Online(now time.Time) bool { return now.Sub(c.LastSeenAt) < OnlineWithin }

// JoinToken describes a join token; the secret itself is shown only once.
type JoinToken struct {
	ID        string
	NodePool  string
	CreatedBy string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Service manages collectors.
type Service struct {
	db  *store.DB
	now func() time.Time

	mu       sync.Mutex
	lastSeen map[string]time.Time
}

// New returns the collector registry.
func New(db *store.DB) *Service {
	return &Service{db: db, now: time.Now, lastSeen: map[string]time.Time{}}
}

func hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func secret(prefix string) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// CreateJoinToken returns a one-time token that lets a collector join pool
// within ttl.
func (s *Service) CreateJoinToken(ctx context.Context, pool string, ttl time.Duration, createdBy string) (string, JoinToken, error) {
	var v validate.Errors
	if !nameRE.MatchString(pool) {
		v.Add("nodePool", "use 1 to 63 lowercase letters, digits, '.', '_' or '-'")
	}
	if ttl < time.Minute || ttl > 7*24*time.Hour {
		v.Add("expiresInSeconds", "use 60 seconds to 7 days")
	}
	if err := v.Err(); err != nil {
		return "", JoinToken{}, err
	}
	now := s.now().Truncate(time.Second)
	jt := JoinToken{ID: store.NewID(), NodePool: pool, CreatedBy: createdBy, CreatedAt: now, ExpiresAt: now.Add(ttl)}
	tok := secret(JoinTokenPrefix)
	_, err := s.db.ExecContext(ctx, s.db.Rebind(`INSERT INTO join_tokens
		(id, token_hash, node_pool, created_by, created_at, expires_at, used_at, used_by) VALUES (?, ?, ?, ?, ?, ?, 0, '')`),
		jt.ID, hash(tok), pool, createdBy, now.Unix(), jt.ExpiresAt.Unix())
	if err != nil {
		return "", JoinToken{}, err
	}
	return tok, jt, nil
}

// Register uses a join token to register a collector and returns it with
// its collector token.
func (s *Service) Register(ctx context.Context, joinToken, name, version, address string) (Collector, string, error) {
	if !strings.HasPrefix(joinToken, JoinTokenPrefix) {
		return Collector{}, "", ErrBadJoinToken
	}
	var v validate.Errors
	if !nameRE.MatchString(name) {
		v.Add("name", "use 1 to 63 lowercase letters, digits, '.', '_' or '-', e.g. the host name")
	} else if name == BuiltinName {
		v.Add("name", "%q is reserved for the controller's built-in collector", BuiltinName)
	}
	if err := v.Err(); err != nil {
		return Collector{}, "", err
	}
	now := s.now().Truncate(time.Second)
	c := Collector{ID: store.NewID(), Name: name, Version: trim(version, 64), Address: trim(address, 255), CreatedAt: now, LastSeenAt: now}
	tok := secret(CollectorTokenPrefix)
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		var id string
		var expires, used int64
		err := tx.QueryRowContext(ctx, s.db.Rebind(
			"SELECT id, node_pool, expires_at, used_at FROM join_tokens WHERE token_hash = ?"), hash(joinToken)).
			Scan(&id, &c.NodePool, &expires, &used)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (used != 0 || expires <= now.Unix())) {
			return ErrBadJoinToken
		}
		if err != nil {
			return err
		}
		var taken int
		if err := tx.QueryRowContext(ctx, s.db.Rebind("SELECT COUNT(*) FROM collectors WHERE name = ?"), name).Scan(&taken); err != nil {
			return err
		}
		if taken > 0 {
			return ErrExists
		}
		res, err := tx.ExecContext(ctx, s.db.Rebind(
			"UPDATE join_tokens SET used_at = ?, used_by = ? WHERE id = ? AND used_at = 0"), now.Unix(), name, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrBadJoinToken
		}
		_, err = tx.ExecContext(ctx, s.db.Rebind(`INSERT INTO collectors
			(id, name, node_pool, token_hash, version, address, created_at, last_seen_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
			c.ID, c.Name, c.NodePool, hash(tok), c.Version, c.Address, now.Unix(), now.Unix())
		return err
	})
	if err != nil {
		return Collector{}, "", err
	}
	return c, tok, nil
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

const cols = "id, name, node_pool, version, address, created_at, last_seen_at"

func scan(sc interface{ Scan(...any) error }) (Collector, error) {
	var c Collector
	var created, seen int64
	if err := sc.Scan(&c.ID, &c.Name, &c.NodePool, &c.Version, &c.Address, &created, &seen); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Collector{}, ErrNotFound
		}
		return Collector{}, err
	}
	c.CreatedAt, c.LastSeenAt = time.Unix(created, 0).UTC(), time.Unix(seen, 0).UTC()
	return c, nil
}

// Authenticate resolves a collector token and records that the collector
// was seen, from address, running version.
func (s *Service) Authenticate(ctx context.Context, token, version, address string) (Collector, error) {
	if !strings.HasPrefix(token, CollectorTokenPrefix) {
		return Collector{}, ErrUnauthenticated
	}
	c, err := scan(s.db.QueryRowContext(ctx, s.db.Rebind("SELECT "+cols+" FROM collectors WHERE token_hash = ?"), hash(token)))
	if errors.Is(err, ErrNotFound) {
		return Collector{}, ErrUnauthenticated
	}
	if err != nil {
		return Collector{}, err
	}
	now := s.now()
	s.mu.Lock()
	stale := now.Sub(s.lastSeen[c.ID]) >= 10*time.Second || (version != "" && version != c.Version) || (address != "" && address != c.Address)
	if stale {
		s.lastSeen[c.ID] = now
	}
	s.mu.Unlock()
	if stale {
		if version == "" {
			version = c.Version
		}
		if address == "" {
			address = c.Address
		}
		if _, err := s.db.ExecContext(ctx, s.db.Rebind(
			"UPDATE collectors SET last_seen_at = ?, version = ?, address = ? WHERE id = ?"),
			now.Unix(), trim(version, 64), trim(address, 255), c.ID); err != nil {
			return Collector{}, err
		}
		c.LastSeenAt, c.Version, c.Address = now.Truncate(time.Second), version, address
	}
	return c, nil
}

// List returns all collectors by name.
func (s *Service) List(ctx context.Context) ([]Collector, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+cols+" FROM collectors ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Collector{}
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Delete removes a collector and revokes its token. Runs it holds are
// retried elsewhere once their leases expire.
func (s *Service) Delete(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, s.db.Rebind("DELETE FROM collectors WHERE name = ?"), name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("collector %q: %w", name, ErrNotFound)
	}
	return nil
}
