package apiserver

import (
	"strings"
	"testing"
)

func TestJoinTokenServerURL(t *testing.T) {
	e := newEnv(t)
	admin := e.setup()
	body := map[string]any{"nodePool": "branch"}

	// httptest listens on 127.0.0.1, which other hosts cannot use.
	r := e.do("POST", "/join-tokens", admin, body)
	if r.status != 201 || r.body["serverUrl"] != e.srv.URL || r.body["serverUrlConfigured"] != false ||
		!strings.Contains(cellString(r.body["warning"]), "NETROVE_EXTERNAL_URL") {
		t.Fatalf("loopback: %d %s", r.status, r.raw)
	}
	// A proxy's forwarded host is used, and is not local.
	r = e.do("POST", "/join-tokens", admin, body, "X-Forwarded-Host", "netrove.example.com", "X-Forwarded-Proto", "https")
	if r.body["serverUrl"] != "https://netrove.example.com" || r.body["warning"] != nil {
		t.Fatalf("forwarded: %s", r.raw)
	}

	e = newEnv(t, func(d *Deps) { d.ExternalURL = "https://nrv.corp.example:8443" })
	admin = e.setup()
	r = e.do("POST", "/join-tokens", admin, body)
	if r.body["serverUrl"] != "https://nrv.corp.example:8443" || r.body["serverUrlConfigured"] != true || r.body["warning"] != nil {
		t.Fatalf("configured: %s", r.raw)
	}

	for host, local := range map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true, "0.0.0.0": true,
		"app.localhost": true, "10.0.0.5": false, "netrove": false} {
		if got := isLocalHost(host); got != local {
			t.Errorf("isLocalHost(%q) = %v", host, got)
		}
	}
}

func cellString(v any) string { s, _ := v.(string); return s }
