package web

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dover247/vuldeploy/internal/compose"
	"github.com/dover247/vuldeploy/internal/config"
	"github.com/dover247/vuldeploy/internal/lab"
	"github.com/dover247/vuldeploy/internal/store"
)

// RangeOf returns the range a user deploys to: admins share the admin
// range, everyone else has their own.
func (s *Server) RangeOf(u *store.User) lab.Range {
	if u.IsAdmin() {
		return lab.AdminRange(s.S.Network, u.Username)
	}
	return lab.UserRange(u.Username)
}

// OwnerOf names whose range a lab is on.
func (s *Server) OwnerOf(l *lab.Lab) string {
	if name, ok := strings.CutPrefix(l.Network, "vdu-"); ok {
		return name
	}
	if l.Network == s.S.Network {
		return "admin range"
	}
	return l.Network
}

// canManage reports whether u may act on lab l.
func (s *Server) canManage(u *store.User, l *lab.Lab) bool {
	return u.IsAdmin() || l.Network == s.RangeOf(u).Network
}

// Quota is a user's effective limits.
type Quota struct {
	MaxLabs int           `json:"max_labs"` // 0: unlimited
	Memory  string        `json:"memory"`   // forced per container ("" = none)
	TTL     time.Duration `json:"-"`
	TTLText string        `json:"ttl"` // "" = never
	Risky   bool          `json:"risky"`
}

// QuotaOf returns a user's limits; admins have none.
func (s *Server) QuotaOf(u *store.User) Quota { return QuotaFor(s.S, u) }

// QuotaFor returns a user's limits under the settings st; admins have none.
// The web and the command line ('--user') share it.
func QuotaFor(st *config.Settings, u *store.User) Quota {
	if u.IsAdmin() {
		return Quota{Memory: st.Memory, Risky: true}
	}
	q := Quota{MaxLabs: st.UserMaxLabs, Memory: st.UserMemory, TTL: st.LabTTL, Risky: st.UserRiskyEnvs}
	if u.MaxLabs != nil {
		q.MaxLabs = *u.MaxLabs
	}
	if u.Memory != nil {
		q.Memory = *u.Memory
	}
	if q.TTL > 0 {
		q.TTLText = config.ShortDuration(q.TTL)
	}
	return q
}

// DeployRequest is what a deployment asks for beyond the defaults.
type DeployRequest struct {
	Egress *bool  // nil: the egress setting (users: never)
	Memory string // memory per container; "": the quota's
}

// DeployOptions returns the options for u deploying to their range: an
// admin's request is taken as it is, a user's is held to their quota (memory,
// processes and CPUs forced on every container, no egress). The web and the
// command line ('--user') share it.
func DeployOptions(st *config.Settings, u *store.User, req DeployRequest) (lab.Options, error) {
	quota := QuotaFor(st, u)
	o := lab.Options{Egress: st.Egress, Memory: quota.Memory}
	if req.Egress != nil {
		if !u.IsAdmin() && *req.Egress {
			return o, lab.Errorf("only admins can give labs internet access")
		}
		o.Egress = *req.Egress
	}
	if req.Memory != "" {
		if err := checkMemory(req.Memory); err != nil {
			return o, err
		}
		if !u.IsAdmin() && quota.Memory != "" && config.MemoryBytes(req.Memory) > config.MemoryBytes(quota.Memory) {
			return o, lab.Errorf("memory is limited to %s per container", quota.Memory)
		}
		o.Memory = req.Memory
	}
	if !u.IsAdmin() {
		memory := o.Memory
		UserLimits(st, u, &o)
		o.Memory = memory
	}
	return o, nil
}

// UserLimits forces a user's limits on the options of a lab on their
// range: no egress, their memory quota, and the process and CPU caps.
// Admins have none.
func UserLimits(st *config.Settings, u *store.User, o *lab.Options) {
	if u == nil || u.IsAdmin() {
		return
	}
	o.Egress, o.Memory, o.ForceMemory = false, QuotaFor(st, u).Memory, true
	o.PidsLimit, o.CPUs = st.UserPids, st.UserCPUs
}

// RangeOwner returns the account whose limits apply to labs on network: the
// user a user range ("vdu-NAME") belongs to, or nil for the admin range. A
// range whose account is gone, or is an admin's now, gets the default user
// limits.
func RangeOwner(db *store.Store, network string) *store.User {
	name, ok := strings.CutPrefix(network, lab.UserRange("").Network)
	if !ok || name == "" {
		return nil
	}
	if u, err := db.UserByName(name); err == nil && !u.IsAdmin() {
		return u
	}
	return &store.User{Username: name, Role: store.RoleUser}
}

// RearmLab gives a started or reset lab that expires a fresh lifetime from
// now: the lab_ttl of owner (from RangeOwner; nil for the admin range, which
// gets the configured lab_ttl). With no lifetime to give, the lab no longer
// expires. The lifetime never grows with each restart.
func RearmLab(db *store.Store, st *config.Settings, project string, owner *store.User) error {
	m, err := db.Lab(project)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if m.Expires == nil {
		return nil
	}
	ttl := st.LabTTL
	if owner != nil {
		ttl = QuotaFor(st, owner).TTL
	}
	if ttl <= 0 {
		return db.SetExpiry(project, nil)
	}
	t := time.Now().Add(ttl).Unix()
	return db.SetExpiry(project, &t)
}

// HostMemory returns total and available memory in bytes from
// /proc/meminfo (the host's, also inside a container).
func HostMemory() (total, available int64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		kb, _ := strconv.ParseInt(fields[1], 10, 64)
		switch fields[0] {
		case "MemTotal:":
			total = kb * 1024
		case "MemAvailable:":
			available = kb * 1024
		}
	}
	return total, available
}

// Endpoint is one port of a lab: where to reach it on the range.
type Endpoint struct {
	Service string `json:"service"` // compose service; svcN in a hidden lab
	IP      string `json:"ip"`      // container IP on the range ("" when stopped)
	Port    string `json:"port"`    // container port, e.g. "8080"
	Proto   string `json:"proto"`   // tcp or udp
	Name    string `json:"name"`    // DNS name on the range
	Primary bool   `json:"primary"`
}

// Endpoints lists the ports of a lab, the main service first, without
// revealing a hidden lab's service names.
func Endpoints(l *lab.Lab) []Endpoint {
	out := []Endpoint{}
	for _, c := range l.Containers {
		it := lab.Describe(l, c)
		name := l.Alias
		if len(it.Aliases) > 0 {
			name = it.Aliases[0]
		}
		service := it.Service
		if l.Hidden {
			service, _, _ = strings.Cut(name, ".")
			if name == l.Alias {
				service = "main"
			}
		}
		primary := c.Config.Labels[compose.LabelPrimary] == "true"
		for _, p := range it.Ports {
			port, proto, _ := strings.Cut(p, "/")
			if proto == "" {
				proto = "tcp"
			}
			out = append(out, Endpoint{Service: service, IP: it.IP, Port: port, Proto: proto, Name: name, Primary: primary})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Primary != out[j].Primary {
			return out[i].Primary
		}
		if out[i].Service != out[j].Service {
			return out[i].Service < out[j].Service
		}
		a, _ := strconv.Atoi(out[i].Port)
		b, _ := strconv.Atoi(out[j].Port)
		return a < b
	})
	return out
}

// LabView is a lab as the web page shows it.
type LabView struct {
	Project    string     `json:"project"`
	Alias      string     `json:"alias"`
	Hidden     bool       `json:"hidden"`
	ID         int        `json:"id,omitempty"`
	Path       string     `json:"path,omitempty"`
	Name       string     `json:"name,omitempty"`
	CVEs       []string   `json:"cves"`
	Tags       []string   `json:"tags"`
	State      string     `json:"state"`
	IP         string     `json:"ip"`
	Ports      []string   `json:"ports"`
	Containers []lab.Item `json:"containers"`
	Endpoints  []Endpoint `json:"endpoints"`
	Network    string     `json:"network"`
	Owner      string     `json:"owner"`
	Created    *int64     `json:"created"`
	Expires    *int64     `json:"expires"`
	Expired    bool       `json:"expired"`
	Solved     bool       `json:"solved"`
	Mine       bool       `json:"mine"`
	Egress     bool       `json:"egress,omitempty"` // shown to admins only
}

// LabViews returns the labs u can see: their range, or every range for an
// admin with all set.
func (s *Server) LabViews(ctx context.Context, u *store.User, all bool) ([]LabView, error) {
	views, err := s.labViews(ctx, u, all)
	if err != nil || u.IsAdmin() {
		return views, err
	}
	for i := range views {
		maskHidden(&views[i])
	}
	return views, nil
}

// maskHidden hides the container names of a hidden lab: they hold the
// names of its Compose services, which give it away.
func maskHidden(v *LabView) {
	if !v.Hidden {
		return
	}
	for i := range v.Containers {
		v.Containers[i].Container = fmt.Sprintf("%s-%d", v.Alias, i+1)
	}
}

func (s *Server) labViews(ctx context.Context, u *store.User, all bool) ([]LabView, error) {
	network := s.RangeOf(u).Network
	if all && u.IsAdmin() {
		network = ""
	}
	labs, err := s.E.Labs(ctx, network)
	if err != nil {
		return nil, err
	}
	metas, err := s.DB.LabMetas()
	if err != nil {
		return nil, err
	}
	progress, err := s.DB.ProgressFor(u.ID)
	if err != nil {
		return nil, err
	}
	mine := s.RangeOf(u).Network
	out := []LabView{}
	for _, l := range labs {
		v := LabView{Project: l.Project, Alias: l.Alias, Hidden: l.Hidden, State: l.State(),
			Ports: l.Ports(), Network: l.Network, Owner: s.OwnerOf(l), CVEs: []string{}, Tags: []string{},
			Mine: l.Network == mine}
		if v.Ports == nil {
			v.Ports = []string{}
		}
		for _, c := range l.Containers {
			v.Containers = append(v.Containers, lab.Describe(l, c))
		}
		v.Endpoints = Endpoints(l)
		if p := l.Primary(); p != nil {
			if ep, ok := p.NetworkSettings.Networks[l.Network]; ok {
				v.IP = ep.IPAddress
			}
		}
		if !l.Hidden {
			v.Path = l.Path
			if l.Env != nil {
				v.ID, v.Name, v.CVEs, v.Tags = l.Env.ID, l.Env.Name, l.Env.CVEs, l.Env.Tags
			}
			if p := progress[l.Path]; p != nil && p.Solved != nil {
				v.Solved = true
			}
		}
		if m := metas[l.Project]; m != nil {
			v.Created, v.Expires, v.Expired = &m.Created, m.Expires, m.Expired
			v.Egress = m.Egress && u.IsAdmin()
		}
		out = append(out, v)
	}
	return out, nil
}

// Background tasks ---------------------------------------------------------

func (s *Server) background(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	s.expire(ctx)
	pruned := time.Now()
	s.pruneAudit()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.expire(ctx)
			_ = s.DB.PruneSessions()
			if time.Since(pruned) >= 24*time.Hour {
				pruned = time.Now()
				s.pruneAudit()
			}
		}
	}
}

// pruneAudit deletes audit events older than the retention setting.
func (s *Server) pruneAudit() {
	if s.S.AuditRetention <= 0 {
		return
	}
	n, err := s.DB.PruneAudit(s.S.AuditRetention)
	if err != nil {
		s.event(nil, Event{Name: "audit.prune", Result: Failure, Detail: map[string]any{"error": err.Error()}})
	} else if n > 0 {
		s.event(nil, Event{Name: "audit.prune", Detail: map[string]any{"deleted": n, "retention": s.S.AuditRetention.String()}})
	}
}

// expire stops or removes labs past their expiry time.
func (s *Server) expire(ctx context.Context) {
	metas, err := s.DB.LabMetas()
	if err != nil {
		s.event(nil, Event{Name: "lab.expire", Result: Failure, Level: slog.LevelError, Detail: map[string]any{"error": err.Error()}})
		return
	}
	now := time.Now().Unix()
	var due []*store.LabMeta
	for _, m := range metas {
		if m.Expires != nil && *m.Expires <= now && !m.Expired {
			due = append(due, m)
		}
	}
	if len(due) == 0 {
		return
	}
	labs, err := s.E.Labs(ctx, "")
	if err != nil {
		s.event(nil, Event{Name: "lab.expire", Result: Failure, Level: slog.LevelError, Detail: map[string]any{"error": err.Error()}})
		return
	}
	byProject := map[string]*lab.Lab{}
	for _, l := range labs {
		byProject[l.Project] = l
	}
	for _, m := range due {
		l := byProject[m.Project]
		if l == nil {
			_ = s.DB.ForgetLab(m.Project)
			continue
		}
		// Look again: the owner may have extended or redeployed it since.
		cur, err := s.DB.Lab(m.Project)
		if err != nil || cur.Expired || cur.Expires == nil || *cur.Expires != *m.Expires ||
			cur.Created != m.Created || *cur.Expires > time.Now().Unix() {
			continue
		}
		action := s.S.ExpiryAction
		if action == "remove" {
			err = s.E.Remove(ctx, m.Project, true, nil)
			if err == nil {
				_ = s.DB.ForgetLab(m.Project)
			}
		} else {
			if l.Running() > 0 {
				err = s.E.Lifecycle(ctx, m.Project, "stop", nil)
			}
			if err == nil {
				_ = s.DB.MarkExpired(m.Project)
			}
		}
		ev := Event{Name: "lab.expire", Target: l.Label(), Lab: l.Project, Network: l.Network, Owner: s.OwnerOf(l),
			Env: l.Path, Hidden: l.Hidden, Detail: map[string]any{"action": action}}
		if err != nil {
			ev.Result, ev.Level, ev.Detail["error"] = Failure, slog.LevelError, err.Error()
		}
		s.event(nil, ev)
	}
}

// memoryOK reports whether the host has enough free memory for a user's
// deployment.
func (s *Server) memoryOK(r *http.Request, u *store.User) error {
	if u.IsAdmin() || s.S.MinFreeMemoryMB <= 0 {
		return nil
	}
	_, avail := HostMemory()
	if avail > 0 && avail < int64(s.S.MinFreeMemoryMB)<<20 {
		if !s.rateLimited("low_memory", 5*time.Minute) {
			s.event(r, Event{Name: "resource.low_memory", Result: Denied, Reason: "low_memory",
				Detail: map[string]any{"available_mb": avail >> 20, "min_free_mb": s.S.MinFreeMemoryMB}})
		}
		return lab.Errorf("the host is low on memory (%d MiB free); try again later or remove a lab", avail>>20)
	}
	return nil
}
