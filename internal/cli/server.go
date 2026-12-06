package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/netrove/netrove/internal/controller"
	"github.com/netrove/netrove/internal/logging"
	"github.com/netrove/netrove/internal/remote"
	"github.com/netrove/netrove/internal/worker"
)

func controllerCmd() *Command {
	var (
		cfg                 controller.Config
		logFormat, logLevel string
		collectorConc       string
	)
	return &Command{
		Name:  "controller",
		Short: "Run the control plane (API, UI, scheduler)",
		Usage: "[flags]",
		Flags: func(fs *flag.FlagSet) {
			// Defaults are filled in by Run from the environment, so that every
			// flag can also be set as NETROVE_<FLAG> in a container.
			fs.StringVar(&cfg.Listen, "listen", "", "address to listen on (env NETROVE_LISTEN, default \":8443\")")
			fs.StringVar(&cfg.DataDir, "data-dir", "", "directory for persistent state (env NETROVE_DATA_DIR, default \"/data\")")
			fs.StringVar(&cfg.TLSCert, "tls-cert", "", "PEM certificate; a self-signed one is created when unset (env NETROVE_TLS_CERT)")
			fs.StringVar(&cfg.TLSKey, "tls-key", "", "PEM private key (env NETROVE_TLS_KEY)")
			fs.StringVar(&cfg.DatabaseURL, "database-url", "", "sqlite:///path, postgres://... or mysql://... (env NETROVE_DATABASE_URL, default SQLite in the data dir)")
			fs.BoolVar(&cfg.InsecureHTTP, "insecure-http", false, "serve plain HTTP, only behind a TLS-terminating proxy (env NETROVE_INSECURE_HTTP)")
			fs.StringVar(&cfg.ExternalURL, "external-url", "", "URL other hosts use to reach this controller, e.g. https://netrove.example.com:8443; join commands for remote collectors use it (env NETROVE_EXTERNAL_URL)")
			fs.BoolVar(&cfg.DisableTelnet, "disable-telnet", false, "refuse Telnet logins, even where an access profile allows them (env NETROVE_DISABLE_TELNET)")
			fs.StringVar(&collectorConc, "collector-concurrency", "", "devices the built-in collector backs up at once; 0 disables it (env NETROVE_COLLECTOR_CONCURRENCY, default 32)")
			fs.StringVar(&logFormat, "log-format", "", "json or text (env NETROVE_LOG_FORMAT, default json)")
			fs.StringVar(&logLevel, "log-level", "", "debug, info, warn or error (env NETROVE_LOG_LEVEL, default info)")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if len(args) > 0 {
				return usageErrorf("controller takes no arguments, got %q", args)
			}
			fill := func(p *string, key, def string) {
				if *p == "" {
					*p = envDefault(env, key, def)
				}
			}
			fill(&cfg.Listen, "NETROVE_LISTEN", ":8443")
			fill(&cfg.DataDir, "NETROVE_DATA_DIR", "/data")
			fill(&cfg.DatabaseURL, "NETROVE_DATABASE_URL", controller.DefaultDatabaseURL(cfg.DataDir))
			cfg.MasterKey = env.Getenv("NETROVE_MASTER_KEY")
			fill(&cfg.TLSCert, "NETROVE_TLS_CERT", "")
			fill(&cfg.TLSKey, "NETROVE_TLS_KEY", "")
			fill(&cfg.ExternalURL, "NETROVE_EXTERNAL_URL", "")
			ext, err := controller.NormalizeExternalURL(cfg.ExternalURL)
			if err != nil {
				return usageErrorf("%v", err)
			}
			cfg.ExternalURL = ext
			fill(&logFormat, "NETROVE_LOG_FORMAT", "json")
			fill(&logLevel, "NETROVE_LOG_LEVEL", "info")
			cfg.InsecureHTTP = cfg.InsecureHTTP || envBool(env, "NETROVE_INSECURE_HTTP")
			cfg.DisableTelnet = cfg.DisableTelnet || envBool(env, "NETROVE_DISABLE_TELNET")
			fill(&collectorConc, "NETROVE_COLLECTOR_CONCURRENCY", "32")
			n, err := strconv.Atoi(collectorConc)
			if err != nil || n < 0 || n > 4096 {
				return usageErrorf("--collector-concurrency must be a number from 0 to 4096, got %q", collectorConc)
			}
			cfg.CollectorConcurrency = n

			log, err := logging.New(env.Stderr, logFormat, logLevel)
			if err != nil {
				return usageErrorf("%s", err)
			}
			return controller.New(cfg, log, env.Ext).Run(ctx)
		},
	}
}

func collectorCmd() *Command {
	var (
		server, joinToken, name, pin, dataDir, conc string
		insecure                                    bool
		logFormat, logLevel                         string
	)
	return &Command{
		Name:  "collector",
		Short: "Run a remote collector that backs up devices for one node pool",
		Usage: "--server URL --join-token TOKEN [--name NAME] [--ca-cert-sha256 HASH]",
		Flags: func(fs *flag.FlagSet) {
			fs.StringVar(&server, "server", "", "controller URL, e.g. https://netrove.example.com:8443 (env NETROVE_SERVER)")
			fs.StringVar(&joinToken, "join-token", "", "one-time token from 'netrove create join-token'; only needed the first time (env NETROVE_JOIN_TOKEN)")
			fs.StringVar(&name, "name", "", "collector name (env NETROVE_COLLECTOR_NAME, default the host name)")
			fs.StringVar(&pin, "ca-cert-sha256", "", "pin the controller's TLS certificate, as printed by 'netrove create join-token' (env NETROVE_CA_CERT_SHA256)")
			fs.BoolVar(&insecure, "insecure-skip-tls-verify", false, "do not verify the controller's certificate; for labs only")
			fs.StringVar(&dataDir, "data-dir", "", "where the collector keeps its identity (env NETROVE_DATA_DIR, default \"/data\")")
			fs.StringVar(&conc, "concurrency", "", "devices backed up at once (env NETROVE_COLLECTOR_CONCURRENCY, default 32)")
			fs.StringVar(&logFormat, "log-format", "", "json or text (env NETROVE_LOG_FORMAT, default json)")
			fs.StringVar(&logLevel, "log-level", "", "debug, info, warn or error (env NETROVE_LOG_LEVEL, default info)")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if len(args) > 0 {
				return usageErrorf("collector takes no arguments, got %q", args)
			}
			fill := func(p *string, key, def string) {
				if *p == "" {
					*p = envDefault(env, key, def)
				}
			}
			fill(&server, "NETROVE_SERVER", "")
			fill(&joinToken, "NETROVE_JOIN_TOKEN", "")
			fill(&name, "NETROVE_COLLECTOR_NAME", "")
			fill(&pin, "NETROVE_CA_CERT_SHA256", "")
			fill(&dataDir, "NETROVE_DATA_DIR", "/data")
			fill(&conc, "NETROVE_COLLECTOR_CONCURRENCY", "32")
			fill(&logFormat, "NETROVE_LOG_FORMAT", "json")
			fill(&logLevel, "NETROVE_LOG_LEVEL", "info")
			insecure = insecure || envBool(env, "NETROVE_INSECURE_SKIP_TLS_VERIFY")
			n, err := strconv.Atoi(conc)
			if err != nil || n < 1 || n > 4096 {
				return usageErrorf("--concurrency must be a number from 1 to 4096, got %q", conc)
			}
			log, err := logging.New(env.Stderr, logFormat, logLevel)
			if err != nil {
				return usageErrorf("%s", err)
			}

			id, err := remote.LoadIdentity(dataDir)
			switch {
			case err == nil:
				if server != "" && strings.TrimRight(server, "/") != strings.TrimRight(id.Server, "/") {
					return fmt.Errorf("this collector is registered with %s; to join %s, delete %s first", id.Server, server, remote.IdentityFile(dataDir))
				}
			case errors.Is(err, os.ErrNotExist):
				if server == "" || joinToken == "" {
					return usageErrorf("this collector has not joined a controller yet; give --server and --join-token")
				}
				if name == "" {
					name = defaultCollectorName()
				}
				id, err = remote.Register(ctx, server, joinToken, name, pin, insecure)
				if err != nil {
					return err
				}
				if err := id.Save(dataDir); err != nil {
					return fmt.Errorf("save the collector identity: %w", err)
				}
				log.Info("registered with the controller", "server", id.Server, "collector", id.Name, "node_pool", id.Pool)
			default:
				return err
			}

			log.Info("collector started", "server", id.Server, "collector", id.Name, "node_pool", id.Pool, "concurrency", n)
			w := &worker.Worker{Source: remote.NewSource(id), Concurrency: n, Log: log, PollInterval: time.Second, RenewEvery: 20 * time.Second}
			return w.Run(ctx)
		},
	}
}

// defaultCollectorName turns the host name into a valid collector name.
func defaultCollectorName() string {
	h, _ := os.Hostname()
	h = strings.ToLower(h)
	var b strings.Builder
	for _, r := range h {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	name := strings.Trim(b.String(), ".-_")
	if len(name) > 63 {
		name = strings.Trim(name[:63], ".-_")
	}
	if name == "" {
		name = "collector"
	}
	return name
}
