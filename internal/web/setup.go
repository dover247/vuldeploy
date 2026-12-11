package web

// First start: with no accounts, the login page becomes a form that
// creates the first admin. It needs a one-time code printed in the server
// log, so only someone with access to the host can claim the platform.

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"net/http"
	"strings"
	"time"

	"github.com/dover247/vuldeploy/internal/store"
)

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func setupCode() string {
	c := strings.ToLower(base32.StdEncoding.EncodeToString(randomBytes(5)))
	return c[:4] + "-" + c[4:]
}

// SetupCode is the code that creates the first admin ("" once one exists).
func (s *Server) SetupCode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setup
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
	if s.lockedOut(ip) {
		redirect(w, "/?login=locked")
		return
	}
	if n, err := s.DB.CountUsers(); err != nil || n > 0 {
		redirect(w, "/")
		return
	}
	code := strings.ToLower(strings.TrimSpace(r.PostForm.Get("code")))
	s.mu.Lock()
	want := s.setup
	ok := want != "" && subtle.ConstantTimeCompare([]byte(code), []byte(want)) == 1
	if ok {
		s.setup = "" // one use, even if creating the account fails below
	}
	s.mu.Unlock()
	if !ok {
		s.loginFailed(ip)
		time.Sleep(time.Second)
		redirect(w, "/?setup=code")
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PostForm.Get("username")))
	u, err := s.DB.CreateUser(name, r.PostForm.Get("password"), store.RoleAdmin, false)
	if err != nil {
		s.mu.Lock()
		s.setup = want // let them fix the name or password
		s.mu.Unlock()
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
