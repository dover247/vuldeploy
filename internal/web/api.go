package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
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

var imageName = regexp.MustCompile(`(?i)^[\w.-]+\.(png|jpe?g|gif|webp|svg)$`)

// MaxUserJobs is how many jobs a user (not an admin) may have queued or
// running at once.
const MaxUserJobs = 5

func (s *Server) apiRoutes(m *http.ServeMux) {
	// Everyone.
	m.HandleFunc("GET /api/me", s.auth(s.apiMe))
	m.HandleFunc("GET /api/overview", s.auth(s.apiOverview))
	m.HandleFunc("GET /api/envs", s.auth(s.apiEnvs))
	m.HandleFunc("GET /api/tags", s.auth(s.apiTags))
	m.HandleFunc("GET /api/envs/{id}", s.auth(s.apiEnv))
	m.HandleFunc("GET /api/envs/{id}/readme", s.auth(s.apiReadme))
	m.HandleFunc("GET /api/envs/{id}/files/{name}", s.auth(s.apiEnvFile))
	m.HandleFunc("PUT /api/envs/{id}/progress", s.auth(s.apiSetProgress))
	m.HandleFunc("GET /api/progress", s.auth(s.apiProgress))
	m.HandleFunc("GET /api/labs", s.auth(s.apiLabs))
	m.HandleFunc("GET /api/labs/{project}/logs", s.auth(s.apiLogs))
	m.HandleFunc("GET /api/labs/{project}/reveal", s.auth(s.apiReveal))
	m.HandleFunc("POST /api/labs/{project}/extend", s.auth(s.apiExtend))
	m.HandleFunc("GET /api/hosts", s.auth(s.apiHosts))
	m.HandleFunc("GET /api/resources", s.auth(s.apiResources))
	m.HandleFunc("POST /api/actions/{action}", s.auth(s.apiAction))
	m.HandleFunc("GET /api/jobs", s.auth(s.apiJobs))
	m.HandleFunc("GET /api/jobs/{id}", s.auth(s.apiJob))
	m.HandleFunc("POST /api/jobs/{id}/cancel", s.auth(s.apiCancel))
	m.HandleFunc("GET /api/account/sessions", s.auth(s.apiSessions))
	m.HandleFunc("POST /api/account/password", s.auth(s.apiPassword))
	m.HandleFunc("POST /api/account/logout-others", s.auth(s.apiLogoutOthers))
	m.HandleFunc("GET /api/history", s.auth(s.apiHistory))
	// Admins.
	m.HandleFunc("GET /api/admin/users", s.admin(s.apiUsers))
	m.HandleFunc("POST /api/admin/users", s.admin(s.apiCreateUser))
	m.HandleFunc("PATCH /api/admin/users/{id}", s.admin(s.apiUpdateUser))
	m.HandleFunc("POST /api/admin/users/{id}/password", s.admin(s.apiResetPassword))
	m.HandleFunc("POST /api/admin/users/{id}/contain", s.admin(s.apiContain))
	m.HandleFunc("GET /api/admin/users/{id}/sessions", s.admin(s.apiUserSessions))
	m.HandleFunc("DELETE /api/admin/users/{id}/sessions/{sid}", s.admin(s.apiRevokeSession))
	m.HandleFunc("DELETE /api/admin/users/{id}", s.admin(s.apiDeleteUser))
	m.HandleFunc("GET /api/admin/audit", s.admin(s.apiAudit))
	m.HandleFunc("GET /api/admin/audit/export", s.admin(s.apiAuditExport))
	m.HandleFunc("GET /api/admin/settings", s.admin(s.apiSettings))
}

// Account and overview -----------------------------------------------------

func (s *Server) apiMe(w http.ResponseWriter, r *http.Request, u *store.User) {
	writeJSON(w, 200, map[string]any{"user": u, "range": s.RangeOf(u), "quota": s.QuotaOf(u)})
}

func readLastUpdate(stateDir string) map[string]any {
	data, err := os.ReadFile(filepath.Join(stateDir, lab.LastUpdateFile))
	out := map[string]any{}
	if err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

func (s *Server) apiOverview(w http.ResponseWriter, r *http.Request, u *store.User) {
	ctx := r.Context()
	cat, err := s.E.Catalog()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rg := s.RangeOf(u)
	var network any
	if n, err := docker.NetworkInspect(ctx, rg.Network); err == nil && n != nil {
		network = map[string]any{"name": n.Name, "subnets": n.Subnets(), "internal": n.Internal}
	}
	labs, err := s.E.Labs(ctx, rg.Network)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	running := 0
	for _, l := range labs {
		if l.Running() > 0 {
			running++
		}
	}
	rev, subject := vulhub.Head(ctx, s.S.VulhubDir)
	last := readLastUpdate(s.S.StateDir)
	added, _ := last["added"].([]any)
	total, avail := HostMemory()
	progress, _ := s.DB.ProgressFor(u.ID)
	solved := 0
	for path, p := range progress {
		if p.Solved != nil && cat.Get(path) != nil {
			solved++
		}
	}
	writeJSON(w, 200, map[string]any{
		"version": Version, "user": u, "range": rg, "network": network,
		"quota": s.QuotaOf(u), "labs": len(labs), "running": running,
		"environments": len(cat.Environments), "new": len(added), "solved": solved,
		"vulhub_rev": rev, "vulhub_last_commit": subject, "last_update": last["date"],
		"memory":      map[string]int64{"total": total, "available": avail},
		"jobs_active": s.Jobs.Active(u.ID),
		"defaults":    map[string]any{"egress": s.S.Egress, "memory": s.S.Memory},
	})
}

// Catalog --------------------------------------------------------------------

type envView struct {
	*catalog.Environment
	Deployed bool   `json:"deployed"`
	New      bool   `json:"new"`
	Solved   bool   `json:"solved"`
	Favorite bool   `json:"favorite"`
	HasNotes bool   `json:"has_notes"`
	Deploys  int    `json:"deploys"`
	Project  string `json:"project,omitempty"`
}

func (s *Server) apiEnvs(w http.ResponseWriter, r *http.Request, u *store.User) {
	cat, err := s.E.Catalog()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	labs, err := s.E.Labs(r.Context(), s.RangeOf(u).Network)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	deployed := map[string]string{}
	for _, l := range labs {
		if !l.Hidden {
			deployed[l.Path] = l.Project
		}
	}
	added := map[string]bool{}
	if list, ok := readLastUpdate(s.S.StateDir)["added"].([]any); ok {
		for _, p := range list {
			added[fmt.Sprint(p)] = true
		}
	}
	progress, err := s.DB.ProgressFor(u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]envView, 0, len(cat.Environments))
	for _, e := range cat.Environments {
		v := envView{Environment: e, New: added[e.Path], Project: deployed[e.Path]}
		v.Deployed = v.Project != ""
		if p := progress[e.Path]; p != nil {
			v.Solved, v.Favorite, v.HasNotes, v.Deploys = p.Solved != nil, p.Favorite, p.Notes != "", p.Deploys
		}
		out = append(out, v)
	}
	writeJSON(w, 200, out)
}

func (s *Server) apiTags(w http.ResponseWriter, r *http.Request, u *store.User) {
	cat, err := s.E.Catalog()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	counts, order := cat.Tags()
	out := make([]map[string]any, len(order))
	for i, t := range order {
		out[i] = map[string]any{"tag": t, "count": counts[t]}
	}
	writeJSON(w, 200, out)
}

func (s *Server) envFromPath(r *http.Request) (*catalog.Environment, *catalog.Catalog, error) {
	cat, err := s.E.Catalog()
	if err != nil {
		return nil, nil, err
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || cat.ByID(id) == nil {
		return nil, nil, store.ErrNotFound
	}
	return cat.ByID(id), cat, nil
}

func (s *Server) apiEnv(w http.ResponseWriter, r *http.Request, u *store.User) {
	env, cat, err := s.envFromPath(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cfg, err := docker.ComposeConfig(r.Context(), cat.ComposeFile(env), "vd-"+env.Alias)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	exposed := compose.PublishedPorts(cfg)
	type svc struct {
		Name  string   `json:"name"`
		Image string   `json:"image"`
		Ports []string `json:"ports"`
	}
	var services []svc
	raw, _ := cfg["services"].(map[string]any)
	names := make([]string, 0, len(raw))
	for n := range raw {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		m, _ := raw[n].(map[string]any)
		image, _ := m["image"].(string)
		if image == "" {
			image = "(built locally)"
		}
		ports := exposed[n]
		if ports == nil {
			ports = []string{}
		}
		services = append(services, svc{n, image, ports})
	}
	progress, _ := s.DB.ProgressFor(u.ID)
	p := progress[env.Path]
	if p == nil {
		p = &store.Progress{EnvPath: env.Path}
	}
	warnings := compose.SecurityWarnings(cfg, cat.Dir(env))
	var deployed any
	if l, err := s.E.DeployedLab(r.Context(), s.RangeOf(u), env); err == nil && l != nil {
		deployed = map[string]any{"project": l.Project, "state": l.State(), "endpoints": Endpoints(l)}
	}
	writeJSON(w, 200, map[string]any{
		"environment": env, "services": services, "warnings": warnings,
		"readme": fileExists(filepath.Join(cat.Dir(env), "README.md")), "progress": p, "lab": deployed,
		"allowed": len(warnings) == 0 || s.QuotaOf(u).Risky,
	})
}

func (s *Server) apiReadme(w http.ResponseWriter, r *http.Request, u *store.User) {
	env, _, err := s.envFromPath(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	raw := q.Get("raw") == "1"
	var ips map[string]string
	if !raw {
		if l, err := s.E.DeployedLab(r.Context(), s.RangeOf(u), env); err == nil && l != nil {
			ips = l.ServiceIPs()
		}
	}
	text, err := s.E.Readme(r.Context(), env, raw, ips)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"id": env.ID, "path": env.Path, "text": text, "ips": len(ips) > 0})
}

func (s *Server) apiEnvFile(w http.ResponseWriter, r *http.Request, u *store.User) {
	env, cat, err := s.envFromPath(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := r.PathValue("name")
	if !imageName.MatchString(name) {
		writeErr(w, 404, "not found")
		return
	}
	data, err := os.ReadFile(filepath.Join(cat.Dir(env), name))
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	setHeaders(w)
	w.Header().Set("Content-Type", mime.TypeByExtension(filepath.Ext(name)))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(data)
}

func (s *Server) apiSetProgress(w http.ResponseWriter, r *http.Request, u *store.User) {
	env, _, err := s.envFromPath(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var body struct {
		Solved   *bool   `json:"solved"`
		Favorite *bool   `json:"favorite"`
		Notes    *string `json:"notes"`
	}
	if err := readJSON(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.DB.UpdateProgress(u.ID, env.Path, store.ProgressUpdate{Solved: body.Solved, Favorite: body.Favorite, Notes: body.Notes}); err != nil {
		s.fail(w, r, err)
		return
	}
	if body.Solved != nil {
		name := "progress.unsolve"
		if *body.Solved {
			name = "progress.solve"
		}
		s.event(r, Event{Name: name, Target: fmt.Sprintf("[%d] %s", env.ID, env.Path), Env: env.Path})
	}
	progress, _ := s.DB.ProgressFor(u.ID)
	writeJSON(w, 200, progress[env.Path])
}

func (s *Server) apiProgress(w http.ResponseWriter, r *http.Request, u *store.User) {
	cat, err := s.E.Catalog()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	progress, err := s.DB.ProgressFor(u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type tagStat struct {
		Tag    string `json:"tag"`
		Total  int    `json:"total"`
		Solved int    `json:"solved"`
	}
	stats := map[string]*tagStat{}
	type item struct {
		*catalog.Environment
		*store.Progress
	}
	var solved, favorites, notes []item
	for _, e := range cat.Environments {
		p := progress[e.Path]
		for _, t := range e.Tags {
			if stats[t] == nil {
				stats[t] = &tagStat{Tag: t}
			}
			stats[t].Total++
			if p != nil && p.Solved != nil {
				stats[t].Solved++
			}
		}
		if p == nil {
			continue
		}
		if p.Solved != nil {
			solved = append(solved, item{e, p})
		}
		if p.Favorite {
			favorites = append(favorites, item{e, p})
		}
		if p.Notes != "" {
			notes = append(notes, item{e, p})
		}
	}
	sort.Slice(solved, func(i, j int) bool { return *solved[i].Solved > *solved[j].Solved })
	tags := make([]*tagStat, 0, len(stats))
	for _, t := range stats {
		tags = append(tags, t)
	}
	sort.Slice(tags, func(i, j int) bool {
		if tags[i].Total != tags[j].Total {
			return tags[i].Total > tags[j].Total
		}
		return tags[i].Tag < tags[j].Tag
	})
	writeJSON(w, 200, map[string]any{"total": len(cat.Environments), "solved": nonNil(solved),
		"favorites": nonNil(favorites), "notes": nonNil(notes), "tags": tags})
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// historyItem is an event of the user's own history.
type historyItem struct {
	ID     int64  `json:"id"`
	Time   int64  `json:"time"`
	IP     string `json:"ip"`
	Action string `json:"action"`
	Target string `json:"target"`
	Detail string `json:"detail"`
	Result string `json:"result"`
}

// secretDetail are events whose detail could give a hidden lab away.
var secretDetail = map[string]bool{"lab.deploy_hidden": true, "deploy-hidden": true, "job.error": true, "http.error": true}

func (s *Server) apiHistory(w http.ResponseWriter, r *http.Request, u *store.User) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	events, err := s.DB.Audit(store.AuditQuery{User: u.Username, Before: before, Limit: 100})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]historyItem, 0, len(events))
	for _, e := range events {
		it := historyItem{e.ID, e.Time, e.IP, e.Action, e.Target, e.Detail, e.Result}
		if !u.IsAdmin() {
			var extra struct {
				Hidden bool `json:"hidden"`
			}
			_ = json.Unmarshal(e.Extra, &extra)
			if secretDetail[e.Action] || extra.Hidden {
				it.Detail = ""
			}
		}
		out = append(out, it)
	}
	writeJSON(w, 200, out)
}

// Labs ------------------------------------------------------------------------

func (s *Server) apiLabs(w http.ResponseWriter, r *http.Request, u *store.User) {
	views, err := s.LabViews(r.Context(), u, r.URL.Query().Get("all") == "1")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, views)
}

// denied records a refused access to a lab or job. The reason tells a lab
// that is someone else's from one that does not exist; the response never
// does.
func (s *Server) denied(r *http.Request, reason, target string, l *lab.Lab) {
	e := Event{Name: "authz.denied", Result: Denied, Reason: reason, Target: quoteRaw(target)}
	if l != nil {
		e.Target, e.Owner, e.Network, e.Lab, e.CrossUser = l.Label(), s.OwnerOf(l), l.Network, l.Project, true
	}
	s.event(r, e)
}

// labFromPath returns the lab named in the URL if u may manage it.
func (s *Server) labFromPath(r *http.Request, u *store.User) (*lab.Lab, error) {
	project := r.PathValue("project")
	l, err := s.E.LabByProject(r.Context(), project)
	if err != nil {
		return nil, err
	}
	switch {
	case l == nil:
		s.denied(r, "no_such_lab", project, nil)
		return nil, store.ErrNotFound
	case !s.canManage(u, l):
		s.denied(r, "not_owner", project, l)
		return nil, store.ErrNotFound
	}
	return l, nil
}

func (s *Server) apiLogs(w http.ResponseWriter, r *http.Request, u *store.User) {
	l, err := s.labFromPath(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tail, err := strconv.Atoi(r.URL.Query().Get("tail"))
	if err != nil || tail < 1 {
		tail = 200
	}
	tail = min(tail, 5000)
	secret := l.Hidden && !u.IsAdmin()
	action := []string{"logs", "--no-color", "--tail", strconv.Itoa(tail)}
	if secret {
		action = append(action, "--no-log-prefix") // the prefix names the service
	}
	if svc := r.URL.Query().Get("service"); svc != "" && !l.Hidden {
		found := false
		for _, c := range l.Containers {
			found = found || c.Config.Labels[compose.LabelService] == svc
		}
		if !found {
			writeErr(w, 422, "no service %q", svc)
			return
		}
		action = append(action, svc)
	}
	var buf strings.Builder
	if _, err := docker.ComposeRun(r.Context(), &buf, l.Project, action...); err != nil {
		if secret {
			s.event(r, Event{Name: "lab.logs", Result: Failure, Target: l.Label(), Lab: l.Project, Hidden: true,
				Detail: map[string]any{"error": err.Error()}})
			buf.WriteString(fmt.Sprintf("\ncould not read the logs (request %s)", requestID(r)))
		} else {
			buf.WriteString("\n" + err.Error())
		}
	}
	text := buf.String()
	if !u.IsAdmin() {
		text = s.redact(text)
	}
	writeJSON(w, 200, map[string]string{"text": text})
}

func (s *Server) apiReveal(w http.ResponseWriter, r *http.Request, u *store.User) {
	l, err := s.labFromPath(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.event(r, Event{Name: "lab.reveal", Target: l.Alias, Lab: l.Project, Network: l.Network, Owner: s.OwnerOf(l),
		CrossUser: !s.mine(u, l), Env: l.Path, Detail: map[string]any{"env": l.Path}})
	out := map[string]any{"alias": l.Alias, "path": l.Path}
	if l.Env != nil {
		out["environment"] = l.Env
	}
	writeJSON(w, 200, out)
}

// mine reports whether a lab is on u's own range.
func (s *Server) mine(u *store.User, l *lab.Lab) bool { return l.Network == s.RangeOf(u).Network }

func (s *Server) apiExtend(w http.ResponseWriter, r *http.Request, u *store.User) {
	l, err := s.labFromPath(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var body struct {
		Hours *float64 `json:"hours"` // nil with never: remove expiry (admins)
		Never bool     `json:"never"`
	}
	if err := readJSON(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	var expires *int64
	switch {
	case body.Never:
		if !u.IsAdmin() {
			s.denied(r, "extend_never", l.Project, l)
			writeErr(w, 403, "only admins can remove the expiry")
			return
		}
	default:
		d := s.QuotaOf(u).TTL
		if body.Hours != nil {
			if *body.Hours <= 0 || *body.Hours > 24*30 {
				writeErr(w, 422, "hours must be between 0 and 720")
				return
			}
			d = time.Duration(*body.Hours * float64(time.Hour))
			if !u.IsAdmin() && s.QuotaOf(u).TTL > 0 && d > s.QuotaOf(u).TTL {
				d = s.QuotaOf(u).TTL
			}
		}
		if d == 0 {
			d = 8 * time.Hour
		}
		t := time.Now().Add(d).Unix()
		expires = &t
	}
	if _, err := s.DB.Lab(l.Project); errors.Is(err, store.ErrNotFound) {
		_ = s.DB.RecordLab(l.Project, 0, l.Path, 0)
	}
	if err := s.DB.SetExpiry(l.Project, expires); err != nil {
		s.fail(w, r, err)
		return
	}
	detail := "never"
	if expires != nil {
		detail = time.Unix(*expires, 0).UTC().Format(time.RFC3339)
	}
	s.labEvent(r, u, "lab.extend", l, nil, map[string]any{"expires": detail})
	writeJSON(w, 200, map[string]any{"expires": expires})
}

func (s *Server) apiHosts(w http.ResponseWriter, r *http.Request, u *store.User) {
	labs, err := s.E.Labs(r.Context(), s.RangeOf(u).Network)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var lines []string
	for _, l := range labs {
		for _, c := range l.Containers {
			it := lab.Describe(l, c)
			if it.IP != "" && len(it.Aliases) > 0 {
				lines = append(lines, it.IP+"\t"+strings.Join(it.Aliases, " "))
			}
		}
	}
	writeJSON(w, 200, map[string]string{"text": strings.Join(lines, "\n")})
}

func (s *Server) apiResources(w http.ResponseWriter, r *http.Request, u *store.User) {
	ctx := r.Context()
	all := r.URL.Query().Get("all") == "1" && u.IsAdmin()
	views, err := s.labViews(ctx, u, all) // real container names, to look up their stats
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var names []string
	for _, v := range views {
		for _, c := range v.Containers {
			if c.Running {
				names = append(names, c.Container)
			}
		}
	}
	stats, err := docker.Stats(ctx, names...)
	if err != nil {
		stats = map[string]docker.Stat{}
	}
	type row struct {
		Project   string `json:"project"`
		Alias     string `json:"alias"`
		Owner     string `json:"owner"`
		Container string `json:"container"`
		Service   string `json:"service"`
		CPU       string `json:"cpu"`
		Memory    string `json:"memory"`
		MemPerc   string `json:"mem_perc"`
	}
	rows := []row{}
	for _, v := range views {
		for i, c := range v.Containers {
			st, ok := stats[c.Container]
			if !ok {
				continue
			}
			name := c.Container
			if v.Hidden && !u.IsAdmin() {
				name = fmt.Sprintf("%s-%d", v.Alias, i+1)
			}
			rows = append(rows, row{v.Project, v.Alias, v.Owner, name, c.Service, st.CPUPerc, st.MemUsage, st.MemPerc})
		}
	}
	total, avail := HostMemory()
	out := map[string]any{"containers": rows, "memory": map[string]int64{"total": total, "available": avail}}
	if u.IsAdmin() {
		df, _ := docker.SystemDF(ctx)
		out["disk"] = df
	}
	writeJSON(w, 200, out)
}

// Actions ----------------------------------------------------------------------

type actionBody struct {
	Envs        []string `json:"envs"`
	Labs        []string `json:"labs"` // Compose project names
	All         bool     `json:"all"`
	Egress      *bool    `json:"egress"`
	Memory      string   `json:"memory"`
	Count       int      `json:"count"`
	Tag         string   `json:"tag"`
	Check       bool     `json:"check"`
	DryRun      bool     `json:"dry_run"`
	KeepVolumes bool     `json:"keep_volumes"`
}

func (s *Server) apiAction(w http.ResponseWriter, r *http.Request, u *store.User) {
	var b actionBody
	if err := readJSON(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	title, fn, err := s.action(r, u, r.PathValue("action"), b)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	job, ok := s.submit(w, r, u, title, fn)
	if ok {
		writeJSON(w, http.StatusAccepted, job)
	}
}

func checkMemory(v string) error {
	if !config.ValidMemory(v) {
		return lab.Errorf("invalid memory size %q; use at least 6m, e.g. 512m or 2g", v)
	}
	return nil
}

// action validates a request and returns the job to run.
func (s *Server) action(r *http.Request, u *store.User, name string, b actionBody) (string, jobs.Func, error) {
	ctx := r.Context()
	rg := s.RangeOf(u)
	quota := s.QuotaOf(u)

	deployOptions := func() (lab.Options, error) {
		o := lab.Options{Egress: s.S.Egress, Memory: quota.Memory, ForceMemory: !u.IsAdmin()}
		if !u.IsAdmin() {
			o.PidsLimit, o.CPUs = s.S.UserPids, s.S.UserCPUs
		}
		if b.Egress != nil {
			if !u.IsAdmin() && *b.Egress {
				return o, lab.Errorf("only admins can give labs internet access")
			}
			o.Egress = *b.Egress
		}
		if !u.IsAdmin() {
			o.Egress = false
		}
		if b.Memory != "" {
			if err := checkMemory(b.Memory); err != nil {
				return o, err
			}
			if !u.IsAdmin() && quota.Memory != "" && config.MemoryBytes(b.Memory) > config.MemoryBytes(quota.Memory) {
				return o, lab.Errorf("memory is limited to %s per container", quota.Memory)
			}
			o.Memory = b.Memory
		}
		return o, nil
	}

	switch name {
	case "up":
		cat, err := s.E.Catalog()
		if err != nil {
			return "", nil, err
		}
		envs, err := cat.ResolveMany(b.Envs)
		if err != nil {
			return "", nil, err
		}
		if len(envs) > 50 {
			return "", nil, lab.Errorf("deploy at most 50 environments at once")
		}
		o, err := deployOptions()
		if err != nil {
			return "", nil, err
		}
		if err := s.memoryOK(r, u); err != nil {
			return "", nil, err
		}
		adding, err := s.newOnRange(ctx, rg, envs)
		if err != nil {
			return "", nil, err
		}
		if err := s.checkQuota(ctx, u, rg, adding); err != nil {
			return "", nil, err
		}
		names := make([]string, len(envs))
		for i, e := range envs {
			names[i] = strconv.Itoa(e.ID)
		}
		return "deploy " + strings.Join(names, ", "), func(ctx context.Context, out *jobs.Output) error {
			if _, err := s.E.EnsureNetwork(ctx, rg, true, out); err != nil {
				return err
			}
			failed := 0
			for _, env := range envs {
				// Checked again here: other jobs may have added labs since the request.
				err := s.roomFor(ctx, u, rg, env)
				if err == nil {
					err = s.deployOne(ctx, r, u, rg, env, o, false, out)
				} else {
					s.event(r, Event{Name: "lab.deploy", Result: Denied, Reason: "quota", Target: fmt.Sprintf("[%d] %s", env.ID, env.Path),
						Env: env.Path, Network: rg.Network})
				}
				if err != nil {
					failed++
					out.Printf("[%d] %s failed: %v", env.ID, env.Path, err)
				}
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d environment(s) failed", failed, len(envs))
			}
			return nil
		}, nil

	case "down", "stop", "start", "reset":
		targets, err := s.targets(r, u, b)
		if err != nil {
			return "", nil, err
		}
		if name == "start" || name == "reset" {
			starting := 0
			for _, l := range targets {
				if l.Running() == 0 {
					starting++
				}
			}
			if err := s.checkQuota(ctx, u, rg, starting); err != nil {
				return "", nil, err
			}
		}
		verb := map[string]string{"down": "remove", "stop": "stop", "start": "start", "reset": "reset"}[name]
		event := "lab." + verb
		labels := make([]string, len(targets))
		for i, l := range targets {
			labels[i] = l.Label()
		}
		return verb + " " + strings.Join(labels, ", "), func(ctx context.Context, out *jobs.Output) error {
			failed := 0
			for _, l := range targets {
				err := s.labAction(ctx, r, u, name, l, b, out)
				s.labEvent(r, u, event, l, err, nil)
				if err != nil {
					failed++
					if l.Hidden && !u.IsAdmin() && !userFacing(err) {
						out.Printf("%s: failed (request %s)", l.Label(), requestID(r))
					} else {
						out.Printf("%s: %v", l.Label(), err)
					}
					continue
				}
				out.Printf("%s %s", map[string]string{"down": "removed", "stop": "stopped", "start": "started", "reset": "reset"}[name], l.Label())
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d lab(s) failed", failed, len(targets))
			}
			return nil
		}, nil

	case "random":
		count := max(b.Count, 1)
		if count > 10 {
			return "", nil, lab.Errorf("at most 10 hidden labs at once")
		}
		o, err := deployOptions()
		if err != nil {
			return "", nil, err
		}
		if err := s.memoryOK(r, u); err != nil {
			return "", nil, err
		}
		if err := s.checkQuota(ctx, u, rg, count); err != nil {
			return "", nil, err
		}
		title := fmt.Sprintf("random %d hidden lab(s)", count)
		if b.Tag != "" {
			title += " tagged " + b.Tag
		}
		return title, func(ctx context.Context, out *jobs.Output) error {
			return s.random(ctx, r, u, rg, count, b.Tag, o, out)
		}, nil

	case "destroy":
		return "remove every lab on " + rg.Network, func(ctx context.Context, out *jobs.Output) error {
			labs, err := s.E.Labs(ctx, rg.Network)
			if err != nil {
				return err
			}
			for _, l := range labs {
				var w io.Writer = out
				if l.Hidden && !u.IsAdmin() {
					w = io.Discard
				}
				if err := s.E.Remove(ctx, l.Project, true, w); err != nil {
					s.event(r, Event{Name: "range.destroy", Result: Failure, Target: rg.Network, Network: rg.Network,
						Detail: map[string]any{"error": err.Error()}})
					return err
				}
				_ = s.DB.ForgetLab(l.Project)
				out.Printf("removed %s", l.Label())
			}
			s.event(r, Event{Name: "range.destroy", Target: rg.Network, Network: rg.Network, Detail: map[string]any{"labs": len(labs)}})
			return nil
		}, nil
	}

	if !u.IsAdmin() {
		reason := "admin_only_action"
		if !slices.Contains([]string{"update", "pull", "prune"}, name) {
			reason = "no_such_action"
		}
		s.event(r, Event{Name: "authz.denied", Result: Denied, Reason: reason, Target: quoteRaw(name)})
		return "", nil, store.ErrNotFound
	}
	switch name {
	case "update":
		return map[bool]string{true: "check for Vulhub updates", false: "update Vulhub"}[b.Check],
			func(ctx context.Context, out *jobs.Output) error { return s.update(ctx, r, b.Check, out) }, nil
	case "pull":
		cat, err := s.E.Catalog()
		if err != nil {
			return "", nil, err
		}
		envs, err := cat.ResolveMany(b.Envs)
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("pull images for %d environment(s)", len(envs)), func(ctx context.Context, out *jobs.Output) error {
			var failed []string
			for _, env := range envs {
				out.Printf("pulling [%d] %s", env.ID, env.Path)
				if err := docker.ComposePull(ctx, out, cat.ComposeFile(env)); err != nil {
					failed = append(failed, env.Path)
					out.Printf("[%d] %s: %v", env.ID, env.Path, err)
				}
			}
			e := Event{Name: "images.pull", Target: fmt.Sprintf("%d environment(s)", len(envs)),
				Detail: map[string]any{"ok": len(envs) - len(failed), "failed": len(failed)}}
			if len(failed) > 0 {
				e.Result, e.Detail["failed_envs"] = Failure, failed
			}
			s.event(r, e)
			if len(failed) > 0 {
				return fmt.Errorf("%d of %d failed", len(failed), len(envs))
			}
			return nil
		}, nil
	case "prune":
		return map[bool]string{true: "list unused images", false: "prune unused images"}[b.DryRun],
			func(ctx context.Context, out *jobs.Output) error { return s.prune(ctx, r, b.DryRun, out) }, nil
	}
	return "", nil, store.ErrNotFound
}

// newOnRange counts the environments not yet deployed (visibly) on the
// range: deploying one again replaces it and does not add a lab.
func (s *Server) newOnRange(ctx context.Context, rg lab.Range, envs []*catalog.Environment) (int, error) {
	labs, err := s.E.Labs(ctx, rg.Network)
	if err != nil {
		return 0, err
	}
	// A stopped lab of the same environment starts again, so it counts.
	have := map[string]bool{}
	for _, l := range labs {
		if !l.Hidden && l.Running() > 0 {
			have[l.Path] = true
		}
	}
	n := 0
	for _, e := range envs {
		if !have[e.Path] {
			n++
		}
	}
	return n, nil
}

// checkQuota refuses starting labs past the user's limit. Only running labs
// count: expired labs are stopped, and they use no memory or CPU.
func (s *Server) checkQuota(ctx context.Context, u *store.User, rg lab.Range, adding int) error {
	q := s.QuotaOf(u)
	if q.MaxLabs == 0 || adding == 0 {
		return nil
	}
	labs, err := s.E.Labs(ctx, rg.Network)
	if err != nil {
		return err
	}
	running := 0
	for _, l := range labs {
		if l.Running() > 0 {
			running++
		}
	}
	if running+adding > q.MaxLabs {
		return lab.Errorf("you can run %d lab(s) at a time and have %d running; stop or remove one first", q.MaxLabs, running)
	}
	return nil
}

// roomFor refuses env when deploying it would pass the user's lab limit.
func (s *Server) roomFor(ctx context.Context, u *store.User, rg lab.Range, env *catalog.Environment) error {
	adding, err := s.newOnRange(ctx, rg, []*catalog.Environment{env})
	if err != nil {
		return err
	}
	return s.checkQuota(ctx, u, rg, adding)
}

// labEvent records an action on a lab; err nil means it worked.
func (s *Server) labEvent(r *http.Request, u *store.User, name string, l *lab.Lab, err error, detail map[string]any) {
	e := Event{Name: name, Target: l.Label(), Lab: l.Project, Network: l.Network, Owner: s.OwnerOf(l),
		CrossUser: !s.mine(u, l), Env: l.Path, Hidden: l.Hidden, Detail: detail}
	if err != nil {
		if e.Detail == nil {
			e.Detail = map[string]any{}
		}
		e.Result, e.Detail["error"] = Failure, err.Error()
	}
	s.event(r, e)
}

// bookkeepingTimeout bounds the clean-up and recording a deploy does after
// it failed or was cancelled.
const bookkeepingTimeout = time.Minute

// deployOne checks and deploys one environment and records it. A lab that
// started is always recorded, even when the deploy failed or its job was
// cancelled, so it still expires and counts towards the user's limit;
// a hidden lab that did not deploy is removed.
func (s *Server) deployOne(ctx context.Context, r *http.Request, u *store.User, rg lab.Range, env *catalog.Environment,
	o lab.Options, hidden bool, out *jobs.Output) (err error) {
	q := s.QuotaOf(u)
	alias := o.Alias
	if alias == "" {
		alias = env.Alias
	}
	var warnings []string
	defer func() {
		e := Event{Name: "lab.deploy", Target: fmt.Sprintf("[%d] %s", env.ID, env.Path), Lab: rg.Project(alias),
			Network: rg.Network, Env: env.Path, Owner: rg.Owner,
			Detail: map[string]any{"egress": o.Egress, "memory": o.Memory, "hidden": hidden}}
		if len(warnings) > 0 {
			e.Detail["risky"] = warnings
		}
		if hidden {
			e.Name, e.Target, e.Hidden = "lab.deploy_hidden", alias, true
		}
		if err != nil {
			e.Result, e.Detail["error"] = Failure, err.Error()
		}
		s.event(r, e)
	}()
	if !q.Risky {
		if warnings, err = s.E.Warnings(ctx, env); err != nil {
			return err
		}
		if len(warnings) > 0 {
			if hidden {
				return lab.Errorf("needs weakened isolation")
			}
			return lab.Errorf("not allowed for users: %s", strings.Join(warnings, "; "))
		}
	}
	if !hidden {
		if err := s.E.CheckDeployable(ctx, rg, env); err != nil {
			return err
		}
		out.Printf("deploying [%d] %s", env.ID, env.Path)
	}
	o.Hidden = hidden
	// Compose's output names the images and services of a hidden lab.
	var w io.Writer = out
	if hidden && !u.IsAdmin() {
		w = io.Discard
	}
	warnings, err = s.E.Deploy(ctx, rg, env, o, w)
	meta := store.LabMeta{Project: rg.Project(alias), EnvPath: env.Path, OwnerName: u.Username, Egress: o.Egress, Risky: len(warnings) > 0}
	if err != nil {
		// The job may have been cancelled (by the user, or because the
		// server is stopping), so ctx may be done: clean up and record on a
		// context of our own, or a lab that started would go unrecorded and
		// never expire.
		after, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
		defer cancel()
		if hidden {
			_ = s.E.Remove(after, rg.Project(o.Alias), true, nil)
			return err
		}
		// What did start stays, so its logs can be read; record it so it
		// still expires and counts towards the limit.
		if cs, _ := docker.Containers(after, compose.LabelProject+"="+rg.Project(alias)); len(cs) > 0 {
			if rerr := s.DB.RecordDeploy(meta, u.ID, q.TTL); rerr != nil {
				out.Printf("[%d] could not record the lab: %v", env.ID, rerr)
			}
			out.Printf("[%d] the lab is on the dashboard: read its logs there, then reset or remove it", env.ID)
		}
		return err
	}
	if !hidden {
		for _, w := range warnings {
			out.Printf("warning: %s", w)
		}
	}
	if err := s.DB.RecordDeploy(meta, u.ID, q.TTL); err != nil {
		return err
	}
	_ = s.DB.CountDeploy(u.ID, env.Path)
	if !hidden {
		out.Printf("deployed [%d] %s as %s", env.ID, env.Path, alias)
	}
	return nil
}

// targets resolves the labs named in a request that u may manage.
func (s *Server) targets(r *http.Request, u *store.User, b actionBody) ([]*lab.Lab, error) {
	ctx := r.Context()
	rg := s.RangeOf(u)
	if b.All {
		return s.E.Labs(ctx, rg.Network)
	}
	if len(b.Labs) == 0 {
		return nil, lab.Errorf("no labs given")
	}
	all, err := s.E.Labs(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []*lab.Lab
	for _, name := range b.Labs {
		i := slices.IndexFunc(all, func(l *lab.Lab) bool { return l.Project == name })
		switch {
		case i < 0:
			s.denied(r, "no_such_lab", name, nil)
			return nil, lab.Errorf("no lab %q", name)
		case !s.canManage(u, all[i]):
			s.denied(r, "not_owner", name, all[i])
			return nil, lab.Errorf("no lab %q", name)
		}
		out = append(out, all[i])
	}
	return out, nil
}

// labAction runs a lab action in a job. Starting a stopped lab is checked
// against the quota again: other jobs may have started labs meanwhile.
func (s *Server) labAction(ctx context.Context, r *http.Request, u *store.User, name string, l *lab.Lab, b actionBody, out *jobs.Output) error {
	// Compose's output names the services of a hidden lab.
	var w io.Writer = out
	if l.Hidden && !u.IsAdmin() {
		w = io.Discard
	}
	if name == "start" || name == "reset" {
		now, err := s.E.LabByProject(ctx, l.Project)
		if err != nil {
			return err
		}
		if now == nil {
			return lab.Errorf("it no longer exists")
		}
		if now.Running() == 0 {
			if err := s.checkQuota(ctx, u, s.RangeOf(u), 1); err != nil {
				return err
			}
		}
		l = now
	}
	switch name {
	case "down":
		if err := s.E.Remove(ctx, l.Project, !b.KeepVolumes, w); err != nil {
			return err
		}
		return s.DB.ForgetLab(l.Project)
	case "stop":
		return s.E.Lifecycle(ctx, l.Project, "stop", w)
	case "start":
		if err := s.E.Lifecycle(ctx, l.Project, "start", w); err != nil {
			return err
		}
		return s.rearm(u, l)
	case "reset":
		owner := s.ownerRange(l)
		quota := s.QuotaOf(u)
		if err := s.E.Reset(ctx, owner, l, func(o *lab.Options) {
			if !u.IsAdmin() {
				o.Egress, o.Memory, o.ForceMemory = false, quota.Memory, true
				o.PidsLimit, o.CPUs = s.S.UserPids, s.S.UserCPUs
			}
		}, w); err != nil {
			return err
		}
		return s.rearm(u, l)
	}
	return nil
}

// rearm gives a started or reset lab a fresh lifetime if it expires.
func (s *Server) rearm(u *store.User, l *lab.Lab) error {
	m, err := s.DB.Lab(l.Project)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if m.Expires == nil {
		return nil
	}
	ttl := s.QuotaOf(u).TTL
	if ttl == 0 {
		ttl = time.Duration(*m.Expires-m.Created) * time.Second
	}
	t := time.Now().Add(ttl).Unix()
	return s.DB.SetExpiry(l.Project, &t)
}

// ownerRange returns the range a lab lives on.
func (s *Server) ownerRange(l *lab.Lab) lab.Range {
	if name, ok := strings.CutPrefix(l.Network, "vdu-"); ok {
		return lab.UserRange(name)
	}
	return lab.AdminRange(l.Network, l.Owner)
}

func (s *Server) random(ctx context.Context, r *http.Request, u *store.User, rg lab.Range, count int, tag string,
	o lab.Options, out *jobs.Output) error {
	cat, err := s.E.Catalog()
	if err != nil {
		return err
	}
	current, err := s.E.Labs(ctx, rg.Network)
	if err != nil {
		return err
	}
	deployed, taken := map[string]bool{}, map[string]bool{}
	for _, l := range current {
		deployed[l.Path], taken[l.Alias] = true, true
	}
	var candidates []*catalog.Environment
	for _, e := range cat.Filter(tag, "", "") {
		if !deployed[e.Path] {
			candidates = append(candidates, e)
		}
	}
	if len(candidates) == 0 {
		return lab.Errorf("no undeployed environment matches")
	}
	shuffle(candidates)
	if _, err := s.E.EnsureNetwork(ctx, rg, true, out); err != nil {
		return err
	}
	var aliases []string
	failures := 0
	for _, env := range candidates {
		if len(aliases) == count || failures > count+4 || ctx.Err() != nil {
			break
		}
		// Checked again for each lab: other jobs may have started labs.
		if err := s.checkQuota(ctx, u, rg, 1); err != nil {
			if len(aliases) > 0 {
				out.Printf("ready: %s", strings.Join(aliases, ", "))
			}
			return err
		}
		alias := ""
		for alias == "" || taken[alias] {
			alias = lab.HiddenPrefix + randomHex(2)
		}
		taken[alias] = true
		out.Printf("deploying hidden lab %s", alias)
		lo := o
		lo.Alias = alias
		if err := s.deployOne(ctx, r, u, rg, env, lo, true, out); err != nil {
			failures++
			out.Printf("  it could not start here; trying another")
			continue
		}
		aliases = append(aliases, alias)
	}
	if len(aliases) < count {
		return fmt.Errorf("deployed %d of %d hidden lab(s)", len(aliases), count)
	}
	out.Printf("ready: %s", strings.Join(aliases, ", "))
	return nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func shuffle[T any](s []T) {
	for i := len(s) - 1; i > 0; i-- {
		var b [8]byte
		_, _ = rand.Read(b[:])
		j := int((uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
			uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7]&0x7f)<<56) % uint64(i+1))
		s[i], s[j] = s[j], s[i]
	}
}

func (s *Server) update(ctx context.Context, r *http.Request, check bool, out *jobs.Output) (err error) {
	var res *vulhub.Result
	defer func() {
		if check {
			return
		}
		e := Event{Name: "vulhub.update"}
		if res != nil {
			e.Detail = map[string]any{"old_rev": res.OldRev, "new_rev": res.NewRev, "commits": res.Commits, "added": len(res.Added)}
		}
		if err != nil {
			if e.Detail == nil {
				e.Detail = map[string]any{}
			}
			e.Result, e.Detail["error"] = Failure, err.Error()
		}
		s.event(r, e)
	}()
	res, err = vulhub.Update(ctx, s.S.VulhubDir, check)
	if err != nil {
		return err
	}
	cat, err := s.E.Catalog()
	if err != nil {
		return err
	}
	if !res.Updated() {
		out.Printf("Vulhub is up to date (%.8s)", res.OldRev)
		return nil
	}
	verb := "pulled"
	if check {
		verb = "available"
	}
	out.Printf("%d commit(s) %s: %.8s -> %.8s", res.Commits, verb, res.OldRev, res.NewRev)
	describe := func(path string) string {
		if e := cat.Get(path); e != nil {
			return fmt.Sprintf("[%d] %s  %s", e.ID, e.Path, e.Name)
		}
		return path
	}
	if len(res.Added) > 0 {
		out.Printf("new environments (%d):", len(res.Added))
		for _, p := range res.Added {
			out.Printf("  %s", describe(p))
		}
	}
	if len(res.Changed) > 0 {
		out.Printf("changed environments (%d):", len(res.Changed))
		for _, p := range res.Changed {
			out.Printf("  %s", describe(p))
		}
	}
	if len(res.Removed) > 0 {
		out.Printf("removed environments (%d):", len(res.Removed))
		for _, p := range res.Removed {
			out.Printf("  %s", p)
		}
	}
	if check {
		out.Printf("run the update to apply")
		return nil
	}
	record := map[string]any{"date": time.Now().UTC().Format(time.RFC3339), "old_rev": res.OldRev,
		"new_rev": res.NewRev, "commits": res.Commits, "added": res.Added, "removed": res.Removed, "changed": res.Changed}
	data, _ := json.MarshalIndent(record, "", "  ")
	_ = os.WriteFile(filepath.Join(s.S.StateDir, lab.LastUpdateFile), data, 0o600)
	return nil
}

func (s *Server) prune(ctx context.Context, r *http.Request, dryRun bool, out *jobs.Output) error {
	used, err := docker.UsedImageIDs(ctx)
	if err != nil {
		return err
	}
	var candidates []docker.Image
	for _, ref := range []string{"vulhub/*", "vd-*", "vdu-*"} {
		imgs, err := docker.Images(ctx, ref)
		if err != nil {
			return err
		}
		candidates = append(candidates, imgs...)
	}
	seen := map[string]bool{}
	var unused []docker.Image
	for _, img := range candidates {
		inUse := false
		for id := range used {
			if strings.HasPrefix(id, img.ID) {
				inUse = true
			}
		}
		if !inUse && !seen[img.Ref()] {
			seen[img.Ref()] = true
			unused = append(unused, img)
		}
	}
	if len(unused) == 0 {
		out.Printf("no unused Vulhub images")
		return nil
	}
	for _, img := range unused {
		out.Printf("%-50s %s", img.Ref(), img.Size)
	}
	if dryRun {
		out.Printf("%d unused image(s)", len(unused))
		s.event(r, Event{Name: "images.prune", Detail: map[string]any{"dry_run": true, "unused": len(unused)}})
		return nil
	}
	var removed, failed []string
	for _, img := range unused {
		if err := docker.ImageRemove(ctx, img.Ref()); err != nil {
			failed = append(failed, img.Ref())
			out.Printf("%v", err)
			continue
		}
		removed = append(removed, img.Ref())
		out.Printf("removed %s", img.Ref())
	}
	e := Event{Name: "images.prune", Target: fmt.Sprintf("%d image(s)", len(removed)),
		Detail: map[string]any{"dry_run": false, "removed": removed}}
	if len(failed) > 0 {
		e.Result, e.Detail["failed"] = Failure, failed
	}
	s.event(r, e)
	return nil
}

// Jobs ---------------------------------------------------------------------------

// submit queues a job of u's and answers the request when it cannot. The
// job checks first that u may still act, and hides host paths and internal
// errors from users.
func (s *Server) submit(w http.ResponseWriter, r *http.Request, u *store.User, title string, fn jobs.Func) (*jobs.Job, bool) {
	limit := MaxUserJobs
	if u.IsAdmin() {
		limit = 0
	}
	run := func(ctx context.Context, out *jobs.Output) error {
		// The account may have been disabled or deleted while this waited.
		now, err := s.DB.User(u.ID)
		if err != nil || now.Username != u.Username || now.Disabled || now.Role != u.Role {
			return errors.New("your account changed since this was queued; nothing was done")
		}
		if u.IsAdmin() {
			return fn(ctx, out)
		}
		out.SetFilter(s.redact)
		err = fn(ctx, out)
		if err != nil && !userFacing(err) && ctx.Err() == nil {
			var de *docker.Error
			var ve *vulhub.Error
			if errors.As(err, &de) || errors.As(err, &ve) || strings.HasPrefix(err.Error(), "internal error") {
				s.event(r, Event{Name: "job.error", Result: Failure, Level: slog.LevelError, Target: title, Detail: map[string]any{"error": err.Error()}})
				return fmt.Errorf("internal error (request %s)", requestID(r))
			}
		}
		return err
	}
	job, err := s.Jobs.Run(jobs.Spec{UserID: u.ID, User: u.Username, Title: title, RequestID: requestID(r), Limit: limit}, run)
	switch {
	case errors.Is(err, jobs.ErrUserLimit):
		s.event(r, Event{Name: "job.rejected", Result: Denied, Reason: "user_limit", Target: title, Status: http.StatusTooManyRequests})
		writeErr(w, http.StatusTooManyRequests, "%s", err.Error())
		return nil, false
	case err != nil:
		s.event(r, Event{Name: "job.rejected", Result: Denied, Reason: "queue_full", Target: title, Status: http.StatusServiceUnavailable})
		writeErr(w, http.StatusServiceUnavailable, "%s", err.Error())
		return nil, false
	}
	s.event(r, Event{Name: "job.submit", Target: title, JobID: job.ID})
	return job, true
}

// jobFinished records the end of every job.
func (s *Server) jobFinished(j *jobs.Job) {
	e := Event{Name: "job.finish", Actor: j.User, Target: j.Title, JobID: j.ID, RequestID: j.RequestID,
		Detail: map[string]any{"status": j.Status}}
	if j.Started != nil && j.Finished != nil {
		e.Detail["duration_ms"] = j.Finished.Sub(*j.Started).Milliseconds()
	}
	if j.Status != jobs.Done {
		e.Result = Failure
		if j.Error != "" {
			e.Detail["error"] = j.Error
		}
	}
	s.event(nil, e)
}

func (s *Server) apiJobs(w http.ResponseWriter, r *http.Request, u *store.User) {
	if u.IsAdmin() && r.URL.Query().Get("all") == "1" {
		writeJSON(w, 200, s.Jobs.List(0))
		return
	}
	out := []jobs.Job{}
	for _, j := range s.Jobs.List(u.ID) {
		if j.User == u.Username {
			out = append(out, j)
		}
	}
	writeJSON(w, 200, out)
}

// jobFromPath returns the job in the URL if u may see it. Jobs are kept by
// user ID and name, so a new account never sees an old one's jobs.
func (s *Server) jobFromPath(r *http.Request, u *store.User) (jobs.Job, bool) {
	raw := r.PathValue("id")
	id, _ := strconv.ParseInt(raw, 10, 64)
	job, _, ok := s.Jobs.Get(id, 1<<30)
	switch {
	case !ok:
		s.event(r, Event{Name: "authz.denied", Result: Denied, Reason: "no_such_job", Target: quoteRaw(raw)})
		return jobs.Job{}, false
	case !u.IsAdmin() && (job.UserID != u.ID || job.User != u.Username):
		s.event(r, Event{Name: "authz.denied", Result: Denied, Reason: "not_owner", Target: job.Title, Owner: job.User,
			JobID: job.ID, CrossUser: true})
		return jobs.Job{}, false
	}
	return job, true
}

func (s *Server) apiJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	if _, ok := s.jobFromPath(r, u); !ok {
		writeErr(w, 404, "no such job")
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	since, _ := strconv.Atoi(r.URL.Query().Get("since"))
	job, lines, _ := s.Jobs.Get(id, since)
	writeJSON(w, 200, map[string]any{"job": job, "since": since, "output": nonNil(lines)})
}

func (s *Server) apiCancel(w http.ResponseWriter, r *http.Request, u *store.User) {
	job, ok := s.jobFromPath(r, u)
	if !ok {
		writeErr(w, 404, "no such job")
		return
	}
	s.Jobs.Cancel(job.ID)
	s.event(r, Event{Name: "job.cancel", Target: job.Title, JobID: job.ID, Owner: job.User, CrossUser: job.UserID != u.ID})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// Account ------------------------------------------------------------------------

func (s *Server) apiSessions(w http.ResponseWriter, r *http.Request, u *store.User) {
	token := ""
	if c, err := r.Cookie(Cookie); err == nil {
		token = c.Value
	}
	sessions, err := s.DB.Sessions(u.ID, token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, nonNil(sessions))
}

func (s *Server) apiPassword(w http.ResponseWriter, r *http.Request, u *store.User) {
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := readJSON(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	// The same lockout as logins, by address and by account: a stolen
	// session must not be a way to guess the password.
	keys := []lockKey{{"ip:" + clientIP(r), ipRule}, {"pw:" + u.Username, passwordRule}}
	if ok, reason := s.authenticate(r, keys, u.Username, body.Current, "account.password_change", "current_password"); ok == nil {
		if reason == "locked_out" {
			writeErr(w, http.StatusTooManyRequests, "too many wrong passwords; try again later")
			return
		}
		writeErr(w, 422, "the current password is wrong")
		return
	}
	if err := s.DB.SetPassword(u.ID, body.New); err != nil {
		s.event(r, Event{Name: "account.password_change", Result: Failure, Reason: "invalid"})
		s.fail(w, r, err)
		return
	}
	// SetPassword ended every session. Keep this browser logged in, under a
	// new session ID: the other sessions stay ended.
	rotated := false
	if _, err := r.Cookie(Cookie); err == nil && infoOf(r).session != "" {
		token, err := s.DB.CreateSession(u.ID, clientIP(r), r.UserAgent())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if _, sess, err := s.DB.Session(token, 0); err == nil {
			infoOf(r).session = sess.ID
		}
		s.setSession(w, r, token)
		rotated = true
	}
	s.event(r, Event{Name: "account.password_change", Detail: map[string]any{"sessions_revoked": "others", "session_rotated": rotated}})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) apiLogoutOthers(w http.ResponseWriter, r *http.Request, u *store.User) {
	token := ""
	if c, err := r.Cookie(Cookie); err == nil {
		token = c.Value
	}
	if err := s.DB.DeleteOtherSessions(u.ID, token); err != nil {
		s.fail(w, r, err)
		return
	}
	s.event(r, Event{Name: "account.logout_others"})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
