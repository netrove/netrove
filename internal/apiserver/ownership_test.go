package apiserver

import (
	"strings"
	"testing"
)

func TestCredentialOwnership(t *testing.T) {
	e := newEnv(t)
	admin := e.setup()
	for _, u := range []string{"alice", "bob"} {
		e.do("POST", "/users", admin, map[string]any{"username": u, "password": pw, "role": "operator", "allDevices": true})
	}
	alice := e.do("POST", "/login", "", map[string]string{"username": "alice", "password": pw}).body["token"].(string)
	bob := e.do("POST", "/login", "", map[string]string{"username": "bob", "password": pw}).body["token"].(string)

	cred := func(name, password string) map[string]any {
		return map[string]any{"metadata": map[string]any{"name": name}, "spec": map[string]any{"username": "u", "password": password}}
	}
	profile := func(name string, creds ...string) map[string]any {
		return map[string]any{"metadata": map[string]any{"name": name}, "spec": map[string]any{"credentials": creds}}
	}
	owner := func(r resp) any { return r.body["metadata"].(map[string]any)["owner"] }

	// Admins create shared credentials; operators their own.
	if r := e.do("POST", "/credentials", admin, cred("shared", "s3cret-shared")); r.status != 201 || owner(r) != nil {
		t.Fatalf("admin credential: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/credentials", alice, cred("alice-cred", "s3cret-alice")); r.status != 201 || owner(r) != "alice" {
		t.Fatalf("alice credential: %d %s", r.status, r.raw)
	}

	// Bob does not see Alice's credential, and cannot claim its name.
	r := e.do("GET", "/credentials", bob, nil)
	if strings.Contains(r.raw, "alice-cred") || !strings.Contains(r.raw, "shared") {
		t.Fatalf("bob's list: %s", r.raw)
	}
	if r := e.do("GET", "/credentials/alice-cred", bob, nil); r.status != 404 {
		t.Fatalf("bob reading alice's credential: %d", r.status)
	}
	for _, m := range []string{"POST", "PUT"} {
		path := "/credentials"
		if m == "PUT" {
			path += "/alice-cred"
		}
		if r := e.do(m, path, bob, cred("alice-cred", "takeover-pass")); r.status != 409 {
			t.Fatalf("bob %s alice's credential: %d %s", m, r.status, r.raw)
		}
	}
	if r := e.do("DELETE", "/credentials/alice-cred", bob, nil); r.status != 404 {
		t.Fatalf("bob deleting alice's credential: %d", r.status)
	}

	// Operators cannot change shared credentials; admins cannot change
	// personal ones, but see them (without secrets).
	if r := e.do("PUT", "/credentials/shared", alice, cred("shared", "changed-pass")); r.status != 403 {
		t.Fatalf("alice changing a shared credential: %d", r.status)
	}
	if r := e.do("PUT", "/credentials/alice-cred", admin, cred("alice-cred", "admin-pass")); r.status != 403 {
		t.Fatalf("admin changing alice's credential: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/credentials", admin, nil); !strings.Contains(r.raw, "alice-cred") || strings.Contains(r.raw, "s3cret") {
		t.Fatalf("admin's list: %s", r.raw)
	}
	if r := e.do("PUT", "/credentials/alice-cred", alice, cred("alice-cred", "new-alice-pass")); r.status != 200 || owner(r) != "alice" {
		t.Fatalf("alice updating her credential: %d %s", r.status, r.raw)
	}

	// Personal profiles list only their owner's credentials; shared
	// profiles and output groups only shared ones.
	if r := e.do("POST", "/access-profiles", bob, profile("bob-ap", "alice-cred")); r.status != 422 {
		t.Fatalf("bob using alice's credential: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/access-profiles", alice, profile("alice-ap", "shared")); r.status != 422 {
		t.Fatalf("personal profile with a shared credential: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/access-profiles", admin, profile("shared-ap", "alice-cred")); r.status != 422 {
		t.Fatalf("shared profile with a personal credential: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/access-profiles", alice, profile("alice-ap", "alice-cred")); r.status != 201 || owner(r) != "alice" {
		t.Fatalf("alice's profile: %d %s", r.status, r.raw)
	}
	if r := e.do("PUT", "/access-profiles/alice-ap", bob, profile("alice-ap", "alice-cred")); r.status != 403 {
		t.Fatalf("bob changing alice's profile: %d", r.status)
	}

	// Only Alice may point a device at her profile or move such a device.
	dev := func(name, addr string) map[string]any {
		return map[string]any{"metadata": map[string]any{"name": name}, "spec": map[string]any{"address": addr, "template": "cisco-ios", "accessProfile": "alice-ap"}}
	}
	if r := e.do("POST", "/devices", bob, dev("bob-sw", "10.9.9.9")); r.status != 403 {
		t.Fatalf("bob using alice's profile: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/devices", alice, dev("alice-sw", "10.0.0.1")); r.status != 201 {
		t.Fatalf("alice's device: %d %s", r.status, r.raw)
	}
	if r := e.do("PUT", "/devices/alice-sw", bob, dev("alice-sw", "10.9.9.9")); r.status != 403 {
		t.Fatalf("bob moving alice's device: %d %s", r.status, r.raw)
	}
	moved := dev("alice-sw", "10.0.0.1")
	moved["metadata"].(map[string]any)["description"] = "edited by bob"
	if r := e.do("PUT", "/devices/alice-sw", bob, moved); r.status != 200 {
		t.Fatalf("bob editing the description: %d %s", r.status, r.raw)
	}

	// Admins may delete personal objects once unused.
	if r := e.do("DELETE", "/devices/alice-sw", admin, nil); r.status != 204 {
		t.Fatalf("delete device: %d", r.status)
	}
	if r := e.do("DELETE", "/access-profiles/alice-ap", admin, nil); r.status != 204 {
		t.Fatalf("admin deleting alice's profile: %d %s", r.status, r.raw)
	}
	if r := e.do("DELETE", "/credentials/alice-cred", admin, nil); r.status != 204 {
		t.Fatalf("admin deleting alice's credential: %d %s", r.status, r.raw)
	}
}
