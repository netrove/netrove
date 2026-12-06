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
	c := controller.New(controller.Config{DataDir: t.TempDir()}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err := c.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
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

func TestLoginAndUserCommands(t *testing.T) {
	c := controller.New(controller.Config{DataDir: t.TempDir()}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err := c.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	envs := map[string]string{"NETROVE_CONFIG": t.TempDir() + "/config.json"}
	runIn := func(stdin string, args ...string) (int, string, string) {
		t.Helper()
		var out, errb bytes.Buffer
		env := &Env{Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb, Getenv: func(k string) string { return envs[k] }, Ext: ext.Default()}
		return Main(context.Background(), env, args), out.String(), errb.String()
	}

	if code, _, errOut := runIn("", "whoami"); code != 2 || !strings.Contains(errOut, "netrove login") {
		t.Fatalf("whoami before login: %d %q", code, errOut)
	}
	code, _, errOut := runIn("correct horse battery\n", "setup", "--server", srv.URL, "--code", c.SetupCode(), "--password-stdin")
	if code != 0 {
		t.Fatalf("setup: %d %q", code, errOut)
	}
	if code, out, _ := runIn("", "whoami"); code != 0 || !strings.Contains(out, "admin") {
		t.Fatalf("whoami after setup: %d %q", code, out)
	}
	// Flags after the positional argument must work.
	if code, out, errOut := runIn("another long password\n", "create", "user", "alice", "--role", "operator", "--password-stdin"); code != 0 || !strings.Contains(out, "operator") {
		t.Fatalf("create user: %d %q %q", code, out, errOut)
	}
	if code, out, _ := runIn("", "get", "users", "-o", "json"); code != 0 || !strings.Contains(out, `"username": "alice"`) {
		t.Fatalf("get users -o json: %d %q", code, out)
	}
	if code, out, _ := runIn("", "get", "users", "alice", "-o", "yaml"); code != 0 || !strings.Contains(out, "role: operator") {
		t.Fatalf("get users alice -o yaml: %d %q", code, out)
	}
	code, out, _ := runIn("", "create", "token", "ci", "--expires-in-days", "7")
	if code != 0 || !strings.HasPrefix(out, "nrv_") {
		t.Fatalf("create token: %d %q", code, out)
	}
	if code, _, errOut := runIn("short\n", "create", "user", "bob", "--password-stdin"); code != 1 || !strings.Contains(errOut, "password: use at least 12 characters") {
		t.Fatalf("invalid user: %d %q", code, errOut)
	}
	if code, out, _ := runIn("", "delete", "user", "alice"); code != 0 || !strings.Contains(out, "deleted") {
		t.Fatalf("delete user: %d %q", code, out)
	}
	if code, _, _ := runIn("", "logout"); code != 0 {
		t.Fatal("logout failed")
	}
	if code, _, errOut := runIn("", "whoami"); code != 1 || !strings.Contains(errOut, "Authentication required") {
		t.Fatalf("whoami after logout: %d %q", code, errOut)
	}
}
