package cli

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"text/tabwriter"
	"time"
)

func createJoinTokenCmd() *Command {
	var cf clientFlags
	var pool, serverURL string
	var expires time.Duration
	return &Command{
		Name:  "join-token",
		Short: "Create a one-time token for a remote collector to join a node pool",
		Usage: "[--pool NAME] [--expires 1h] [--server-url URL]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&pool, "pool", "default", "node pool the collector will serve")
			fs.DurationVar(&expires, "expires", time.Hour, "how long the token can be used, 1m to 168h")
			fs.StringVar(&serverURL, "server-url", "", "controller URL for the collector to use (default the controller's external URL, or the URL this command used)")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if len(args) > 0 {
				return usageErrorf("join-token takes no arguments")
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			var jt map[string]any
			body := map[string]any{"nodePool": pool, "expiresInSeconds": int(expires / time.Second)}
			if _, err := apiDo(ctx, r, http.MethodPost, "/join-tokens", body, &jt); err != nil {
				return err
			}
			fmt.Fprintf(env.Stdout, "Join token for node pool %s, valid until %s (shown only once):\n\n  %s\n\n",
				cell(jt["nodePool"]), shortTime(jt["expiresAt"]), cell(jt["token"]))
			server := serverURL
			if server == "" {
				server = cell(jt["serverUrl"])
				if w, ok := jt["warning"].(string); ok && w != "" {
					fmt.Fprintf(env.Stderr, "Warning: %s, or pass --server-url.\n\n", w)
				}
			}
			if server == "" || server == "-" {
				server = r.server
			}
			cmd := fmt.Sprintf("netrove collector --server %s --join-token %s", server, cell(jt["token"]))
			if pin, ok := jt["caCertSha256"]; ok {
				cmd += " --ca-cert-sha256 " + cell(pin)
			}
			fmt.Fprintf(env.Stdout, "Start the collector with:\n\n  %s\n\nor in a container:\n\n  docker run -d --name netrove-collector --restart unless-stopped -v netrove-collector:/data netrove/netrove %s\n",
				cmd, cmd[len("netrove "):])
			return nil
		},
	}
}

func getCollectorsCmd() *Command {
	var cf clientFlags
	var out outputFlag
	return &Command{
		Name:    "collectors",
		Aliases: []string{"collector"},
		Short:   "List remote collectors",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			out.register(fs)
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := out.validate(); err != nil {
				return err
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			var list map[string]any
			if _, err := apiDo(ctx, r, http.MethodGet, "/collectors", nil, &list); err != nil {
				return err
			}
			items, _ := list["items"].([]any)
			return out.print(env.Stdout, list, func(tw *tabwriter.Writer) {
				fmt.Fprintln(tw, "NAME\tNODE POOL\tSTATUS\tRUNNING\tLAST SEEN\tADDRESS\tVERSION")
				for _, it := range items {
					m := it.(map[string]any)
					status := "offline"
					if m["online"] == true {
						status = "online"
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", cell(m["name"]), cell(m["nodePool"]), status,
						cell(m["runningRuns"]), shortTime(m["lastSeenAt"]), cell(m["address"]), cell(m["version"]))
				}
			})
		},
	}
}

func deleteCollectorCmd() *Command {
	var cf clientFlags
	return &Command{
		Name:  "collector",
		Short: "Remove a remote collector and revoke its token",
		Usage: "NAME",
		Flags: cf.register,
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "a collector name"); err != nil {
				return err
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			if _, err := apiDo(ctx, r, http.MethodDelete, "/collectors/"+args[0], nil, nil); err != nil {
				return err
			}
			fmt.Fprintf(env.Stdout, "collector %q deleted; its token no longer works\n", args[0])
			return nil
		},
	}
}
