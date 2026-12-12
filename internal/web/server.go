// Package web is the vuldeploy platform: a JSON API and a single-page front
// end for several users, each with their own range.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dover247/vuldeploy/internal/catalog"
	"github.com/dover247/vuldeploy/internal/compose"
	"github.com/dover247/vuldeploy/internal/config"
	"github.com/dover247/vuldeploy/internal/docker"
	"github.com/dover247/vuldeploy/internal/jobs"
	"github.com/dover247/vuldeploy/internal/lab"
	"github.com/dover247/vuldeploy/internal/store"
	"github.com/dover247/vuldeploy/internal/vulhub"
)

//go:embed static
var staticFiles embed.FS

// Version is set by the main package.
var Version = "dev"

// Cookie holds the session token.
const Cookie = "vuldeploy_session"

// Failed logins allowed per address within lockoutWindow.
const (
	maxFailures   = 10
	lockoutWindow = 5 * time.Minute
	maxBody       = 256 << 10
)

var securityHeaders = map[string]string{
	"X-Content-Type-Options": "nosniff",
	// Not "no-referrer": with it browsers send "Origin: null" on POSTs,
	// which the cross-origin check must refuse.
	"Referrer-Policy": "same-origin",
	"X-Frame-Options": "DENY",
	"Cache-Control":   "no-store",
}

const pageCSP = "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Server is the web platform.
type Server struct {
	S    *config.Settings
	E    *lab.Engine
	DB   *store.Store
	Jobs *jobs.Runner
	Log  *log.Logger

	mu         sync.Mutex
	failures   map[string][]time.Time
	joined     map[string]bool // range networks the lab proxy joined
	secret     []byte          // signs lab cookies
	setupUntil time.Time       // the first admin can be created until then
	setupMu    sync.Mutex      // serializes creating the first admin
	mux        *http.ServeMux
}

// New builds a server.
func New(s *config.Settings, e *lab.Engine, db *store.Store) *Server {
	srv := &Server{S: s, E: e, DB: db, Jobs: jobs.NewRunner(s.Jobs),
		Log: log.New(os.Stderr, "", log.LstdFlags), failures: map[string][]time.Time{},
		joined: map[string]bool{}, secret: randomBytes(32)}
	if n, err := db.CountUsers(); err == nil && n == 0 {
		srv.setupUntil = time.Now().Add(SetupWindow)
	}
	srv.routes()
	return srv
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler { return s.mux }

// Run serves until ctx is cancelled.
func (s *Server) Run(ctx context.Context, listen string) error {
	hs := &http.Server{Addr: listen, Handler: s.mux, ReadHeaderTimeout: 10 * time.Second,
		ErrorLog: log.New(io.Discard, "", 0)}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return lab.Errorf("cannot listen on %s: %v", listen, err)
	}
	go s.background(ctx)
	if s.S.LabListen != "" {
		labSrv := &http.Server{Addr: s.S.LabListen, Handler: s.LabHandler(), ReadHeaderTimeout: 10 * time.Second,
			ErrorLog: log.New(io.Discard, "", 0)}
		labLn, err := net.Listen("tcp", s.S.LabListen)
		if err != nil {
			return lab.Errorf("cannot listen on %s (lab_listen): %v", s.S.LabListen, err)
		}
		go func() { _ = labSrv.Serve(labLn) }()
		go func() { <-ctx.Done(); _ = labSrv.Close() }()
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(shutdown)
	}()
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Responses ---------------------------------------------------------------

func setHeaders(w http.ResponseWriter) {
	for k, v := range securityHeaders {
		w.Header().Set(k, v)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	setHeaders(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, format string, args ...any) {
	writeJSON(w, status, map[string]string{"error": fmt.Sprintf(format, args...)})
}

// fail maps an error to a status code.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ue *lab.UserError
	var ce *catalog.Error
	var co *compose.Error
	var ie *store.InputError
	var de *docker.Error
	var ve *vulhub.Error
	switch {
	case errors.As(err, &ue), errors.As(err, &ce), errors.As(err, &co), errors.As(err, &ie):
		writeErr(w, http.StatusUnprocessableEntity, "%s", err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case errors.As(err, &de), errors.As(err, &ve):
		writeErr(w, http.StatusBadGateway, "%s", err.Error())
	default:
		s.Log.Printf("error serving %s %s: %v", r.Method, r.URL.Path, err)
		writeErr(w, http.StatusInternalServerError, "internal error; see the server log")
	}
}

func readJSON(r *http.Request, v any) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return &lab.UserError{Msg: "send JSON (Content-Type: application/json)"}
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return &lab.UserError{Msg: "invalid JSON: " + err.Error()}
	}
	return nil
}

// Request checks ----------------------------------------------------------

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// sameOrigin refuses cross-site POSTs. Browsers send Sec-Fetch-Site on
// HTTPS and Origin on POSTs; a missing Origin means a non-browser client,
// which has no cookie to abuse. "Origin: null" is refused.
func (s *Server) sameOrigin(r *http.Request) bool {
	// Sec-Fetch-Site is set by the browser and cannot be forged by a page,
	// so it settles the question even when privacy settings send Origin: null.
	switch site := r.Header.Get("Sec-Fetch-Site"); site {
	case "same-origin", "none":
		return true
	case "":
	default:
		s.Log.Printf("%s cross-origin %s refused: Sec-Fetch-Site %s", clientIP(r), r.Method, site)
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host != r.Host {
		s.Log.Printf("%s cross-origin %s refused: Origin %q, Host %q", clientIP(r), r.Method, origin, r.Host)
		return false
	}
	return true
}

func (s *Server) lockedOut(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cut := time.Now().Add(-lockoutWindow)
	var recent []time.Time
	for _, t := range s.failures[ip] {
		if t.After(cut) {
			recent = append(recent, t)
		}
	}
	s.failures[ip] = recent
	return len(recent) >= maxFailures
}

func (s *Server) loginFailed(ip string) {
	s.mu.Lock()
	s.failures[ip] = append(s.failures[ip], time.Now())
	s.mu.Unlock()
}

func (s *Server) loginSucceeded(ip string) {
	s.mu.Lock()
	delete(s.failures, ip)
	s.mu.Unlock()
}

// currentUser returns the logged-in user from the session cookie or HTTP
// Basic credentials, or nil.
func (s *Server) currentUser(r *http.Request) *store.User {
	if name, pass, ok := r.BasicAuth(); ok {
		ip := clientIP(r)
		if s.lockedOut(ip) {
			return nil
		}
		u, err := s.DB.Authenticate(name, pass)
		if err != nil {
			s.loginFailed(ip)
			return nil
		}
		s.loginSucceeded(ip)
		return u
	}
	c, err := r.Cookie(Cookie)
	if err != nil {
		return nil
	}
	u, err := s.DB.SessionUser(c.Value)
	if err != nil {
		return nil
	}
	return u
}

type handler func(w http.ResponseWriter, r *http.Request, u *store.User)

// auth wraps an API handler: login required, same-origin POSTs.
func (s *Server) auth(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		u := s.currentUser(r)
		if u == nil {
			writeErr(w, http.StatusUnauthorized, "log in first")
			return
		}
		// Pages of the lab port share this host: refuse their reads too.
		if site := r.Header.Get("Sec-Fetch-Site"); site == "same-site" || site == "cross-site" {
			writeErr(w, http.StatusForbidden, "cross-origin request")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !s.sameOrigin(r) {
			writeErr(w, http.StatusForbidden, "cross-origin request")
			return
		}
		h(w, r, u)
	}
}

// admin wraps an API handler for admins only.
func (s *Server) admin(h handler) http.HandlerFunc {
	return s.auth(func(w http.ResponseWriter, r *http.Request, u *store.User) {
		if !u.IsAdmin() {
			writeErr(w, http.StatusForbidden, "admins only")
			return
		}
		h(w, r, u)
	})
}

func (s *Server) audit(r *http.Request, u *store.User, action, target, detail string) {
	name := ""
	if u != nil {
		name = u.Username
	}
	s.DB.Log(name, clientIP(r), action, target, detail)
}

// Pages and login -----------------------------------------------------------

func (s *Server) routes() {
	m := http.NewServeMux()
	s.mux = m
	m.HandleFunc("GET /{$}", s.page)
	m.HandleFunc("GET /static/{name}", s.static)
	m.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	m.HandleFunc("POST /login", s.login)
	m.HandleFunc("POST /logout", s.logout)
	m.HandleFunc("POST /setup", s.createFirstAdmin)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeErr(w, http.StatusNotFound, "no such endpoint") })
	s.apiRoutes(m)
}

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	mode := "app"
	if s.currentUser(r) == nil {
		mode = "login"
		if n, err := s.DB.CountUsers(); err == nil && n == 0 {
			mode = "setup"
			if !s.SetupOpen() {
				mode = "closed"
			}
		}
	}
	s.serveStatic(w, "index.html", mode)
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	s.serveStatic(w, r.PathValue("name"), "")
}

func (s *Server) serveStatic(w http.ResponseWriter, name, mode string) {
	data, err := fs.ReadFile(staticFiles, "static/"+name)
	if err != nil || strings.Contains(name, "/") {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	kind := "application/octet-stream"
	switch {
	case strings.HasSuffix(name, ".html"):
		kind = "text/html; charset=utf-8"
		data = []byte(strings.ReplaceAll(string(data), "{{MODE}}", mode))
		data = []byte(strings.ReplaceAll(string(data), "{{VERSION}}", Version))
	case strings.HasSuffix(name, ".js"):
		kind = "text/javascript; charset=utf-8"
	case strings.HasSuffix(name, ".css"):
		kind = "text/css; charset=utf-8"
	case strings.HasSuffix(name, ".svg"):
		kind = "image/svg+xml"
	case strings.HasSuffix(name, ".woff2"):
		kind = "font/woff2"
	case strings.HasSuffix(name, ".txt"):
		kind = "text/plain; charset=utf-8"
	}
	setHeaders(w)
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Security-Policy", pageCSP)
	if !strings.HasSuffix(name, ".html") {
		w.Header().Set("Cache-Control", "no-cache")
	}
	_, _ = w.Write(data)
}

func redirect(w http.ResponseWriter, location string) {
	setHeaders(w)
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusSeeOther)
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
	if s.lockedOut(ip) {
		redirect(w, "/?login=locked")
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.PostForm.Get("username")))
	u, err := s.DB.Authenticate(name, r.PostForm.Get("password"))
	if err != nil {
		s.loginFailed(ip)
		s.DB.Log(name, ip, "login-failed", "", "")
		time.Sleep(time.Second)
		redirect(w, "/?login=failed")
		return
	}
	s.loginSucceeded(ip)
	token, err := s.DB.CreateSession(u.ID, ip, r.UserAgent())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.DB.Log(u.Username, ip, "login", "", "")
	http.SetCookie(w, &http.Cookie{Name: Cookie, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(store.SessionTTL / time.Second),
		Secure: r.TLS != nil})
	redirect(w, "/")
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "cross-origin request")
		return
	}
	if c, err := r.Cookie(Cookie); err == nil {
		_ = s.DB.DeleteSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: Cookie, Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
	redirect(w, "/")
}
