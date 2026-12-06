package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/netrove/netrove/internal/controller"
	"github.com/netrove/netrove/pkg/ext"
)

func run(t *testing.T, environ map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	env := &Env{Stdout: &out, Stderr: &errb, Getenv: func(k string) string { return environ[k] }, Ext: ext.Default()}
	code := Main(context.Background(), env, args)
	return code, out.String(), errb.String()
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{{}, {"--help"}, {"help"}} {
		code, out, _ := run(t, nil, args...)
		if code != 0 || !strings.Contains(out, "controller") || !strings.Contains(out, "version") {
			t.Errorf("args %q: code %d, out %q", args, code, out)
		}
	}
	code, out, _ := run(t, nil, "help", "controller")
	if code != 0 || !strings.Contains(out, "-listen") {
		t.Errorf("help controller: code %d, out %q", code, out)
	}
}

func TestUnknownCommand(t *testing.T) {
	code, _, errOut := run(t, nil, "frobnicate")
	if code != 2 || !strings.Contains(errOut, `unknown command "frobnicate"`) {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestBadFlag(t *testing.T) {
	code, _, errOut := run(t, nil, "version", "--nope")
	if code != 2 || !strings.Contains(errOut, "nope") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestVersionClientOnly(t *testing.T) {
	code, out, _ := run(t, nil, "version")
	if code != 0 || !strings.HasPrefix(out, "Client: ") || strings.Contains(out, "Server:") {
		t.Fatalf("code %d, out %q", code, out)
	}
}

func TestVersionAgainstServer(t *testing.T) {
	c := controller.New(controller.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	code, out, errOut := run(t, map[string]string{"NETROVE_SERVER": srv.URL}, "version", "-o", "json")
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	var res struct {
		Client map[string]string `json:"client"`
		Server map[string]string `json:"server"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if res.Server["version"] == "" || res.Client["version"] != res.Server["version"] {
		t.Fatalf("unexpected versions: %s", out)
	}
}

func TestControllerRejectsBadLogLevel(t *testing.T) {
	code, _, errOut := run(t, nil, "controller", "--log-level", "loud", "--insecure-http", "--listen", "127.0.0.1:0")
	if code != 2 || !strings.Contains(errOut, "invalid log level") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestAdminMigrate(t *testing.T) {
	envs := map[string]string{"NETROVE_DATA_DIR": t.TempDir()}
	code, out, errOut := run(t, envs, "admin", "migrate", "--dry-run")
	if code != 0 || !strings.Contains(out, "Applied: 0") || !strings.Contains(out, "0001 settings") {
		t.Fatalf("dry run: code %d, out %q, err %q", code, out, errOut)
	}
	code, out, errOut = run(t, envs, "admin", "migrate")
	if code != 0 || !strings.Contains(out, "applied 0001 settings") {
		t.Fatalf("migrate: code %d, out %q, err %q", code, out, errOut)
	}
	code, out, _ = run(t, envs, "admin", "migrate")
	if code != 0 || !strings.Contains(out, "up to date") {
		t.Fatalf("second migrate: code %d, out %q", code, out)
	}
}
