package cli

import (
	"strings"
	"testing"
)

func TestScopeCommands(t *testing.T) {
	h := newHarness(t)
	h.ok("", "create", "device", "east-sw01", "--address", "10.0.0.1", "--template", "cisco-ios", "--group", "dc-east")
	h.ok("", "create", "device", "west-sw01", "--address", "10.0.0.2", "--template", "cisco-ios", "--group", "dc-west")
	out := h.ok("", "create", "scope", "east", "--device-groups", "dc-east", "--labels", "site=nyc")
	if !strings.Contains(out, "east") {
		t.Fatalf("create scope: %s", out)
	}
	h.ok("", "create", "scope", "east-all", "--device-groups", "dc-east")
	if out := h.ok("", "get", "scopes"); !strings.Contains(out, "east-all") || !strings.Contains(out, "dc-east") {
		t.Fatalf("get scopes: %s", out)
	}
	out = h.ok("long enough password\n", "create", "user", "eva", "--role", "operator", "--scopes", "east-all", "--password-stdin")
	if !strings.Contains(out, "east-all") {
		t.Fatalf("create user: %s", out)
	}
	if out := h.ok("", "get", "scope", "east-all"); !strings.Contains(out, "eva") {
		t.Fatalf("scope users: %s", out)
	}
	if code, _, errOut := h.run("", "delete", "scope", "east-all"); code == 0 || !strings.Contains(errOut, "user eva") {
		t.Fatalf("delete scope in use: %d %s", code, errOut)
	}
	out = h.ok("", "set", "user", "eva", "--all-devices")
	if !strings.Contains(out, "<all>") {
		t.Fatalf("set user --all-devices: %s", out)
	}
	if out := h.ok("", "set", "user", "eva", "--no-devices"); !strings.Contains(out, "<none>") {
		t.Fatalf("set user --no-devices: %s", out)
	}
	if out := h.ok("long enough password\n", "create", "user", "new", "--password-stdin"); !strings.Contains(out, "<none>") {
		t.Fatalf("new user default: %s", out)
	}
	if code, _, errOut := h.run("", "set", "user", "eva"); code == 0 || !strings.Contains(errOut, "nothing to change") {
		t.Fatalf("set user without flags: %d %s", code, errOut)
	}
	h.ok("", "delete", "scope", "east-all")
}
