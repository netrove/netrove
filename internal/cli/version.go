package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"

	"github.com/netrove/netrove/internal/buildinfo"
	"github.com/netrove/netrove/pkg/client"
)

func versionCmd() *Command {
	var (
		cf     clientFlags
		output string
	)
	return &Command{
		Name:  "version",
		Short: "Print the client version, and the server version when a server is set",
		Usage: "[flags]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&output, "o", "text", "output format: text or json")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if len(args) > 0 {
				return usageErrorf("version takes no arguments")
			}
			if output != "text" && output != "json" {
				return usageErrorf("unknown output format %q; use text or json", output)
			}
			type result struct {
				Client buildinfo.Info      `json:"client"`
				Server *client.VersionInfo `json:"server,omitempty"`
			}
			res := result{Client: buildinfo.Get()}
			if cf.configured(env) {
				c, err := cf.newClient(env)
				if err != nil {
					return err
				}
				resp, err := c.GetVersionWithResponse(ctx)
				if err != nil {
					return fmt.Errorf("contact server: %w", err)
				}
				if resp.JSON200 == nil {
					return fmt.Errorf("server returned %s", resp.Status())
				}
				res.Server = resp.JSON200
			}
			if output == "json" {
				enc := json.NewEncoder(env.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(res)
			}
			fmt.Fprintf(env.Stdout, "Client: %s (commit %s, %s, %s edition)\n",
				res.Client.Version, res.Client.Commit, res.Client.GoVersion, env.Ext.Edition)
			if res.Server != nil {
				fmt.Fprintf(env.Stdout, "Server: %s (commit %s, %s)\n", res.Server.Version, res.Server.Commit, res.Server.GoVersion)
			}
			return nil
		},
	}
}
