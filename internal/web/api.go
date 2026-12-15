package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	m.HandleFunc("DELETE /api/admin/users/{id}", s.admin(s.apiDeleteUser))
	m.HandleFunc("GET /api/admin/audit", s.admin(s.apiAudit))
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
		action := "unsolve"
		if *body.Solved {
			action = "solve"
		}
		s.audit(r, u, action, fmt.Sprintf("[%d] %s", env.ID, env.Path), "")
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

func (s *Server) apiHistory(w http.ResponseWriter, r *http.Request, u *store.User) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	events, err := s.DB.Audit(store.AuditQuery{User: u.Username, Before: before, Limit: 100})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, events)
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

// labFromPath returns the lab named in the URL if u may manage it.
func (s *Server) labFromPath(r *http.Request, u *store.User) (*lab.Lab, error) {
	l, err := s.E.LabByProject(r.Context(), r.PathValue("project"))
	if err != nil {
		return nil, err
	}
	if l == nil || !s.canManage(u, l) {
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
	action := []string{"logs", "--no-color", "--tail", strconv.Itoa(tail)}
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
		buf.WriteString("\n" + err.Error())
	}
	writeJSON(w, 200, map[string]string{"text": buf.String()})
}

func (s *Server) apiReveal(w http.ResponseWriter, r *http.Request, u *store.User) {
	l, err := s.labFromPath(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, u, "reveal", l.Alias, l.Path)
	out := map[string]any{"alias": l.Alias, "path": l.Path}
	if l.Env != nil {
		out["environment"] = l.Env
	}
	writeJSON(w, 200, out)
}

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
	metas, _ := s.DB.LabMetas()
	if metas[l.Project] == nil {
		_ = s.DB.RecordLab(l.Project, 0, l.Path, 0)
	}
	var expires *int64
	switch {
	case body.Never:
		if !u.IsAdmin() {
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
	if err := s.DB.SetExpiry(l.Project, expires); err != nil {
		s.fail(w, r, err)
		return
	}
	detail := "never"
	if expires != nil {
		detail = time.Unix(*expires, 0).UTC().Format(time.RFC3339)
	}
	s.audit(r, u, "extend", l.Label(), detail)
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
	views, err := s.LabViews(ctx, u, all)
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
		for _, c := range v.Containers {
			st, ok := stats[c.Container]
			if !ok {
				continue
			}
			rows = append(rows, row{v.Project, v.Alias, v.Owner, c.Container, c.Service, st.CPUPerc, st.MemUsage, st.MemPerc})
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
	job, err := s.Jobs.Submit(u.ID, u.Username, title, fn)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "%s", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

// action validates a request and returns the job to run.
func (s *Server) action(r *http.Request, u *store.User, name string, b actionBody) (string, jobs.Func, error) {
	ctx := r.Context()
	ip := clientIP(r)
	rg := s.RangeOf(u)
	quota := s.QuotaOf(u)
	logEvent := func(action, target, detail string) { s.DB.Log(u.Username, ip, action, target, detail) }

	deployOptions := func() (lab.Options, error) {
		o := lab.Options{Egress: s.S.Egress, Memory: quota.Memory, ForceMemory: !u.IsAdmin()}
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
			if !config.ValidMemory(b.Memory) {
				return o, lab.Errorf("invalid memory size %q; use e.g. 512m or 2g", b.Memory)
			}
			if !u.IsAdmin() && config.MemoryBytes(b.Memory) > config.MemoryBytes(quota.Memory) && quota.Memory != "" {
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
		if err := s.memoryOK(u); err != nil {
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
					err = s.deployOne(ctx, u, rg, env, o, false, out, logEvent)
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
		targets, err := s.targets(ctx, u, b)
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
		labels := make([]string, len(targets))
		for i, l := range targets {
			labels[i] = l.Label()
		}
		return verb + " " + strings.Join(labels, ", "), func(ctx context.Context, out *jobs.Output) error {
			failed := 0
			for _, l := range targets {
				if err := s.labAction(ctx, u, name, l, b, out); err != nil {
					failed++
					out.Printf("%s: %v", l.Label(), err)
					continue
				}
				logEvent(name, l.Label(), "")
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
		if err := s.memoryOK(u); err != nil {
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
			return s.random(ctx, u, rg, count, b.Tag, o, out, logEvent)
		}, nil

	case "destroy":
		return "remove every lab on " + rg.Network, func(ctx context.Context, out *jobs.Output) error {
			labs, err := s.E.Labs(ctx, rg.Network)
			if err != nil {
				return err
			}
			for _, l := range labs {
				if err := s.E.Remove(ctx, l.Project, true, out); err != nil {
					return err
				}
				_ = s.DB.ForgetLab(l.Project)
				out.Printf("removed %s", l.Label())
			}
			logEvent("destroy", rg.Network, fmt.Sprintf("%d lab(s)", len(labs)))
			return nil
		}, nil
	}

	if !u.IsAdmin() {
		return "", nil, store.ErrNotFound
	}
	switch name {
	case "update":
		return map[bool]string{true: "check for Vulhub updates", false: "update Vulhub"}[b.Check],
			func(ctx context.Context, out *jobs.Output) error { return s.update(ctx, b.Check, out, logEvent) }, nil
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
			failed := 0
			for _, env := range envs {
				out.Printf("pulling [%d] %s", env.ID, env.Path)
				if err := docker.ComposePull(ctx, out, cat.ComposeFile(env)); err != nil {
					failed++
					out.Printf("[%d] %s: %v", env.ID, env.Path, err)
				}
			}
			logEvent("pull", fmt.Sprintf("%d environment(s)", len(envs)), "")
			if failed > 0 {
				return fmt.Errorf("%d of %d failed", failed, len(envs))
			}
			return nil
		}, nil
	case "prune":
		return map[bool]string{true: "list unused images", false: "prune unused images"}[b.DryRun],
			func(ctx context.Context, out *jobs.Output) error { return s.prune(ctx, b.DryRun, out, logEvent) }, nil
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

// deployOne checks and deploys one environment and records it.
func (s *Server) deployOne(ctx context.Context, u *store.User, rg lab.Range, env *catalog.Environment,
	o lab.Options, hidden bool, out *jobs.Output, logEvent func(string, string, string)) error {
	q := s.QuotaOf(u)
	if !q.Risky {
		warnings, err := s.E.Warnings(ctx, env)
		if err != nil {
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
	warnings, err := s.E.Deploy(ctx, rg, env, o, out)
	if err != nil {
		if hidden {
			_ = s.E.Remove(context.WithoutCancel(ctx), rg.Project(o.Alias), true, nil)
			return err
		}
		// What did start stays, so its logs can be read; record it so it
		// still expires and counts towards the limit.
		alias := o.Alias
		if alias == "" {
			alias = env.Alias
		}
		if cs, _ := docker.Containers(ctx, compose.LabelProject+"="+rg.Project(alias)); len(cs) > 0 {
			_ = s.DB.RecordLab(rg.Project(alias), u.ID, env.Path, q.TTL)
			out.Printf("[%d] the lab is on the dashboard: read its logs there, then reset or remove it", env.ID)
		}
		return err
	}
	for _, w := range warnings {
		out.Printf("warning: %s", w)
	}
	alias := o.Alias
	if alias == "" {
		alias = env.Alias
	}
	if err := s.DB.RecordLab(rg.Project(alias), u.ID, env.Path, q.TTL); err != nil {
		return err
	}
	_ = s.DB.CountDeploy(u.ID, env.Path)
	if hidden {
		logEvent("deploy-hidden", alias, env.Path)
	} else {
		logEvent("deploy", fmt.Sprintf("[%d] %s", env.ID, env.Path), "")
		out.Printf("deployed [%d] %s as %s", env.ID, env.Path, alias)
	}
	return nil
}

// targets resolves the labs named in a request that u may manage.
func (s *Server) targets(ctx context.Context, u *store.User, b actionBody) ([]*lab.Lab, error) {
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
		if i < 0 || !s.canManage(u, all[i]) {
			return nil, lab.Errorf("no lab %q", name)
		}
		out = append(out, all[i])
	}
	return out, nil
}

func (s *Server) labAction(ctx context.Context, u *store.User, name string, l *lab.Lab, b actionBody, out *jobs.Output) error {
	switch name {
	case "down":
		if err := s.E.Remove(ctx, l.Project, !b.KeepVolumes, out); err != nil {
			return err
		}
		return s.DB.ForgetLab(l.Project)
	case "stop":
		return s.E.Lifecycle(ctx, l.Project, "stop", out)
	case "start":
		if err := s.E.Lifecycle(ctx, l.Project, "start", out); err != nil {
			return err
		}
		return s.rearm(u, l)
	case "reset":
		owner := s.ownerRange(l)
		quota := s.QuotaOf(u)
		if err := s.E.Reset(ctx, owner, l, func(o *lab.Options) {
			if !u.IsAdmin() {
				o.Egress, o.Memory, o.ForceMemory = false, quota.Memory, true
			}
		}, out); err != nil {
			return err
		}
		return s.rearm(u, l)
	}
	return nil
}

// rearm gives a started or reset lab a fresh lifetime if it expires.
func (s *Server) rearm(u *store.User, l *lab.Lab) error {
	metas, err := s.DB.LabMetas()
	if err != nil {
		return err
	}
	m := metas[l.Project]
	if m == nil || m.Expires == nil {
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

func (s *Server) random(ctx context.Context, u *store.User, rg lab.Range, count int, tag string,
	o lab.Options, out *jobs.Output, logEvent func(string, string, string)) error {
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
		alias := ""
		for alias == "" || taken[alias] {
			alias = lab.HiddenPrefix + randomHex(2)
		}
		taken[alias] = true
		out.Printf("deploying hidden lab %s", alias)
		lo := o
		lo.Alias = alias
		if err := s.deployOne(ctx, u, rg, env, lo, true, out, logEvent); err != nil {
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

func (s *Server) update(ctx context.Context, check bool, out *jobs.Output, logEvent func(string, string, string)) error {
	res, err := vulhub.Update(ctx, s.S.VulhubDir, check)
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
	logEvent("update", fmt.Sprintf("%.8s -> %.8s", res.OldRev, res.NewRev), fmt.Sprintf("%d new", len(res.Added)))
	return nil
}

func (s *Server) prune(ctx context.Context, dryRun bool, out *jobs.Output, logEvent func(string, string, string)) error {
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
		return nil
	}
	for _, img := range unused {
		if err := docker.ImageRemove(ctx, img.Ref()); err != nil {
			out.Printf("%v", err)
			continue
		}
		out.Printf("removed %s", img.Ref())
	}
	logEvent("prune", fmt.Sprintf("%d image(s)", len(unused)), "")
	return nil
}

// Jobs ---------------------------------------------------------------------------

func (s *Server) apiJobs(w http.ResponseWriter, r *http.Request, u *store.User) {
	uid := u.ID
	if u.IsAdmin() && r.URL.Query().Get("all") == "1" {
		uid = 0
	}
	writeJSON(w, 200, s.Jobs.List(uid))
}

func (s *Server) jobFromPath(r *http.Request, u *store.User) (jobs.Job, bool) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	since, _ := strconv.Atoi(r.URL.Query().Get("since"))
	job, _, ok := s.Jobs.Get(id, since)
	if !ok || (job.UserID != u.ID && !u.IsAdmin()) {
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
	s.audit(r, u, "cancel", job.Title, "")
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
	if _, err := s.DB.Authenticate(u.Username, body.Current); err != nil {
		writeErr(w, 422, "the current password is wrong")
		return
	}
	if err := s.DB.SetPassword(u.ID, body.New); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, u, "password", u.Username, "changed own password")
	writeJSON(w, 200, map[string]any{"ok": true, "relogin": true})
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
	s.audit(r, u, "logout-others", u.Username, "")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
