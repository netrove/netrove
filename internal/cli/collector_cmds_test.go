package cli

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/netrove/netrove/internal/collect/fakedevice"
	"github.com/netrove/netrove/internal/controller"
	"github.com/netrove/netrove/pkg/ext"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestRemoteCollectorEndToEnd(t *testing.T) {
	raw, err := os.ReadFile("../templates/testdata/cisco-ios.raw.txt")
	if err != nil {
		t.Fatal(err)
	}
	dev := fakedevice.Start(t, fakedevice.Device{
		Hostname: "edge-sw9", Users: map[string]string{"backup": "pw-good-enough"},
		Commands: map[string]string{
			"terminal width 0": "", "show version": "Cisco IOS XE Software", "show inventory": "",
			"show running-config": strings.ReplaceAll(string(raw), "\r", ""),
		},
	})
	// No built-in collector: only the remote one can do the backup.
	h, c := newHarnessWith(t, controller.Config{DataDir: t.TempDir()})
	stop := c.StartBackground(context.Background())
	t.Cleanup(stop)

	out := h.ok("", "create", "join-token", "--pool", "branch")
	tok := regexp.MustCompile(`nrvj_[0-9a-f]+`).FindString(out)
	if tok == "" || !strings.Contains(out, "netrove collector --server") {
		t.Fatalf("join-token:\n%s", out)
	}

	ctx, cancel := context.WithCancel(context.Background())
	dataDir := t.TempDir()
	logs := &syncBuffer{}
	done := make(chan int)
	go func() {
		env := &Env{Stdin: strings.NewReader(""), Stdout: logs, Stderr: logs, Getenv: func(string) string { return "" }, Ext: ext.Default()}
		done <- Main(ctx, env, []string{"collector", "--server", h.url, "--join-token", tok, "--name", "branch-1",
			"--data-dir", dataDir, "--log-format", "text"})
	}()
	t.Cleanup(func() { cancel(); <-done })

	h.ok("pw-good-enough\n", "create", "credential", "tacacs", "--username", "backup", "--password-stdin")
	h.ok("", "create", "access-profile", "branch", "--credentials", "tacacs", "--node-pool", "branch")
	h.ok("", "create", "device", "edge-sw9", "--address", dev.Addr, "--port", strconv.Itoa(dev.Port),
		"--template", "cisco-ios", "--access-profile", "branch")

	out = h.ok("", "backup", "edge-sw9", "--wait", "--timeout", "40s")
	if !strings.Contains(out, "edge-sw9: succeeded") {
		t.Fatalf("backup through the remote collector:\n%s\ncollector log:\n%s", out, logs.String())
	}
	out = h.ok("", "logs", "--device", "edge-sw9")
	for _, want := range []string{"claimed by collector branch-1 from node pool branch", "collector  connecting to", "backup succeeded"} {
		if !strings.Contains(out, want) {
			t.Errorf("logs lack %q:\n%s", want, out)
		}
	}
	out = h.ok("", "get", "collectors")
	if !regexp.MustCompile(`branch-1\s+branch\s+online`).MatchString(out) {
		t.Fatalf("get collectors:\n%s", out)
	}

	// The identity is saved, and a collector can be removed.
	if _, err := os.Stat(dataDir + "/collector.json"); err != nil {
		t.Fatal(err)
	}
	h.ok("", "delete", "collector", "branch-1")
}
