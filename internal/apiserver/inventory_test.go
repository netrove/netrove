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

	// Credentials: an admin's are shared, secrets are never returned.
	// Personal credentials are covered by TestCredentialOwnership.
	cred := map[string]any{"metadata": map[string]any{"name": "tacacs"}, "spec": map[string]any{"username": "backup", "password": "hunter2hunter2"}}
	if r := e.do("POST", "/credentials", vi, cred); r.status != 403 {
		t.Fatalf("viewer creating a credential: %d", r.status)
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

func TestCustomTemplateAPI(t *testing.T) {
	e := newEnv(t)
	admin := e.setup()
	if r := e.do("POST", "/users", admin, map[string]string{"username": "opal", "password": pw, "role": "operator"}); r.status != 201 {
		t.Fatalf("create user: %d %s", r.status, r.raw)
	}
	operator := e.do("POST", "/login", "", map[string]string{"username": "opal", "password": pw}).body["token"].(string)

	doc := "apiVersion: netrove.io/v1alpha1\nkind: Template\nmetadata:\n  name: acme-os\nspec:\n  vendor: Acme\n  prompt: '[unclosed'\n  commands:\n    - run: show config\n"

	// The check lists problems with lines and still returns the structure.
	r := e.do("POST", "/template-check", operator, map[string]any{"yaml": doc})
	if r.status != 200 || r.body["valid"] != false || !strings.Contains(r.raw, `"field":"spec.prompt","line":7`) ||
		r.body["definition"].(map[string]any)["spec"].(map[string]any)["vendor"] != "Acme" {
		t.Fatalf("check invalid: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/template-check", operator, map[string]any{"yaml": "kind: [\n"}); r.status != 200 || r.body["definition"] != nil || r.body["valid"] != false {
		t.Fatalf("check undecodable: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/templates", admin, map[string]any{"yaml": doc}); r.status != 422 || !strings.Contains(r.raw, "spec.prompt") {
		t.Fatalf("create invalid: %d %s", r.status, r.raw)
	}

	doc = strings.Replace(doc, "[unclosed", `[>#]\s?$`, 1)
	if r := e.do("POST", "/templates", operator, map[string]any{"yaml": doc}); r.status != 403 {
		t.Fatalf("operator create: %d %s", r.status, r.raw)
	}
	r = e.do("POST", "/templates", admin, map[string]any{"yaml": doc})
	if r.status != 201 || r.body["source"] != "custom" || r.body["resourceVersion"] != "1" || r.body["yaml"] != doc {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	r = e.do("PUT", "/templates/acme-os", admin, map[string]any{"yaml": strings.Replace(doc, "Acme", "Acme Corp", 1), "resourceVersion": "1"})
	if r.status != 200 || r.body["vendor"] != "Acme Corp" || r.body["resourceVersion"] != "2" {
		t.Fatalf("update: %d %s", r.status, r.raw)
	}
	if r := e.do("PUT", "/templates/acme-os", admin, map[string]any{"yaml": doc, "resourceVersion": "1"}); r.status != 409 {
		t.Fatalf("stale update: %d %s", r.status, r.raw)
	}
	r = e.do("GET", "/templates/acme-os", operator, nil)
	if r.status != 200 || r.body["definition"].(map[string]any)["metadata"].(map[string]any)["name"] != "acme-os" {
		t.Fatalf("get: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/templates", operator, nil); !strings.Contains(r.raw, `"name":"acme-os"`) || !strings.Contains(r.raw, `"gaia"`) {
		t.Fatalf("list: %s", r.raw)
	}
	if r := e.do("POST", "/devices", admin, map[string]any{"metadata": map[string]any{"name": "sw1"}, "spec": map[string]any{"address": "10.0.0.9", "template": "acme-os"}}); r.status != 201 {
		t.Fatalf("device with a custom template: %d %s", r.status, r.raw)
	}
	if r := e.do("DELETE", "/templates/acme-os", admin, nil); r.status != 409 {
		t.Fatalf("delete used: %d %s", r.status, r.raw)
	}
	if r := e.do("DELETE", "/templates/cisco-ios", admin, nil); r.status != 409 || !strings.Contains(r.raw, "built in") {
		t.Fatalf("delete built-in: %d %s", r.status, r.raw)
	}
	if r := e.do("DELETE", "/devices/sw1", admin, nil); r.status != 204 {
		t.Fatalf("delete device: %d", r.status)
	}
	if r := e.do("DELETE", "/templates/acme-os", admin, nil); r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/templates/acme-os", admin, nil); r.status != 404 {
		t.Fatalf("get deleted: %d", r.status)
	}
}
