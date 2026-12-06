package apiserver

import (
	"strings"
	"testing"
)

func TestInventoryAPI(t *testing.T) {
	e := newEnv(t)
	admin := e.setup()
	e.do("POST", "/users", admin, map[string]any{"username": "op", "password": pw, "role": "operator", "allDevices": true})
	e.do("POST", "/users", admin, map[string]any{"username": "vi", "password": pw, "role": "viewer", "allDevices": true})
	op := e.do("POST", "/login", "", map[string]string{"username": "op", "password": pw}).body["token"].(string)
	vi := e.do("POST", "/login", "", map[string]string{"username": "vi", "password": pw}).body["token"].(string)

	// Defaults exist out of the box.
	for _, p := range []string{"/access-profiles/default", "/backup-groups/daily", "/output-groups/default"} {
		if r := e.do("GET", p, vi, nil); r.status != 200 {
			t.Fatalf("GET %s: %d %s", p, r.status, r.raw)
		}
	}
	if r := e.do("GET", "/templates", vi, nil); r.status != 200 || len(r.body["items"].([]any)) != 15 {
		t.Fatalf("templates: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/templates/junos", vi, nil); r.status != 200 || !strings.Contains(r.body["yaml"].(string), "kind: Template") {
		t.Fatalf("template junos: %d %s", r.status, r.raw)
	}

	// Credentials: admin only to write, secrets never returned.
	cred := map[string]any{"metadata": map[string]any{"name": "tacacs"}, "spec": map[string]any{"username": "backup", "password": "hunter2hunter2"}}
	if r := e.do("POST", "/credentials", op, cred); r.status != 403 {
		t.Fatalf("operator creating a credential: %d", r.status)
	}
	r := e.do("POST", "/credentials", admin, cred)
	if r.status != 201 || strings.Contains(r.raw, "hunter2") || r.body["status"].(map[string]any)["hasPassword"] != true {
		t.Fatalf("create credential: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/credentials", vi, nil); r.status != 403 {
		t.Fatalf("viewer listing credentials: %d", r.status)
	}

	// Devices: operators manage them; readiness explains what is missing.
	dev := map[string]any{"metadata": map[string]any{"name": "core-sw01"}, "spec": map[string]any{"address": "10.0.0.1", "template": "cisco-ios"}}
	if r := e.do("POST", "/devices", vi, dev); r.status != 403 {
		t.Fatalf("viewer creating a device: %d", r.status)
	}
	r = e.do("POST", "/devices", op, dev)
	if r.status != 201 {
		t.Fatalf("create device: %d %s", r.status, r.raw)
	}
	st := r.body["status"].(map[string]any)
	if st["ready"] != false || !strings.Contains(r.raw, "no credentials") {
		t.Fatalf("device status: %s", r.raw)
	}

	ap := map[string]any{"metadata": map[string]any{"name": "default"}, "spec": map[string]any{"credentials": []string{"tacacs"}}}
	if r := e.do("PUT", "/access-profiles/default", admin, ap); r.status != 200 {
		t.Fatalf("update access profile: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/devices/core-sw01", vi, nil); r.body["status"].(map[string]any)["ready"] != true {
		t.Fatalf("device not ready after adding a credential: %s", r.raw)
	}

	// PUT creates, then replaces; a stale resourceVersion conflicts.
	dev2 := map[string]any{"metadata": map[string]any{"name": "edge-fw1"}, "spec": map[string]any{"address": "fw1.example.com", "template": "cisco-asa"}}
	r = e.do("PUT", "/devices/edge-fw1", op, dev2)
	if r.status != 201 {
		t.Fatalf("PUT new device: %d %s", r.status, r.raw)
	}
	stale := r.body["metadata"].(map[string]any)["resourceVersion"]
	dev2["metadata"].(map[string]any)["resourceVersion"] = stale
	if r := e.do("PUT", "/devices/edge-fw1", op, dev2); r.status != 200 {
		t.Fatalf("PUT existing device: %d %s", r.status, r.raw)
	}
	if r := e.do("PUT", "/devices/edge-fw1", op, dev2); r.status != 409 {
		t.Fatalf("PUT with stale version: %d %s", r.status, r.raw)
	}
	if r := e.do("PUT", "/devices/other", op, dev2); r.status != 400 {
		t.Fatalf("PUT with mismatched name: %d %s", r.status, r.raw)
	}

	// Every invalid field is reported at once.
	bad := map[string]any{"metadata": map[string]any{"name": "x"}, "spec": map[string]any{"address": "", "template": "nope", "backupGroup": "ghost"}}
	r = e.do("POST", "/devices", op, bad)
	if r.status != 422 || len(r.body["errors"].([]any)) != 3 {
		t.Fatalf("invalid device: %d %s", r.status, r.raw)
	}

	// Objects in use cannot be deleted.
	if r := e.do("DELETE", "/access-profiles/default", admin, nil); r.status != 409 || !strings.Contains(r.raw, "device core-sw01") {
		t.Fatalf("deleting a used access profile: %d %s", r.status, r.raw)
	}
	if r := e.do("DELETE", "/credentials/tacacs", admin, nil); r.status != 409 {
		t.Fatalf("deleting a used credential: %d %s", r.status, r.raw)
	}
	if r := e.do("DELETE", "/devices/edge-fw1", op, nil); r.status != 204 {
		t.Fatalf("delete device: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/devices/edge-fw1", op, nil); r.status != 404 {
		t.Fatalf("deleted device: %d", r.status)
	}
	if r := e.do("GET", "/backup-groups", vi, nil); !strings.Contains(r.raw, `"devices":1`) {
		t.Fatalf("backup group device count: %s", r.raw)
	}
}

func TestSchedulePreview(t *testing.T) {
	e := newEnv(t)
	admin := e.setup()
	r := e.do("POST", "/schedule-preview?count=3", admin, map[string]any{"cron": "0 2,14 * * 1-5", "timezone": "America/Chicago"})
	if r.status != 200 || len(r.body["nextRuns"].([]any)) != 3 || r.body["spreadSeconds"].(float64) != 1800 {
		t.Fatalf("cron preview: %d %s", r.status, r.raw)
	}
	r = e.do("POST", "/schedule-preview", admin, map[string]any{"cron": "*/10 * * * *"})
	if r.status != 200 || len(r.body["nextRuns"].([]any)) != 5 || r.body["spreadSeconds"].(float64) != 600 ||
		r.body["schedule"].(map[string]any)["timezone"] != "UTC" {
		t.Fatalf("short cron preview: %d %s", r.status, r.raw)
	}
	r = e.do("POST", "/schedule-preview", admin, map[string]any{})
	if r.status != 200 || r.body["schedule"].(map[string]any)["dailyAt"] != "02:00" || len(r.body["nextRuns"].([]any)) != 5 {
		t.Fatalf("default preview: %d %s", r.status, r.raw)
	}
	r = e.do("POST", "/schedule-preview", admin, map[string]any{"every": "4h"})
	if r.status != 200 || len(r.body["nextRuns"].([]any)) != 0 || r.body["spreadSeconds"].(float64) != 4*3600 {
		t.Fatalf("interval preview: %d %s", r.status, r.raw)
	}
	r = e.do("POST", "/schedule-preview", admin, map[string]any{"cron": "0 2 * *"})
	if r.status != 422 || !strings.Contains(r.raw, "spec.schedule.cron") {
		t.Fatalf("invalid cron: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/schedule-preview", "", map[string]any{"cron": "@daily"}); r.status != 401 {
		t.Fatalf("anonymous preview: %d", r.status)
	}
}
