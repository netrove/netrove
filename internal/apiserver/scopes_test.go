package apiserver

import (
	"os"
	"strings"
	"testing"
)

func names(r resp) []string {
	var out []string
	for _, it := range r.body["items"].([]any) {
		m := it.(map[string]any)
		if md, ok := m["metadata"].(map[string]any); ok {
			out = append(out, md["name"].(string))
		} else if d, ok := m["device"].(string); ok {
			out = append(out, d)
		}
	}
	return out
}

func TestScopes(t *testing.T) {
	e := newEnv(t)
	admin := e.setup()
	e.do("POST", "/credentials", admin, map[string]any{"metadata": map[string]any{"name": "tacacs"},
		"spec": map[string]any{"username": "backup", "password": "pw-good-enough"}})
	e.do("PUT", "/access-profiles/default", admin, map[string]any{"metadata": map[string]any{"name": "default"},
		"spec": map[string]any{"credentials": []string{"tacacs"}}})
	e.do("POST", "/output-groups", admin, map[string]any{"metadata": map[string]any{"name": "east-git"},
		"spec": map[string]any{"targets": []any{map[string]any{"name": "git", "git": map[string]any{"repository": "east"}}}}})
	dev := func(name, group, out string, labels map[string]string) map[string]any {
		md := map[string]any{"name": name}
		if labels != nil {
			md["labels"] = labels
		}
		spec := map[string]any{"address": "10.0.0.1", "template": "cisco-ios", "group": group}
		if out != "" {
			spec["outputGroup"] = out
		}
		return map[string]any{"metadata": md, "spec": spec}
	}
	for _, d := range []map[string]any{
		dev("east-sw01", "dc-east", "east-git", nil),
		dev("east-sw02", "dc-east", "east-git", map[string]string{"tier": "core"}),
		dev("west-sw01", "dc-west", "", nil),
	} {
		if r := e.do("POST", "/devices", admin, d); r.status != 201 {
			t.Fatalf("create device: %d %s", r.status, r.raw)
		}
	}

	// Scopes are validated and admin-only.
	if r := e.do("POST", "/scopes", admin, map[string]any{"metadata": map[string]any{"name": "everything"}, "spec": map[string]any{}}); r.status != 422 {
		t.Fatalf("empty scope: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/scopes", admin, map[string]any{"metadata": map[string]any{"name": "east"},
		"spec": map[string]any{"deviceGroups": []string{"dc-east"}, "outputGroups": []string{"nope"}}}); r.status != 422 {
		t.Fatalf("scope with unknown output group: %d %s", r.status, r.raw)
	}
	r := e.do("POST", "/scopes", admin, map[string]any{"metadata": map[string]any{"name": "east"},
		"spec": map[string]any{"deviceGroups": []string{"dc-east"}, "outputGroups": []string{"east-git"}}})
	if r.status != 201 || r.body["status"].(map[string]any)["devices"] != float64(2) {
		t.Fatalf("create scope: %d %s", r.status, r.raw)
	}

	// Users get scopes; admins cannot have any.
	if r := e.do("POST", "/users", admin, map[string]any{"username": "boss", "password": pw, "role": "admin", "scopes": []string{"east"}}); r.status != 422 {
		t.Fatalf("admin with scopes: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/users", admin, map[string]any{"username": "x", "password": pw, "role": "viewer", "scopes": []string{"nope"}}); r.status != 422 {
		t.Fatalf("unknown scope: %d %s", r.status, r.raw)
	}
	r = e.do("POST", "/users", admin, map[string]any{"username": "eva", "password": pw, "role": "operator", "scopes": []string{"east"}})
	if r.status != 201 || len(r.body["scopes"].([]any)) != 1 {
		t.Fatalf("create scoped user: %d %s", r.status, r.raw)
	}
	e.do("POST", "/users", admin, map[string]any{"username": "will", "password": pw, "role": "viewer"})
	eva := e.do("POST", "/login", "", map[string]string{"username": "eva", "password": pw}).body["token"].(string)
	will := e.do("POST", "/login", "", map[string]string{"username": "will", "password": pw}).body["token"].(string)
	if r := e.do("GET", "/scopes", eva, nil); r.status != 403 {
		t.Fatalf("operator listing scopes: %d", r.status)
	}
	if r := e.do("GET", "/whoami", eva, nil); r.body["scopes"].([]any)[0] != "east" {
		t.Fatalf("whoami: %s", r.raw)
	}
	if r := e.do("PATCH", "/users/eva", admin, map[string]any{"role": "admin"}); r.status != 422 {
		t.Fatalf("promoting a scoped user to admin: %d %s", r.status, r.raw)
	}
	if r := e.do("DELETE", "/scopes/east", admin, nil); r.status != 409 || !strings.Contains(r.raw, "user eva") {
		t.Fatalf("deleting a scope in use: %d %s", r.status, r.raw)
	}

	// Lists show only devices in scope; others look like they do not exist.
	if got := strings.Join(names(e.do("GET", "/devices", eva, nil)), ","); got != "east-sw01,east-sw02" {
		t.Fatalf("eva sees %s", got)
	}
	if got := strings.Join(names(e.do("GET", "/devices", will, nil)), ","); got != "east-sw01,east-sw02,west-sw01" {
		t.Fatalf("unscoped viewer sees %s", got)
	}
	for _, p := range []string{"/devices/west-sw01", "/devices/west-sw01/versions", "/devices/west-sw01/diff", "/devices/west-sw01/versions/1"} {
		if r := e.do("GET", p, eva, nil); r.status != 404 || !strings.Contains(r.raw, "does not exist") {
			t.Fatalf("GET %s: %d %s", p, r.status, r.raw)
		}
	}
	for _, p := range []string{"/devices/west-sw01/backup", "/devices/west-sw01/reset-breaker"} {
		if r := e.do("POST", p, eva, nil); r.status != 404 {
			t.Fatalf("POST %s: %d %s", p, r.status, r.raw)
		}
	}
	if r := e.do("DELETE", "/devices/west-sw01", eva, nil); r.status != 404 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	r = e.do("GET", "/output-groups/default", eva, nil)
	if r.body["status"].(map[string]any)["devices"] != float64(0) {
		t.Fatalf("output group count leaks other devices: %s", r.raw)
	}

	// Writes must stay inside the scope and its output groups.
	if r := e.do("POST", "/devices", eva, dev("west-sw02", "dc-west", "", nil)); r.status != 422 || !strings.Contains(r.raw, "outside your scopes") {
		t.Fatalf("creating outside scope: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/devices", eva, dev("east-sw03", "dc-east", "default", nil)); r.status != 422 || !strings.Contains(r.raw, "output group") {
		t.Fatalf("disallowed output group: %d %s", r.status, r.raw)
	}
	if r := e.do("PUT", "/devices/west-sw01", eva, dev("west-sw01", "dc-east", "east-git", nil)); r.status != 409 {
		t.Fatalf("taking over a hidden device: %d %s", r.status, r.raw)
	}
	if r := e.do("PUT", "/devices/east-sw01", eva, dev("east-sw01", "dc-west", "east-git", nil)); r.status != 422 {
		t.Fatalf("moving a device out of scope: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/devices", eva, dev("east-sw03", "dc-east", "east-git", nil)); r.status != 201 {
		t.Fatalf("creating inside scope: %d %s", r.status, r.raw)
	}

	// Runs and logs of hidden devices are hidden too.
	raw, err := os.ReadFile("../templates/testdata/cisco-ios.raw.txt")
	if err != nil {
		t.Fatal(err)
	}
	westRun := e.do("POST", "/devices/west-sw01/backup", admin, nil).body["id"].(string)
	e.complete(strings.ReplaceAll(string(raw), "\r", ""))
	eastRun := e.do("POST", "/devices/east-sw01/backup", eva, nil).body["id"].(string)
	if got := names(e.do("GET", "/runs", eva, nil)); len(got) != 1 || got[0] != "east-sw01" {
		t.Fatalf("eva's runs: %v", got)
	}
	if got := names(e.do("GET", "/runs?device=west-sw01", eva, nil)); len(got) != 0 {
		t.Fatalf("eva's runs filtered to a hidden device: %v", got)
	}
	if got := names(e.do("GET", "/runs", will, nil)); len(got) != 2 {
		t.Fatalf("unscoped runs: %v", got)
	}
	for _, p := range []string{"/runs/" + westRun, "/runs/" + westRun + "/log"} {
		if r := e.do("GET", p, eva, nil); r.status != 404 {
			t.Fatalf("GET %s: %d %s", p, r.status, r.raw)
		}
	}
	if r := e.do("GET", "/runs/"+eastRun+"/log", eva, nil); r.status != 200 {
		t.Fatalf("own run log: %d %s", r.status, r.raw)
	}

	// Removing the scopes lifts the restriction.
	if r := e.do("PATCH", "/users/eva", eva, map[string]any{"scopes": []string{}}); r.status != 403 {
		t.Fatalf("user clearing own scopes: %d %s", r.status, r.raw)
	}
	if r := e.do("PATCH", "/users/eva", admin, map[string]any{"scopes": []string{}}); r.status != 200 || len(r.body["scopes"].([]any)) != 0 {
		t.Fatalf("clear scopes: %d %s", r.status, r.raw)
	}
	if got := names(e.do("GET", "/devices", eva, nil)); len(got) != 4 {
		t.Fatalf("after clearing scopes: %v", got)
	}
	if r := e.do("DELETE", "/scopes/east", admin, nil); r.status != 204 {
		t.Fatalf("delete unused scope: %d %s", r.status, r.raw)
	}
}
