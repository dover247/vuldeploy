package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestLabCookieSignature(t *testing.T) {
	s := &Server{secret: randomBytes(32)}
	v := s.sign(labTarget{User: 7, Project: "vdu-amy-x", Addr: "10.250.16.2:8000", Exp: time.Now().Add(time.Hour).Unix()})
	if got, ok := s.verify(v); !ok || got.User != 7 || got.Addr != "10.250.16.2:8000" {
		t.Fatalf("verify = %v, %v", got, ok)
	}
	if _, ok := s.verify(v[:len(v)-2] + "AA"); ok {
		t.Error("tampered signature accepted")
	}
	if _, ok := (&Server{secret: randomBytes(32)}).verify(v); ok {
		t.Error("other secret accepted")
	}
	old := s.sign(labTarget{User: 7, Exp: time.Now().Add(-time.Minute).Unix()})
	if _, ok := s.verify(old); ok {
		t.Error("expired cookie accepted")
	}
}

func TestDropOwnCookies(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Cookie", "PHPSESSID=abc; "+Cookie+"=secret; x=\"q\"; "+labCookie+"=t")
	dropOwnCookies(r)
	if got := r.Header.Get("Cookie"); got != `PHPSESSID=abc; x="q"` {
		t.Errorf("Cookie = %q", got)
	}
}

func TestLabPortNeedsSessionAndLab(t *testing.T) {
	e := setup(t, true)
	lp := httptest.NewServer(e.s.LabHandler())
	defer lp.Close()
	res, err := http.Get(lp.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("no session: %d", res.StatusCode)
	}
	// A session but no lab cookie, and a lab cookie for another user.
	c := e.login("amy", "userpass1")
	u, _ := url.Parse(e.srv.URL)
	lu, _ := url.Parse(lp.URL)
	c.Jar.SetCookies(lu, c.Jar.Cookies(u))
	for _, cookie := range []string{"", e.s.sign(labTarget{User: 999, Addr: "127.0.0.1:1", Exp: time.Now().Add(time.Hour).Unix()})} {
		req, _ := http.NewRequest("GET", lp.URL+"/", nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: labCookie, Value: cookie})
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("lab cookie %q: %d", cookie, res.StatusCode)
		}
	}
	// Opening a lab that is not on amy's range.
	res, err = c.Get(lp.URL + openPath + "?lab=vd-other&to=10.250.0.2:80")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("open other lab: %d", res.StatusCode)
	}
}

func TestAPIRefusesLabPages(t *testing.T) {
	e := setup(t, true)
	c := e.login("amy", "userpass1")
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
	code := e.s.SetupCode()
	if code == "" {
		t.Fatal("no setup code without accounts")
	}
	post := func(code, name, pass string) *http.Response {
		res, _ := e.do(e.client(), "POST", "/setup", url.Values{"code": {code}, "username": {name}, "password": {pass}}.Encode(),
			map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": e.srv.URL})
		return res
	}
	if res := post("wrong-code", "boss", "adminpass1"); !strings.Contains(res.Header.Get("Location"), "setup=code") {
		t.Errorf("wrong code: %s", res.Header.Get("Location"))
	}
	if res := post(code, "boss", "short"); !strings.Contains(res.Header.Get("Location"), "setup=invalid") {
		t.Errorf("short password: %s", res.Header.Get("Location"))
	}
	res := post(strings.ToUpper(code), "boss", "adminpass1")
	if res.Header.Get("Location") != "/" || len(res.Cookies()) == 0 {
		t.Fatalf("setup: %s %v", res.Header.Get("Location"), res.Cookies())
	}
	if u, err := e.db.UserByName("boss"); err != nil || !u.IsAdmin() {
		t.Fatalf("admin not created: %v", err)
	}
	post(code, "eve", "adminpass1")
	if n, _ := e.db.CountUsers(); n != 1 {
		t.Errorf("setup code reused: %d accounts", n)
	}
}
