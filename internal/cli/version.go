package cli

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"time"

	"github.com/netrove/netrove/internal/buildinfo"
	"github.com/netrove/netrove/pkg/client"
)

// clientFlags are the connection flags shared by every client command.
type clientFlags struct {
	server   string
	insecure bool
}

func (f *clientFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.server, "server", "", "control plane URL, e.g. https://netrove.example.com:8443 (env NETROVE_SERVER)")
	fs.BoolVar(&f.insecure, "insecure-skip-tls-verify", false, "accept any server certificate, e.g. the default self-signed one (env NETROVE_INSECURE_SKIP_TLS_VERIFY)")
}

// newClient builds an API client from flags and environment.
func (f *clientFlags) newClient(env *Env) (*client.ClientWithResponses, error) {
	server := f.server
	if server == "" {
		server = env.Getenv("NETROVE_SERVER")
	}
	if server == "" {
		return nil, usageErrorf("no server given; pass --server or set NETROVE_SERVER")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if f.insecure || envBool(env, "NETROVE_INSECURE_SKIP_TLS_VERIFY") {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit user opt-in
	}
	hc := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	return client.NewClientWithResponses(server+"/api/v1", client.WithHTTPClient(hc))
}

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
			if cf.server != "" || env.Getenv("NETROVE_SERVER") != "" {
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
