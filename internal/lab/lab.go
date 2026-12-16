// Package lab deploys Vulhub environments onto ranges and finds them again.
//
// A range is a Docker network plus a Compose project prefix. The admin
// range is the configured network ("vuldeploy", projects "vd-<alias>");
// each web user has a range "vdu-<user>" with projects "vdu-<user>-<alias>".
// Docker labels are the source of truth for what is deployed.
package lab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dover247/vuldeploy/internal/catalog"
	"github.com/dover247/vuldeploy/internal/compose"
	"github.com/dover247/vuldeploy/internal/config"
	"github.com/dover247/vuldeploy/internal/docker"
)

// Files kept in the state directory.
const (
	IDFile         = "ids.json"
	LastUpdateFile = "last-update.json"
	ComposeName    = "compose.json"
	OptionsName    = "options.json"
	HiddenPrefix   = "mystery-"
)

// UserError is an error the user can fix (bad input or state).
type UserError struct{ Msg string }

func (e *UserError) Error() string { return e.Msg }

// Errorf returns a UserError.
func Errorf(format string, args ...any) error { return &UserError{fmt.Sprintf(format, args...)} }

// Range is where labs are deployed.
type Range struct {
	Network string `json:"network"`
	Prefix  string `json:"prefix"` // Compose project prefix
	Owner   string `json:"owner"`  // username, "" for the CLI's range
	Default bool   `json:"default"`
}

// Project returns the Compose project name for an alias.
func (r Range) Project(alias string) string { return r.Prefix + alias }

// AdminRange is the configured range network with the "vd-" prefix.
func AdminRange(network, owner string) Range {
	return Range{Network: network, Prefix: "vd-", Owner: owner, Default: true}
}

// UserRange is a web user's own range.
func UserRange(username string) Range {
	return Range{Network: "vdu-" + username, Prefix: "vdu-" + username + "-", Owner: username}
}

// Engine deploys and finds labs.
type Engine struct {
	S *config.Settings
	// Preparing is set while Vulhub is cloned on the first start.
	Preparing atomic.Bool

	mu         sync.Mutex
	cat        *catalog.Catalog
	catMtime   time.Time
	mountsOnce sync.Once
	mounts     []docker.Mount
	locksMu    sync.Mutex
	locks      map[string]*sync.Mutex // per Compose project, see lockProject
}

// New returns an engine for settings.
func New(s *config.Settings) *Engine { return &Engine{S: s} }

// Catalog returns the catalog, reloading it when the registry changes.
func (e *Engine) Catalog() (*catalog.Catalog, error) {
	if e.Preparing.Load() {
		return nil, Errorf("Vulhub is still downloading (first start); try again in a minute")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	info, err := os.Stat(filepath.Join(e.S.VulhubDir, catalog.RegistryFile))
	if err == nil && e.cat != nil && info.ModTime().Equal(e.catMtime) {
		return e.cat, nil
	}
	c, err := catalog.Load(e.S.VulhubDir, filepath.Join(e.S.StateDir, IDFile))
	if err != nil {
		return nil, err
	}
	e.cat = c
	if info != nil {
		e.catMtime = info.ModTime()
	}
	return c, nil
}

// mapBindSources rewrites the bind sources of a rendered configuration to
// the host's view of them, and fails if one is in vuldeploy's own
// container filesystem: the host's daemon would mount whatever is at that
// path on the host instead.
func (e *Engine) mapBindSources(ctx context.Context, cfg compose.Config) error {
	e.mountsOnce.Do(func() { e.mounts = docker.SelfMounts(ctx) })
	unmapped := ""
	compose.MapBindSources(cfg, func(p string) string {
		h, ok := docker.HostPath(e.mounts, p)
		if !ok {
			unmapped = p
		}
		return h
	})
	if unmapped != "" {
		return Errorf("cannot mount %s into a lab: it is not on a volume of vuldeploy's container (keep state_dir on one)", unmapped)
	}
	return nil
}

// ProjectDir holds a project's generated files.
func (e *Engine) ProjectDir(project string) string { return filepath.Join(e.S.StateDir, project) }

// SourceDir is the lab's own copy of its environment directory, inside
// ProjectDir: its bind mounts point there, so a lab can never change the
// shared Vulhub checkout that other labs are deployed from.
const SourceDir = "src"

// CopyEnv copies an environment directory into dst, an empty directory.
// It copies directories and regular files (without set-id bits) and keeps
// symbolic links only when they stay inside src, rewritten as relative
// links; anything else is refused.
func CopyEnv(src, dst string) error {
	root, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := info.Mode()
		switch {
		case mode.IsDir() && rel == ".":
			return os.Chmod(target, mode.Perm()|0o700)
		case mode.IsDir():
			return os.Mkdir(target, mode.Perm()|0o700)
		case mode.IsRegular():
			return copyFile(path, target, mode.Perm())
		case mode&fs.ModeSymlink != 0:
			to, err := filepath.EvalSymlinks(path)
			if err != nil || !(to == root || strings.HasPrefix(to, root+string(filepath.Separator))) {
				return Errorf("%s links outside its environment directory; refusing to deploy it", rel)
			}
			link, err := filepath.Rel(filepath.Dir(path), to)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		return Errorf("%s is not a regular file or directory; refusing to deploy it", rel)
	})
}

// copySource copies an environment directory to a new SourceDir-* in a
// project's directory and returns its path. Every deploy gets a fresh copy
// under a new name, so Compose recreates the containers that mount it.
func (e *Engine) copySource(envDir, projectDir string) (string, error) {
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		return "", err
	}
	src, err := os.MkdirTemp(projectDir, SourceDir+"-")
	if err != nil {
		return "", err
	}
	if err := CopyEnv(envDir, src); err != nil {
		_ = os.RemoveAll(src)
		return "", err
	}
	return src, nil
}

// removeOldSources removes the copies of earlier deploys of a project.
func removeOldSources(projectDir, keep string) {
	old, _ := filepath.Glob(filepath.Join(projectDir, SourceDir+"-*"))
	for _, p := range old {
		if p != keep {
			_ = os.RemoveAll(p)
		}
	}
}

func copyFile(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// O_EXCL: never write through something already at dst.
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, perm) // the umask must not change the copy
}

// Networks -------------------------------------------------------------------

func overlaps(a netip.Prefix, others []netip.Prefix) bool {
	for _, b := range others {
		if a.Overlaps(b) {
			return true
		}
	}
	return false
}

// CandidateSubnets lists subnets to try: preferred first, then free blocks
// of size bits from the pool that overlap no existing network.
func CandidateSubnets(preferred string, bits int, existing []string) []string {
	var taken []netip.Prefix
	for _, s := range existing {
		if p, err := netip.ParsePrefix(s); err == nil {
			taken = append(taken, p)
		}
	}
	var out []string
	if preferred != "" {
		if p, err := netip.ParsePrefix(preferred); err == nil && !overlaps(p, taken) {
			out = append(out, preferred)
		}
	}
	pool := netip.MustParsePrefix(config.SubnetPool)
	if bits < pool.Bits() {
		return out
	}
	step := uint32(1) << (32 - bits)
	base := pool.Addr().As4()
	start := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	count := uint32(1) << (bits - pool.Bits())
	for i := uint32(0); i < count; i++ {
		v := start + i*step
		addr := netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
		p := netip.PrefixFrom(addr, bits)
		if p.String() != preferred && !overlaps(p, taken) {
			out = append(out, p.String())
		}
	}
	return out
}

// CreateNetwork creates a range network and returns its subnet.
func (e *Engine) CreateNetwork(ctx context.Context, r Range, subnet string, internal bool, log io.Writer) (string, error) {
	var candidates []string
	if subnet != "" {
		candidates = []string{subnet}
	} else {
		existing, err := docker.AllSubnets(ctx)
		if err != nil {
			return "", err
		}
		if r.Default {
			if e.S.Origins["subnet"] != "default" {
				candidates = []string{e.S.Subnet}
			} else {
				p := netip.MustParsePrefix(e.S.Subnet)
				candidates = CandidateSubnets(e.S.Subnet, p.Bits(), existing)
			}
		} else {
			candidates = CandidateSubnets("", 24, existing)
		}
	}
	labels := map[string]string{}
	if r.Owner != "" {
		labels[compose.LabelOwner] = r.Owner
	}
	for _, c := range candidates {
		err := docker.NetworkCreate(ctx, r.Network, c, internal, labels)
		if err == nil {
			kind := "internal"
			if !internal {
				kind = "with egress"
			}
			logf(log, "created range network %s (%s, %s)", r.Network, c, kind)
			return c, nil
		}
		if !strings.Contains(err.Error(), "overlaps") {
			return "", err
		}
		if len(candidates) == 1 {
			return "", Errorf("subnet %s overlaps an existing network; choose another with --subnet", c)
		}
	}
	return "", Errorf("no free subnet left in %s", config.SubnetPool)
}

// EnsureNetwork returns the range network, creating it if allowed.
func (e *Engine) EnsureNetwork(ctx context.Context, r Range, create bool, log io.Writer) (*docker.Network, error) {
	n, err := docker.NetworkInspect(ctx, r.Network)
	if err != nil || n != nil {
		return n, err
	}
	if !create {
		return nil, Errorf("range network %q does not exist yet", r.Network)
	}
	if _, err := e.CreateNetwork(ctx, r, "", true, log); err != nil {
		return nil, err
	}
	return docker.NetworkInspect(ctx, r.Network)
}

// Finding labs ---------------------------------------------------------------

// Lab is one deployed environment (a Compose project on a range).
type Lab struct {
	Project    string
	Path       string
	Alias      string
	Hidden     bool
	Network    string
	Owner      string
	Containers []docker.Container
	Env        *catalog.Environment
}

// Label refers to the lab in messages without revealing hidden labs.
func (l *Lab) Label() string {
	if l.Hidden {
		return l.Alias
	}
	if l.Env != nil {
		return fmt.Sprintf("[%d] %s", l.Env.ID, l.Path)
	}
	return l.Path
}

// Running reports how many containers run.
func (l *Lab) Running() int {
	n := 0
	for _, c := range l.Containers {
		if c.State.Running {
			n++
		}
	}
	return n
}

// State is running, stopped or partial.
func (l *Lab) State() string {
	switch n := l.Running(); {
	case n == len(l.Containers):
		return "running"
	case n == 0:
		return "stopped"
	}
	return "partial"
}

// Labs returns the labs on a network ("" = every range), grouped by
// Compose project.
func (e *Engine) Labs(ctx context.Context, network string) ([]*Lab, error) {
	filter := compose.LabelNetwork
	if network != "" {
		filter += "=" + network
	}
	cs, err := docker.Containers(ctx, filter)
	if err != nil {
		return nil, err
	}
	cat, _ := e.Catalog()
	grouped := map[string]*Lab{}
	for _, c := range cs {
		l := c.Config.Labels
		project := l[compose.LabelProject]
		lab := grouped[project]
		if lab == nil {
			alias := l[compose.LabelAlias]
			if alias == "" {
				alias = strings.TrimPrefix(project, "vd-")
			}
			lab = &Lab{Project: project, Path: l[compose.LabelEnv], Alias: alias,
				Hidden: l[compose.LabelHidden] == "true", Network: l[compose.LabelNetwork],
				Owner: l[compose.LabelOwner]}
			if cat != nil {
				lab.Env = cat.Get(lab.Path)
			}
			grouped[project] = lab
		}
		lab.Containers = append(lab.Containers, c)
	}
	out := make([]*Lab, 0, len(grouped))
	for _, l := range grouped {
		sort.Slice(l.Containers, func(i, j int) bool { return l.Containers[i].Name < l.Containers[j].Name })
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Network != b.Network {
			return a.Network < b.Network
		}
		if a.Hidden != b.Hidden {
			return !a.Hidden
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Alias < b.Alias
	})
	return out, nil
}

// LabByProject returns the lab with this Compose project, or nil.
func (e *Engine) LabByProject(ctx context.Context, project string) (*Lab, error) {
	labs, err := e.Labs(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, l := range labs {
		if l.Project == project {
			return l, nil
		}
	}
	return nil, nil
}

// FindLabs resolves identifiers to labs on a range: aliases (also hidden
// ones), project names, or anything the catalog accepts. It returns the
// labs found and descriptions of environments that are not deployed.
func (e *Engine) FindLabs(ctx context.Context, r Range, idents []string) ([]*Lab, []string, error) {
	current, err := e.Labs(ctx, r.Network)
	if err != nil {
		return nil, nil, err
	}
	byName := map[string]*Lab{}
	byPath := map[string][]*Lab{}
	for _, l := range current {
		byName[l.Alias], byName[l.Project] = l, l
		byPath[l.Path] = append(byPath[l.Path], l)
	}
	var found []*Lab
	var missing []string
	seen := map[string]bool{}
	add := func(l *Lab) {
		if !seen[l.Project] {
			seen[l.Project] = true
			found = append(found, l)
		}
	}
	for _, ident := range idents {
		for _, part := range strings.Split(ident, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if l := byName[strings.ToLower(part)]; l != nil {
				add(l)
				continue
			}
			cat, err := e.Catalog()
			if err != nil {
				return nil, nil, err
			}
			envs, err := cat.ResolveMany([]string{part})
			if err != nil {
				return nil, nil, err
			}
			for _, env := range envs {
				if ls := byPath[env.Path]; len(ls) > 0 {
					for _, l := range ls {
						add(l)
					}
				} else {
					missing = append(missing, fmt.Sprintf("[%d] %s", env.ID, env.Path))
				}
			}
		}
	}
	return found, missing, nil
}

// Deploying -------------------------------------------------------------------

// Options control one deployment.
type Options struct {
	Alias       string // default: the environment's slug
	Hidden      bool
	Egress      bool
	Memory      string
	ForceMemory bool   // replace the environment's own memory, pid and CPU limits
	PidsLimit   int    // processes per container (0 = none)
	CPUs        string // CPUs per container, e.g. "1.0" ("" or "0" = none)
	Wait        bool
	TTL         time.Duration // recorded by the caller, kept in options.json
}

// Saved is what options.json records about a deployment.
type Saved struct {
	Path        string `json:"path"`
	Alias       string `json:"alias"`
	Hidden      bool   `json:"hidden"`
	Egress      bool   `json:"egress"`
	Memory      string `json:"memory"`
	ForceMemory bool   `json:"force_memory,omitempty"`
	PidsLimit   int    `json:"pids_limit,omitempty"`
	CPUs        string `json:"cpus,omitempty"`
	Owner       string `json:"owner,omitempty"`
	Network     string `json:"network,omitempty"`
}

func writePrivate(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadSaved returns the options a project was deployed with.
func (e *Engine) ReadSaved(project string) (Saved, bool) {
	var s Saved
	data, err := os.ReadFile(filepath.Join(e.ProjectDir(project), OptionsName))
	if err != nil || json.Unmarshal(data, &s) != nil {
		return Saved{}, false
	}
	return s, true
}

func logf(w io.Writer, format string, args ...any) {
	if w != nil {
		fmt.Fprintf(w, format+"\n", args...)
	}
}

// FailedContainers describes containers of a project that stopped right
// after starting, naming architecture mismatches.
func FailedContainers(ctx context.Context, project string) []string {
	cs, err := docker.Containers(ctx, compose.LabelProject+"="+project)
	if err != nil {
		return []string{err.Error()}
	}
	var out []string
	hostArch := ""
	for _, c := range cs {
		svc := c.Config.Labels[compose.LabelService]
		primary := c.Config.Labels[compose.LabelPrimary] == "true"
		var msg string
		switch {
		case c.State.Restarting:
			msg = fmt.Sprintf("service %q keeps crashing (exit status %d)", svc, c.State.ExitCode)
		case c.State.Running || c.State.Status == "created":
			continue
		case c.State.ExitCode == 0 && !primary:
			continue // a one-shot service, such as a database initialiser, that finished
		default:
			msg = fmt.Sprintf("service %q exited with status %d", svc, c.State.ExitCode)
		}
		if hostArch == "" {
			hostArch = docker.ServerArch(ctx)
		}
		if arch := docker.ImageArch(ctx, c.Image); arch != "" && arch != hostArch {
			msg += fmt.Sprintf(" (image is %s but this host is %s, so it cannot run here)", arch, hostArch)
		} else if tail := docker.LogTail(ctx, c.ID, 3); tail != "" {
			msg += "; its last output: " + tail
		}
		out = append(out, msg)
	}
	return out
}

// Warnings returns the isolation warnings of an environment.
func (e *Engine) Warnings(ctx context.Context, env *catalog.Environment) ([]string, error) {
	cat, err := e.Catalog()
	if err != nil {
		return nil, err
	}
	cfg, err := docker.ComposeConfig(ctx, cat.ComposeFile(env), "vd-"+env.Alias)
	if err != nil {
		return nil, err
	}
	return compose.SecurityWarnings(cfg, cat.Dir(env)), nil
}

// Deploy deploys one environment on a range and returns isolation
// warnings. Containers that exit right after starting count as a failure.
func (e *Engine) Deploy(ctx context.Context, r Range, env *catalog.Environment, o Options, out io.Writer) ([]string, error) {
	cat, err := e.Catalog()
	if err != nil {
		return nil, err
	}
	source := cat.ComposeFile(env)
	if _, err := os.Stat(source); err != nil {
		return nil, Errorf("%s not found", source)
	}
	if o.Alias == "" {
		o.Alias = env.Alias
	}
	project := r.Project(o.Alias)
	unlock := e.lockProject(project)
	defer unlock()
	dir := e.ProjectDir(project)
	src, err := e.copySource(cat.Dir(env), dir)
	if err != nil {
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			_ = os.RemoveAll(src)
			_ = os.Remove(dir) // only if nothing else is in it
		}
	}()
	cfg, err := docker.ComposeConfig(ctx, filepath.Join(src, catalog.ComposeFile), project, compose.AddressEnv(o.Alias)...)
	if err != nil {
		return nil, err
	}
	// A user's lab is checked here, on what is deployed, whatever the
	// caller checked before.
	user := !r.Default
	warnings := compose.SecurityWarnings(cfg, src)
	if user && !e.S.UserRiskyEnvs && len(warnings) > 0 {
		if o.Hidden {
			return nil, Errorf("needs weakened isolation")
		}
		return nil, Errorf("not allowed for users: %s", strings.Join(warnings, "; "))
	}
	logSize := ""
	if user { // the current setting: a reset picks up a change
		logSize = e.S.UserLogSize
	}
	rendered, err := compose.BuildRangeConfig(cfg, env.Path, compose.Options{
		Project: project, Network: r.Network, Alias: o.Alias, Owner: r.Owner,
		Hidden: o.Hidden, Egress: o.Egress, Memory: o.Memory, ForceMemory: o.ForceMemory,
		PidsLimit: o.PidsLimit, CPUs: o.CPUs, User: user, LogSize: logSize,
	})
	if err != nil {
		return nil, err
	}
	if err := e.mapBindSources(ctx, rendered); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, ComposeName)
	if err := writePrivate(file, rendered); err != nil {
		return nil, err
	}
	saved := Saved{Path: env.Path, Alias: o.Alias, Hidden: o.Hidden, Egress: o.Egress,
		Memory: o.Memory, ForceMemory: o.ForceMemory, PidsLimit: o.PidsLimit, CPUs: o.CPUs,
		Owner: r.Owner, Network: r.Network}
	if err := writePrivate(filepath.Join(dir, OptionsName), saved); err != nil {
		return nil, err
	}
	err = docker.ComposeUp(ctx, out, project, file, o.Wait)
	started = true // containers may use the copy now
	if err != nil {
		return nil, startHint(err, o)
	}
	removeOldSources(dir, src)
	// A service can start and then crash a few seconds later (a missing
	// database, a port it cannot bind): look again before calling it done.
	failures := FailedContainers(ctx, project)
	if len(failures) == 0 && !o.Wait {
		select {
		case <-time.After(settleTime):
		case <-ctx.Done():
			// Cancelled while watching: the lab is up, and the caller
			// records what started (see web's deployOne).
			return nil, fmt.Errorf("cancelled after the lab started: %w", ctx.Err())
		}
		failures = FailedContainers(ctx, project)
	}
	if len(failures) > 0 {
		return nil, startHint(Errorf("%s", strings.Join(failures, "; ")), o)
	}
	return warnings, nil
}

// settleTime is how long Deploy watches a lab for crashes after it starts.
var settleTime = 5 * time.Second

// startHint adds what usually explains a lab that does not start.
func startHint(err error, o Options) error {
	if o.Egress {
		return err
	}
	return Errorf("%v (labs have no internet access: one that downloads something when it starts needs an admin to deploy it with internet access)", err)
}

// lockProject serialises deploys and removals of one Compose project, so two
// jobs never run 'docker compose' on the same lab at once.
func (e *Engine) lockProject(project string) func() {
	e.locksMu.Lock()
	if e.locks == nil {
		e.locks = map[string]*sync.Mutex{}
	}
	m := e.locks[project]
	if m == nil {
		m = &sync.Mutex{}
		e.locks[project] = m
	}
	e.locksMu.Unlock()
	m.Lock()
	return m.Unlock
}

// Remove removes one lab, its volumes and its generated files.
func (e *Engine) Remove(ctx context.Context, project string, volumes bool, out io.Writer) error {
	unlock := e.lockProject(project)
	defer unlock()
	dir := e.ProjectDir(project)
	if err := docker.ComposeDown(ctx, out, project, filepath.Join(dir, ComposeName), volumes); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// Lifecycle runs stop or start on a lab.
func (e *Engine) Lifecycle(ctx context.Context, project, action string, out io.Writer) error {
	unlock := e.lockProject(project)
	defer unlock()
	_, err := docker.ComposeRun(ctx, out, project, action)
	return err
}

// Reset removes a lab with its volumes and deploys it again with the
// options it was deployed with, changed by override when given.
func (e *Engine) Reset(ctx context.Context, r Range, l *Lab, override func(*Options), out io.Writer) error {
	if l.Env == nil {
		return Errorf("%s is no longer in the Vulhub catalog; remove it instead", l.Label())
	}
	o := Options{Alias: l.Alias, Hidden: l.Hidden, Egress: e.S.Egress, Memory: e.S.Memory}
	if saved, ok := e.ReadSaved(l.Project); ok {
		o.Egress, o.Memory, o.ForceMemory = saved.Egress, saved.Memory, saved.ForceMemory
		o.PidsLimit, o.CPUs = saved.PidsLimit, saved.CPUs
	}
	if override != nil {
		override(&o)
	}
	if err := e.Remove(ctx, l.Project, true, out); err != nil {
		return err
	}
	_, err := e.Deploy(ctx, r, l.Env, o, out)
	return err
}

// CheckDeployable refuses an environment already deployed as a hidden lab
// on the same range (it would give the hidden lab away).
func (e *Engine) CheckDeployable(ctx context.Context, r Range, env *catalog.Environment) error {
	cs, err := docker.Containers(ctx, compose.LabelEnv+"="+env.Path, compose.LabelNetwork+"="+r.Network)
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.Config.Labels[compose.LabelHidden] == "true" {
			return Errorf("[%d] is already deployed as one of the hidden labs (reveal them to see which)", env.ID)
		}
	}
	return nil
}

// Describing -------------------------------------------------------------------

// Item is one container of a lab, for status output.
type Item struct {
	Project     string   `json:"project"`
	ID          int      `json:"id,omitempty"`
	Environment string   `json:"environment,omitempty"`
	Hidden      bool     `json:"hidden"`
	Alias       string   `json:"alias"`
	Service     string   `json:"service"`
	Container   string   `json:"container"`
	State       string   `json:"state"`
	Running     bool     `json:"running"`
	IP          string   `json:"ip"`
	Aliases     []string `json:"aliases"`
	Ports       []string `json:"ports"`
	Network     string   `json:"network"`
	Owner       string   `json:"owner,omitempty"`
}

// Describe summarises one container of a lab without revealing hidden labs.
func Describe(l *Lab, c docker.Container) Item {
	labels := c.Config.Labels
	status := c.State.Status
	if c.State.Health != nil && c.State.Health.Status != "" {
		status += " (" + c.State.Health.Status + ")"
	}
	it := Item{Project: l.Project, Hidden: l.Hidden, Alias: l.Alias, State: status,
		Running: c.State.Running, Container: c.ShortName(), Network: l.Network,
		Owner: l.Owner, Ports: split(labels[compose.LabelPorts]), Aliases: []string{}}
	if l.Hidden {
		it.Service = "?"
	} else {
		it.Service = labels[compose.LabelService]
		it.Environment = l.Path
		if l.Env != nil {
			it.ID = l.Env.ID
		}
	}
	if ep, ok := c.NetworkSettings.Networks[l.Network]; ok {
		it.IP = ep.IPAddress
		it.Aliases = split(labels[compose.LabelAliases])
	}
	return it
}

func split(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Primary returns the lab's main container.
func (l *Lab) Primary() *docker.Container {
	for i := range l.Containers {
		if l.Containers[i].Config.Labels[compose.LabelPrimary] == "true" {
			return &l.Containers[i]
		}
	}
	if len(l.Containers) == 0 {
		return nil
	}
	return &l.Containers[0]
}

// Ports returns every range port of the lab.
func (l *Lab) Ports() []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range l.Containers {
		for _, p := range split(c.Config.Labels[compose.LabelPorts]) {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) < len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

// Readme ------------------------------------------------------------------------

var yourIP = regexp.MustCompile(`(?i)your-ip(?::(\d+))?`)

// RewriteAddresses replaces Vulhub's your-ip:PORT with the range address:
// host ports map to the container port and the service's IP when the lab is
// deployed (ips maps service to IP), its DNS alias otherwise.
func RewriteAddresses(text, alias string, published map[string]compose.Published, primary string, ips map[string]string) string {
	host := func(service string) string {
		if ip := ips[service]; ip != "" {
			return ip
		}
		if service == primary {
			return alias
		}
		return catalog.Slugify(service) + "." + alias
	}
	return yourIP.ReplaceAllStringFunc(text, func(m string) string {
		sub := yourIP.FindStringSubmatch(m)
		port := sub[1]
		if port == "" {
			if p, ok := published["80"]; ok {
				if p.Target == "80" {
					return host(p.Service)
				}
				return host(p.Service) + ":" + p.Target
			}
			return host(primary)
		}
		if p, ok := published[port]; ok {
			return host(p.Service) + ":" + p.Target
		}
		return host(primary) + ":" + port
	})
}

// ServiceIPs maps each service of the lab to its IP on the range.
func (l *Lab) ServiceIPs() map[string]string {
	out := map[string]string{}
	for _, c := range l.Containers {
		if ep, ok := c.NetworkSettings.Networks[l.Network]; ok && ep.IPAddress != "" {
			out[c.Config.Labels[compose.LabelService]] = ep.IPAddress
		}
	}
	return out
}

// DeployedLab returns env's visible (not hidden) lab on the range, or nil.
func (e *Engine) DeployedLab(ctx context.Context, r Range, env *catalog.Environment) (*Lab, error) {
	labs, err := e.Labs(ctx, r.Network)
	if err != nil {
		return nil, err
	}
	for _, l := range labs {
		if !l.Hidden && l.Path == env.Path {
			return l, nil
		}
	}
	return nil, nil
}

// Readme returns an environment's README, with range addresses unless raw.
// ips (service to IP, from a deployed lab) replaces DNS aliases with IPs.
func (e *Engine) Readme(ctx context.Context, env *catalog.Environment, raw bool, ips map[string]string) (string, error) {
	cat, err := e.Catalog()
	if err != nil {
		return "", err
	}
	name := "README.md"
	data, err := os.ReadFile(filepath.Join(cat.Dir(env), name))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", Errorf("%s has no %s", env.Path, name)
		}
		return "", err
	}
	if raw {
		return string(data), nil
	}
	text := CleanReadme(string(data))
	cfg, err := docker.ComposeConfig(ctx, cat.ComposeFile(env), "vd-"+env.Alias)
	if err != nil {
		return "", err
	}
	primary, err := compose.PrimaryService(cfg)
	if err != nil {
		return "", err
	}
	return RewriteAddresses(text, env.Alias, compose.PublishedMap(cfg), primary, ips), nil
}
