package web

import (
	"context"
	"net/http"
	"strconv"

	"github.com/dover247/vuldeploy/internal/config"
	"github.com/dover247/vuldeploy/internal/docker"
	"github.com/dover247/vuldeploy/internal/jobs"
	"github.com/dover247/vuldeploy/internal/lab"
	"github.com/dover247/vuldeploy/internal/store"
)

type jobsOutput = jobs.Output

type userView struct {
	*store.User
	Range   string `json:"range"`
	Labs    int    `json:"labs"`
	Running int    `json:"running"`
	Quota   Quota  `json:"quota"`
}

func (s *Server) apiUsers(w http.ResponseWriter, r *http.Request, u *store.User) {
	users, err := s.DB.Users()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	labs, err := s.E.Labs(r.Context(), "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	count, running := map[string]int{}, map[string]int{}
	for _, l := range labs {
		count[l.Network]++
		if l.Running() > 0 {
			running[l.Network]++
		}
	}
	out := []userView{}
	for _, x := range users {
		rg := s.RangeOf(x)
		out = append(out, userView{User: x, Range: rg.Network, Labs: count[rg.Network],
			Running: running[rg.Network], Quota: s.QuotaOf(x)})
	}
	writeJSON(w, 200, out)
}

func (s *Server) apiCreateUser(w http.ResponseWriter, r *http.Request, u *store.User) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := readJSON(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	if body.Role == "" {
		body.Role = store.RoleUser
	}
	created, err := s.DB.CreateUser(body.Username, body.Password, body.Role, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, u, "user-add", created.Username, created.Role)
	writeJSON(w, 201, created)
}

func (s *Server) userFromPath(r *http.Request) (*store.User, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil, store.ErrNotFound
	}
	return s.DB.User(id)
}

func (s *Server) apiUpdateUser(w http.ResponseWriter, r *http.Request, u *store.User) {
	target, err := s.userFromPath(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var body struct {
		Role     *string  `json:"role"`
		Disabled *bool    `json:"disabled"`
		MaxLabs  *int     `json:"max_labs"`
		Memory   *string  `json:"memory"`
		Default  []string `json:"default"` // fields to reset: max_labs, memory
	}
	if err := readJSON(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	demoting := (body.Role != nil && *body.Role != store.RoleAdmin) || (body.Disabled != nil && *body.Disabled)
	if target.IsAdmin() && demoting {
		if n, _ := s.DB.AdminCount(); n <= 1 {
			writeErr(w, 422, "%s is the last admin", target.Username)
			return
		}
	}
	if body.Memory != nil && *body.Memory != "" && !config.ValidMemory(*body.Memory) {
		writeErr(w, 422, "invalid memory size %q; use e.g. 512m or 2g", *body.Memory)
		return
	}
	up := store.UserUpdate{Role: body.Role, Disabled: body.Disabled, MaxLabs: body.MaxLabs, Memory: body.Memory}
	for _, f := range body.Default {
		switch f {
		case "max_labs":
			up.ClearMaxLabs = true
		case "memory":
			up.ClearMemory = true
		}
	}
	if err := s.DB.UpdateUser(target.ID, up); err != nil {
		s.fail(w, r, err)
		return
	}
	updated, _ := s.DB.User(target.ID)
	s.audit(r, u, "user-update", target.Username, describeUpdate(body.Role, body.Disabled, body.MaxLabs, body.Memory, body.Default))
	writeJSON(w, 200, updated)
}

func describeUpdate(role *string, disabled *bool, maxLabs *int, memory *string, reset []string) string {
	var parts []string
	if role != nil {
		parts = append(parts, "role="+*role)
	}
	if disabled != nil {
		parts = append(parts, "disabled="+strconv.FormatBool(*disabled))
	}
	if maxLabs != nil {
		parts = append(parts, "max_labs="+strconv.Itoa(*maxLabs))
	}
	if memory != nil {
		parts = append(parts, "memory="+*memory)
	}
	for _, f := range reset {
		parts = append(parts, f+"=default")
	}
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += " "
		}
		out += p
	}
	return out
}

func (s *Server) apiResetPassword(w http.ResponseWriter, r *http.Request, u *store.User) {
	target, err := s.userFromPath(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := readJSON(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.DB.SetPassword(target.ID, body.Password); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, u, "user-password", target.Username, "set by admin")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) apiDeleteUser(w http.ResponseWriter, r *http.Request, u *store.User) {
	target, err := s.userFromPath(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if target.ID == u.ID {
		writeErr(w, 422, "you cannot delete your own account")
		return
	}
	if target.IsAdmin() {
		if n, _ := s.DB.AdminCount(); n <= 1 {
			writeErr(w, 422, "%s is the last admin", target.Username)
			return
		}
	}
	rg := s.RangeOf(target)
	if err := s.DB.DeleteUser(target.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, u, "user-delete", target.Username, "")
	// Remove the user's own range in the background.
	if !rg.Default {
		_, _ = s.Jobs.Submit(u.ID, u.Username, "remove the range of "+target.Username,
			func(ctx context.Context, out *jobsOutput) error { return s.removeRange(ctx, rg, out) })
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// removeRange removes every lab of a range and its network.
func (s *Server) removeRange(ctx context.Context, rg lab.Range, out *jobsOutput) error {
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
	n, err := docker.NetworkInspect(ctx, rg.Network)
	if err != nil || n == nil {
		return err
	}
	for _, c := range n.Containers {
		_ = docker.NetworkDisconnect(ctx, rg.Network, c.Name)
	}
	if err := docker.NetworkRemove(ctx, rg.Network); err != nil {
		return err
	}
	out.Printf("removed network %s", rg.Network)
	return nil
}

func (s *Server) apiAudit(w http.ResponseWriter, r *http.Request, u *store.User) {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	events, err := s.DB.Audit(store.AuditQuery{User: q.Get("user"), Action: q.Get("action"), Before: before, Limit: limit})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, events)
}

func (s *Server) apiSettings(w http.ResponseWriter, r *http.Request, u *store.User) {
	values := s.S.Values()
	type row struct {
		Key    string `json:"key"`
		Value  string `json:"value"`
		Origin string `json:"origin"`
	}
	var rows []row
	for _, k := range config.Keys() {
		rows = append(rows, row{k, values[k], s.S.Origins[k]})
	}
	writeJSON(w, 200, map[string]any{"config_file": s.S.ConfigFile, "settings": rows})
}
