package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAPIRefusesSameSitePages(t *testing.T) {
	e := setup(t, true)
	c := e.login("amy", "user-pass-2026x")
	res, _ := e.do(c, "GET", "/api/me", "", map[string]string{"Sec-Fetch-Site": "same-site"})
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("same-site read: %d", res.StatusCode)
	}
	res, _ = e.do(c, "GET", "/api/me", "", map[string]string{"Sec-Fetch-Site": "same-origin"})
	if res.StatusCode != 200 {
		t.Errorf("same-origin read: %d", res.StatusCode)
	}
}

func TestFirstAdminSetup(t *testing.T) {
	e := setup(t, false)
	if !e.s.SetupOpen() {
		t.Fatal("setup closed without accounts")
	}
	post := func(name, pass string) *http.Response {
		res, _ := e.do(e.client(), "POST", "/setup", url.Values{"username": {name}, "password": {pass}}.Encode(),
			map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": e.srv.URL})
		return res
	}
	if res := post("boss", "short"); !strings.Contains(res.Header.Get("Location"), "setup=invalid") {
		t.Errorf("short password: %s", res.Header.Get("Location"))
	}
	res := post("boss", "admin-pass-2026x")
	if res.Header.Get("Location") != "/" || len(res.Cookies()) == 0 {
		t.Fatalf("setup: %s %v", res.Header.Get("Location"), res.Cookies())
	}
	if u, err := e.db.UserByName("boss"); err != nil || !u.IsAdmin() {
		t.Fatalf("admin not created: %v", err)
	}
	post("eve", "admin-pass-2026x")
	if n, _ := e.db.CountUsers(); n != 1 {
		t.Errorf("a second admin through setup: %d accounts", n)
	}
}

func TestSetupWindowCloses(t *testing.T) {
	e := setup(t, false)
	e.s.mu.Lock()
	e.s.setupUntil = time.Now().Add(-time.Second)
	e.s.mu.Unlock()
	e.do(e.client(), "POST", "/setup", url.Values{"username": {"late"}, "password": {"admin-pass-2026x"}}.Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": e.srv.URL})
	if n, _ := e.db.CountUsers(); n != 0 {
		t.Errorf("admin created after the setup window: %d accounts", n)
	}
	if _, body := e.do(e.client(), "GET", "/", "", nil); !strings.Contains(body, "mode-closed") {
		t.Error("page does not say setup is closed")
	}
}
