package cli

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netrove/netrove/internal/controller"
	"github.com/netrove/netrove/pkg/ext"
)

// cliHarness runs commands against a real controller as a logged-in admin.
type cliHarness struct {
	t    *testing.T
	envs map[string]string
	url  string
}

func newHarness(t *testing.T) *cliHarness {
	t.Helper()
	h, _ := newHarnessWith(t, controller.Config{DataDir: t.TempDir()})
	return h
}

func newHarnessWith(t *testing.T, cfg controller.Config) (*cliHarness, *controller.Controller) {
	t.Helper()
	c := controller.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err := c.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	h := &cliHarness{t: t, envs: map[string]string{"NETROVE_CONFIG": filepath.Join(t.TempDir(), "config.json")}, url: srv.URL}
	h.ok("correct horse battery\n", "setup", "--server", srv.URL, "--code", c.SetupCode(), "--password-stdin")
	return h, c
}

func (h *cliHarness) run(stdin string, args ...string) (int, string, string) {
	h.t.Helper()
	var out, errb bytes.Buffer
	env := &Env{Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb, Getenv: func(k string) string { return h.envs[k] }, Ext: ext.Default()}
	return Main(context.Background(), env, args), out.String(), errb.String()
}

func (h *cliHarness) ok(stdin string, args ...string) string {
	h.t.Helper()
	code, out, errOut := h.run(stdin, args...)
	if code != 0 {
		h.t.Fatalf("%v: exit %d\nstdout: %s\nstderr: %s", args, code, out, errOut)
	}
	return out
}

func TestInventoryCommands(t *testing.T) {
	h := newHarness(t)
	h.ok("hunter2hunter2\n", "create", "credential", "tacacs", "--username", "backup", "--password-stdin")
	h.ok("", "create", "access-profile", "lab", "--credentials", "tacacs", "--legacy-algorithms")
	h.ok("", "create", "backup-group", "hourly", "--every", "1h")
	out := h.ok("", "create", "device", "core-sw01", "--address", "10.0.0.1", "--template", "cisco-ios",
		"--access-profile", "lab", "--backup-group", "hourly", "--label", "site=chi")
	if strings.Contains(out, "Not ready") {
		t.Fatalf("device should be ready: %s", out)
	}
	out = h.ok("", "create", "device", "r2", "--address", "r2.example.com", "--template", "junos")
	if !strings.Contains(out, "no credentials") {
		t.Fatalf("expected a readiness hint: %s", out)
	}

	out = h.ok("", "get", "devices")
	if !strings.Contains(out, "core-sw01") || !strings.Contains(out, "10.0.0.1") || !strings.Contains(out, "READY") {
		t.Fatalf("get devices: %s", out)
	}
	if out := h.ok("", "get", "dev", "core-sw01", "-o", "wide"); !strings.Contains(out, "lab") {
		t.Fatalf("get dev -o wide: %s", out)
	}
	if out := h.ok("", "get", "credentials"); strings.Contains(out, "hunter2") || !strings.Contains(out, "access profile lab") {
		t.Fatalf("get credentials: %s", out)
	}
	if out := h.ok("", "get", "template", "junos", "-o", "yaml"); !strings.HasPrefix(out, "apiVersion: netrove.io/v1alpha1") {
		t.Fatalf("get template -o yaml: %s", out)
	}

	// Export, edit and re-apply: exported server fields must not get in the way.
	exported := h.ok("", "get", "devices", "-o", "yaml")
	edited := strings.Replace(exported, "address: 10.0.0.1", "address: 10.0.0.9", 1)
	if out := h.ok(edited, "apply", "-f", "-"); !strings.Contains(out, "device/core-sw01 configured") {
		t.Fatalf("apply: %s", out)
	}
	if out := h.ok("", "get", "device", "core-sw01", "-o", "json"); !strings.Contains(out, `"address": "10.0.0.9"`) {
		t.Fatalf("after apply: %s", out)
	}

	// A file with several kinds is applied in dependency order.
	dir := t.TempDir()
	manifest := `kind: Device
metadata: {name: edge-fw1}
spec: {address: 192.0.2.1, template: cisco-asa, accessProfile: dmz}
---
kind: AccessProfile
metadata: {name: dmz}
spec: {credentials: [tacacs], port: 2222}
`
	if err := os.WriteFile(filepath.Join(dir, "net.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	out = h.ok("", "apply", "-f", dir)
	if !strings.Contains(out, "access-profile/dmz created\ndevice/edge-fw1 created") {
		t.Fatalf("apply order: %s", out)
	}

	code, _, errOut := h.run("", "create", "device", "bad", "--address", "", "--template", "nope")
	if code != 1 || !strings.Contains(errOut, "spec.address") || !strings.Contains(errOut, "spec.template") {
		t.Fatalf("invalid device: %d %s", code, errOut)
	}
	code, _, errOut = h.run("", "delete", "access-profile", "lab")
	if code != 1 || !strings.Contains(errOut, "device core-sw01") {
		t.Fatalf("delete used profile: %d %s", code, errOut)
	}
	h.ok("", "delete", "device", "core-sw01")
	h.ok("", "delete", "access-profile", "lab")
}
