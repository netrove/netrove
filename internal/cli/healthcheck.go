package cli

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"net"
	"net/http"
	"time"
)

// healthcheckCmd probes the local controller. Container images have no curl,
// so Docker's HEALTHCHECK calls the binary itself.
func healthcheckCmd() *Command {
	var url string
	return &Command{
		Name:  "healthcheck",
		Short: "Probe the local controller's /healthz endpoint (for container health checks)",
		Usage: "[flags]",
		Flags: func(fs *flag.FlagSet) {
			fs.StringVar(&url, "url", "", "URL to probe (default derived from NETROVE_LISTEN and NETROVE_INSECURE_HTTP)")
		},
		Run: func(ctx context.Context, env *Env, _ []string) error {
			if url == "" {
				_, port, err := net.SplitHostPort(envDefault(env, "NETROVE_LISTEN", ":8443"))
				if err != nil {
					return usageErrorf("cannot parse NETROVE_LISTEN: %s", err)
				}
				scheme := "https"
				if envBool(env, "NETROVE_INSECURE_HTTP") {
					scheme = "http"
				}
				url = fmt.Sprintf("%s://127.0.0.1:%s/healthz", scheme, port)
			}
			hc := &http.Client{
				Timeout: 5 * time.Second,
				// The probe only checks liveness of the local process.
				Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, //nolint:gosec // loopback liveness probe
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return err
			}
			resp, err := hc.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("%s returned %s", url, resp.Status)
			}
			fmt.Fprintln(env.Stdout, "ok")
			return nil
		},
	}
}
