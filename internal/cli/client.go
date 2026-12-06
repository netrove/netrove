package cli

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/term"

	"github.com/netrove/netrove/pkg/client"
)

// cliConfig is what `netrove login` saves, so later commands need no flags.
type cliConfig struct {
	Server                string `json:"server"`
	Token                 string `json:"token,omitempty"`
	InsecureSkipTLSVerify bool   `json:"insecureSkipTLSVerify,omitempty"`
}

func configPath(env *Env) string {
	if p := env.Getenv("NETROVE_CONFIG"); p != "" {
		return p
	}
	dir := env.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		dir = filepath.Join(env.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "netrove", "config.json")
}

func loadConfig(env *Env) (cliConfig, error) {
	var c cliConfig
	b, err := os.ReadFile(configPath(env))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("read %s: %w", configPath(env), err)
	}
	return c, nil
}

func saveConfig(env *Env, c cliConfig) error {
	p := configPath(env)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(p, append(b, '\n'), 0o600)
}

// clientFlags are the connection flags shared by every client command.
// Precedence: flag, then environment variable, then the saved config.
type clientFlags struct {
	server   string
	token    string
	insecure bool
}

func (f *clientFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.server, "server", "", "control plane URL, e.g. https://netrove.example.com:8443 (env NETROVE_SERVER)")
	fs.StringVar(&f.token, "token", "", "API token (env NETROVE_TOKEN; default from 'netrove login')")
	fs.BoolVar(&f.insecure, "insecure-skip-tls-verify", false, "accept any server certificate, e.g. the default self-signed one (env NETROVE_INSECURE_SKIP_TLS_VERIFY)")
}

type resolved struct {
	server, token string
	insecure      bool
}

func (f *clientFlags) resolve(env *Env) (resolved, error) {
	cfg, err := loadConfig(env)
	if err != nil {
		return resolved{}, err
	}
	r := resolved{server: f.server, token: f.token, insecure: f.insecure || envBool(env, "NETROVE_INSECURE_SKIP_TLS_VERIFY")}
	if r.server == "" {
		r.server = env.Getenv("NETROVE_SERVER")
	}
	fromConfig := r.server == "" || strings.TrimRight(r.server, "/") == strings.TrimRight(cfg.Server, "/")
	if r.server == "" {
		r.server = cfg.Server
	}
	if r.token == "" {
		r.token = env.Getenv("NETROVE_TOKEN")
	}
	if fromConfig {
		if r.token == "" {
			r.token = cfg.Token
		}
		r.insecure = r.insecure || cfg.InsecureSkipTLSVerify
	}
	r.server = strings.TrimRight(r.server, "/")
	return r, nil
}

func (f *clientFlags) configured(env *Env) bool {
	r, err := f.resolve(env)
	return err == nil && r.server != ""
}

func httpClient(insecure bool) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit user opt-in
	}
	return &http.Client{Transport: transport, Timeout: 60 * time.Second}
}

// newClient builds an API client from flags, environment and saved config.
func (f *clientFlags) newClient(env *Env) (*client.ClientWithResponses, error) {
	r, err := f.resolve(env)
	if err != nil {
		return nil, err
	}
	return newAPIClient(r)
}

func newAPIClient(r resolved) (*client.ClientWithResponses, error) {
	if r.server == "" {
		return nil, usageErrorf("no server given; run 'netrove login --server URL', pass --server or set NETROVE_SERVER")
	}
	opts := []client.ClientOption{client.WithHTTPClient(httpClient(r.insecure))}
	if r.token != "" {
		tok := r.token
		opts = append(opts, client.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+tok)
			return nil
		}))
	}
	return client.NewClientWithResponses(r.server+"/api/v1", opts...)
}

// apiError turns a non-success response into a readable error.
func apiError(status string, problem *client.Problem, body []byte) error {
	if problem == nil {
		var p client.Problem
		if json.Unmarshal(body, &p) == nil && p.Title != "" {
			problem = &p
		}
	}
	if problem == nil {
		return fmt.Errorf("server returned %s", status)
	}
	msg := problem.Title
	if problem.Detail != nil && *problem.Detail != "" {
		msg += ": " + *problem.Detail
	}
	if problem.Errors != nil {
		for _, fe := range *problem.Errors {
			msg += fmt.Sprintf("\n  %s: %s", fe.Field, fe.Message)
		}
	}
	if problem.Status == http.StatusUnauthorized {
		msg += "\nRun 'netrove login' or pass --token."
	}
	return errors.New(msg)
}

// readSecret reads a secret from stdin when fromStdin is set, otherwise
// prompts on the terminal without echo.
func readSecret(env *Env, prompt string, fromStdin bool) (string, error) {
	if fromStdin {
		line, err := bufio.NewReader(env.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	f, ok := env.Stdin.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) { //nolint:gosec // file descriptors fit in int
		return "", usageErrorf("no terminal to prompt for the %s; pipe it in with --password-stdin", strings.ToLower(prompt))
	}
	fmt.Fprintf(env.Stderr, "%s: ", prompt)
	b, err := term.ReadPassword(int(f.Fd())) //nolint:gosec // file descriptors fit in int
	fmt.Fprintln(env.Stderr)
	return string(b), err
}

// output formats.
type outputFlag struct{ format string }

func (o *outputFlag) register(fs *flag.FlagSet) {
	fs.StringVar(&o.format, "o", "table", "output format: table, json or yaml")
}

func (o *outputFlag) validate() error {
	switch o.format {
	case "table", "json", "yaml":
		return nil
	}
	return usageErrorf("unknown output format %q; use table, json or yaml", o.format)
}

// print writes v as JSON or YAML, or calls table for the table format.
func (o *outputFlag) print(w io.Writer, v any, table func(tw *tabwriter.Writer)) error {
	switch o.format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	case "yaml":
		// Round-trip through JSON so YAML uses the API's field names.
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		var generic any
		if err := json.Unmarshal(b, &generic); err != nil {
			return err
		}
		enc := yaml.NewEncoder(w)
		enc.SetIndent(2)
		return enc.Encode(generic)
	default:
		tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
		table(tw)
		return tw.Flush()
	}
}

func fmtTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}
