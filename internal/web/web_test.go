package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/dover247/vuldeploy/internal/config"
	"github.com/dover247/vuldeploy/internal/lab"
	"github.com/dover247/vuldeploy/internal/store"
	"github.com/dover247/vuldeploy/internal/testutil"
)

type env struct {
	t   *testing.T
	srv *httptest.Server
	db  *store.Store
	s   *Server
}

func setup(t *testing.T, users bool) *env {
	t.Helper()
	state := t.TempDir()
	s, err := config.Load(config.Options{VulhubDir: testutil.Vulhub(t, testutil.Registry), StateDir: state,
		Config: state + "/none.toml"}, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if users {
		_, _ = db.CreateUser("boss", "admin-pass-2026x", store.RoleAdmin, false)
		_, _ = db.CreateUser("amy", "user-pass-2026x", store.RoleUser, false)
	}
	ws := New(s, lab.New(s), db)
	t.Cleanup(func() { // before db.Close: jobs write to the database as they end
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = ws.Jobs.Close(ctx)
	})
	srv := httptest.NewServer(ws.Handler())
	t.Cleanup(srv.Close)
	return &env{t, srv, db, ws}
}

func (e *env) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (e *env) do(c *http.Client, method, path, body string, headers map[string]string) (*http.Response, string) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res, string(data)
}

func (e *env) login(name, pass string) *http.Client {
	c := e.client()
	res, _ := e.do(c, "POST", "/login", url.Values{"username": {name}, "password": {pass}}.Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": e.srv.URL})
	if loc := res.Header.Get("Location"); res.StatusCode != 303 || loc != "/" {
		e.t.Fatalf("login %s: %d %s", name, res.StatusCode, loc)
	}
	return c
}

func (e *env) json(c *http.Client, method, path, body string) (int, map[string]any) {
	res, text := e.do(c, method, path, body, map[string]string{"Content-Type": "application/json", "Origin": e.srv.URL})
	var out map[string]any
	_ = json.Unmarshal([]byte(text), &out)
	return res.StatusCode, out
}

func TestPageModes(t *testing.T) {
	e := setup(t, false)
	_, body := e.do(e.client(), "GET", "/", "", nil)
	if !strings.Contains(body, `class="mode-setup"`) {
		t.Error("no users: want setup mode")
	}
	_, _ = e.db.CreateUser("boss", "admin-pass-2026x", store.RoleAdmin, false)
	_, body = e.do(e.client(), "GET", "/", "", nil)
	if !strings.Contains(body, `class="mode-login"`) {
		t.Error("want login mode")
	}
	c := e.login("boss", "admin-pass-2026x")
	res, body := e.do(c, "GET", "/", "", nil)
	if !strings.Contains(body, `class="mode-app"`) {
		t.Error("want app mode")
	}
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-inline") && strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Errorf("CSP = %q", csp)
	}
	if res.Header.Get("Referrer-Policy") != "same-origin" {
		t.Errorf("Referrer-Policy = %q", res.Header.Get("Referrer-Policy"))
	}
}

func TestLoginOriginChecks(t *testing.T) {
	e := setup(t, true)
	form := url.Values{"username": {"amy"}, "password": {"user-pass-2026x"}}.Encode()
	ct := "application/x-www-form-urlencoded"
	for name, h := range map[string]map[string]string{
		"other origin":    {"Origin": "http://evil.example"},
		"null origin":     {"Origin": "null"},
		"cross-site":      {"Sec-Fetch-Site": "cross-site"},
		"cross-site+orig": {"Sec-Fetch-Site": "cross-site", "Origin": e.srv.URL},
	} {
		h["Content-Type"] = ct
		if res, _ := e.do(e.client(), "POST", "/login", form, h); res.StatusCode != 403 {
			t.Errorf("%s: status %d, want 403", name, res.StatusCode)
		}
	}
	for name, h := range map[string]map[string]string{
		"same origin":    {"Origin": e.srv.URL},
		"same-origin sf": {"Sec-Fetch-Site": "same-origin", "Origin": "null"},
		"no headers":     {},
	} {
		h["Content-Type"] = ct
		if res, _ := e.do(e.client(), "POST", "/login", form, h); res.StatusCode != 303 || res.Header.Get("Location") != "/" {
			t.Errorf("%s: status %d %s", name, res.StatusCode, res.Header.Get("Location"))
		}
	}
	res, _ := e.do(e.client(), "POST", "/login", url.Values{"username": {"amy"}, "password": {"nope-nope-nope"}}.Encode(),
		map[string]string{"Content-Type": ct})
	if res.Header.Get("Location") != "/?login=failed" {
		t.Errorf("wrong password: %s", res.Header.Get("Location"))
	}
}

func TestAPIAuth(t *testing.T) {
	e := setup(t, true)
	if code, _ := e.json(e.client(), "GET", "/api/me", ""); code != 401 {
		t.Errorf("anonymous: %d", code)
	}
	user := e.login("amy", "user-pass-2026x")
	code, me := e.json(user, "GET", "/api/me", "")
	if code != 200 || me["range"].(map[string]any)["network"] != "vdu-amy" {
		t.Errorf("me: %d %v", code, me)
	}
	if code, _ := e.json(user, "GET", "/api/admin/settings", ""); code != 403 {
		t.Errorf("user on admin API: %d", code)
	}
	// Cross-origin API writes are refused even with a valid session.
	res, _ := e.do(user, "PUT", "/api/envs/1/progress", `{"solved":true}`,
		map[string]string{"Content-Type": "application/json", "Origin": "http://evil.example"})
	if res.StatusCode != 403 {
		t.Errorf("cross-origin write: %d", res.StatusCode)
	}
	// Basic auth works for scripts.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/me", nil)
	req.SetBasicAuth("boss", "admin-pass-2026x")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 {
		t.Errorf("basic auth: %v %v", res.StatusCode, err)
	}
	admin := e.login("boss", "admin-pass-2026x")
	if code, _ := e.json(admin, "GET", "/api/admin/settings", ""); code != 200 {
		t.Errorf("admin settings: %d", code)
	}
}

func TestProgressAndUnknownFields(t *testing.T) {
	e := setup(t, true)
	c := e.login("amy", "user-pass-2026x")
	code, p := e.json(c, "PUT", "/api/envs/2/progress", `{"solved":true,"favorite":true,"notes":"x"}`)
	if code != 200 || p["favorite"] != true || p["solved"] == nil {
		t.Fatalf("progress: %d %v", code, p)
	}
	if code, _ := e.json(c, "PUT", "/api/envs/2/progress", `{"bogus":1}`); code != 422 && code != 400 {
		t.Errorf("unknown field: %d", code)
	}
	if code, _ := e.json(c, "PUT", "/api/envs/99/progress", `{"solved":true}`); code != 404 {
		t.Errorf("unknown env: %d", code)
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed: skipping the README check")
	}
	res, text := e.do(c, "GET", "/api/envs/1/readme", "", nil)
	if res.StatusCode != 200 || !strings.Contains(text, "gotenberg-cve-2026-40281:8080") {
		t.Errorf("readme address not rewritten: %s", text)
	}
}

func TestUserCannotRequestEgress(t *testing.T) {
	e := setup(t, true)
	c := e.login("amy", "user-pass-2026x")
	code, out := e.json(c, "POST", "/api/actions/up", `{"envs":["1"],"egress":true}`)
	if code != 422 || !strings.Contains(out["error"].(string), "internet") {
		t.Errorf("egress: %d %v", code, out)
	}
	if code, _ := e.json(c, "POST", "/api/actions/update", `{}`); code < 400 {
		t.Errorf("user update: %d", code)
	}
}

func TestPasswordChange(t *testing.T) {
	e := setup(t, true)
	c := e.login("amy", "user-pass-2026x")
	if code, _ := e.json(c, "POST", "/api/account/password", `{"current":"wrong-one","new":"new-pass-2026xy"}`); code == 200 {
		t.Error("wrong current password accepted")
	}
	if code, _ := e.json(c, "POST", "/api/account/password", `{"current":"user-pass-2026x","new":"new-pass-2026xy"}`); code != 200 {
		t.Errorf("change: %d", code)
	}
	e.login("amy", "new-pass-2026xy")
}
