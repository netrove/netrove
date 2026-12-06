package controller

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netrove/netrove/pkg/ext"
)

func newTestServer(t *testing.T, reg *ext.Registry) *httptest.Server {
	t.Helper()
	c := New(Config{DataDir: t.TempDir()}, slog.New(slog.NewTextHandler(io.Discard, nil)), reg)
	if err := c.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	c.ready.Store(true)
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestEndpoints(t *testing.T) {
	srv := newTestServer(t, nil)
	tests := []struct {
		path        string
		status      int
		contentType string
		contains    string
	}{
		{"/healthz", 200, "text/plain", "ok"},
		{"/readyz", 200, "text/plain", "ok"},
		{"/metrics", 200, "text/plain", `netrove_build_info{`},
		{"/api/v1/version", 200, "application/json", `"goVersion"`},
		{"/api/v1/setup", 200, "application/json", `"required":true`},
		{"/api/v1/whoami", 401, "application/problem+json", `"status":401`},
		{"/api/v1/openapi.yaml", 200, "application/yaml", "openapi: 3"},
		{"/api/v1/nope", 404, "application/problem+json", `"status":404`},
		{"/", 200, "text/html", "Netrove"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			resp, body := get(t, srv.URL+tt.path)
			if resp.StatusCode != tt.status {
				t.Fatalf("status = %d, want %d; body: %s", resp.StatusCode, tt.status, body)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, tt.contentType) {
				t.Errorf("Content-Type = %q, want prefix %q", ct, tt.contentType)
			}
			if !strings.Contains(body, tt.contains) {
				t.Errorf("body does not contain %q: %s", tt.contains, body)
			}
		})
	}
}

func TestVersionMatchesContract(t *testing.T) {
	srv := newTestServer(t, nil)
	_, body := get(t, srv.URL+"/api/v1/version")
	var v map[string]string
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"version", "commit", "buildDate", "goVersion"} {
		if v[k] == "" {
			t.Errorf("missing %q in %s", k, body)
		}
	}
}

func TestReadyzBeforeStart(t *testing.T) {
	c := New(Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	rec := httptest.NewRecorder()
	c.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestExtensionsAreApplied(t *testing.T) {
	reg := ext.Default()
	reg.Routes = append(reg.Routes, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /ext/hello", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("hi")) })
	})
	reg.HTTPMiddleware = append(reg.HTTPMiddleware, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Ext", "1")
			next.ServeHTTP(w, r)
		})
	})
	srv := newTestServer(t, reg)
	resp, body := get(t, srv.URL+"/ext/hello")
	if body != "hi" || resp.Header.Get("X-Ext") != "1" {
		t.Fatalf("extension not applied: body=%q header=%q", body, resp.Header.Get("X-Ext"))
	}
}

func TestRunMigratesServesAndShutsDown(t *testing.T) {
	dir := t.TempDir()
	c := New(Config{Listen: "127.0.0.1:0", InsecureHTTP: true, DataDir: dir}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for !c.ready.Load() {
		select {
		case err := <-done:
			t.Fatalf("Run exited early: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("controller did not become ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if id, err := c.db.GetSetting(ctx, "instance_id"); err != nil || len(id) != 32 {
		t.Fatalf("instance_id = %q, %v", id, err)
	}
	if len(c.setupCode) != 14 {
		t.Fatalf("setup code = %q, want XXXX-XXXX-XXXX", c.setupCode)
	}
	rec := httptest.NewRecorder()
	c.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("readyz = %d", rec.Code)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "netrove.db")); err != nil {
		t.Fatalf("default SQLite database not created: %v", err)
	}
}

func TestNormalizeExternalURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                                  "",
		"https://netrove.example.com:8443/": "https://netrove.example.com:8443",
		"http://10.0.0.5:8080":              "http://10.0.0.5:8080",
		"https://example.com/netrove":       "https://example.com/netrove",
	} {
		if got, err := NormalizeExternalURL(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"netrove.example.com:8443", "ftp://x", "https://", "https://u:p@x", "https://x/?a=1"} {
		if _, err := NormalizeExternalURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
