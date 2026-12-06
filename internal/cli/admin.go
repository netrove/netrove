package cli

import (
	"context"
	"flag"
	"fmt"

	"github.com/netrove/netrove/internal/controller"
	"github.com/netrove/netrove/internal/logging"
	"github.com/netrove/netrove/internal/store"
)

// adminCmd groups maintenance commands that act on the control plane's own
// state directly rather than through the API.
func adminCmd() *Command {
	return &Command{
		Name:  "admin",
		Short: "Maintain the control plane (database migrations)",
		Sub:   []*Command{adminMigrateCmd()},
	}
}

func adminMigrateCmd() *Command {
	var dbURL, dataDir string
	var dryRun bool
	return &Command{
		Name:  "migrate",
		Short: "Apply database schema migrations (the controller also does this at startup)",
		Usage: "[flags]",
		Flags: func(fs *flag.FlagSet) {
			fs.StringVar(&dbURL, "database-url", "", "database URL (env NETROVE_DATABASE_URL, default SQLite in the data dir)")
			fs.StringVar(&dataDir, "data-dir", "", "data directory (env NETROVE_DATA_DIR, default \"/data\")")
			fs.BoolVar(&dryRun, "dry-run", false, "only list the migrations that would be applied")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if len(args) > 0 {
				return usageErrorf("migrate takes no arguments")
			}
			if dataDir == "" {
				dataDir = envDefault(env, "NETROVE_DATA_DIR", "/data")
			}
			if dbURL == "" {
				dbURL = envDefault(env, "NETROVE_DATABASE_URL", controller.DefaultDatabaseURL(dataDir))
			}
			log, _ := logging.New(env.Stderr, "text", "warn")
			db, err := store.Open(ctx, dbURL, log)
			if err != nil {
				return err
			}
			defer db.Close()

			if dryRun {
				st, err := db.MigrationStatus(ctx)
				if err != nil {
					return err
				}
				fmt.Fprintf(env.Stdout, "Database: %s\nApplied: %d\n", db, len(st.Applied))
				if len(st.Pending) == 0 {
					fmt.Fprintln(env.Stdout, "Pending: none, the schema is up to date")
					return nil
				}
				fmt.Fprintf(env.Stdout, "Pending: %d\n", len(st.Pending))
				for _, m := range st.Pending {
					fmt.Fprintf(env.Stdout, "  %04d %s\n", m.Version, m.Name)
				}
				return nil
			}
			applied, err := db.Migrate(ctx)
			if err != nil {
				return err
			}
			if len(applied) == 0 {
				fmt.Fprintf(env.Stdout, "%s: the schema is up to date\n", db)
				return nil
			}
			for _, m := range applied {
				fmt.Fprintf(env.Stdout, "applied %04d %s\n", m.Version, m.Name)
			}
			return nil
		},
	}
}
