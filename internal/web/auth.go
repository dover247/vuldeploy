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

// A rule limits failed passwords for a key. A hard rule locks the key for
// lock after limit failures within window. A soft rule (lock = 0) never
// locks: past limit failures each attempt is delayed instead.
type rule struct {
	scope        string // for the log: ip, user_ip, user or password
	limit        int
	window, lock time.Duration
}

func (r rule) soft() bool { return r.lock == 0 }

var (
	// One address, whatever names it tries.
	ipRule = rule{"ip", 10, 5 * time.Minute, 5 * time.Minute}
	// One account from one address: a stranger who guesses only locks
	// themselves out of that account, not its owner.
	userIPRule = rule{"user_ip", 5, 15 * time.Minute, 15 * time.Minute}
	// One account from anywhere: a guessing campaign spread over many
	// addresses slows down, but the right password still gets in.
	userRule = rule{"user", 20, 15 * time.Minute, 0}
	// Password changes by a logged-in user: only the session holder can
	// trip it, so it locks.
	passwordRule = rule{"password", 5, 15 * time.Minute, 15 * time.Minute}
)

// maxWindow is the longest rule window.
const maxWindow = 15 * time.Minute

// maxTracked bounds the maps of addresses and names the server tracks.
const maxTracked = 10000

var (
	// failDelay slows down every failed login.
	failDelay = time.Second
	// throttleBase and throttleMax bound the delay of a soft rule: it
	// doubles with each failure past the limit.
	throttleBase = time.Second
	throttleMax  = 15 * time.Second
	// lockWait is how long a check waits for others in progress on the same
	// key before it gives up as locked out.
	lockWait = 15 * time.Second
)

type counter struct {
	fails   []time.Time
	pending int // checks in progress: they may fail too
	until   time.Time
}

// lockout counts failed passwords by key. A check reserves its place
// before the password is checked, so concurrent attempts cannot get past
// a limit; a check that would go past it waits for the others to finish.
// Only failed checks count, so many correct requests at once are fine.
type lockout struct {
	mu      sync.Mutex
	m       map[string]*counter
	changed chan struct{} // closed and replaced when a check ends
}

func newLockout() *lockout {
	return &lockout{m: map[string]*counter{}, changed: make(chan struct{})}
}

type lockKey struct {
	key  string
	rule rule
}

func loginKeys(ip, name string) []lockKey {
	if len(name) > 64 {
		name = name[:64]
	}
	return []lockKey{{"ip:" + ip, ipRule}, {"user_ip:" + name + "|" + ip, userIPRule}, {"user:" + name, userRule}}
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
		if c.pending == 0 && now.After(c.until) && (len(c.fails) == 0 || now.Sub(c.fails[len(c.fails)-1]) > maxWindow) {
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

// throttle is the delay of a soft rule with n failures in its window.
func throttle(n, limit int) time.Duration {
	if n < limit {
		return 0
	}
	d := throttleBase << min(n-limit, 10)
	return min(d, throttleMax)
}

// begin reserves an attempt. It returns the scope that is locked out, or
// "" and how long to wait before checking the password.
func (l *lockout) begin(keys []lockKey) (string, time.Duration) {
	deadline := time.Now().Add(lockWait)
	for {
		l.mu.Lock()
		now := time.Now()
		busy := ""
		for _, k := range keys {
			if k.rule.soft() {
				continue
			}
			c := l.get(k, now)
			if now.Before(c.until) || len(c.fails) >= k.rule.limit {
				l.mu.Unlock()
				return k.rule.scope, 0
			}
			if busy == "" && len(c.fails)+c.pending >= k.rule.limit {
				busy = k.rule.scope
			}
		}
		if busy == "" {
			var delay time.Duration
			for _, k := range keys {
				c := l.get(k, now)
				if k.rule.soft() {
					delay = max(delay, throttle(len(c.fails), k.rule.limit))
				} else {
					c.pending++
				}
			}
			l.mu.Unlock()
			return "", delay
		}
		// Checks in progress may use up the limit: wait for one to end.
		changed := l.changed
		l.mu.Unlock()
		wait := time.Until(deadline)
		if wait <= 0 {
			return busy, 0
		}
		t := time.NewTimer(wait)
		select {
		case <-changed:
		case <-t.C:
		}
		t.Stop()
	}
}

// limitHit is a rule that a failure has just tripped.
type limitHit struct {
	rule     rule
	failures int
}

// end releases a reservation and records the outcome; it returns the rules
// that this failure tripped.
func (l *lockout) end(keys []lockKey, failed bool) []limitHit {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	var hits []limitHit
	for _, k := range keys {
		c := l.get(k, now)
		if !k.rule.soft() {
			c.pending = max(0, c.pending-1)
		}
		switch {
		case failed:
			c.fails = append(c.fails, now)
			if len(c.fails) < k.rule.limit {
				break
			}
			if k.rule.soft() {
				if len(c.fails) == k.rule.limit {
					hits = append(hits, limitHit{k.rule, len(c.fails)})
				}
			} else if !now.Before(c.until) {
				c.until = now.Add(k.rule.lock)
				hits = append(hits, limitHit{k.rule, len(c.fails)})
			}
		case k.rule.scope == userIPRule.scope:
			c.fails = nil // the owner got in from here; the address keeps its count
		}
	}
	close(l.changed)
	l.changed = make(chan struct{})
	return hits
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
	ip := clientIP(r)
	fail := func(reason string) {
		s.event(r, Event{Name: event, Result: Failure, Reason: reason, Actor: actor, ActorRaw: raw,
			Detail: map[string]any{"method": method}})
		time.Sleep(failDelay)
	}
	scope, delay := s.lock.begin(keys)
	if scope != "" {
		if !s.rateLimited("ratelimit:"+scope+":"+ip+":"+name, time.Minute) {
			s.event(r, Event{Name: "ratelimit.hit", Result: Denied, Reason: "locked_out", Actor: actor, ActorRaw: raw,
				Detail: map[string]any{"scope": scope, "method": method}})
		}
		// Refused attempts cost nothing to send: every one goes to standard
		// output, but the audit log gets one row per address and name a
		// minute, with the number left out since the last one.
		ev := Event{Name: event, Result: Failure, Reason: "locked_out", Actor: actor, ActorRaw: raw,
			Detail: map[string]any{"method": method, "scope": scope}}
		if first, skipped := s.sample("locked:"+event+":"+ip+":"+name, time.Minute); !first {
			ev.StdoutOnly = true
		} else if skipped > 0 {
			ev.Detail["suppressed"] = skipped
		}
		s.event(r, ev)
		time.Sleep(failDelay)
		return nil, "locked_out"
	}
	if delay > 0 {
		time.Sleep(delay)
	}
	u, err := s.checkPassword(name, password)
	if err != nil {
		var ae *store.AuthError
		reason := "error"
		if errors.As(err, &ae) {
			reason = ae.Reason
		}
		for _, hit := range s.lock.end(keys, true) {
			ev := Event{Name: "auth.lockout", Result: Denied, Reason: "too_many_failures", Actor: actor, ActorRaw: raw,
				Detail: map[string]any{"scope": hit.rule.scope, "method": method, "failures": hit.failures}}
			if hit.rule.soft() {
				ev.Name = "auth.throttle"
			}
			s.event(r, ev)
		}
		fail(reason)
		return nil, reason
	}
	s.lock.end(keys, false)
	return u, ""
}

// secure reports whether the client uses HTTPS, so cookies get the Secure
// flag and responses HSTS: over TLS, through a trusted proxy that says
// X-Forwarded-Proto: https, or when public_url is an https:// address.
func (s *Server) secure(r *http.Request) bool {
	return r.TLS != nil || infoOf(r).https || strings.HasPrefix(strings.ToLower(s.S.PublicURL), "https://")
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
