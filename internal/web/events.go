package web

// Security events. Every event is one JSON line on standard output, for a
// SIEM or 'docker logs', and a row in the audit log, for the Audit page:
//
//	{"ts":"2026-12-15T10:00:00.123Z","level":"WARN","event":"auth.login","app":"vuldeploy",
//	 "result":"failure","reason":"bad_password","actor":"amy","ip":"10.0.0.5",...}

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dover247/vuldeploy/internal/store"
)

// Event results.
const (
	Success = "success"
	Failure = "failure"
	Denied  = "denied"
)

// Event is a security event. Empty fields are left out.
type Event struct {
	Name      string // e.g. auth.login, lab.deploy
	Result    string // Success (default), Failure or Denied
	Reason    string // why it failed or was denied, e.g. bad_password
	Level     slog.Level
	Actor     string // default: the request's user, or "anonymous"
	ActorID   int64  // the actor's account; default: the request's user, else the account named Actor
	ActorRaw  string // the name an unknown or invalid actor gave
	Role      string
	Target    string // what was acted on, as people read it
	Owner     string // whose the target is
	Network   string
	CrossUser bool // the actor acted on someone else's lab or account
	Env       string
	Lab       string // Compose project
	Hidden    bool   // about a hidden lab: its users do not see the details
	JobID     int64
	Status    int    // HTTP status of the response, when known
	RequestID string // default: the request's
	Detail    map[string]any
}

// reqInfo is what the server knows about a request; the handler fills it in.
type reqInfo struct {
	id      string
	user    *store.User
	session string // first 12 characters of the session hash
}

type infoKey struct{}

func infoOf(r *http.Request) *reqInfo {
	if r != nil {
		if info, ok := r.Context().Value(infoKey{}).(*reqInfo); ok {
			return info
		}
	}
	return &reqInfo{}
}

// userOf returns the logged-in user of a request handled by auth, or nil.
func userOf(r *http.Request) *store.User { return infoOf(r).user }

// requestID returns the ID of a request ("" outside one).
func requestID(r *http.Request) string { return infoOf(r).id }

func newRequestID() string { return hex.EncodeToString(randomBytes(8)) }

// withRequestInfo gives every request an ID, sent back as X-Request-ID.
func withRequestInfo(r *http.Request, w http.ResponseWriter) *http.Request {
	info := &reqInfo{id: newRequestID()}
	w.Header().Set("X-Request-ID", info.id)
	return r.WithContext(context.WithValue(r.Context(), infoKey{}, info))
}

func newEventLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) > 0 {
				return a
			}
			switch a.Key {
			case slog.TimeKey:
				return slog.String("ts", a.Value.Time().UTC().Format(time.RFC3339Nano))
			case slog.MessageKey:
				a.Key = "event"
			}
			return a
		},
	}))
}

// SetEventOutput sends the JSON event lines to w instead of standard output.
func (s *Server) SetEventOutput(w io.Writer) {
	s.evMu.Lock()
	s.events = newEventLogger(w)
	s.evMu.Unlock()
}

func (s *Server) eventLogger() *slog.Logger {
	s.evMu.Lock()
	defer s.evMu.Unlock()
	if s.events == nil {
		s.events = newEventLogger(os.Stdout)
	}
	return s.events
}

// quoteRaw quotes untrusted input for the log, cut to 64 bytes.
func quoteRaw(v string) string {
	if len(v) > 64 {
		v = v[:64]
		for len(v) > 0 && !utf8.ValidString(v) {
			v = v[:len(v)-1]
		}
	}
	return strconv.Quote(v)
}

// actorName returns a name to log for what someone typed as a username.
func actorName(name string) (actor, raw string) {
	if store.ValidUsername(name) == nil {
		return name, ""
	}
	return "<invalid>", quoteRaw(name)
}

// event records a security event; r may be nil for the system's own.
func (s *Server) event(r *http.Request, e Event) {
	info := infoOf(r)
	if e.Result == "" {
		e.Result = Success
	}
	if e.Level == 0 && e.Result != Success {
		e.Level = slog.LevelWarn
	}
	if e.Actor == "" {
		switch {
		case info.user != nil:
			e.Actor = info.user.Username
		case r == nil:
			e.Actor = "system"
		default:
			e.Actor = "anonymous"
		}
	}
	if e.Role == "" && info.user != nil && info.user.Username == e.Actor {
		e.Role = info.user.Role
	}
	if e.RequestID == "" {
		e.RequestID = info.id
	}
	if e.ActorID == 0 && info.user != nil && info.user.Username == e.Actor {
		e.ActorID = info.user.ID
	}
	if e.ActorID == 0 && r != nil && info.user == nil && store.ValidUsername(e.Actor) == nil {
		// Before login (auth.login ...): the account the name belongs to now.
		if u, err := s.DB.UserByName(e.Actor); err == nil {
			e.ActorID = u.ID
		}
	}
	var ip, ua, method, path string
	if r != nil {
		ip, ua, method, path = clientIP(r), store.Clean(r.UserAgent(), store.MaxField), r.Method, store.Clean(r.URL.Path, store.MaxField)
	}
	_ = emit(s.DB, s.eventLogger(), e, ip, ua, method, path, info.session)
}

// EmitEvent records an event that happened outside a request, such as a
// command line action: the same JSON line, written to w (nil: none), and the
// same audit row as the web's. e.Actor must be set.
func EmitEvent(db *store.Store, w io.Writer, e Event) error {
	if e.Result == "" {
		e.Result = Success
	}
	if e.Level == 0 && e.Result != Success {
		e.Level = slog.LevelWarn
	}
	logger := newEventLogger(io.Discard)
	if w != nil {
		logger = newEventLogger(w)
	}
	return emit(db, logger, e, "", "", "", "", "")
}

// emit writes a complete event to the log and the audit table.
func emit(db *store.Store, logger *slog.Logger, e Event, ip, ua, method, path, session string) error {

	// Standard output.
	attrs := []slog.Attr{slog.String("app", "vuldeploy"), slog.String("result", e.Result), slog.String("actor", e.Actor)}
	add := func(k, v string) {
		if v != "" {
			attrs = append(attrs, slog.String(k, v))
		}
	}
	add("reason", e.Reason)
	add("actor_raw", e.ActorRaw)
	add("role", e.Role)
	add("ip", ip)
	add("ua", ua)
	add("method", method)
	add("path", path)
	if e.Status != 0 {
		attrs = append(attrs, slog.Int("status", e.Status))
	}
	add("request_id", e.RequestID)
	add("session", session)
	add("target", store.Clean(e.Target, store.MaxField))
	add("owner", e.Owner)
	add("network", e.Network)
	if e.CrossUser {
		attrs = append(attrs, slog.Bool("cross_user", true))
	}
	add("env", e.Env)
	add("lab", e.Lab)
	if e.Hidden {
		attrs = append(attrs, slog.Bool("hidden", true))
	}
	if e.JobID != 0 {
		attrs = append(attrs, slog.Int64("job_id", e.JobID))
	}
	if len(e.Detail) > 0 {
		attrs = append(attrs, slog.Any("detail", e.Detail))
	}
	logger.LogAttrs(context.Background(), e.Level, e.Name, attrs...)

	// Audit log.
	extra := map[string]any{}
	for k, v := range map[string]string{"role": e.Role, "session": session, "method": method, "path": path,
		"network": e.Network, "env": e.Env, "lab": e.Lab, "actor_raw": e.ActorRaw} {
		if v != "" {
			extra[k] = v
		}
	}
	if e.Status != 0 {
		extra["status"] = e.Status
	}
	if e.CrossUser {
		extra["cross_user"] = true
	}
	if e.Hidden {
		extra["hidden"] = true
	}
	if e.JobID != 0 {
		extra["job_id"] = e.JobID
	}
	if len(e.Detail) > 0 {
		extra["detail"] = e.Detail
	}
	raw, _ := json.Marshal(extra)
	err := db.Record(store.Event{User: e.Actor, UserID: e.ActorID, IP: ip, Action: e.Name, Target: e.Target, Detail: summary(e),
		Result: e.Result, Reason: e.Reason, UA: ua, Owner: e.Owner, RequestID: e.RequestID, Extra: raw})
	if err != nil {
		logger.LogAttrs(context.Background(), slog.LevelError, "audit_write_error",
			slog.String("app", "vuldeploy"), slog.String("result", Failure), slog.String("actor", "system"),
			slog.String("lost_event", e.Name), slog.String("error", err.Error()))
	}
	return err
}

// summary is the audit page's Detail column: the reason, then the details.
func summary(e Event) string {
	var parts []string
	if e.Reason != "" {
		parts = append(parts, e.Reason)
	}
	keys := make([]string, 0, len(e.Detail))
	for k := range e.Detail {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := e.Detail[k]
		switch x := v.(type) {
		case []string:
			v = strings.Join(x, ",")
		}
		parts = append(parts, fmt.Sprintf("%s=%v", k, v))
	}
	return strings.Join(parts, " ")
}

// rateLimited reports whether an event with this key was recorded within
// every; if not, it notes one now. It keeps noisy events (a flood of
// refused logins) from flooding the log.
func (s *Server) rateLimited(key string, every time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if t, ok := s.lastEvent[key]; ok && now.Sub(t) < every {
		return true
	}
	if len(s.lastEvent) > maxTracked {
		for k, t := range s.lastEvent {
			if now.Sub(t) > time.Hour {
				delete(s.lastEvent, k)
			}
		}
		if len(s.lastEvent) > maxTracked {
			clear(s.lastEvent)
		}
	}
	s.lastEvent[key] = now
	return false
}
