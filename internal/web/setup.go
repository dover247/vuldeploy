package web

// First start: with no accounts, the login page becomes a form that
// creates the first admin, as in Portainer. It is open for SetupWindow
// after vuldeploy starts with no accounts; after that, a restart reopens it.

import (
	"crypto/rand"
	"net/http"
	"strings"
	"time"

	"github.com/dover247/vuldeploy/internal/store"
)

// SetupWindow is how long the first-admin form stays open.
const SetupWindow = 15 * time.Minute

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// SetupOpen reports whether the first admin can still be created.
func (s *Server) SetupOpen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.setupUntil)
}

func (s *Server) createFirstAdmin(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "cross-origin request")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		redirect(w, "/?setup=failed")
		return
	}
	ip := clientIP(r)
	name := strings.ToLower(strings.TrimSpace(r.PostForm.Get("username")))
	actor, raw := actorName(name)
	refuse := func(reason string) {
		s.event(r, Event{Name: "setup.attempt", Result: Denied, Reason: reason, Actor: actor, ActorRaw: raw})
	}
	if !s.SetupOpen() {
		refuse("window_closed")
		redirect(w, "/")
		return
	}
	// One admin, even with two forms sent at once.
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if n, err := s.DB.CountUsers(); err != nil || n > 0 {
		refuse("already_configured")
		redirect(w, "/")
		return
	}
	s.bcrypt <- struct{}{}
	u, err := s.DB.CreateUser(name, r.PostForm.Get("password"), store.RoleAdmin, false)
	<-s.bcrypt
	if err != nil {
		s.event(r, Event{Name: "setup.attempt", Result: Failure, Reason: "invalid", Actor: actor, ActorRaw: raw})
		redirect(w, "/?setup=invalid")
		return
	}
	s.mu.Lock()
	s.setupUntil = time.Time{} // done: closed for good
	s.mu.Unlock()
	token, err := s.DB.CreateSession(u.ID, ip, r.UserAgent())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	infoOf(r).user = u
	s.event(r, Event{Name: "setup.first_admin", Target: u.Username})
	s.setSession(w, r, token)
	redirect(w, "/")
}
