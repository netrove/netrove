package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/netrove/netrove/api"
	"github.com/netrove/netrove/internal/auth"
	"github.com/netrove/netrove/internal/inventory"
	"github.com/netrove/netrove/internal/nodes"
	"github.com/netrove/netrove/internal/output"
	"github.com/netrove/netrove/internal/scheduler"
	"github.com/netrove/netrove/internal/secrets"
	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/store/storetest"
	"github.com/netrove/netrove/internal/templates"
	"github.com/netrove/netrove/internal/versions"
)

const pw = "correct horse battery"

type env struct {
	t     *testing.T
	srv   *httptest.Server
	auth  *auth.Service
	db    *store.DB
	inv   *inventory.Service
	sched *scheduler.Scheduler
	outs  *output.Service
}

func newEnv(t *testing.T, opts ...func(*Deps)) *env {
	t.Helper()
	tgt := storetest.Targets(t)[0] // SQLite; the service tests cover the other databases
	db, err := store.Open(context.Background(), tgt.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := auth.NewService(db)
	box, _ := secrets.New(bytes.Repeat([]byte{1}, secrets.KeyLen))
	reg, err := templates.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	inv := inventory.NewService(db, box, reg)
	if err := inv.EnsureDefaults(context.Background()); err != nil {
		t.Fatal(err)
	}
	vs := versions.New(db)
	sched := scheduler.New(db, inv, vs, nil)
	outs := output.New(db, inv, vs, t.TempDir(), nil)
	sched.OnVersion = func(ctx context.Context, r *scheduler.Run, v *versions.Version) { _ = outs.Enqueue(ctx, r.Device, v) }
	deps := Deps{Auth: a, Inventory: inv, Scheduler: sched, Versions: vs, Outputs: outs, Nodes: nodes.New(db)}
	for _, o := range opts {
		o(&deps)
	}
	srv := httptest.NewServer(New(deps).Handler())
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, auth: a, db: db, inv: inv, sched: sched, outs: outs}
}

type resp struct {
	status int
	header http.Header
	body   map[string]any
	raw    string
}

func (e *env) do(method, path, token string, body any, hdr ...string) resp {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+"/api/v1"+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := resp{status: res.StatusCode, header: res.Header, raw: string(raw)}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func (e *env) setup() string {
	e.t.Helper()
	code, err := e.auth.NewSetupCode(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	r := e.do("POST", "/setup", "", map[string]string{"setupCode": code, "username": "admin", "password": pw})
	if r.status != 201 {
		e.t.Fatalf("setup: %d %s", r.status, r.raw)
	}
	return r.body["token"].(string)
}

func TestEveryOperationHasAnAccessRule(t *testing.T) {
	re := regexp.MustCompile(`operationId:\s*(\w+)`)
	for _, m := range re.FindAllStringSubmatch(string(api.Spec), -1) {
		id := strings.ToUpper(m[1][:1]) + m[1][1:]
		if _, ok := operationAccess[id]; !ok {
			t.Errorf("operation %s has no entry in operationAccess", id)
		}
	}
}

func TestSetupFlow(t *testing.T) {
	e := newEnv(t)
	if r := e.do("GET", "/setup", "", nil); r.body["required"] != true {
		t.Fatalf("setup status: %s", r.raw)
	}
	_, _ = e.auth.NewSetupCode(context.Background())
	r := e.do("POST", "/setup", "", map[string]string{"setupCode": "WRONG", "username": "admin", "password": pw})
	if r.status != 401 || r.header.Get("Content-Type") != "application/problem+json" {
		t.Fatalf("wrong code: %d %s", r.status, r.raw)
	}
	tok := e.setup()
	cookie := ""
	if r := e.do("GET", "/whoami", tok, nil); r.status != 200 || r.body["username"] != "admin" || r.body["role"] != "admin" {
		t.Fatalf("whoami: %d %s", r.status, r.raw)
	}
	r = e.do("POST", "/login", "", map[string]string{"username": "admin", "password": pw})
	if r.status != 200 {
		t.Fatalf("login: %d %s", r.status, r.raw)
	}
	cookie = r.header.Get("Set-Cookie")
	if !strings.Contains(cookie, SessionCookie+"=nrv_") || !strings.Contains(cookie, "HttpOnly") || !strings.Contains(cookie, "SameSite=Strict") {
		t.Fatalf("session cookie: %q", cookie)
	}
	if r := e.do("GET", "/setup", "", nil); r.body["required"] != false {
		t.Fatalf("setup still required: %s", r.raw)
	}
}

func TestValidationErrorsListEveryField(t *testing.T) {
	e := newEnv(t)
	tok := e.setup()
	r := e.do("POST", "/users", tok, map[string]string{"username": "Bad Name", "password": "x", "role": "root"})
	if r.status != 422 {
		t.Fatalf("status %d: %s", r.status, r.raw)
	}
	errs, _ := r.body["errors"].([]any)
	if len(errs) != 3 {
		t.Fatalf("want 3 field errors, got %s", r.raw)
	}
}

func TestRolesAndTokens(t *testing.T) {
	e := newEnv(t)
	admin := e.setup()
	if r := e.do("POST", "/users", admin, map[string]string{"username": "vic", "password": pw, "role": "viewer"}); r.status != 201 {
		t.Fatalf("create user: %d %s", r.status, r.raw)
	}
	viewer := e.do("POST", "/login", "", map[string]string{"username": "vic", "password": pw}).body["token"].(string)

	if r := e.do("GET", "/users", viewer, nil); r.status != 403 {
		t.Fatalf("viewer listing users: %d", r.status)
	}
	if r := e.do("GET", "/users", "", nil); r.status != 401 || r.header.Get("WWW-Authenticate") == "" {
		t.Fatalf("anonymous listing users: %d", r.status)
	}
	if r := e.do("GET", "/users", admin, nil); r.status != 200 || len(r.body["items"].([]any)) != 2 {
		t.Fatalf("admin listing users: %d %s", r.status, r.raw)
	}

	r := e.do("POST", "/tokens", viewer, map[string]any{"name": "grafana", "expiresInDays": 90})
	if r.status != 201 {
		t.Fatalf("create token: %d %s", r.status, r.raw)
	}
	apiTok, id := r.body["token"].(string), r.body["id"].(string)
	if r := e.do("GET", "/whoami", apiTok, nil); r.body["username"] != "vic" {
		t.Fatalf("API token whoami: %s", r.raw)
	}
	if r := e.do("GET", "/tokens", admin, nil); len(r.body["items"].([]any)) != 0 {
		t.Fatalf("admin sees another user's tokens: %s", r.raw)
	}
	if r := e.do("DELETE", "/tokens/"+id, admin, nil); r.status != 404 {
		t.Fatalf("admin revoking another user's token: %d", r.status)
	}
	if r := e.do("DELETE", "/tokens/"+id, viewer, nil); r.status != 204 {
		t.Fatalf("revoke: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/whoami", apiTok, nil); r.status != 401 {
		t.Fatalf("revoked token: %d", r.status)
	}
	if r := e.do("POST", "/logout", viewer, nil); r.status != 204 {
		t.Fatalf("logout: %d", r.status)
	}
	if r := e.do("GET", "/whoami", viewer, nil); r.status != 401 {
		t.Fatalf("session after logout: %d", r.status)
	}
}

func TestCookieRequiresCSRFHeaderForChanges(t *testing.T) {
	e := newEnv(t)
	tok := e.setup()
	cookie := SessionCookie + "=" + tok
	if r := e.do("GET", "/whoami", "", nil, "Cookie", cookie); r.status != 200 {
		t.Fatalf("cookie GET: %d", r.status)
	}
	if r := e.do("POST", "/tokens", "", map[string]string{"name": "x"}, "Cookie", cookie); r.status != 403 {
		t.Fatalf("cookie POST without CSRF header: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/tokens", "", map[string]string{"name": "x"}, "Cookie", cookie, CSRFHeader, "1"); r.status != 201 {
		t.Fatalf("cookie POST with CSRF header: %d %s", r.status, r.raw)
	}
}

func TestLoginThrottling(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var r resp
	for range 11 {
		r = e.do("POST", "/login", "", map[string]string{"username": "admin", "password": "wrong password"})
	}
	if r.status != 429 || r.header.Get("Retry-After") == "" {
		t.Fatalf("after 11 failures: %d %v", r.status, r.header)
	}
}
