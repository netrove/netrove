// Package controller runs the Netrove control plane: the REST API, the
// embedded web UI, health and metrics endpoints, and (in later releases) the
// scheduler and the collector channel.
package controller

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/netrove/netrove/internal/apiserver"
	"github.com/netrove/netrove/internal/auth"
	"github.com/netrove/netrove/internal/buildinfo"
	"github.com/netrove/netrove/internal/inventory"
	"github.com/netrove/netrove/internal/metrics"
	"github.com/netrove/netrove/internal/nodes"
	"github.com/netrove/netrove/internal/output"
	"github.com/netrove/netrove/internal/scheduler"
	"github.com/netrove/netrove/internal/secrets"
	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/templates"
	"github.com/netrove/netrove/internal/tlsutil"
	"github.com/netrove/netrove/internal/versions"
	"github.com/netrove/netrove/pkg/ext"
	"github.com/netrove/netrove/web"
)

// Config holds the control plane settings.
type Config struct {
	Listen       string // address to listen on, e.g. ":8443"
	DataDir      string // persistent state directory
	TLSCert      string // optional PEM certificate path
	TLSKey       string // optional PEM key path
	InsecureHTTP bool   // serve plain HTTP, for use behind a TLS-terminating proxy
	DatabaseURL  string // sqlite:, postgres:// or mysql:// URL
	MasterKey    string // base64 master key; default data-dir/master.key

	// CollectorConcurrency is how many devices the built-in collector backs
	// up at once; 0 disables it, so only remote collectors do backups.
	CollectorConcurrency int
	// DisableTelnet refuses Telnet logins everywhere.
	DisableTelnet bool
	// ExternalURL is how other hosts reach the controller, e.g.
	// https://netrove.example.com:8443. Join commands for collectors use it.
	ExternalURL string
}

func (c *Controller) externalHosts() []string {
	if u, err := url.Parse(c.cfg.ExternalURL); err == nil && u.Hostname() != "" {
		return []string{u.Hostname()}
	}
	return nil
}

// NormalizeExternalURL checks an external URL and returns it without a
// trailing slash.
func NormalizeExternalURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Hostname() == "" ||
		u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("external URL %q: use an http or https URL such as https://netrove.example.com:8443", raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// DefaultDatabaseURL is the SQLite database inside the data directory.
func DefaultDatabaseURL(dataDir string) string {
	return "sqlite://" + filepath.Join(dataDir, "netrove.db")
}

// Controller is a configured control plane.
type Controller struct {
	cfg        Config
	log        *slog.Logger
	ext        *ext.Registry
	db         *store.DB
	auth       *auth.Service
	inventory  *inventory.Service
	versions   *versions.Store
	scheduler  *scheduler.Scheduler
	outputs    *output.Service
	nodes      *nodes.Service
	certSHA256 atomic.Value // string
	instanceID string
	setupCode  string
	ready      atomic.Bool
	started    time.Time
}

// New returns a control plane. Call Run to serve.
func New(cfg Config, log *slog.Logger, reg *ext.Registry) *Controller {
	if reg == nil {
		reg = ext.Default()
	}
	return &Controller{cfg: cfg, log: log, ext: reg, started: time.Now()}
}

// Handler returns the control plane's root HTTP handler.
func (c *Controller) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if !c.ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("starting\n"))
			return
		}
		if c.db != nil {
			if err := c.db.PingContext(r.Context()); err != nil {
				c.log.Warn("readiness check: database unreachable", "err", err)
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("database unreachable\n"))
				return
			}
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /metrics", c.serveMetrics)
	mux.Handle("/api/v1/", apiserver.New(apiserver.Deps{
		Log: c.log, Auth: c.auth, Inventory: c.inventory,
		Scheduler: c.scheduler, Versions: c.versions, Outputs: c.outputs, Nodes: c.nodes,
		CertSHA256:  func() string { v, _ := c.certSHA256.Load().(string); return v },
		ExternalURL: c.cfg.ExternalURL,
	}).Handler())
	mux.Handle("/", web.Handler())
	for _, register := range c.ext.Routes {
		register(mux)
	}

	var h http.Handler = mux
	for i := len(c.ext.HTTPMiddleware) - 1; i >= 0; i-- {
		h = c.ext.HTTPMiddleware[i](h)
	}
	return accessLog(c.log, h)
}

// metricsPerDevice reports whether the scrape may see per-device series:
// it must send an API token of an admin or of a user allowed every device.
func (c *Controller) metricsPerDevice(ctx context.Context, r *http.Request) bool {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || c.auth == nil {
		return false
	}
	p, err := c.auth.Authenticate(ctx, strings.TrimSpace(tok))
	if err != nil {
		return false
	}
	return p.User.SeesAllDevices()
}

// serveMetrics writes Prometheus text exposition. The metric set grows with
// the scheduler and collector work; for now it reports build and uptime.
func (c *Controller) serveMetrics(w http.ResponseWriter, r *http.Request) {
	bi := buildinfo.Get()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "# HELP netrove_build_info Build information of the running binary.\n")
	fmt.Fprintf(w, "# TYPE netrove_build_info gauge\n")
	fmt.Fprintf(w, "netrove_build_info{version=%q,commit=%q,goversion=%q,edition=%q,role=\"controller\"} 1\n",
		bi.Version, bi.Commit, bi.GoVersion, c.ext.Edition)
	fmt.Fprintf(w, "# HELP netrove_start_time_seconds Unix time the process started.\n")
	fmt.Fprintf(w, "# TYPE netrove_start_time_seconds gauge\n")
	fmt.Fprintf(w, "netrove_start_time_seconds %d\n", c.started.Unix())
	if c.db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := metrics.Write(ctx, c.db, w, time.Now(), c.metricsPerDevice(ctx, r)); err != nil {
		c.log.Error("rendering metrics failed", "err", err)
		fmt.Fprintf(w, "# error: %s\n", "metrics are incomplete; see the controller log")
	}
}

// Open connects to and migrates the database and builds the services.
// Run calls it when it has not been called yet.
func (c *Controller) Open(ctx context.Context) error {
	if c.db != nil {
		return nil
	}
	if c.cfg.DatabaseURL == "" {
		c.cfg.DatabaseURL = DefaultDatabaseURL(c.cfg.DataDir)
	}
	db, err := store.Open(ctx, c.cfg.DatabaseURL, c.log)
	if err != nil {
		return err
	}
	if _, err := db.Migrate(ctx); err != nil {
		_ = db.Close()
		return err
	}
	c.instanceID, err = db.SetSettingIfAbsent(ctx, "instance_id", newInstanceID())
	if err != nil {
		_ = db.Close()
		return fmt.Errorf("read instance ID: %w", err)
	}
	c.auth = auth.NewService(db)
	c.setupCode, err = c.auth.NewSetupCode(ctx)
	if err != nil {
		_ = db.Close()
		return fmt.Errorf("create setup code: %w", err)
	}
	if err := c.openInventory(ctx, db); err != nil {
		_ = db.Close()
		return err
	}
	c.versions = versions.New(db)
	c.scheduler = scheduler.New(db, c.inventory, c.versions, c.log)
	c.scheduler.DisableTelnet = c.cfg.DisableTelnet
	c.nodes = nodes.New(db)
	c.outputs = output.New(db, c.inventory, c.versions, filepath.Join(c.cfg.DataDir, "output"), c.log)
	c.scheduler.OnVersion = func(ctx context.Context, run *scheduler.Run, v *versions.Version) {
		if err := c.outputs.Enqueue(ctx, run.Device, v); err != nil {
			c.log.Error("could not queue a version for its outputs", "device", run.Device, "version", v.Number, "err", err)
		}
	}
	c.db = db
	return nil
}

func (c *Controller) openInventory(ctx context.Context, db *store.DB) error {
	key, created, err := secrets.LoadOrCreateKey(c.cfg.MasterKey, c.cfg.DataDir)
	if err != nil {
		return fmt.Errorf("load master key: %w", err)
	}
	if created {
		c.log.Warn("created a new master key; back up master.key separately from the database, because credentials cannot be decrypted without it",
			"path", filepath.Join(c.cfg.DataDir, "master.key"))
	}
	box, err := secrets.New(key)
	if err != nil {
		return err
	}
	if err := checkMasterKey(ctx, db, box); err != nil {
		return err
	}
	reg, err := templates.NewRegistry()
	if err != nil {
		return err
	}
	c.inventory = inventory.NewService(db, box, reg)
	if err := c.inventory.EnsureDefaults(ctx); err != nil {
		return fmt.Errorf("create default objects: %w", err)
	}
	return nil
}

// checkMasterKey refuses to start with a different master key than the one
// the database was used with, which would make every credential unreadable.
func checkMasterKey(ctx context.Context, db *store.DB, box *secrets.Box) error {
	stored, err := db.SetSettingIfAbsent(ctx, "master_key_id", box.KeyID())
	if err != nil {
		return err
	}
	if stored != box.KeyID() {
		return fmt.Errorf("the master key (id %s) is not the one this database was created with (id %s); restore the original master.key or NETROVE_MASTER_KEY", box.KeyID(), stored)
	}
	return nil
}

// SetupCode returns the one-time setup code, or "" once setup is done.
func (c *Controller) SetupCode() string { return c.setupCode }

// Close releases the database.
func (c *Controller) Close() error {
	if c.db == nil {
		return nil
	}
	return c.db.Close()
}

// StartBackground starts the scheduler, the output delivery loop and the
// built-in collector. The returned function stops them and waits. Run
// calls it; tests that serve Handler themselves can too.
func (c *Controller) StartBackground(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { _ = c.scheduler.Run(ctx) })
	wg.Go(func() { _ = c.outputs.Run(ctx) })
	if n := c.cfg.CollectorConcurrency; n > 0 {
		lc := c.scheduler.LocalWorker("builtin", []string{"default"}, n)
		wg.Go(func() { _ = lc.Run(ctx) })
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			wg.Wait()
		})
	}
}

// Run opens the control plane if needed, serves until ctx is cancelled and
// shuts down gracefully.
func (c *Controller) Run(ctx context.Context) error {
	if err := c.Open(ctx); err != nil {
		return err
	}
	defer func() { _ = c.Close() }()

	srv := &http.Server{
		Handler:           c.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(c.log.Handler(), slog.LevelWarn),
	}
	ln, err := net.Listen("tcp", c.cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", c.cfg.Listen, err)
	}
	scheme := "http"
	if !c.cfg.InsecureHTTP {
		tlsCfg, selfSigned, err := tlsutil.Load(c.cfg.TLSCert, c.cfg.TLSKey, filepath.Join(c.cfg.DataDir, "tls"), c.externalHosts()...)
		if err != nil {
			_ = ln.Close()
			return err
		}
		if selfSigned {
			c.log.Warn("using a self-signed TLS certificate; set --tls-cert and --tls-key for production")
		}
		srv.TLSConfig = tlsCfg
		scheme = "https"
		if len(tlsCfg.Certificates) > 0 && len(tlsCfg.Certificates[0].Certificate) > 0 {
			sum := sha256.Sum256(tlsCfg.Certificates[0].Certificate[0])
			c.certSHA256.Store(hex.EncodeToString(sum[:]))
		}
	}

	bi := buildinfo.Get()
	c.log.Info("netrove controller started",
		"version", bi.Version, "commit", bi.Commit, "edition", c.ext.Edition,
		"url", fmt.Sprintf("%s://%s", scheme, displayAddr(ln.Addr())), "data_dir", c.cfg.DataDir,
		"database", c.db.String(), "instance_id", c.instanceID)
	if c.setupCode != "" {
		c.log.Warn("first-time setup: open the URL above and enter the setup code, or run 'netrove setup'",
			"url", fmt.Sprintf("%s://%s", scheme, displayAddr(ln.Addr())), "setup_code", c.setupCode)
	}

	errc := make(chan error, 1)
	go func() {
		if srv.TLSConfig != nil {
			errc <- srv.ServeTLS(ln, "", "")
		} else {
			errc <- srv.Serve(ln)
		}
	}()
	stopBackground := c.StartBackground(ctx)
	defer stopBackground()
	c.ready.Store(true)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	c.ready.Store(false)
	c.log.Info("shutting down")
	stopBackground()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func newInstanceID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func displayAddr(a net.Addr) string {
	tcp, ok := a.(*net.TCPAddr)
	if !ok || !tcp.IP.IsUnspecified() {
		return a.String()
	}
	return net.JoinHostPort("localhost", fmt.Sprint(tcp.Port))
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func accessLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		switch r.URL.Path {
		case "/healthz", "/readyz", "/metrics":
			return // probes would drown out everything else
		}
		log.Debug("http request", "method", r.Method, "path", r.URL.Path,
			"status", rec.status, "duration_ms", time.Since(start).Milliseconds())
	})
}
