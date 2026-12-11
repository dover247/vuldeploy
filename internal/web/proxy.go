package web

// The lab proxy opens a lab's web service in the browser. Labs sit on
// internal networks that neither the host nor the browser can reach, so
// vuldeploy's own container joins the user's range network and forwards
// requests on a separate port (lab_listen). The lab gets that whole origin,
// so its absolute links work without rewriting.
//
// Which lab a browser sees is kept in a signed cookie, set by
// /__vuldeploy/open. Every request also needs a valid vuldeploy session,
// and the user's own cookies for vuldeploy are never forwarded to a lab.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/dover247/vuldeploy/internal/docker"
	"github.com/dover247/vuldeploy/internal/store"
)

const (
	labCookie = "vuldeploy_lab"
	openPath  = "/__vuldeploy/open"
)

// labTarget is the content of the lab cookie.
type labTarget struct {
	User    int64  `json:"u"`
	Project string `json:"p"`
	Addr    string `json:"a"` // ip:port on the range
	Exp     int64  `json:"e"`
}

func (s *Server) sign(t labTarget) string {
	data, _ := json.Marshal(t)
	mac := hmac.New(sha256.New, s.secret)
	mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(data) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) verify(v string) (labTarget, bool) {
	var t labTarget
	data64, sig64, ok := strings.Cut(v, ".")
	data, err1 := base64.RawURLEncoding.DecodeString(data64)
	sig, err2 := base64.RawURLEncoding.DecodeString(sig64)
	if !ok || err1 != nil || err2 != nil {
		return t, false
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write(data)
	if !hmac.Equal(sig, mac.Sum(nil)) || json.Unmarshal(data, &t) != nil || time.Now().Unix() > t.Exp {
		return t, false
	}
	return t, true
}

// sessionUser is the logged-in user from the session cookie only: labs
// may use HTTP Basic auth themselves.
func (s *Server) sessionUser(r *http.Request) *store.User {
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

// labPage answers on the lab port with a short message.
func labPage(w http.ResponseWriter, status int, title, text string) {
	setHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!DOCTYPE html><title>%s</title><body style="font:16px system-ui;max-width:36em;margin:12vh auto;padding:0 1em;color:#333">`+
		`<h1 style="font-size:1.3em">%s</h1><p>%s</p></body>`, html.EscapeString(title), html.EscapeString(title), text)
}

// LabHandler serves the lab port.
func (s *Server) LabHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == openPath {
			s.labOpen(w, r)
			return
		}
		u := s.sessionUser(r)
		if u == nil {
			labPage(w, http.StatusUnauthorized, "Log in to vuldeploy first",
				"Then open the lab again from your dashboard.")
			return
		}
		c, err := r.Cookie(labCookie)
		t, ok := s.verify(valueOf(c, err))
		if !ok || t.User != u.ID {
			labPage(w, http.StatusBadRequest, "No lab selected",
				"Open a lab from your vuldeploy dashboard with its <b>Open</b> button.")
			return
		}
		s.proxyTo(t.Addr).ServeHTTP(w, r)
	})
}

func valueOf(c *http.Cookie, err error) string {
	if err != nil {
		return ""
	}
	return c.Value
}

// labOpen checks that the user may open lab:addr, joins its range network
// and points the browser's lab cookie at it.
func (s *Server) labOpen(w http.ResponseWriter, r *http.Request) {
	u := s.sessionUser(r)
	if u == nil {
		labPage(w, http.StatusUnauthorized, "Log in to vuldeploy first", "Then open the lab again from your dashboard.")
		return
	}
	project, addr := r.URL.Query().Get("lab"), r.URL.Query().Get("to")
	l, err := s.E.LabByProject(r.Context(), project)
	if err != nil || l == nil || l.Network != s.RangeOf(u).Network {
		labPage(w, http.StatusNotFound, "Lab not found", "It may have been removed. Check your dashboard.")
		return
	}
	found := false
	for _, ep := range Endpoints(l) {
		if ep.IP != "" && ep.Proto == "tcp" && net.JoinHostPort(ep.IP, ep.Port) == addr {
			found = true
		}
	}
	if !found {
		labPage(w, http.StatusNotFound, "That address is not part of this lab",
			"The lab may have restarted with a new IP. Open it again from your dashboard.")
		return
	}
	if err := s.joinRange(r.Context(), l.Network); err != nil {
		labPage(w, http.StatusServiceUnavailable, "Cannot reach the lab", html.EscapeString(err.Error()))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: labCookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Value: s.sign(labTarget{User: u.ID, Project: l.Project, Addr: addr, Exp: time.Now().Add(24 * time.Hour).Unix()})})
	s.audit(r, u, "open", l.Label(), addr)
	setHeaders(w)
	w.Header().Set("Location", "/")
	w.WriteHeader(http.StatusSeeOther)
}

// joinRange attaches vuldeploy's container to a range network once.
func (s *Server) joinRange(ctx context.Context, network string) error {
	self := docker.Self()
	if self == "" {
		return fmt.Errorf("opening labs in the browser needs vuldeploy to run in its container")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.joined[network] {
		return nil
	}
	if err := docker.NetworkConnect(ctx, network, self); err != nil && !strings.Contains(err.Error(), "already exists") {
		return err
	}
	s.joined[network] = true
	return nil
}

// proxyTo forwards to a lab service. The browser's Host is kept, so the
// lab builds links back to the proxy rather than to its range IP.
func (s *Server) proxyTo(addr string) http.Handler {
	scheme := "http"
	if _, port, _ := net.SplitHostPort(addr); port == "443" || port == "8443" || port == "9443" {
		scheme = "https"
	}
	target := scheme + "://" + addr
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: scheme, Host: addr})
			pr.Out.Host = pr.In.Host
			dropOwnCookies(pr.Out)
		},
		ModifyResponse: func(resp *http.Response) error {
			if loc := resp.Header.Get("Location"); strings.HasPrefix(loc, target) {
				resp.Header.Set("Location", strings.TrimPrefix(loc, target))
			}
			var keep []string
			for _, c := range resp.Header.Values("Set-Cookie") {
				name, _, _ := strings.Cut(c, "=")
				if n := strings.TrimSpace(name); n != Cookie && n != labCookie {
					keep = append(keep, c)
				}
			}
			resp.Header.Del("Set-Cookie")
			for _, c := range keep {
				resp.Header.Add("Set-Cookie", c)
			}
			return nil
		},
		Transport: labTransport,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			labPage(w, http.StatusBadGateway, "The lab is not answering",
				"It may still be starting: wait a few seconds and reload. If it keeps failing, this port may not be a web service.")
		},
	}
}

var labTransport = &http.Transport{
	DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	TLSClientConfig:       &tls.Config{InsecureSkipVerify: true}, // labs use self-signed certificates
	ResponseHeaderTimeout: 60 * time.Second,
	IdleConnTimeout:       30 * time.Second,
}

// dropOwnCookies removes vuldeploy's cookies from a request to a lab.
func dropOwnCookies(r *http.Request) {
	var keep []string
	for _, line := range r.Header.Values("Cookie") {
		for _, part := range strings.Split(line, ";") {
			name, _, _ := strings.Cut(strings.TrimSpace(part), "=")
			if part = strings.TrimSpace(part); part != "" && name != Cookie && name != labCookie {
				keep = append(keep, part)
			}
		}
	}
	r.Header.Del("Cookie")
	if len(keep) > 0 {
		r.Header.Set("Cookie", strings.Join(keep, "; "))
	}
}

// labPort is the port labs open on in the browser, or "" when the lab
// proxy is off or cannot reach the ranges (vuldeploy not in a container).
func (s *Server) labPort() string {
	if s.S.LabListen == "" || docker.Self() == "" {
		return ""
	}
	_, port, _ := net.SplitHostPort(s.S.LabListen)
	return port
}
