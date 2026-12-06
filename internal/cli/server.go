package cli

import (
	"context"
	"errors"
	"flag"
	"strconv"

	"github.com/netrove/netrove/internal/controller"
	"github.com/netrove/netrove/internal/logging"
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
			fill(&logFormat, "NETROVE_LOG_FORMAT", "json")
			fill(&logLevel, "NETROVE_LOG_LEVEL", "info")
			cfg.InsecureHTTP = cfg.InsecureHTTP || envBool(env, "NETROVE_INSECURE_HTTP")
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
	return &Command{
		Name:  "collector",
		Short: "Run a collector node that logs in to devices (not yet available)",
		Usage: "--join URL --token TOKEN",
		Run: func(context.Context, *Env, []string) error {
			return errors.New("the collector role is not implemented yet; the controller will include a built-in collector")
		},
	}
}
