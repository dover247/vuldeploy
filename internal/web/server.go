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
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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

const maxBody = 256 << 10

var securityHeaders = map[string]string{
	"X-Content-Type-Options": "nosniff",
	// Not "no-referrer": with it browsers send "Origin: null" on POSTs,
	// which the cross-origin check must refuse.
	"Referrer-Policy":              "same-origin",
	"X-Frame-Options":              "DENY",
	"Cache-Control":                "no-store",
	"Permissions-Policy":           "camera=(), microphone=(), geolocation=(), payment=(), usb=(), interest-cohort=()",
	"Cross-Origin-Opener-Policy":   "same-origin",
	"Cross-Origin-Resource-Policy": "same-origin",
}

const pageCSP = "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// jsonCSP is for API responses, which are never rendered.
const jsonCSP = "default-src 'none'; frame-ancestors 'none'"

// Server is the web platform.
type Server struct {
	S    *config.Settings
	E    *lab.Engine
	DB   *store.Store
	Jobs *jobs.Runner

	mu         sync.Mutex
	lastEvent  map[string]time.Time // rate limit of noisy events
	samples    map[string]*sampled  // audit rows left out of noisy events
	limiter    *limiter             // API rate limit
	setupUntil time.Time            // the first admin can be created until then
	setupMu    sync.Mutex           // serializes creating the first admin
	lock       *lockout
	bcrypt     chan struct{} // password checks running
	redactRe   *regexp.Regexp
	redactTo   map[string]string
	evMu       sync.Mutex
	events     *slog.Logger
	mux        *http.ServeMux
}

// New builds a server.
func New(s *config.Settings, e *lab.Engine, db *store.Store) *Server {
	srv := &Server{S: s, E: e, DB: db, Jobs: jobs.NewRunner(s.Jobs),
		lastEvent: map[string]time.Time{}, samples: map[string]*sampled{}, lock: newLockout(), limiter: newLimiter(),
		bcrypt: make(chan struct{}, max(1, runtime.NumCPU())),
	}
	srv.redactRe, srv.redactTo = redactor(s)
	srv.Jobs.OnFinish = srv.jobFinished
	if n, err := db.CountUsers(); err == nil && n == 0 {
		srv.setupUntil = time.Now().Add(SetupWindow)
		srv.event(nil, Event{Name: "setup.window_open", Detail: map[string]any{"minutes": int(SetupWindow / time.Minute)}})
	}
	srv.routes()
	return srv
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setHeaders(w)
		r = s.withRequestInfo(r, w)
		if s.secure(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		s.mux.ServeHTTP(w, r)
	})
}

// Run serves until ctx is cancelled.
func (s *Server) Run(ctx context.Context, listen string) error {
	// No WriteTimeout: the audit export streams for as long as it needs.
	hs := &http.Server{Addr: listen, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return lab.Errorf("cannot listen on %s: %v", listen, err)
	}
	s.event(nil, Event{Name: "server.start", Detail: map[string]any{
		"version": Version, "listen": listen, "public_url": s.S.PublicURL, "network": s.S.Network,
		"user_max_labs": s.S.UserMaxLabs, "user_memory": s.S.UserMemory, "lab_ttl": s.S.LabTTL.String(),
		"egress": s.S.Egress, "user_risky_envs": s.S.UserRiskyEnvs, "session_idle": s.S.SessionIdle.String(),
		"audit_retention": s.S.AuditRetention.String(), "setup_open": s.SetupOpen(),
		"trusted_proxies": s.S.Values()["trusted_proxies"],
	}})
	var bg sync.WaitGroup
	bg.Add(1)
	go func() {
		defer bg.Done()
		s.background(ctx)
	}()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		e := Event{Name: "server.stop", Detail: map[string]any{"jobs_cancelled": s.Jobs.Active(0)}}
		if n := s.shutdown(hs); n > 0 {
			e.Result, e.Reason, e.Detail["jobs_unfinished"] = Failure, "jobs_unfinished", n
		}
		s.event(nil, e)
	}()
	err = hs.Serve(ln)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		_ = hs.Close()
		stop, cancel := context.WithTimeout(context.Background(), jobShutdownTimeout)
		defer cancel()
		_ = s.Jobs.Close(stop)
		return err
	}
	// Serve returns as soon as Shutdown starts: wait until requests and jobs
	// are finished, so the caller can close the database.
	<-stopped
	bg.Wait()
	return nil
}

// Shutdown timeouts. Together they stay below the 10 seconds Docker waits
// before it kills a container.
var (
	httpShutdownTimeout = 5 * time.Second
	jobShutdownTimeout  = 8 * time.Second
)

// shutdown drains the HTTP server and stops the jobs at the same time:
// running jobs are cancelled and get jobShutdownTimeout to record what they
// started (see deployOne) and log how they ended. It returns how many jobs
// had not ended by then.
func (s *Server) shutdown(hs *http.Server) int {
	unfinished := 0
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), httpShutdownTimeout)
		defer cancel()
		_ = hs.Shutdown(ctx)
	}()
	go func() {
		defer wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), jobShutdownTimeout)
		defer cancel()
		if err := s.Jobs.Close(ctx); err != nil {
			unfinished = s.Jobs.Active(0)
		}
	}()
	wg.Wait()
	return unfinished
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
	w.Header().Set("Content-Security-Policy", jsonCSP)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, format string, args ...any) {
	writeJSON(w, status, map[string]string{"error": fmt.Sprintf(format, args...)})
}

// redactor matches the host paths non-admins must not see: the state and
// Vulhub directories and the home directory.
func redactor(s *config.Settings) (*regexp.Regexp, map[string]string) {
	to := map[string]string{}
	for path, name := range map[string]string{s.StateDir: "<state>", s.VulhubDir: "<vulhub>", os.Getenv("HOME"): "~"} {
		path = strings.TrimRight(path, "/")
		if len(path) > 1 {
			to[path] = name
		}
	}
	if len(to) == 0 {
		return nil, nil
	}
	paths := make([]string, 0, len(to))
	for p := range to {
		paths = append(paths, p)
	}
	sort.Slice(paths, func(i, j int) bool { return len(paths[i]) > len(paths[j]) }) // longest first
	for i, p := range paths {
		paths[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile(`(` + strings.Join(paths, "|") + `)([^\w.-]|$)`), to
}

// redact hides host paths in text shown to non-admins.
func (s *Server) redact(text string) string {
	if s.redactRe == nil {
		return text
	}
	return s.redactRe.ReplaceAllStringFunc(text, func(m string) string {
		for p, name := range s.redactTo {
			if rest, ok := strings.CutPrefix(m, p); ok && utf8.RuneCountInString(rest) <= 1 {
				return name + rest
			}
		}
		return m
	})
}

// userFacing reports whether an error's text is meant for the user.
func userFacing(err error) bool {
	var ue *lab.UserError
	var ce *catalog.Error
	var co *compose.Error
	var ie *store.InputError
	return errors.As(err, &ue) || errors.As(err, &ce) || errors.As(err, &co) || errors.As(err, &ie)
}

// fail maps an error to a status code. Admins see Docker's and Vulhub's
// errors; users get a request ID, and the details go to the server log.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	u := userOf(r)
	admin := u != nil && u.IsAdmin()
	var de *docker.Error
	var ve *vulhub.Error
	switch {
	case userFacing(err):
		msg := err.Error()
		if !admin {
			msg = s.redact(msg)
		}
		writeErr(w, http.StatusUnprocessableEntity, "%s", msg)
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case (errors.As(err, &de) || errors.As(err, &ve)) && admin:
		writeErr(w, http.StatusBadGateway, "%s", err.Error())
	default:
		status := http.StatusInternalServerError
		if de != nil || ve != nil {
			status = http.StatusBadGateway
		}
		s.event(r, Event{Name: "http.error", Result: Failure, Reason: "internal_error", Level: slog.LevelError,
			Status: status, Detail: map[string]any{"error": err.Error()}})
		writeErr(w, status, "internal error (request %s)", requestID(r))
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

func (s *Server) csrfRejected(r *http.Request, reason string) {
	if !s.rateLimited("csrf:"+clientIP(r)+":"+reason, 10*time.Second) {
		s.event(r, Event{Name: "http.csrf_rejected", Result: Denied, Reason: reason, Status: http.StatusForbidden,
			Detail: map[string]any{"origin": quoteRaw(r.Header.Get("Origin")), "sec_fetch_site": quoteRaw(r.Header.Get("Sec-Fetch-Site"))}})
	}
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
		s.csrfRejected(r, "sec_fetch_site")
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host != r.Host {
		s.csrfRejected(r, "origin")
		return false
	}
	return true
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
			s.csrfRejected(r, "sec_fetch_site")
			writeErr(w, http.StatusForbidden, "cross-origin request")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !s.sameOrigin(r) {
			writeErr(w, http.StatusForbidden, "cross-origin request")
			return
		}
		if !s.rateLimit(w, r, u) {
			return
		}
		h(w, r, u)
	}
}

// admin wraps an API handler for admins only.
func (s *Server) admin(h handler) http.HandlerFunc {
	return s.auth(func(w http.ResponseWriter, r *http.Request, u *store.User) {
		if !u.IsAdmin() {
			s.event(r, Event{Name: "authz.denied", Result: Denied, Reason: "not_admin", Status: http.StatusForbidden})
			writeErr(w, http.StatusForbidden, "admins only")
			return
		}
		h(w, r, u)
	})
}

// Pages -------------------------------------------------------------------------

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
		version := ""
		if mode == "app" { // the version is no business of people who are not logged in
			version = Version
		}
		data = []byte(strings.ReplaceAll(string(data), "{{MODE}}", mode))
		data = []byte(strings.ReplaceAll(string(data), "{{VERSION}}", version))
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
