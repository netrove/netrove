package cli

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netrove/netrove/internal/collect/fakedevice"
	"github.com/netrove/netrove/internal/controller"
)

func TestBackupCommandsEndToEnd(t *testing.T) {
	raw, err := os.ReadFile("../templates/testdata/cisco-ios.raw.txt")
	if err != nil {
		t.Fatal(err)
	}
	dev := fakedevice.Start(t, fakedevice.Device{
		Hostname:       "core-sw01",
		Users:          map[string]string{"backup": "pw-good-enough"},
		EnablePassword: "en-good",
		Commands: map[string]string{
			"terminal width 0":    "",
			"show version":        "Cisco IOS XE Software, Version 17.09.04a",
			"show inventory":      `NAME: "Chassis", DESCR: "C9300-48P"`,
			"show running-config": strings.ReplaceAll(string(raw), "\r", ""),
		},
	})
	dataDir := t.TempDir()
	h, c := newHarnessWith(t, controller.Config{DataDir: dataDir, CollectorConcurrency: 4})
	stop := c.StartBackground(context.Background())
	t.Cleanup(stop)

	enable := dataDir + "/enable.txt"
	if err := os.WriteFile(enable, []byte("en-good\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.ok("pw-good-enough\n", "create", "credential", "tacacs", "--username", "backup", "--password-stdin", "--enable-password-file", enable)
	h.ok("", "create", "access-profile", "lab", "--credentials", "tacacs")
	h.ok("", "create", "device", "core-sw01", "--address", dev.Addr, "--port", strconv.Itoa(dev.Port),
		"--template", "cisco-ios", "--access-profile", "lab")

	out := h.ok("", "backup", "core-sw01", "--wait", "--timeout", "30s")
	if !strings.Contains(out, "core-sw01: succeeded") {
		t.Fatalf("backup --wait:\n%s", out)
	}

	out = h.ok("", "get", "runs", "--device", "core-sw01")
	if !strings.Contains(out, "succeeded") || !strings.Contains(out, "saved version 1") {
		t.Fatalf("get runs:\n%s", out)
	}
	runID := strings.Fields(strings.Split(out, "\n")[len(strings.Split(strings.TrimSpace(out), "\n"))-1])[0]

	out = h.ok("", "describe", "run", runID)
	for _, want := range []string{"State:", "succeeded", "Steps:", "show running-config", "Version:", "Deliveries:", "default/git"} {
		if !strings.Contains(out, want) {
			t.Fatalf("describe run lacks %q:\n%s", want, out)
		}
	}

	out = h.ok("", "get", "versions", "core-sw01")
	if !strings.Contains(out, "VERSION") || !strings.Contains(out, "\n1 ") {
		t.Fatalf("get versions:\n%s", out)
	}
	if out := h.ok("", "show-config", "core-sw01"); !strings.Contains(out, "hostname core-sw01") {
		t.Fatalf("show-config:\n%s", out)
	}
	if code, _, errOut := h.run("", "diff", "core-sw01"); code != 1 || !strings.Contains(errOut, "fewer than 2 versions") {
		t.Fatalf("diff with one version: %d %s", code, errOut)
	}
	out = h.ok("", "get", "devices")
	if !strings.Contains(out, "LAST SUCCESS") || !strings.Contains(out, "core-sw01") {
		t.Fatalf("get devices:\n%s", out)
	}

	// The version reaches the default git output.
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(dataDir + "/output/git/default.git/refs/heads/main"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the version was not committed to the git output")
		}
		time.Sleep(50 * time.Millisecond)
	}
	out = h.ok("", "logs", "--device", "core-sw01")
	for _, want := range []string{
		"controller queued for core-sw01: manual backup requested by admin",
		"claimed by collector builtin",
		"collector  connecting to 127.0.0.1:",
		"trying credential 1 of 1: tacacs",
		"sending command: show running-config",
		"rendered the configuration with template cisco-ios",
		"saved version 1",
		"backup succeeded",
		"output     output default/git: queued version 1",
		"committed version 1 as",
		"output default/git: delivered",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("logs lack %q:\n%s", want, out)
		}
	}
	h.ok("", "reset-breaker", "core-sw01")
	h.ok("", "forget-host-key", "core-sw01")
}
