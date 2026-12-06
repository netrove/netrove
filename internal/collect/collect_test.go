package collect

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/netrove/netrove/internal/collect/fakedevice"
	"github.com/netrove/netrove/internal/failure"
	"github.com/netrove/netrove/internal/templates"
)

func iosDevice() fakedevice.Device {
	run, _ := os.ReadFile("../templates/testdata/cisco-ios.raw.txt")
	return fakedevice.Device{
		Hostname:       "core-sw01",
		Users:          map[string]string{"backup": "pw-good"},
		EnablePassword: "en-good",
		Banner:         "Authorized access only",
		Paging:         10,
		Commands: map[string]string{
			"terminal width 0":    "",
			"show version":        "Cisco IOS XE Software, Version 17.09.04a\ncore-sw01 uptime is 3 weeks\nConfiguration register is 0x102",
			"show inventory":      `NAME: "Chassis", DESCR: "C9300-48P"`,
			"show running-config": strings.ReplaceAll(string(run), "\r", ""),
		},
	}
}

func job(t *testing.T, s *fakedevice.Server, creds ...Credential) Job {
	t.Helper()
	reg, err := templates.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	tpl, _ := reg.Get("cisco-ios")
	return Job{
		RunID: "run1", Device: "core-sw01", Address: s.Addr, Port: s.Port, Template: "cisco-ios", TemplateYAML: tpl.Raw,
		Credentials: creds, ConnectTimeout: Duration(5 * time.Second), CommandTimeout: Duration(5 * time.Second),
	}
}

var good = Credential{Name: "tacacs", Username: "backup", Password: "pw-good", EnablePassword: "en-good"}

func TestSuccessfulBackup(t *testing.T) {
	dev := fakedevice.Start(t, iosDevice())
	bad := Credential{Name: "old", Username: "backup", Password: "nope"}
	res := Run(context.Background(), job(t, dev, bad, good))
	if !res.OK() {
		t.Fatalf("run failed: %s %s\nsteps: %+v", res.FailureClass, res.Message, res.Steps)
	}
	if res.CredentialUsed != "tacacs" || res.HostKey == "" {
		t.Fatalf("credential %q host key %q", res.CredentialUsed, res.HostKey)
	}
	if len(res.Outputs) != 3 {
		t.Fatalf("outputs: %d", len(res.Outputs))
	}
	cfg := res.Outputs[2]
	if !strings.Contains(cfg, "hostname core-sw01") || !strings.HasSuffix(strings.TrimSpace(cfg), "end") {
		t.Fatalf("running-config output:\n%s", cfg)
	}
	if strings.Contains(cfg, "show running-config") || strings.Contains(cfg, "core-sw01#") || strings.Contains(cfg, "More") {
		t.Fatalf("echo, prompt or pager left in output:\n%s", cfg)
	}
	// The rendered result passes the template's checks.
	reg, _ := templates.NewRegistry()
	tpl, _ := reg.Get("cisco-ios")
	rendered, err := tpl.Render(res.Outputs)
	if err != nil || tpl.Validate(rendered) != nil {
		t.Fatalf("render: %v %v", err, tpl.Validate(rendered))
	}
	want := []string{"enable", "terminal length 0", "terminal width 0", "show version", "show inventory", "show running-config", "exit"}
	got := dev.Commands()
	// The second connection is the one that logged in; the password line
	// is not echoed and not recorded as a command.
	if strings.Join(got[len(got)-len(want):], "|") != strings.Join(want, "|") {
		t.Fatalf("commands sent: %q", got)
	}
	names := []string{}
	for _, s := range res.Steps {
		names = append(names, s.Name)
	}
	if names[0] != "connect" || names[1] != "wait for prompt" || names[2] != "enable" {
		t.Fatalf("steps: %v", names)
	}
}

func TestFailureClasses(t *testing.T) {
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	closedPort := closed.Addr().(*net.TCPAddr).Port
	_ = closed.Close()

	tests := []struct {
		name  string
		dev   func(*fakedevice.Device)
		job   func(*Job)
		class failure.Class
		msg   string
	}{
		{name: "all credentials rejected", job: func(j *Job) { j.Credentials = []Credential{{Name: "a", Username: "x", Password: "y"}} },
			class: failure.AuthFailed, msg: "every credential was rejected"},
		{name: "no enable password", job: func(j *Job) { j.Credentials[0].EnablePassword = "" },
			class: failure.AuthFailed, msg: "has none"},
		{name: "wrong enable password", job: func(j *Job) { j.Credentials[0].EnablePassword = "bad" },
			class: failure.AuthFailed, msg: "rejected the enable password"},
		{name: "unsupported command", dev: func(d *fakedevice.Device) { delete(d.Commands, "show inventory") },
			class: failure.CommandRejected, msg: "show inventory"},
		{name: "stuck command", dev: func(d *fakedevice.Device) { d.Hang = map[string]bool{"show running-config": true} },
			job: func(j *Job) { j.CommandTimeout = Duration(300 * time.Millisecond) }, class: failure.PromptTimeout, msg: "show running-config"},
		{name: "port closed", job: func(j *Job) { j.Port = closedPort }, class: failure.Unreachable, msg: "refused"},
		{name: "legacy device", dev: func(d *fakedevice.Device) { d.LegacyOnly = true }, class: failure.SSHNegotiation, msg: "legacyAlgorithms"},
		{name: "host key changed", job: func(j *Job) {
			j.HostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJw5c5gqv7HsNj1k8bdnKVb9W3m9Q5v6rD0j5q1c8b2s"
		},
			class: failure.SSHNegotiation, msg: "host key changed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := iosDevice()
			if tt.dev != nil {
				tt.dev(&d)
			}
			s := fakedevice.Start(t, d)
			j := job(t, s, good)
			if tt.job != nil {
				tt.job(&j)
			}
			res := Run(context.Background(), j)
			if res.FailureClass != tt.class || !strings.Contains(res.Message, tt.msg) {
				t.Fatalf("got %s %q, want %s containing %q", res.FailureClass, res.Message, tt.class, tt.msg)
			}
			if len(res.Steps) == 0 || res.Steps[len(res.Steps)-1].OK {
				t.Fatalf("last step should be the failed one: %+v", res.Steps)
			}
		})
	}
}

func TestLegacyAlgorithms(t *testing.T) {
	d := iosDevice()
	d.LegacyOnly = true
	s := fakedevice.Start(t, d)
	j := job(t, s, good)
	j.LegacyAlgorithms = true
	if res := Run(context.Background(), j); !res.OK() {
		t.Fatalf("legacy run failed: %s %s", res.FailureClass, res.Message)
	}
}

func TestCommandOutput(t *testing.T) {
	if got := commandOutput("show clock\r\n12:00:00 UTC\r\nr1#"); got != "12:00:00 UTC\n" {
		t.Fatalf("got %q", got)
	}
	if got := commandOutput("show clock"); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestRunLogTellsTheWholeStory(t *testing.T) {
	dev := fakedevice.Start(t, iosDevice())
	bad := Credential{Name: "old", Username: "backup", Password: "nope"}
	res := RunWithProgress(context.Background(), job(t, dev, bad, good), nil)
	if !res.OK() {
		t.Fatalf("run failed: %s", res.Message)
	}
	var b strings.Builder
	for _, l := range res.Log {
		b.WriteString(l.Level + " " + l.Message + "\n")
	}
	log := b.String()
	for _, want := range []string{
		"connecting to 127.0.0.1:",
		"trying credential 1 of 2: old (user backup, password)",
		"warn credential old was rejected",
		"trying credential 2 of 2: tacacs",
		"first contact, now trusted",
		"entering privileged mode",
		"sending the one from credential tacacs",
		"sending command: show running-config",
		`step "show running-config" done in`,
		"disconnected",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	for _, secret := range []string{"pw-good", "en-good", "nope"} {
		if strings.Contains(log, secret) {
			t.Fatalf("log leaks %q", secret)
		}
	}
}
