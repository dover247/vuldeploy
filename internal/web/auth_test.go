package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dover247/vuldeploy/internal/config"
	"github.com/dover247/vuldeploy/internal/store"
)

// trustLocalProxy makes the test server's own address (127.0.0.1) a
// trusted proxy, so requests can carry the client's address in
// X-Forwarded-For.
func (e *env) trustLocalProxy() {
	e.s.S.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
}

func (e *env) loginFrom(ip, name, pass string) (*http.Response, *http.Client) {
	c := e.client()
	res, _ := e.do(c, "POST", "/login", url.Values{"username": {name}, "password": {pass}}.Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": e.srv.URL, "X-Forwarded-For": ip})
	return res, c
}

func TestResolveClient(t *testing.T) {
	s := &Server{S: &config.Settings{}}
	var err error
	if s.S.TrustedProxies, err = config.ParseProxies("10.0.0.0/8, 192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, peer string
		headers    map[string]string
		ip         string
		https      bool
	}{
		{"no proxy", "203.0.113.9:4000", nil, "203.0.113.9", false},
		{"untrusted peer forges XFF", "203.0.113.9:4000", map[string]string{"X-Forwarded-For": "1.1.1.1", "X-Real-IP": "1.1.1.1", "X-Forwarded-Proto": "https"}, "203.0.113.9", false},
		{"trusted proxy", "10.1.2.3:4000", map[string]string{"X-Forwarded-For": "198.51.100.7"}, "198.51.100.7", false},
		{"client forges the left of XFF", "10.1.2.3:4000", map[string]string{"X-Forwarded-For": "6.6.6.6, 198.51.100.7"}, "198.51.100.7", false},
		{"chain of trusted proxies", "10.1.2.3:4000", map[string]string{"X-Forwarded-For": "6.6.6.6, 198.51.100.7, 192.0.2.1, 10.9.9.9"}, "198.51.100.7", false},
		{"every hop trusted", "10.1.2.3:4000", map[string]string{"X-Forwarded-For": "10.0.0.7, 10.0.0.8"}, "10.0.0.7", false},
		{"garbage at the right", "10.1.2.3:4000", map[string]string{"X-Forwarded-For": "198.51.100.7, nonsense"}, "10.1.2.3", false},
		{"port and IPv6", "10.1.2.3:4000", map[string]string{"X-Forwarded-For": "[2001:db8::1]:5555"}, "2001:db8::1", false},
		{"X-Real-IP", "10.1.2.3:4000", map[string]string{"X-Real-IP": "198.51.100.8"}, "198.51.100.8", false},
		{"X-Forwarded-Proto", "10.1.2.3:4000", map[string]string{"X-Forwarded-Proto": "https"}, "10.1.2.3", true},
		{"IPv4-mapped peer", "[::ffff:10.1.2.3]:4000", map[string]string{"X-Forwarded-For": "198.51.100.7"}, "198.51.100.7", false},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		ip, _, https := s.resolveClient(r)
		if ip != c.ip || https != c.https {
			t.Errorf("%s: got %s %v, want %s %v", c.name, ip, https, c.ip, c.https)
		}
	}
}

// F-01: without trusted_proxies a forged X-Forwarded-For changes nothing;
// with them, each client behind the proxy has its own address.
func TestClientIPBehindProxy(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	// Untrusted: the forged header is ignored, and the address lockout still
	// applies to the real peer whatever the header says.
	for i := 0; i < ipRule.limit; i++ {
		e.loginFrom(fmt.Sprintf("198.51.100.%d", i), fmt.Sprintf("nobody%d", i), "wrong-one")
	}
	if res, _ := e.loginFrom("198.51.100.200", "amy", "user-pass-2026x"); res.Header.Get("Location") != "/?login=locked" {
		t.Errorf("forged XFF got around the address lockout: %s", res.Header.Get("Location"))
	}
	for _, ev := range log.find("auth.login", nil) {
		if ev["ip"] != "127.0.0.1" || ev["peer_ip"] != nil {
			t.Fatalf("untrusted XFF used: %v", ev)
		}
	}

	e = setup(t, true)
	e.trustLocalProxy()
	log = e.capture()
	for i := 0; i < ipRule.limit; i++ {
		e.loginFrom("198.51.100.1", "nobody"+string(rune('a'+i)), "wrong-one")
	}
	// The attacker's address is locked; another client of the proxy is not.
	if res, _ := e.loginFrom("198.51.100.1", "amy", "user-pass-2026x"); res.Header.Get("Location") != "/?login=locked" {
		t.Errorf("attacker not locked: %s", res.Header.Get("Location"))
	}
	res, c := e.loginFrom("198.51.100.2", "amy", "user-pass-2026x")
	if res.Header.Get("Location") != "/" {
		t.Fatalf("another client of the proxy was locked out: %s", res.Header.Get("Location"))
	}
	ok := log.find("auth.login", func(m map[string]any) bool { return m["result"] == "success" })
	if len(ok) != 1 || ok[0]["ip"] != "198.51.100.2" || ok[0]["peer_ip"] != "127.0.0.1" {
		t.Errorf("success event: %v", ok)
	}
	rows, _ := e.db.Audit(store.AuditQuery{Action: "auth.login", Result: "success"})
	if len(rows) != 1 || rows[0].IP != "198.51.100.2" {
		t.Errorf("audit: %+v", rows)
	}
	// The session follows the client's address, not the proxy's.
	e.do(c, "GET", "/api/me", "", map[string]string{"X-Forwarded-For": "198.51.100.3"})
	if ch := log.find("auth.session_ip_change", nil); len(ch) != 1 || ch[0]["detail"].(map[string]any)["from"] != "198.51.100.2" ||
		ch[0]["detail"].(map[string]any)["to"] != "198.51.100.3" {
		t.Errorf("session IP change: %v", ch)
	}
}

// F-03: Secure cookies and HSTS follow HTTPS at a trusted proxy.
func TestSecureBehindProxy(t *testing.T) {
	cookie := func(res *http.Response) *http.Cookie {
		for _, c := range res.Cookies() {
			if c.Name == Cookie {
				return c
			}
		}
		t.Fatal("no session cookie")
		return nil
	}
	login := func(e *env, headers map[string]string) *http.Response {
		headers["Content-Type"] = "application/x-www-form-urlencoded"
		res, _ := e.do(e.client(), "POST", "/login", url.Values{"username": {"amy"}, "password": {"user-pass-2026x"}}.Encode(), headers)
		return res
	}
	e := setup(t, true)
	// Plain HTTP, and a forged header from an untrusted peer: no Secure, no HSTS.
	for _, h := range []map[string]string{{}, {"X-Forwarded-Proto": "https"}} {
		res := login(e, h)
		if cookie(res).Secure || res.Header.Get("Strict-Transport-Security") != "" {
			t.Errorf("%v: Secure or HSTS over plain HTTP", h)
		}
	}
	e.trustLocalProxy()
	res := login(e, map[string]string{"X-Forwarded-Proto": "https"})
	if !cookie(res).Secure || !strings.HasPrefix(res.Header.Get("Strict-Transport-Security"), "max-age=") {
		t.Errorf("behind an HTTPS proxy: cookie %+v, HSTS %q", cookie(res), res.Header.Get("Strict-Transport-Security"))
	}
	res = login(e, map[string]string{"X-Forwarded-Proto": "http"})
	if cookie(res).Secure {
		t.Error("Secure over HTTP at the proxy")
	}
}

// F-02: a stranger who guesses an account's password locks only
// themselves out of it; a campaign from many addresses slows down but does
// not lock the owner out.
func TestAccountLockoutIsPerAddress(t *testing.T) {
	old := throttleBase
	throttleBase = time.Millisecond
	t.Cleanup(func() { throttleBase = old })
	e := setup(t, true)
	e.trustLocalProxy()
	log := e.capture()
	for i := 0; i < userIPRule.limit; i++ {
		e.loginFrom("203.0.113.66", "boss", "wrong-one")
	}
	if res, _ := e.loginFrom("203.0.113.66", "boss", "admin-pass-2026x"); res.Header.Get("Location") != "/?login=locked" {
		t.Errorf("attacker's address not locked: %s", res.Header.Get("Location"))
	}
	if res, _ := e.loginFrom("198.51.100.10", "boss", "admin-pass-2026x"); res.Header.Get("Location") != "/" {
		t.Errorf("the admin was locked out by a stranger: %s", res.Header.Get("Location"))
	}
	// Many addresses: past userRule.limit failures the account is throttled.
	for i := 0; i < userRule.limit; i++ {
		e.loginFrom(fmt.Sprintf("203.0.113.%d", 10+i/4), "boss", "wrong-one")
	}
	if th := log.find("auth.throttle", nil); len(th) != 1 || th[0]["detail"].(map[string]any)["scope"] != "user" || th[0]["actor"] != "boss" {
		t.Errorf("throttle events: %v", th)
	}
	if res, _ := e.loginFrom("198.51.100.10", "boss", "admin-pass-2026x"); res.Header.Get("Location") != "/" {
		t.Errorf("throttled account refused the right password: %s", res.Header.Get("Location"))
	}
	if d := throttle(userRule.limit+3, userRule.limit); d != 8*time.Millisecond {
		t.Errorf("throttle = %v", d)
	}
	throttleBase = time.Second
	if d := throttle(userRule.limit+100, userRule.limit); d != throttleMax {
		t.Errorf("throttle cap = %v", d)
	}
}

// B-8: correct Basic credentials sent many at once all succeed.
func TestConcurrentBasicAuth(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	var wg sync.WaitGroup
	codes := make(chan int, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest("GET", e.srv.URL+"/api/me", nil)
			req.SetBasicAuth("amy", "user-pass-2026x")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			res.Body.Close()
			codes <- res.StatusCode
		}()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		if code != 200 {
			t.Errorf("status %d", code)
		}
	}
	if f := log.find("auth.login", func(m map[string]any) bool { return m["result"] != "success" }); len(f) != 0 {
		t.Errorf("failures logged: %v", f)
	}
}

// F-07: the per-user API rate limit.
func TestAPIRateLimit(t *testing.T) {
	old := apiRates
	t.Cleanup(func() { apiRates = old })
	apiRates.user, apiRates.admin = rate{0.01, 5}, rate{0.01, 8}
	apiRates.dockerUser, apiRates.dockerAdmin = rate{0.01, 2}, rate{0.01, 4}
	e := setup(t, true)
	log := e.capture()
	amy := e.login("amy", "user-pass-2026x")
	// Docker routes have the tighter bucket.
	for i := 0; i < 2; i++ {
		if res, _ := e.do(amy, "GET", "/api/hosts", "", nil); res.StatusCode == http.StatusTooManyRequests {
			t.Fatalf("request %d limited", i)
		}
	}
	res, body := e.do(amy, "GET", "/api/hosts", "", nil)
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" ||
		!strings.Contains(body, `"error":"too many requests`) || res.Header.Get("Content-Type") != "application/json" {
		t.Errorf("docker route: %d %q %s", res.StatusCode, res.Header.Get("Retry-After"), body)
	}
	// Two more requests use up the general bucket of 5.
	for i := 0; i < 2; i++ {
		if res, _ := e.do(amy, "GET", "/api/me", "", nil); res.StatusCode != 200 {
			t.Fatalf("me %d: %d", i, res.StatusCode)
		}
	}
	if res, _ := e.do(amy, "GET", "/api/me", "", nil); res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("general limit: %d", res.StatusCode)
	}
	// Admins have their own, larger buckets.
	boss := e.login("boss", "admin-pass-2026x")
	for i := 0; i < 8; i++ {
		if res, _ := e.do(boss, "GET", "/api/me", "", nil); res.StatusCode != 200 {
			t.Fatalf("admin %d: %d", i, res.StatusCode)
		}
	}
	if res, _ := e.do(boss, "GET", "/api/me", "", nil); res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("admin limit: %d", res.StatusCode)
	}
	hits := log.find("ratelimit.hit", func(m map[string]any) bool { return m["reason"] == "rate_limit" })
	if len(hits) != 3 || hits[0]["actor"] != "amy" || hits[0]["detail"].(map[string]any)["scope"] != "docker" {
		t.Errorf("events: %v", hits)
	}
}

// F-08: refused attempts against a locked key go to standard output but
// only one audit row a minute.
func TestLockedOutAttemptsAggregated(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	for i := 0; i < userIPRule.limit; i++ {
		e.tryLogin("amy", "wrong-one")
	}
	for i := 0; i < 20; i++ {
		e.tryLogin("amy", "wrong-one")
	}
	if l := log.find("auth.login", func(m map[string]any) bool { return m["reason"] == "locked_out" }); len(l) != 20 {
		t.Errorf("%d locked_out events on stdout, want 20", len(l))
	}
	rows, _ := e.db.Audit(store.AuditQuery{Action: "auth.login"})
	locked := 0
	for _, r := range rows {
		if r.Reason == "locked_out" {
			locked++
		}
	}
	if len(rows) != userIPRule.limit+1 || locked != 1 {
		t.Errorf("%d audit rows (%d locked_out), want %d", len(rows), locked, userIPRule.limit+1)
	}
	// The next row after the minute carries the count left out.
	e.s.mu.Lock()
	for _, x := range e.s.samples {
		x.at = x.at.Add(-time.Minute)
	}
	e.s.mu.Unlock()
	e.tryLogin("amy", "wrong-one")
	rows, _ = e.db.Audit(store.AuditQuery{Action: "auth.login", Limit: 1})
	if len(rows) != 1 || !strings.Contains(rows[0].Detail, "suppressed=19") {
		t.Errorf("aggregated row: %+v", rows)
	}
}

// I-3: a password change keeps this session, under a new ID, and ends the
// others.
func TestPasswordChangeKeepsSession(t *testing.T) {
	e := setup(t, true)
	c := e.login("amy", "user-pass-2026x")
	other := e.login("amy", "user-pass-2026x")
	u, _ := url.Parse(e.srv.URL)
	before := c.Jar.Cookies(u)[0].Value
	if code, out := e.json(c, "POST", "/api/account/password", `{"current":"user-pass-2026x","new":"new-pass-2026xy"}`); code != 200 || out["relogin"] != nil {
		t.Fatalf("change: %d %v", code, out)
	}
	after := c.Jar.Cookies(u)[0].Value
	if after == before {
		t.Error("session ID not rotated")
	}
	if code, _ := e.json(c, "GET", "/api/me", ""); code != 200 {
		t.Errorf("this session ended: %d", code)
	}
	if code, _ := e.json(other, "GET", "/api/me", ""); code != 401 {
		t.Errorf("other session survived: %d", code)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/me", nil)
	req.AddCookie(&http.Cookie{Name: Cookie, Value: before})
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
		t.Errorf("old session ID still works: %v", err)
	}
	// The new password policy applies.
	if code, out := e.json(c, "POST", "/api/account/password", `{"current":"new-pass-2026xy","new":"password1234"}`); code != 422 {
		t.Errorf("common password: %d %v", code, out)
	}
}
