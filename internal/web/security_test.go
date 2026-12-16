package web

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/dover247/vuldeploy/internal/jobs"
	"github.com/dover247/vuldeploy/internal/store"
)

func TestMain(m *testing.M) {
	failDelay = 0                   // keep failed logins fast in tests
	store.HashCost = bcrypt.MinCost // and password hashing
	os.Exit(m.Run())
}

// eventLog collects the JSON event lines of a server.
type eventLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *eventLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *eventLog) events() []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(l.buf.Bytes()))
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			panic("not JSON: " + sc.Text())
		}
		out = append(out, m)
	}
	return out
}

func (l *eventLog) find(name string, match func(map[string]any) bool) []map[string]any {
	var out []map[string]any
	for _, e := range l.events() {
		if e["event"] == name && (match == nil || match(e)) {
			out = append(out, e)
		}
	}
	return out
}

func (e *env) capture() *eventLog {
	l := &eventLog{}
	e.s.SetEventOutput(l)
	return l
}

func (e *env) tryLogin(name, pass string) string {
	res, _ := e.do(e.client(), "POST", "/login", url.Values{"username": {name}, "password": {pass}}.Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": e.srv.URL})
	return res.Header.Get("Location")
}

func TestEventShape(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	res, _ := e.do(e.client(), "POST", "/login", url.Values{"username": {"amy"}, "password": {"wrong-one"}}.Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": e.srv.URL, "User-Agent": "tester/1"})
	rid := res.Header.Get("X-Request-ID")
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(rid) {
		t.Fatalf("X-Request-ID = %q", rid)
	}
	got := log.find("auth.login", nil)
	if len(got) != 1 {
		t.Fatalf("events: %v", log.events())
	}
	ev := got[0]
	ts, _ := ev["ts"].(string)
	if parsed, err := time.Parse(time.RFC3339Nano, ts); err != nil || !strings.HasSuffix(ts, "Z") || time.Since(parsed) > time.Minute {
		t.Errorf("ts = %q", ts)
	}
	for k, want := range map[string]any{"level": "WARN", "app": "vuldeploy", "result": "failure", "reason": "bad_password",
		"actor": "amy", "ip": "127.0.0.1", "ua": "tester/1", "method": "POST", "path": "/login", "request_id": rid} {
		if ev[k] != want {
			t.Errorf("%s = %v, want %v", k, ev[k], want)
		}
	}
	if d, _ := ev["detail"].(map[string]any); d["method"] != "form" {
		t.Errorf("detail = %v", ev["detail"])
	}
	// The same event is in the audit log.
	rows, _ := e.db.Audit(store.AuditQuery{Action: "auth.login"})
	if len(rows) != 1 || rows[0].Result != "failure" || rows[0].Reason != "bad_password" || rows[0].RequestID != rid {
		t.Errorf("audit row: %+v", rows)
	}
	// Success is INFO; an invalid name is logged quoted, not as the actor.
	e.login("amy", "user-pass-2026x")
	if ok := log.find("auth.login", func(m map[string]any) bool { return m["result"] == "success" }); len(ok) != 1 || ok[0]["level"] != "INFO" || ok[0]["session"] == nil {
		t.Errorf("success event: %v", ok)
	}
	e.tryLogin("Bad Name\n<script>", "x")
	bad := log.find("auth.login", func(m map[string]any) bool { return m["actor"] == "<invalid>" })
	if len(bad) != 1 || bad[0]["actor_raw"] != `"bad name\n<script>"` {
		t.Errorf("invalid name: %v", bad)
	}
}

func TestLoginLockoutRace(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	// Many wrong logins at once, all from one address, with different names:
	// no more than the address limit may reach the password check.
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			e.tryLogin("nobody"+string(rune('a'+i)), "wrong-one")
		}(i)
	}
	wg.Wait()
	checked := log.find("auth.login", func(m map[string]any) bool { return m["reason"] == "unknown_user" })
	if len(checked) > ipRule.limit {
		t.Errorf("%d passwords checked, limit %d", len(checked), ipRule.limit)
	}
	if len(log.find("auth.lockout", nil)) == 0 {
		t.Error("no lockout event")
	}
	// The address is locked, even with the right password.
	if loc := e.tryLogin("amy", "user-pass-2026x"); loc != "/?login=locked" {
		t.Errorf("locked address logged in: %s", loc)
	}
}

func TestUserLockout(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	for i := 0; i < userIPRule.limit; i++ {
		e.tryLogin("amy", "wrong-one")
	}
	if loc := e.tryLogin("amy", "user-pass-2026x"); loc != "/?login=locked" {
		t.Errorf("locked user logged in: %s", loc)
	}
	if l := log.find("auth.lockout", func(m map[string]any) bool { return m["detail"].(map[string]any)["scope"] == "user_ip" }); len(l) != 1 {
		t.Errorf("lockout events: %v", l)
	}
	// Another account from the same address still works: 6 failures < 10.
	e.login("boss", "admin-pass-2026x")
	// Basic auth goes through the same lockout.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/me", nil)
	req.SetBasicAuth("amy", "user-pass-2026x")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
		t.Errorf("basic auth of a locked user: %v %v", res.StatusCode, err)
	}
	if l := log.find("auth.login", func(m map[string]any) bool {
		return m["reason"] == "locked_out" && m["detail"].(map[string]any)["method"] == "basic"
	}); len(l) != 1 {
		t.Errorf("basic lockout not logged: %v", l)
	}
}

func TestPasswordChangeLockout(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	c := e.login("amy", "user-pass-2026x")
	for i := 0; i < passwordRule.limit; i++ {
		if code, _ := e.json(c, "POST", "/api/account/password", `{"current":"wrong-one","new":"new-pass-2026xy"}`); code != 422 {
			t.Fatalf("wrong current password: %d", code)
		}
	}
	if code, _ := e.json(c, "POST", "/api/account/password", `{"current":"user-pass-2026x","new":"new-pass-2026xy"}`); code != 429 {
		t.Errorf("after %d wrong passwords: %d", passwordRule.limit, code)
	}
	if l := log.find("account.password_change", func(m map[string]any) bool { return m["result"] == "failure" }); len(l) != passwordRule.limit+1 {
		t.Errorf("%d failure events", len(l))
	}
	if u, _ := e.db.Authenticate("amy", "user-pass-2026x"); u == nil {
		t.Error("password changed while locked")
	}
}

func TestIdleSessionAndCookie(t *testing.T) {
	e := setup(t, true)
	e.s.S.SessionIdle = time.Second
	e.s.S.PublicURL = "https://lab.example.net"
	res, _ := e.do(e.client(), "POST", "/login", url.Values{"username": {"amy"}, "password": {"user-pass-2026x"}}.Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	var cookie *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == Cookie {
			cookie = c
		}
	}
	if cookie == nil || !cookie.Secure || cookie.MaxAge != int(store.SessionTTL/time.Second) {
		t.Fatalf("cookie = %+v", cookie)
	}
	get := func() int {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/me", nil)
		req.AddCookie(&http.Cookie{Name: Cookie, Value: cookie.Value})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := get(); code != 200 {
		t.Fatalf("fresh session: %d", code)
	}
	time.Sleep(2100 * time.Millisecond)
	if code := get(); code != 401 {
		t.Errorf("idle session: %d", code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := setup(t, true)
	res, body := e.do(e.client(), "GET", "/", "", nil)
	for _, h := range []string{"Permissions-Policy", "Cross-Origin-Opener-Policy", "Cross-Origin-Resource-Policy", "X-Request-ID"} {
		if res.Header.Get(h) == "" {
			t.Errorf("no %s", h)
		}
	}
	if res.Header.Get("Strict-Transport-Security") != "" {
		t.Error("HSTS without https")
	}
	if strings.Contains(body, "vuldeploy "+Version) || strings.Contains(body, "v"+Version+"<") {
		t.Error("version shown on the login page")
	}
	res, _ = e.do(e.client(), "GET", "/api/me", "", nil)
	if res.Header.Get("Content-Security-Policy") != jsonCSP {
		t.Errorf("JSON CSP = %q", res.Header.Get("Content-Security-Policy"))
	}
}

func TestMemoryZeroRejected(t *testing.T) {
	e := setup(t, true)
	for _, who := range [][2]string{{"boss", "admin-pass-2026x"}, {"amy", "user-pass-2026x"}} {
		c := e.login(who[0], who[1])
		for _, mem := range []string{"0", "5m", "1k"} {
			code, out := e.json(c, "POST", "/api/actions/up", `{"envs":["1"],"memory":"`+mem+`"}`)
			if code != 422 || !strings.Contains(out["error"].(string), "6m") {
				t.Errorf("%s memory %s: %d %v", who[0], mem, code, out)
			}
		}
	}
	admin := e.login("boss", "admin-pass-2026x")
	amy, _ := e.db.UserByName("amy")
	if code, _ := e.json(admin, "PATCH", "/api/admin/users/"+strconvI(amy.ID), `{"memory":"0"}`); code != 422 {
		t.Errorf("quota memory 0: %d", code)
	}
	if code, _ := e.json(admin, "PATCH", "/api/admin/users/"+strconvI(amy.ID), `{"memory":"512m"}`); code != 200 {
		t.Errorf("quota memory 512m: %d", code)
	}
}

func TestHistoryHidesHiddenLabs(t *testing.T) {
	e := setup(t, true)
	amy, _ := e.db.UserByName("amy")
	_ = e.db.Record(store.Event{User: "amy", UserID: amy.ID, Action: "lab.deploy_hidden", Target: "mystery-ab12", Detail: "env=redis/unacc"})
	_ = e.db.Record(store.Event{User: "amy", UserID: amy.ID, Action: "lab.stop", Target: "mystery-ab12", Detail: "error=redis-1 failed",
		Extra: []byte(`{"hidden":true,"env":"redis/unacc"}`)})
	_ = e.db.Record(store.Event{User: "amy", UserID: amy.ID, Action: "lab.stop", Target: "[1] a/b", Detail: "by=me"})
	c := e.login("amy", "user-pass-2026x")
	_, text := e.do(c, "GET", "/api/history", "", nil)
	if strings.Contains(text, "redis") {
		t.Errorf("history gives a hidden lab away: %s", text)
	}
	if !strings.Contains(text, "by=me") {
		t.Errorf("history lost a visible detail: %s", text)
	}
}

func TestJobLimitAndOwnership(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	amy, _ := e.db.UserByName("amy")
	release := make(chan struct{})
	defer close(release)
	var ids []int64
	for i := 0; i < MaxUserJobs; i++ {
		j, err := e.s.Jobs.Run(jobs.Spec{UserID: amy.ID, User: "amy", Title: "wait"}, func(ctx context.Context, out *jobs.Output) error {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	c := e.login("amy", "user-pass-2026x")
	if code, out := e.json(c, "POST", "/api/actions/destroy", `{}`); code != 429 || !strings.Contains(out["error"].(string), "too many jobs") {
		t.Errorf("past the job limit: %d %v", code, out)
	}
	if len(log.find("job.rejected", func(m map[string]any) bool { return m["reason"] == "user_limit" })) != 1 {
		t.Error("no job.rejected event")
	}
	// A job of another account with the same ID (a deleted user's) is not hers.
	other, _ := e.s.Jobs.Run(jobs.Spec{UserID: amy.ID, User: "old-amy", Title: "old"}, func(ctx context.Context, out *jobs.Output) error { return nil })
	if code, _ := e.json(c, "GET", "/api/jobs/"+strconvI(other.ID), ""); code != 404 {
		t.Errorf("another account's job: %d", code)
	}
	if code, _ := e.json(c, "GET", "/api/jobs/"+strconvI(ids[0]), ""); code != 200 {
		t.Errorf("own job: %d", code)
	}
	if l := log.find("authz.denied", func(m map[string]any) bool { return m["reason"] == "not_owner" }); len(l) != 1 {
		t.Errorf("authz events: %v", l)
	}
}

func strconvI(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestContain(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	amy, _ := e.db.UserByName("amy")
	user := e.login("amy", "user-pass-2026x")
	started := make(chan struct{})
	job, _ := e.s.Jobs.Run(jobs.Spec{UserID: amy.ID, User: "amy", Title: "slow"}, func(ctx context.Context, out *jobs.Output) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	<-started
	admin := e.login("boss", "admin-pass-2026x")
	id := strconvI(amy.ID)

	// Admins only, and same origin only.
	if code, _ := e.json(user, "POST", "/api/admin/users/"+id+"/contain", ""); code != 403 {
		t.Errorf("user contains: %d", code)
	}
	res, _ := e.do(admin, "POST", "/api/admin/users/"+id+"/contain", "", map[string]string{"Origin": "http://evil.example"})
	if res.StatusCode != 403 {
		t.Errorf("cross-origin contain: %d", res.StatusCode)
	}
	if u, _ := e.db.User(amy.ID); u.Disabled {
		t.Fatal("contained by a refused request")
	}

	code, out := e.json(admin, "POST", "/api/admin/users/"+id+"/contain", "")
	if code != 200 || out["sessions"].(float64) < 1 || out["jobs"].(float64) != 1 {
		t.Fatalf("contain: %d %v", code, out)
	}
	if u, _ := e.db.User(amy.ID); !u.Disabled {
		t.Error("not disabled")
	}
	if code, _ := e.json(user, "GET", "/api/me", ""); code != 401 {
		t.Errorf("contained user's session: %d", code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, _, _ := e.s.Jobs.Get(job.ID, 0)
		if j.Status == jobs.Cancelled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job not cancelled: %s", j.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if l := log.find("user.contain", nil); len(l) != 1 || l[0]["target"] != "amy" {
		t.Errorf("contain events: %v", l)
	}
	// Self and the last admin are refused.
	boss, _ := e.db.UserByName("boss")
	if code, _ := e.json(admin, "POST", "/api/admin/users/"+strconvI(boss.ID)+"/contain", ""); code != 422 {
		t.Errorf("contain self: %d", code)
	}
}

func TestAdminSessionEndpoints(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	amy, _ := e.db.UserByName("amy")
	user := e.login("amy", "user-pass-2026x")
	admin := e.login("boss", "admin-pass-2026x")
	id := strconvI(amy.ID)
	if code, _ := e.json(user, "GET", "/api/admin/users/"+id+"/sessions", ""); code != 403 {
		t.Errorf("user lists sessions: %d", code)
	}
	res, text := e.do(admin, "GET", "/api/admin/users/"+id+"/sessions", "", nil)
	var list []store.Session
	_ = json.Unmarshal([]byte(text), &list)
	if res.StatusCode != 200 || len(list) != 1 {
		t.Fatalf("sessions: %d %s", res.StatusCode, text)
	}
	path := "/api/admin/users/" + id + "/sessions/" + list[0].ID
	if code, _ := e.json(user, "DELETE", path, ""); code != 403 {
		t.Errorf("user revokes: %d", code)
	}
	res, _ = e.do(admin, "DELETE", path, "", map[string]string{"Origin": "http://evil.example"})
	if res.StatusCode != 403 {
		t.Errorf("cross-origin revoke: %d", res.StatusCode)
	}
	if len(log.find("http.csrf_rejected", nil)) == 0 {
		t.Error("no csrf event")
	}
	if code, _ := e.json(admin, "DELETE", path, ""); code != 200 {
		t.Errorf("revoke: %d", code)
	}
	if code, _ := e.json(user, "GET", "/api/me", ""); code != 401 {
		t.Errorf("revoked session: %d", code)
	}
	if l := log.find("session.revoke", nil); len(l) != 1 {
		t.Errorf("revoke events: %v", l)
	}
}

func TestAuditExport(t *testing.T) {
	e := setup(t, true)
	user := e.login("amy", "user-pass-2026x")
	admin := e.login("boss", "admin-pass-2026x")
	if code, _ := e.json(user, "GET", "/api/admin/audit/export", ""); code != 403 {
		t.Errorf("user export: %d", code)
	}
	res, text := e.do(admin, "GET", "/api/admin/audit/export?format=jsonl&since=0", "", nil)
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("export: %d %v", res.StatusCode, res.Header)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	var first store.Event
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil || first.Action != "auth.login" {
		t.Errorf("first line: %s", lines[0])
	}
	res, _ = e.do(admin, "GET", "/api/admin/audit/export?format=csv", "", nil)
	if res.StatusCode != 422 {
		t.Errorf("csv: %d", res.StatusCode)
	}
	if ev, _ := e.db.Audit(store.AuditQuery{Action: "audit.export"}); len(ev) != 1 {
		t.Errorf("export not audited: %d", len(ev))
	}
	// Filters of the audit page.
	code, _ := e.json(admin, "GET", "/api/admin/audit?ip=127.0.0.1&result=success&since=1&until=99999999999", "")
	if code != 200 {
		t.Errorf("filters: %d", code)
	}
	if code, _ := e.json(admin, "GET", "/api/admin/audit?since=yesterday", ""); code != 422 {
		t.Errorf("bad since: %d", code)
	}
}

func TestRedact(t *testing.T) {
	e := setup(t, true)
	state := e.s.S.StateDir
	got := e.s.redact("open " + state + "/projects/x: denied; " + state + "x/y; " + state)
	if strings.Contains(got, state+"/") || !strings.Contains(got, "<state>/projects/x") || strings.Contains(got, "<state>x") ||
		!strings.HasSuffix(got, "<state>") {
		t.Errorf("redact = %q", got)
	}
}
