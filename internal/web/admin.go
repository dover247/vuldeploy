package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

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
		target, _ := actorName(body.Username)
		s.event(r, Event{Name: "user.create", Result: Failure, Reason: "invalid", Target: target, Detail: map[string]any{"error": err.Error()}})
		s.fail(w, r, err)
		return
	}
	s.event(r, Event{Name: "user.create", Target: created.Username, Owner: created.Username, Detail: map[string]any{"role": created.Role}})
	writeJSON(w, 201, created)
}

func (s *Server) userFromPath(r *http.Request) (*store.User, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil, store.ErrNotFound
	}
	return s.DB.User(id)
}

// lastAdmin reports whether target is the only enabled admin.
func (s *Server) lastAdmin(target *store.User) bool {
	if !target.IsAdmin() || target.Disabled {
		return false
	}
	n, err := s.DB.AdminCount()
	return err != nil || n <= 1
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
	ev := func(name string, result, reason string, detail map[string]any) {
		s.event(r, Event{Name: name, Result: result, Reason: reason, Target: target.Username, Owner: target.Username,
			CrossUser: target.ID != u.ID, Detail: detail})
	}
	demoting := (body.Role != nil && *body.Role != store.RoleAdmin) || (body.Disabled != nil && *body.Disabled)
	if demoting && s.lastAdmin(target) {
		ev("user.role_change", Denied, "last_admin", nil)
		writeErr(w, 422, "%s is the last admin", target.Username)
		return
	}
	if body.Memory != nil && *body.Memory != "" {
		if err := checkMemory(*body.Memory); err != nil {
			ev("user.quota_change", Failure, "invalid", map[string]any{"field": "memory", "to": quoteRaw(*body.Memory)})
			s.fail(w, r, err)
			return
		}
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
		ev("user.update", Failure, "invalid", map[string]any{"error": err.Error()})
		s.fail(w, r, err)
		return
	}
	updated, err := s.DB.User(target.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if updated.Role != target.Role {
		ev("user.role_change", Success, "", map[string]any{"from": target.Role, "to": updated.Role})
	}
	if updated.Disabled != target.Disabled {
		if updated.Disabled {
			// Disabled: their sessions are gone (UpdateUser), and so are their jobs.
			ev("user.disable", Success, "", map[string]any{"jobs_cancelled": s.Jobs.CancelUser(target.ID)})
		} else {
			ev("user.enable", Success, "", nil)
		}
	}
	quota := func(v any) any {
		switch x := v.(type) {
		case *int:
			if x != nil {
				return *x
			}
		case *string:
			if x != nil {
				return *x
			}
		}
		return "default"
	}
	if quota(updated.MaxLabs) != quota(target.MaxLabs) {
		ev("user.quota_change", Success, "", map[string]any{"field": "max_labs", "from": quota(target.MaxLabs), "to": quota(updated.MaxLabs)})
	}
	if quota(updated.Memory) != quota(target.Memory) {
		ev("user.quota_change", Success, "", map[string]any{"field": "memory", "from": quota(target.Memory), "to": quota(updated.Memory)})
	}
	writeJSON(w, 200, updated)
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
		s.event(r, Event{Name: "user.password_reset", Result: Failure, Reason: "invalid", Target: target.Username,
			Owner: target.Username, CrossUser: target.ID != u.ID})
		s.fail(w, r, err)
		return
	}
	s.event(r, Event{Name: "user.password_reset", Target: target.Username, Owner: target.Username, CrossUser: target.ID != u.ID,
		Detail: map[string]any{"sessions_revoked": true}})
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
	if s.lastAdmin(target) {
		s.event(r, Event{Name: "user.delete", Result: Denied, Reason: "last_admin", Target: target.Username, Owner: target.Username})
		writeErr(w, 422, "%s is the last admin", target.Username)
		return
	}
	rg := s.RangeOf(target)
	labs := 0
	if !rg.Default {
		if l, err := s.E.Labs(r.Context(), rg.Network); err == nil {
			labs = len(l)
		}
	}
	cancelled := s.Jobs.CancelUser(target.ID)
	if err := s.DB.DeleteUser(target.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.event(r, Event{Name: "user.delete", Target: target.Username, Owner: target.Username, CrossUser: true, Network: rg.Network,
		Detail: map[string]any{"labs_removed": labs, "jobs_cancelled": cancelled}})
	// Remove the user's own range in the background, once their jobs
	// stopped. It runs in the account's system lane, not behind the admin's
	// own jobs.
	out := map[string]any{"ok": true}
	if !rg.Default {
		job, err := s.Jobs.Run(jobs.Spec{UserID: u.ID, User: u.Username, Title: "remove the range of " + target.Username,
			RequestID: requestID(r), Lane: jobs.SystemLane(target.ID), Urgent: true},
			func(ctx context.Context, out *jobsOutput) error {
				s.waitIdle(ctx, target.ID)
				return s.removeRange(ctx, rg, out)
			})
		if err != nil {
			s.event(r, Event{Name: "range.destroy", Result: Failure, Reason: "not_queued", Target: rg.Network,
				Owner: target.Username, CrossUser: true, Network: rg.Network, Detail: map[string]any{"error": err.Error()}})
			out["error"] = fmt.Sprintf("the account is deleted, but removing its range could not start (%v): "+
				"remove its labs and the network %s with 'vuldeploy destroy --user %s'", err, rg.Network, target.Username)
		} else {
			out["job"] = job.ID
		}
	}
	writeJSON(w, 200, out)
}

// waitIdle waits (a while) until a user has no job running, so cleaning up
// after them does not race a job of theirs that is being cancelled.
func (s *Server) waitIdle(ctx context.Context, userID int64) {
	deadline := time.Now().Add(2 * time.Minute)
	for s.Jobs.Running(userID) && time.Now().Before(deadline) && ctx.Err() == nil {
		time.Sleep(200 * time.Millisecond)
	}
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

// labsOf returns the labs a user deployed: their range, or for an admin
// their labs on the shared admin range.
func (s *Server) labsOf(ctx context.Context, target *store.User) ([]*lab.Lab, error) {
	rg := s.RangeOf(target)
	labs, err := s.E.Labs(ctx, rg.Network)
	if err != nil || !rg.Default {
		return labs, err
	}
	var mine []*lab.Lab
	for _, l := range labs {
		if l.Owner == target.Username {
			mine = append(mine, l)
		}
	}
	return mine, nil
}

// apiContain is incident response for a suspect account: disable it, end
// its sessions, cancel its jobs and stop its labs.
func (s *Server) apiContain(w http.ResponseWriter, r *http.Request, u *store.User) {
	target, err := s.userFromPath(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if target.ID == u.ID {
		writeErr(w, 422, "you cannot contain your own account")
		return
	}
	if s.lastAdmin(target) {
		s.event(r, Event{Name: "user.contain", Result: Denied, Reason: "last_admin", Target: target.Username, Owner: target.Username})
		writeErr(w, 422, "%s is the last admin", target.Username)
		return
	}
	sessions, err := s.DB.DeleteSessions(target.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	disabled := true
	if err := s.DB.UpdateUser(target.ID, store.UserUpdate{Disabled: &disabled}); err != nil {
		s.fail(w, r, err)
		return
	}
	cancelled := s.Jobs.CancelUser(target.ID)
	// The account is contained by now; a Docker error only leaves labs running.
	labs, labsErr := s.labsOf(r.Context(), target)
	var running []*lab.Lab
	for _, l := range labs {
		if l.Running() > 0 {
			running = append(running, l)
		}
	}
	var jobID int64
	if len(running) > 0 {
		// The account's system lane: containment must not wait behind the
		// admin's own jobs.
		job, err := s.Jobs.Run(jobs.Spec{UserID: u.ID, User: u.Username, Title: "stop the labs of " + target.Username,
			RequestID: requestID(r), Lane: jobs.SystemLane(target.ID), Urgent: true},
			func(ctx context.Context, out *jobsOutput) error {
				s.waitIdle(ctx, target.ID)
				failed := 0
				for _, l := range running {
					err := s.E.Lifecycle(ctx, l.Project, "stop", out)
					s.labEvent(r, u, "lab.stop", l, err, map[string]any{"by": "contain"})
					if err != nil {
						failed++
						out.Printf("%s: %v", l.Label(), err)
						continue
					}
					out.Printf("stopped %s", l.Label())
				}
				if failed > 0 {
					return fmt.Errorf("%d of %d lab(s) did not stop", failed, len(running))
				}
				return nil
			})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		jobID = job.ID
	}
	e := Event{Name: "user.contain", Target: target.Username, Owner: target.Username, CrossUser: true, JobID: jobID,
		Detail: map[string]any{"sessions_revoked": sessions, "jobs_cancelled": cancelled, "labs_stopping": len(running)}}
	out := map[string]any{"ok": true, "sessions": sessions, "jobs": cancelled, "labs": len(running), "job": jobID}
	if labsErr != nil {
		e.Result, e.Reason, e.Detail["error"] = Failure, "labs_not_stopped", labsErr.Error()
		out["error"] = "the account is disabled, but its labs could not be listed to stop them: " + labsErr.Error()
	}
	s.event(r, e)
	writeJSON(w, 200, out)
}

func (s *Server) apiUserSessions(w http.ResponseWriter, r *http.Request, u *store.User) {
	target, err := s.userFromPath(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sessions, err := s.DB.Sessions(target.ID, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, nonNil(sessions))
}

func (s *Server) apiRevokeSession(w http.ResponseWriter, r *http.Request, u *store.User) {
	target, err := s.userFromPath(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sid := r.PathValue("sid")
	if err := s.DB.DeleteSessionByID(target.ID, sid); err != nil {
		s.fail(w, r, err)
		return
	}
	s.event(r, Event{Name: "session.revoke", Target: target.Username, Owner: target.Username, CrossUser: target.ID != u.ID,
		Detail: map[string]any{"by": "admin", "session": sid}})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// parseTime reads a time given as Unix seconds or RFC 3339 (0: not given).
func parseTime(v string) (int64, error) {
	if v == "" {
		return 0, nil
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
		return n, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return 0, lab.Errorf("invalid time %q: use Unix seconds or RFC 3339", v)
	}
	return t.Unix(), nil
}

func auditQuery(r *http.Request) (store.AuditQuery, error) {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	aq := store.AuditQuery{User: q.Get("user"), Action: q.Get("action"), IP: q.Get("ip"), Target: q.Get("target"),
		Result: q.Get("result"), Before: before, Limit: limit}
	var err error
	if aq.Since, err = parseTime(q.Get("since")); err != nil {
		return aq, err
	}
	aq.Until, err = parseTime(q.Get("until"))
	return aq, err
}

func (s *Server) apiAudit(w http.ResponseWriter, r *http.Request, u *store.User) {
	q, err := auditQuery(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	events, err := s.DB.Audit(q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, events)
}

// apiAuditExport streams the audit log as JSON lines, oldest first.
func (s *Server) apiAuditExport(w http.ResponseWriter, r *http.Request, u *store.User) {
	if f := r.URL.Query().Get("format"); f != "" && f != "jsonl" {
		writeErr(w, 422, "format must be jsonl")
		return
	}
	q, err := auditQuery(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.event(r, Event{Name: "audit.export", Detail: map[string]any{"since": q.Since, "until": q.Until, "user": q.User,
		"action": q.Action, "ip": q.IP, "result": q.Result}})
	setHeaders(w)
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Security-Policy", jsonCSP)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="vuldeploy-audit-%s.jsonl"`, time.Now().UTC().Format("20060102-150405")))
	enc := json.NewEncoder(w)
	err = s.DB.EachEvent(q, func(e store.Event) error { return enc.Encode(e) })
	if err != nil {
		// Too late for a status code: end with a line that says so.
		_ = enc.Encode(map[string]string{"error": "export interrupted", "request_id": requestID(r)})
	}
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
