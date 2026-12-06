package apiserver

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/netrove/netrove/internal/collect"
)

// complete claims the next run and reports config as its running-config.
func (e *env) complete(config string) {
	e.t.Helper()
	ctx := context.Background()
	leases, err := e.sched.Claim(ctx, "test", []string{"default"}, 1)
	if err != nil || len(leases) != 1 {
		e.t.Fatalf("claim: %d %v", len(leases), err)
	}
	tpl, _ := e.inv.Templates().Get("cisco-ios")
	outs := make([]string, len(tpl.Spec.Commands))
	for i, c := range tpl.Spec.Commands {
		if strings.Contains(c.Run, "running-config") {
			outs[i] = config
		}
	}
	res := &collect.Result{RunID: leases[0].Run.ID, Outputs: outs, CredentialUsed: "tacacs",
		Steps: []collect.Step{{Name: "connect", OK: true, Detail: "logged in"}}}
	if _, err := e.sched.Complete(ctx, "test", leases[0].Run.ID, leases[0].Epoch, res); err != nil {
		e.t.Fatal(err)
	}
}

func TestBackupAndVersionAPI(t *testing.T) {
	e := newEnv(t)
	admin := e.setup()
	e.do("POST", "/users", admin, map[string]any{"username": "op", "password": pw, "role": "operator", "allDevices": true})
	e.do("POST", "/users", admin, map[string]any{"username": "vi", "password": pw, "role": "viewer", "allDevices": true})
	op := e.do("POST", "/login", "", map[string]string{"username": "op", "password": pw}).body["token"].(string)
	vi := e.do("POST", "/login", "", map[string]string{"username": "vi", "password": pw}).body["token"].(string)

	e.do("POST", "/credentials", admin, map[string]any{"metadata": map[string]any{"name": "tacacs"},
		"spec": map[string]any{"username": "backup", "password": "pw-good-enough"}})
	e.do("PUT", "/access-profiles/default", admin, map[string]any{"metadata": map[string]any{"name": "default"},
		"spec": map[string]any{"credentials": []string{"tacacs"}}})
	e.do("POST", "/devices", op, map[string]any{"metadata": map[string]any{"name": "core-sw01"},
		"spec": map[string]any{"address": "10.0.0.1", "template": "cisco-ios"}})

	if r := e.do("POST", "/devices/core-sw01/backup", vi, nil); r.status != 403 {
		t.Fatalf("viewer backup: %d", r.status)
	}
	if r := e.do("POST", "/devices/nope/backup", op, nil); r.status != 404 || !strings.Contains(r.raw, "nope") {
		t.Fatalf("unknown device: %d %s", r.status, r.raw)
	}
	r := e.do("POST", "/devices/core-sw01/backup", op, map[string]any{})
	if r.status != 202 || r.body["state"] != "queued" || r.body["reason"] != "manual" || r.body["requestedBy"] != "op" {
		t.Fatalf("backup: %d %s", r.status, r.raw)
	}
	runID := r.body["id"].(string)
	if r := e.do("POST", "/devices/core-sw01/backup", op, nil); r.status != 200 || r.body["id"] != runID {
		t.Fatalf("second backup request: %d %s", r.status, r.raw)
	}

	raw, err := os.ReadFile("../templates/testdata/cisco-ios.raw.txt")
	if err != nil {
		t.Fatal(err)
	}
	cfg := strings.ReplaceAll(string(raw), "\r", "")
	e.complete(cfg)

	r = e.do("GET", "/runs/"+runID, vi, nil)
	if r.status != 200 || r.body["state"] != "succeeded" || r.body["changed"] != true || r.body["versionNumber"] != float64(1) {
		t.Fatalf("run: %d %s", r.status, r.raw)
	}
	if ds := r.body["deliveries"].([]any); len(ds) != 1 || ds[0].(map[string]any)["state"] != "pending" {
		t.Fatalf("deliveries: %s", r.raw)
	}
	if steps := r.body["steps"].([]any); len(steps) != 1 {
		t.Fatalf("steps: %s", r.raw)
	}

	// A changed configuration makes version 2, and the diff shows it.
	e.do("POST", "/devices/core-sw01/backup", op, nil)
	e.complete(strings.Replace(cfg, "\nend", "\nntp server 10.9.9.9\nend", 1))

	r = e.do("GET", "/devices/core-sw01/versions", vi, nil)
	if items := r.body["items"].([]any); r.status != 200 || len(items) != 2 || items[0].(map[string]any)["number"] != float64(2) {
		t.Fatalf("versions: %d %s", r.status, r.raw)
	}
	r = e.do("GET", "/devices/core-sw01/versions/-1", vi, nil)
	if r.status != 200 || !strings.Contains(r.body["config"].(string), "ntp server 10.9.9.9") {
		t.Fatalf("latest version: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/devices/core-sw01/versions/7", vi, nil); r.status != 404 || !strings.Contains(r.raw, "no version 7") {
		t.Fatalf("missing version: %d %s", r.status, r.raw)
	}
	r = e.do("GET", "/devices/core-sw01/diff", vi, nil)
	if r.status != 200 || r.body["linesAdded"] != float64(1) || !strings.Contains(r.body["unified"].(string), "+ntp server 10.9.9.9") {
		t.Fatalf("diff: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/devices/core-sw01/diff?from=1&to=1", vi, nil); r.status != 200 || r.body["unified"] != "" {
		t.Fatalf("identical diff: %d %s", r.status, r.raw)
	}

	r = e.do("GET", "/devices/core-sw01", vi, nil)
	st := r.body["status"].(map[string]any)
	if st["latestVersion"] != float64(2) || st["lastSuccessAt"] == nil || st["consecutiveFailures"] != float64(0) {
		t.Fatalf("device status: %s", r.raw)
	}

	r = e.do("GET", "/runs?device=core-sw01&limit=1", vi, nil)
	if items := r.body["items"].([]any); len(items) != 1 || r.body["next"] == nil {
		t.Fatalf("runs page 1: %s", r.raw)
	}
	r = e.do("GET", fmt.Sprintf("/runs?device=core-sw01&before=%s", r.body["next"]), vi, nil)
	if items := r.body["items"].([]any); len(items) != 1 || items[0].(map[string]any)["id"] != runID {
		t.Fatalf("runs page 2: %s", r.raw)
	}
	if r := e.do("GET", "/runs?state=bogus", vi, nil); r.status != 400 {
		t.Fatalf("bad state filter: %d", r.status)
	}

	if r := e.do("POST", "/devices/core-sw01/reset-breaker", op, nil); r.status != 204 {
		t.Fatalf("reset breaker: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/devices/core-sw01/forget-host-key", op, nil); r.status != 403 {
		t.Fatalf("operator forgetting a host key: %d", r.status)
	}
	if r := e.do("POST", "/devices/core-sw01/forget-host-key", admin, nil); r.status != 204 {
		t.Fatalf("forget host key: %d %s", r.status, r.raw)
	}
	r = e.do("GET", "/failure-classes", vi, nil)
	if items := r.body["items"].([]any); len(items) != 11 {
		t.Fatalf("failure classes: %s", r.raw)
	}
}
