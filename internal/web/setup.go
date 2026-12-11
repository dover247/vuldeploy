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
	if !s.SetupOpen() {
		redirect(w, "/")
		return
	}
	// One admin, even with two forms sent at once.
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if n, err := s.DB.CountUsers(); err != nil || n > 0 {
		redirect(w, "/")
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PostForm.Get("username")))
	u, err := s.DB.CreateUser(name, r.PostForm.Get("password"), store.RoleAdmin, false)
	if err != nil {
		redirect(w, "/?setup=invalid")
		return
	}
	s.DB.Log(u.Username, ip, "user-add", u.Username, "first admin, from the setup page")
	token, err := s.DB.CreateSession(u.ID, ip, r.UserAgent())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: Cookie, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(store.SessionTTL / time.Second),
		Secure: r.TLS != nil})
	redirect(w, "/")
}
