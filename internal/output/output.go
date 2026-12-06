// Package output copies new configuration versions to the targets of each
// device's output group. In this release the only target type is git,
// with Oxidized's three repository layouts so existing tooling keeps
// working after a migration.
//
// The database holds the history; outputs are copies. Deliveries are a
// durable queue: a target that is down is retried with backoff and catches
// up in order, and a delivery overtaken by a newer version of the same
// device is marked superseded instead of rewriting old content.
package output

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	neturl "net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"

	"github.com/netrove/netrove/internal/inventory"
	"github.com/netrove/netrove/internal/runlog"
	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/versions"
)

// Delivery states.
const (
	StatePending    = "pending"
	StateDelivered  = "delivered"
	StateSuperseded = "superseded"
	StateFailed     = "failed"
)

// maxAttempts is how often a delivery is tried before it is given up.
// With the backoff below this spans more than a day.
const maxAttempts = 60

// Delivery is one version on its way to one target.
type Delivery struct {
	ID            string
	VersionID     string
	Device        string
	DeviceGroup   string
	VersionNumber int64
	OutputGroup   string
	Target        string
	State         string
	Attempts      int
	NextAttemptAt time.Time
	LastError     string
	CreatedAt     time.Time
	DeliveredAt   time.Time

	runID string // the run that created the version, for its log
}

func label(d *Delivery) string { return "output " + d.OutputGroup + "/" + d.Target }

// logf adds an output line to a run's log; failures are only logged.
func (s *Service) logf(ctx context.Context, runID, level, format string, args ...any) {
	if runID == "" {
		return
	}
	if err := runlog.Printf(ctx, s.db, s.db, runID, runlog.Output, level, format, args...); err != nil {
		s.log.Warn("could not write a run's log", "run", runID, "err", err)
	}
}

// runOf finds the run that created a delivery's version.
func (s *Service) runOf(ctx context.Context, d *Delivery) string {
	if d.runID == "" {
		if v, err := s.versions.GetByID(ctx, d.VersionID); err == nil {
			d.runID = v.RunID
		}
	}
	return d.runID
}

// Service delivers versions.
type Service struct {
	db       *store.DB
	inv      *inventory.Service
	versions *versions.Store
	dir      string
	log      *slog.Logger
	now      func() time.Time
	// PushTimeout bounds one push to a remote.
	PushTimeout time.Duration

	wake chan struct{}
	mu   sync.Mutex // one delivery pass at a time
}

// New returns a delivery service that keeps repositories under dir.
func New(db *store.DB, inv *inventory.Service, vs *versions.Store, dir string, log *slog.Logger) *Service {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{
		db: db, inv: inv, versions: vs, dir: dir, log: log, now: time.Now,
		PushTimeout: 2 * time.Minute, wake: make(chan struct{}, 1),
	}
}

// RepoDir is where a git target's repositories live.
func (s *Service) RepoDir() string { return filepath.Join(s.dir, "git") }

// Enqueue queues delivery of version v of device to every target of the
// device's output group.
func (s *Service) Enqueue(ctx context.Context, device string, v *versions.Version) error {
	dev, err := s.inv.GetDevice(ctx, device)
	if err != nil {
		return err
	}
	og, err := s.inv.GetOutputGroup(ctx, dev.Spec.OutputGroup)
	if err != nil {
		return err
	}
	now := s.now()
	for _, t := range og.Spec.Targets {
		_, err := s.db.ExecContext(ctx, s.db.Rebind(`INSERT INTO deliveries (id, version_id, device, device_group,
			version_number, output_group, target, state, attempts, next_attempt_at, last_error, created_at, delivered_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'pending', 0, ?, '', ?, 0)`),
			store.NewSortableID(now), v.ID, device, groupOf(dev.Spec.Group), v.Number, og.Meta.Name, t.Name,
			now.Unix(), now.Unix())
		if err != nil {
			return fmt.Errorf("queue delivery to %s: %w", t.Name, err)
		}
		kind := "git"
		if t.Git != nil {
			repo, file := Location(*t.Git, device, dev.Spec.Group)
			kind = fmt.Sprintf("git repository %s, file %s", repo, file)
		}
		s.logf(ctx, v.RunID, runlog.Info, "output %s/%s: queued version %d for delivery (%s)", og.Meta.Name, t.Name, v.Number, kind)
	}
	if len(og.Spec.Targets) > 0 {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

func groupOf(g string) string {
	if g == "" {
		return "default"
	}
	return g
}

// Run delivers queued versions until ctx ends.
func (s *Service) Run(ctx context.Context) error {
	for {
		if _, err := s.ProcessDue(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("delivering versions failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake:
		case <-time.After(5 * time.Second):
		}
	}
}

const deliveryCols = `id, version_id, device, device_group, version_number, output_group, target, state, attempts,
	next_attempt_at, last_error, created_at, delivered_at`

func scanDelivery(sc interface{ Scan(...any) error }) (*Delivery, error) {
	var d Delivery
	var next, created, delivered int64
	if err := sc.Scan(&d.ID, &d.VersionID, &d.Device, &d.DeviceGroup, &d.VersionNumber, &d.OutputGroup, &d.Target,
		&d.State, &d.Attempts, &next, &d.LastError, &created, &delivered); err != nil {
		return nil, err
	}
	d.NextAttemptAt, d.CreatedAt = time.Unix(next, 0).UTC(), time.Unix(created, 0).UTC()
	if delivered > 0 {
		d.DeliveredAt = time.Unix(delivered, 0).UTC()
	}
	return &d, nil
}

// DeliveryFilter narrows ListDeliveries.
type DeliveryFilter struct {
	Device    string
	VersionID string
	State     string
	Limit     int
}

// ListDeliveries returns deliveries, newest first.
func (s *Service) ListDeliveries(ctx context.Context, f DeliveryFilter) ([]Delivery, error) {
	var where []string
	var args []any
	for col, val := range map[string]string{"device": f.Device, "version_id": f.VersionID, "state": f.State} {
		if val != "" {
			where = append(where, col+" = ?")
			args = append(args, val)
		}
	}
	q := "SELECT " + deliveryCols + " FROM deliveries"
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	q += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Delivery{}
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

// pendingRepo collects the deliveries committed to one repository in a
// pass, so the repository is pushed once.
type pendingRepo struct {
	repo   *git.Repository
	target inventory.GitTarget
	group  string
	ids    []*Delivery
}

// ProcessDue delivers every due delivery once and returns how many it
// handled.
func (s *Service) ProcessDue(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		"SELECT "+deliveryCols+" FROM deliveries WHERE state = 'pending' AND next_attempt_at <= ? ORDER BY id LIMIT 500"),
		s.now().Unix())
	if err != nil {
		return 0, err
	}
	var due []*Delivery
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			_ = rows.Close()
			return 0, err
		}
		due = append(due, d)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}

	repos := map[string]*pendingRepo{}
	var order []string
	for _, d := range due {
		key, pr, err := s.commit(ctx, d, repos)
		switch {
		case errors.Is(err, errSuperseded):
			s.mark(ctx, d, StateSuperseded, "")
		case errors.Is(err, errGone):
			s.mark(ctx, d, StateFailed, err.Error())
		case err != nil:
			s.retry(ctx, d, err)
		case pr.target.Remote == "":
			s.mark(ctx, d, StateDelivered, "")
		default:
			if _, seen := repos[key]; !seen {
				order = append(order, key)
			}
			repos[key] = pr
			pr.ids = append(pr.ids, d)
		}
	}
	for _, key := range order {
		pr := repos[key]
		url := RemoteURL(pr.target, pr.group)
		start := time.Now()
		err := s.pushRepo(ctx, pr)
		for _, d := range pr.ids {
			if err != nil {
				s.retry(ctx, d, err)
			} else {
				s.logf(ctx, d.runID, runlog.Info, "%s: pushed repository %s to %s branch %s in %s",
					label(d), key, redactURL(url), pr.target.RemoteBranch, time.Since(start).Round(time.Millisecond))
				s.mark(ctx, d, StateDelivered, "")
			}
		}
	}
	return len(due), nil
}

var (
	errSuperseded = errors.New("superseded by a newer version")
	errGone       = errors.New("gone")
)

type goneError struct{ msg string }

func (e goneError) Error() string        { return e.msg }
func (e goneError) Is(target error) bool { return target == errGone }

// commit writes d's version to its repository and returns the repository.
func (s *Service) commit(ctx context.Context, d *Delivery, repos map[string]*pendingRepo) (string, *pendingRepo, error) {
	var newer int
	err := s.db.QueryRowContext(ctx, s.db.Rebind(`SELECT COUNT(*) FROM deliveries WHERE device = ? AND output_group = ?
		AND target = ? AND state = 'delivered' AND version_number > ?`),
		d.Device, d.OutputGroup, d.Target, d.VersionNumber).Scan(&newer)
	if err != nil {
		return "", nil, err
	}
	if newer > 0 {
		return "", nil, errSuperseded
	}
	og, err := s.inv.GetOutputGroup(ctx, d.OutputGroup)
	if errors.Is(err, inventory.ErrNotFound) {
		return "", nil, goneError{fmt.Sprintf("output group %s was deleted", d.OutputGroup)}
	}
	if err != nil {
		return "", nil, err
	}
	var target *inventory.GitTarget
	for _, t := range og.Spec.Targets {
		if t.Name == d.Target && t.Git != nil {
			target = t.Git
		}
	}
	if target == nil {
		return "", nil, goneError{fmt.Sprintf("target %s was removed from output group %s", d.Target, d.OutputGroup)}
	}
	v, err := s.versions.Get(ctx, d.Device, d.VersionNumber)
	if err != nil {
		return "", nil, err
	}
	content, err := s.versions.Content(ctx, v)
	if err != nil {
		return "", nil, err
	}
	repoRel, file := Location(*target, d.Device, d.DeviceGroup)
	key := repoRel
	pr, ok := repos[key]
	if !ok {
		repo, err := openRepo(filepath.Join(s.RepoDir(), filepath.FromSlash(repoRel)))
		if err != nil {
			return "", nil, fmt.Errorf("open repository %s: %w", repoRel, err)
		}
		pr = &pendingRepo{repo: repo, target: *target, group: d.DeviceGroup}
	}
	msg := fmt.Sprintf("%s: version %d (+%d -%d)\n\nNetrove-Device: %s\nNetrove-Version: %d\nNetrove-Run: %s\n",
		d.Device, v.Number, v.LinesAdded, v.LinesRemoved, d.Device, v.Number, v.RunID)
	sig := object.Signature{Name: target.AuthorName, Email: target.AuthorEmail, When: v.CreatedAt}
	h, changed, err := commitFile(pr.repo, file, []byte(content), msg, sig)
	if err != nil {
		return "", nil, fmt.Errorf("commit %s to %s: %w", file, repoRel, err)
	}
	if changed {
		s.logf(ctx, v.RunID, runlog.Info, "%s: committed version %d as %s in repository %s, file %s",
			label(d), v.Number, h.String()[:10], repoRel, file)
	} else {
		s.logf(ctx, v.RunID, runlog.Info, "%s: repository %s already has this content in %s; nothing to commit", label(d), repoRel, file)
	}
	d.runID = v.RunID
	return key, pr, nil
}

// Location returns a target's repository path (relative to the git
// directory) and the file path inside it, following Oxidized's layouts:
//
//	flat:                <repository>.git            <device>
//	single-repo-groups:  <repository>.git            <group>/<device>
//	repo-per-group:      <repository>/<group>.git    <device>
func Location(t inventory.GitTarget, device, group string) (repo, file string) {
	group = groupOf(group)
	switch t.Layout {
	case inventory.LayoutSingleRepoGroups:
		return t.Repository + ".git", group + "/" + device
	case inventory.LayoutRepoPerGroup:
		return t.Repository + "/" + group + ".git", device
	default:
		return t.Repository + ".git", device
	}
}

// RemoteURL returns the remote for a group; "{group}" in the URL is
// replaced, which repo-per-group targets use to push each group's
// repository to its own remote.
func RemoteURL(t inventory.GitTarget, group string) string {
	return strings.ReplaceAll(t.Remote, "{group}", groupOf(group))
}

func (s *Service) pushRepo(ctx context.Context, pr *pendingRepo) error {
	auth, err := s.remoteAuth(ctx, pr.target)
	if err != nil {
		return err
	}
	return push(pr.repo, RemoteURL(pr.target, pr.group), pr.target.RemoteBranch, auth, s.PushTimeout)
}

func (s *Service) remoteAuth(ctx context.Context, t inventory.GitTarget) (transport.AuthMethod, error) {
	if t.RemoteCredential == "" {
		return nil, nil
	}
	spec, sec, err := s.inv.CredentialSecrets(ctx, t.RemoteCredential)
	if err != nil {
		return nil, fmt.Errorf("remote credential %s: %w", t.RemoteCredential, err)
	}
	if sec.PrivateKey != nil && *sec.PrivateKey != "" {
		user := spec.Username
		if user == "" {
			user = "git"
		}
		pass := ""
		if sec.PrivateKeyPassphrase != nil {
			pass = *sec.PrivateKeyPassphrase
		}
		keys, err := gitssh.NewPublicKeys(user, []byte(*sec.PrivateKey), pass)
		if err != nil {
			return nil, fmt.Errorf("remote credential %s: %w", t.RemoteCredential, err)
		}
		keys.HostKeyCallback = trustOnFirstUse(filepath.Join(s.dir, "known_hosts"))
		return keys, nil
	}
	pw := ""
	if sec.Password != nil {
		pw = *sec.Password
	}
	return &githttp.BasicAuth{Username: spec.Username, Password: pw}, nil
}

func (s *Service) mark(ctx context.Context, d *Delivery, state, msg string) {
	switch state {
	case StateDelivered:
		s.logf(ctx, s.runOf(ctx, d), runlog.Info, "%s: delivered", label(d))
	case StateSuperseded:
		s.logf(ctx, s.runOf(ctx, d), runlog.Info, "%s: skipped because a newer version of %s was already delivered", label(d), d.Device)
	case StateFailed:
		s.logf(ctx, s.runOf(ctx, d), runlog.Error, "%s: delivery failed for good: %s", label(d), msg)
	}
	delivered := int64(0)
	if state == StateDelivered {
		delivered = s.now().Unix()
	}
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		"UPDATE deliveries SET state = ?, last_error = ?, delivered_at = ?, attempts = attempts + 1 WHERE id = ?"),
		state, msg, delivered, d.ID); err != nil {
		s.log.Error("could not record a delivery", "delivery", d.ID, "err", err)
	}
	if state == StateFailed {
		s.log.Warn("delivery failed permanently", "device", d.Device, "target", d.Target, "err", msg)
	}
}

func (s *Service) retry(ctx context.Context, d *Delivery, cause error) {
	attempts := d.Attempts + 1
	if attempts >= maxAttempts {
		s.mark(ctx, d, StateFailed, cause.Error())
		return
	}
	wait := 30 * time.Second
	for i := 1; i < attempts && wait < 30*time.Minute; i++ {
		wait *= 2
	}
	wait = min(wait, 30*time.Minute)
	s.logf(ctx, s.runOf(ctx, d), runlog.Warn, "%s: attempt %d failed: %v; retrying in %s", label(d), attempts, cause, wait)
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		"UPDATE deliveries SET attempts = ?, next_attempt_at = ?, last_error = ? WHERE id = ?"),
		attempts, s.now().Add(wait).Unix(), cause.Error(), d.ID); err != nil {
		s.log.Error("could not record a delivery failure", "delivery", d.ID, "err", err)
	}
	s.log.Warn("delivery failed; will retry", "device", d.Device, "target", d.Target,
		"attempt", attempts, "retry_in", wait.String(), "err", cause)
}

// redactURL removes any password from a remote URL before logging it.
func redactURL(raw string) string {
	if u, err := neturl.Parse(raw); err == nil && u.User != nil {
		return u.Redacted()
	}
	return raw
}
