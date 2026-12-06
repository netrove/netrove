// Package remote is the collector side of the collector protocol: it
// registers with a join token and then leases work from the controller
// over outbound HTTPS only.
package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/netrove/netrove/internal/buildinfo"
	"github.com/netrove/netrove/internal/collect"
	"github.com/netrove/netrove/internal/worker"
)

// Identity is what a registered collector keeps on disk.
type Identity struct {
	Server string `json:"server"`
	Name   string `json:"name"`
	Pool   string `json:"nodePool"`
	Token  string `json:"token"`
	// CACertSHA256 pins the controller's TLS certificate when set.
	CACertSHA256 string `json:"caCertSha256,omitempty"`
	Insecure     bool   `json:"insecureSkipTLSVerify,omitempty"`
}

// IdentityFile is where a collector's identity lives in its data directory.
func IdentityFile(dataDir string) string { return filepath.Join(dataDir, "collector.json") }

// LoadIdentity reads a saved identity; os.ErrNotExist when there is none.
func LoadIdentity(dataDir string) (*Identity, error) {
	b, err := os.ReadFile(IdentityFile(dataDir)) //nolint:gosec // path is inside the configured data directory
	if err != nil {
		return nil, err
	}
	var id Identity
	if err := json.Unmarshal(b, &id); err != nil {
		return nil, fmt.Errorf("read %s: %w", IdentityFile(dataDir), err)
	}
	return &id, nil
}

// Save writes the identity with owner-only permissions.
func (id *Identity) Save(dataDir string) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(id, "", "  ")
	return os.WriteFile(IdentityFile(dataDir), b, 0o600)
}

// httpClient builds a client that pins the certificate when asked to.
func httpClient(pin string, insecure bool) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	pin = strings.ToLower(strings.ReplaceAll(pin, ":", ""))
	switch {
	case pin != "":
		tr.TLSClientConfig = &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, //nolint:gosec // replaced by the pin check below
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					return errors.New("the controller sent no certificate")
				}
				sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
				if got := hex.EncodeToString(sum[:]); got != pin {
					return fmt.Errorf("the controller's certificate (sha256 %s) does not match the pinned %s", got, pin)
				}
				return nil
			},
		}
	case insecure:
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true} //nolint:gosec // explicitly requested
	}
	return &http.Client{Transport: tr, Timeout: 60 * time.Second}
}

// Problem is an error response from the controller.
type Problem struct {
	Status int
	Title  string
	Detail string
}

func (p *Problem) Error() string {
	if p.Detail != "" {
		return fmt.Sprintf("%s (%d): %s", p.Title, p.Status, p.Detail)
	}
	return fmt.Sprintf("%s (%d)", p.Title, p.Status)
}

// ConnError is a failure to reach the controller, with a hint about what
// to check.
type ConnError struct {
	Server string
	Hint   string
	Err    error
}

func (e *ConnError) Error() string {
	return fmt.Sprintf("cannot reach the controller at %s: %s (%v)", e.Server, e.Hint, e.Err)
}

func (e *ConnError) Unwrap() error { return e.Err }

func explainConnError(server string, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	host, local := server, false
	if u, perr := url.Parse(server); perr == nil && u.Host != "" {
		host = u.Host
		ip := net.ParseIP(u.Hostname())
		local = strings.EqualFold(u.Hostname(), "localhost") || ip != nil && ip.IsLoopback()
	}
	var dnsErr *net.DNSError
	var unknownCA x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	var netErr net.Error
	var hint string
	switch {
	case errors.As(err, &dnsErr):
		hint = "this host cannot resolve " + dnsErr.Name + "; use a name it can resolve, or the controller's IP address"
	case errors.Is(err, syscall.ECONNREFUSED):
		hint = "nothing accepts connections at " + host + "; check that the controller is running, that its port is published " +
			"(docker run -p 8443:8443) and that no firewall rejects it"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		hint = "no route to " + host + " from this host; check routing and firewalls"
	case errors.As(err, &netErr) && netErr.Timeout():
		hint = "no answer from " + host + "; check firewalls and routing between this host and the controller"
	case errors.As(err, &unknownCA), errors.As(err, &hostnameErr):
		hint = "the controller's certificate is not trusted here; pass --ca-cert-sha256 as printed with the join token"
	case strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
		hint = "the controller serves plain HTTP; use an http:// URL or put it behind HTTPS"
	default:
		return err
	}
	if local {
		hint += ". The URL points at this host itself; a collector on another host or in a container needs the " +
			"controller's address as other hosts see it (set NETROVE_EXTERNAL_URL on the controller so join commands print it)"
	}
	return &ConnError{Server: server, Hint: hint, Err: err}
}

func do(ctx context.Context, c *http.Client, server, token, path string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(server, "/")+"/api/v1"+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Netrove-Collector-Version", buildinfo.Get().Version)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.Do(req)
	if err != nil {
		return explainConnError(server, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var p struct{ Title, Detail string }
		_ = json.Unmarshal(raw, &p)
		if p.Title == "" {
			p.Title = resp.Status
		}
		return &Problem{Status: resp.StatusCode, Title: p.Title, Detail: p.Detail}
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// Register exchanges a join token for a collector identity.
func Register(ctx context.Context, server, joinToken, name, pin string, insecure bool) (*Identity, error) {
	u, err := url.Parse(server)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("--server must be the controller's URL, e.g. https://netrove.example.com:8443")
	}
	var resp struct {
		Name     string `json:"name"`
		NodePool string `json:"nodePool"`
		Token    string `json:"token"`
	}
	body := map[string]string{"joinToken": joinToken, "name": name, "version": buildinfo.Get().Version}
	if err := do(ctx, httpClient(pin, insecure), server, "", "/collector/register", body, &resp); err != nil {
		return nil, fmt.Errorf("register with %s: %w", server, err)
	}
	return &Identity{Server: server, Name: resp.Name, Pool: resp.NodePool, Token: resp.Token, CACertSHA256: pin, Insecure: insecure}, nil
}

// Source leases work from the controller. It implements worker.Source.
type Source struct {
	id     *Identity
	client *http.Client
	// Wait is how long a claim may wait for work on the controller.
	Wait time.Duration
}

var _ worker.Source = (*Source)(nil)

// NewSource returns a source for a registered collector.
func NewSource(id *Identity) *Source {
	c := httpClient(id.CACertSHA256, id.Insecure)
	return &Source{id: id, client: c, Wait: 20 * time.Second}
}

func (s *Source) post(ctx context.Context, path string, body, out any) error {
	err := do(ctx, s.client, s.id.Server, s.id.Token, path, body, out)
	var p *Problem
	if errors.As(err, &p) && p.Status == http.StatusConflict && p.Title == "Lease lost" {
		return worker.ErrLeaseLost
	}
	return err
}

// Claim implements worker.Source.
func (s *Source) Claim(ctx context.Context, maxN int) ([]worker.Lease, error) {
	var resp struct {
		Leases []worker.Lease `json:"leases"`
	}
	err := s.post(ctx, "/collector/claim", map[string]any{"max": maxN, "waitSeconds": int(s.Wait / time.Second)}, &resp)
	return resp.Leases, err
}

func (s *Source) runPath(id, action string) string {
	return "/collector/runs/" + url.PathEscape(id) + "/" + action
}

// Renew implements worker.Source.
func (s *Source) Renew(ctx context.Context, runID string, epoch int64) error {
	return s.post(ctx, s.runPath(runID, "renew"), map[string]any{"epoch": epoch}, nil)
}

// Report implements worker.Source.
func (s *Source) Report(ctx context.Context, runID string, epoch int64, p collect.Progress) error {
	return s.post(ctx, s.runPath(runID, "progress"), map[string]any{"epoch": epoch, "progress": p}, nil)
}

// Complete implements worker.Source. Results are retried for a while,
// because losing one means redoing the backup.
func (s *Source) Complete(ctx context.Context, runID string, epoch int64, res *collect.Result) error {
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		err = s.post(ctx, s.runPath(runID, "complete"), map[string]any{"epoch": epoch, "result": res}, nil)
		var p *Problem
		if err == nil || errors.Is(err, worker.ErrLeaseLost) || (errors.As(err, &p) && p.Status < 500) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(attempt+1) * 2 * time.Second):
		}
	}
	return err
}

// Release implements worker.Source.
func (s *Source) Release(ctx context.Context, runID string, epoch int64) error {
	return s.post(ctx, s.runPath(runID, "release"), map[string]any{"epoch": epoch}, nil)
}
