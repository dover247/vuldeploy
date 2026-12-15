package web

// Logins: the lockout, password checks, sessions and the login form.

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dover247/vuldeploy/internal/store"
)

// A rule locks a key for lock after limit failures within window.
type rule struct {
	scope        string // ip or user, for the log
	limit        int
	window, lock time.Duration
}

var (
	ipRule   = rule{"ip", 10, 5 * time.Minute, 5 * time.Minute}
	userRule = rule{"user", 5, 15 * time.Minute, 15 * time.Minute}
)

// maxTracked bounds the maps of addresses and names the server tracks.
const maxTracked = 10000

// failDelay slows down every failed login.
var failDelay = time.Second

type counter struct {
	fails   []time.Time
	pending int // checks in progress: they may fail too
	until   time.Time
}

// lockout counts failed logins by address and by username. A check
// reserves its place before the password is checked, so concurrent
// attempts cannot get past the limit.
type lockout struct {
	mu sync.Mutex
	m  map[string]*counter
}

type lockKey struct {
	key  string
	rule rule
}

func loginKeys(ip, name string) []lockKey {
	if len(name) > 64 {
		name = name[:64]
	}
	return []lockKey{{"ip:" + ip, ipRule}, {"user:" + name, userRule}}
}

func (l *lockout) get(k lockKey, now time.Time) *counter {
	c := l.m[k.key]
	if c == nil {
		if len(l.m) >= maxTracked {
			l.prune(now)
		}
		c = &counter{}
		l.m[k.key] = c
	}
	cut := now.Add(-k.rule.window)
	i := 0
	for i < len(c.fails) && !c.fails[i].After(cut) {
		i++
	}
	c.fails = c.fails[i:]
	return c
}

// prune forgets idle keys; called with l.mu held.
func (l *lockout) prune(now time.Time) {
	for k, c := range l.m {
		if c.pending == 0 && now.After(c.until) && (len(c.fails) == 0 || now.Sub(c.fails[len(c.fails)-1]) > userRule.window) {
			delete(l.m, k)
		}
	}
	// Still full: an attack from many addresses. Forget the oldest half
	// rather than grow without bound.
	for k, c := range l.m {
		if len(l.m) < maxTracked/2 {
			break
		}
		if c.pending == 0 {
			delete(l.m, k)
		}
	}
}

// begin reserves an attempt; it returns the scope that is locked out, or "".
func (l *lockout) begin(keys []lockKey) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for _, k := range keys {
		c := l.get(k, now)
		if now.Before(c.until) || len(c.fails)+c.pending >= k.rule.limit {
			return k.rule.scope
		}
	}
	for _, k := range keys {
		l.get(k, now).pending++
	}
	return ""
}

// end releases a reservation and records the outcome; it returns the scopes
// that this failure locked.
func (l *lockout) end(keys []lockKey, failed bool) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	var locked []string
	for _, k := range keys {
		c := l.get(k, now)
		c.pending = max(0, c.pending-1)
		switch {
		case failed:
			c.fails = append(c.fails, now)
			if len(c.fails) >= k.rule.limit && !now.Before(c.until) {
				c.until = now.Add(k.rule.lock)
				locked = append(locked, k.rule.scope)
			}
		case k.rule.scope == "user":
			c.fails = nil // the name's owner got in; the address keeps its count
		}
	}
	return locked
}

// checkPassword runs a bcrypt check; at most one per CPU run at once so a
// flood of logins cannot take the whole machine.
func (s *Server) checkPassword(name, password string) (*store.User, error) {
	s.bcrypt <- struct{}{}
	defer func() { <-s.bcrypt }()
	return s.DB.Authenticate(name, password)
}

// authenticate checks a login with the lockout, records failures and slows
// them down. keys are the lockout keys; event is the event name.
func (s *Server) authenticate(r *http.Request, keys []lockKey, name, password, event, method string) (*store.User, string) {
	actor, raw := actorName(name)
	fail := func(reason string) {
		s.event(r, Event{Name: event, Result: Failure, Reason: reason, Actor: actor, ActorRaw: raw,
			Detail: map[string]any{"method": method}})
		time.Sleep(failDelay)
	}
	if scope := s.lock.begin(keys); scope != "" {
		if !s.rateLimited("ratelimit:"+scope+":"+clientIP(r)+":"+name, time.Minute) {
			s.event(r, Event{Name: "ratelimit.hit", Result: Denied, Reason: "locked_out", Actor: actor, ActorRaw: raw,
				Detail: map[string]any{"scope": scope, "method": method}})
		}
		fail("locked_out")
		return nil, "locked_out"
	}
	u, err := s.checkPassword(name, password)
	if err != nil {
		var ae *store.AuthError
		reason := "error"
		if errors.As(err, &ae) {
			reason = ae.Reason
		}
		for _, scope := range s.lock.end(keys, true) {
			s.event(r, Event{Name: "auth.lockout", Result: Denied, Reason: "too_many_failures", Actor: actor, ActorRaw: raw,
				Detail: map[string]any{"scope": scope, "method": method}})
		}
		fail(reason)
		return nil, reason
	}
	s.lock.end(keys, false)
	return u, ""
}

// secure reports whether cookies need the Secure flag.
func (s *Server) secure(r *http.Request) bool {
	return r.TLS != nil || strings.HasPrefix(strings.ToLower(s.S.PublicURL), "https://")
}

func (s *Server) setSession(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{Name: Cookie, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(store.SessionTTL / time.Second), Secure: s.secure(r)})
}

// currentUser returns the logged-in user from the session cookie or HTTP
// Basic credentials, or nil, and notes them in the request's info.
func (s *Server) currentUser(r *http.Request) *store.User {
	info := infoOf(r)
	if info.user != nil {
		return info.user
	}
	ip := clientIP(r)
	if name, pass, ok := r.BasicAuth(); ok {
		name = strings.ToLower(strings.TrimSpace(name))
		u, _ := s.authenticate(r, loginKeys(ip, name), name, pass, "auth.login", "basic")
		if u == nil {
			return nil
		}
		info.user = u
		// A script sends its password with every request: log it once in a while.
		if !s.rateLimited("basic:"+u.Username+":"+ip, 10*time.Minute) {
			s.event(r, Event{Name: "auth.login", Detail: map[string]any{"method": "basic"}})
		}
		return u
	}
	c, err := r.Cookie(Cookie)
	if err != nil {
		return nil
	}
	u, sess, err := s.DB.Session(c.Value, s.S.SessionIdle)
	if err != nil {
		return nil
	}
	info.user, info.session = u, sess.ID
	if sess.IP != ip {
		_ = s.DB.SetSessionIP(c.Value, ip)
		s.event(r, Event{Name: "auth.session_ip_change", Detail: map[string]any{"from": sess.IP, "to": ip}})
	}
	return u
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "cross-origin request")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		redirect(w, "/?login=failed")
		return
	}
	ip := clientIP(r)
	name := strings.ToLower(strings.TrimSpace(r.PostForm.Get("username")))
	u, reason := s.authenticate(r, loginKeys(ip, name), name, r.PostForm.Get("password"), "auth.login", "form")
	if u == nil {
		if reason == "locked_out" {
			redirect(w, "/?login=locked")
		} else {
			redirect(w, "/?login=failed")
		}
		return
	}
	token, err := s.DB.CreateSession(u.ID, ip, r.UserAgent())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	info := infoOf(r)
	info.user = u
	if _, sess, err := s.DB.Session(token, 0); err == nil {
		info.session = sess.ID
	}
	s.event(r, Event{Name: "auth.login", Detail: map[string]any{"method": "form"}})
	s.setSession(w, r, token)
	redirect(w, "/")
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "cross-origin request")
		return
	}
	if c, err := r.Cookie(Cookie); err == nil {
		if u, sess, err := s.DB.Session(c.Value, 0); err == nil {
			info := infoOf(r)
			info.user, info.session = u, sess.ID
			s.event(r, Event{Name: "auth.logout"})
		}
		_ = s.DB.DeleteSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: Cookie, Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: -1, Secure: s.secure(r)})
	redirect(w, "/")
}
