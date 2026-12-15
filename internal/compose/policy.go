package compose

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// allowedServiceKeys are the service settings a lab may use without a
// warning. Anything else, including keys a later Compose version adds,
// counts as weakened isolation: the check fails closed. Keys that are only
// risky with some values (network_mode, pid, volumes ...) are listed here
// and checked one by one in serviceWarnings.
var allowedServiceKeys = map[string]bool{
	"image": true, "build": true, "command": true, "entrypoint": true,
	"environment": true, "env_file": true, "labels": true, "annotations": true,
	"networks": true, "network_mode": true, "ports": true, "expose": true,
	"links": true, "hostname": true, "domainname": true, "extra_hosts": true,
	"dns": true, "dns_search": true, "dns_opt": true, "mac_address": true,
	"depends_on": true, "healthcheck": true, "restart": true, "init": true,
	"user": true, "working_dir": true, "tty": true, "stdin_open": true,
	"stop_signal": true, "stop_grace_period": true, "read_only": true,
	"shm_size": true, "tmpfs": true, "ulimits": true, "volumes": true,
	"configs": true, "secrets": true, "container_name": true,
	"platform": true, "pull_policy": true, "profiles": true, "scale": true,
	"deploy": true, "mem_limit": true, "memswap_limit": true,
	"mem_reservation": true, "cpus": true, "cpu_shares": true, "pids_limit": true,
	"pid": true, "ipc": true, "uts": true, "userns_mode": true, "cgroup": true,
	"oom_score_adj": true,
	// Checked for non-empty values below.
	"privileged": true, "cap_add": true, "cap_drop": true, "security_opt": true,
	"devices": true, "device_cgroup_rules": true, "sysctls": true,
	"cgroup_parent": true, "runtime": true, "volumes_from": true,
	"isolation": true, "oom_kill_disable": true,
}

// allowedBuildKeys are the build settings that cannot reach the host.
var allowedBuildKeys = map[string]bool{
	"context": true, "dockerfile": true, "dockerfile_inline": true, "args": true,
	"target": true, "labels": true, "pull": true, "no_cache": true,
	"platforms": true, "tags": true, "extra_hosts": true, "shm_size": true,
}

// SecurityWarnings lists the settings of a rendered compose configuration
// (from 'docker compose config') that weaken container isolation or reach
// outside the lab. dir is the environment's directory: every bind mount,
// build context and file-based config or secret must stay inside it. The
// check fails closed: settings it does not know are reported too. Users may
// only deploy environments without warnings.
func SecurityWarnings(cfg Config, dir string) []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	project := str(cfg["name"])
	svcs := services(cfg)
	if raw, _ := cfg["services"].(map[string]any); len(raw) != len(svcs) {
		add("a service definition cannot be read")
	}
	for _, name := range sortedKeys(svcs) {
		out = append(out, serviceWarnings(name, svcs[name], svcs, dir)...)
	}
	out = append(out, nestedBinds(svcs)...)

	for _, key := range []string{"volumes", "networks"} {
		top, _ := cfg[key].(map[string]any)
		kind := strings.TrimSuffix(key, "s")
		for _, name := range sortedKeys(top) {
			def, _ := top[name].(map[string]any)
			if ext, _ := def["external"].(bool); ext {
				add("%s %q is external (shared outside the lab)", kind, name)
			}
			if n := str(def["name"]); n != "" && n != project+"_"+name {
				add("%s %q uses the fixed name %q", kind, name, n)
			}
			if opts, _ := def["driver_opts"].(map[string]any); len(opts) > 0 {
				add("%s %q sets driver options", kind, name)
			}
			driver := str(def["driver"])
			if key == "volumes" && driver != "" && driver != "local" {
				add("volume %q uses the driver %q", name, driver)
			}
			if key == "networks" && driver != "" && driver != "bridge" {
				add("network %q uses the driver %q", name, driver)
			}
			if ipam, _ := def["ipam"].(map[string]any); key == "networks" && len(ipam) > 0 {
				add("network %q sets its own addresses (ipam)", name)
			}
		}
	}
	for _, key := range []string{"configs", "secrets"} {
		top, _ := cfg[key].(map[string]any)
		for _, name := range sortedKeys(top) {
			def, _ := top[name].(map[string]any)
			if ext, _ := def["external"].(bool); ext {
				add("%s %q is external", strings.TrimSuffix(key, "s"), name)
			}
			if f := str(def["file"]); f != "" && !Within(dir, f) {
				add("%s %q reads %s, outside the environment", strings.TrimSuffix(key, "s"), name, f)
			}
		}
	}
	return out
}

func serviceWarnings(name string, svc map[string]any, svcs map[string]map[string]any, dir string) []string {
	var out []string
	add := func(format string, args ...any) {
		out = append(out, fmt.Sprintf("service %q ", name)+fmt.Sprintf(format, args...))
	}
	for _, key := range sortedKeys(svc) {
		if !allowedServiceKeys[key] && !strings.HasPrefix(key, "x-") {
			add("uses %q, which labs may not use", key)
		}
	}
	if b, _ := svc["privileged"].(bool); b {
		add("runs privileged")
	}
	if v := strList(svc["cap_add"]); len(v) > 0 {
		add("adds capabilities: %s", strings.Join(v, ", "))
	}
	if v := strList(svc["security_opt"]); len(v) > 0 {
		add("changes security options: %s", strings.Join(v, ", "))
	}
	if v := list(svc["devices"]); len(v) > 0 {
		add("uses host devices")
	}
	if v := list(svc["device_cgroup_rules"]); len(v) > 0 {
		add("adds device cgroup rules")
	}
	if notEmpty(svc["sysctls"]) {
		add("sets kernel parameters (sysctls)")
	}
	for _, key := range []string{"cgroup_parent", "runtime", "isolation"} {
		if v := str(svc[key]); v != "" {
			add("sets %s %q", key, v)
		}
	}
	if v := strList(svc["volumes_from"]); len(v) > 0 {
		add("mounts the volumes of %s", strings.Join(v, ", "))
	}
	if b, _ := svc["oom_kill_disable"].(bool); b {
		add("disables the OOM killer")
	}
	if adj, ok := svc["oom_score_adj"].(float64); ok && adj < 0 {
		add("protects itself from the OOM killer (oom_score_adj %v)", adj)
	}
	inProject := func(mode string) bool {
		other, ok := strings.CutPrefix(mode, "service:")
		_, exists := svcs[other]
		return ok && exists
	}
	for _, key := range []string{"pid", "ipc", "uts", "userns_mode", "cgroup"} {
		mode := str(svc[key])
		switch {
		case mode == "" || mode == "private" || inProject(mode):
		case key == "ipc" && mode == "shareable":
		case mode == "host":
			add("shares the host's %s namespace", strings.TrimSuffix(key, "_mode"))
		default:
			add("sets %s %q", key, mode)
		}
	}
	if mode := str(svc["network_mode"]); mode != "" && !inProject(mode) {
		if mode == "host" {
			add("uses the host's network")
		} else {
			add("uses network_mode %q", mode)
		}
	}
	for _, v := range list(svc["volumes"]) {
		if w := volumeWarning(v, dir); w != "" {
			add("%s", w)
		}
	}
	if build, ok := svc["build"].(map[string]any); ok {
		for _, key := range sortedKeys(build) {
			if !allowedBuildKeys[key] {
				add("builds with %q", key)
			}
		}
		if c := str(build["context"]); !Within(dir, c) {
			add("builds from %s, outside the environment", c)
		} else if f := str(build["dockerfile"]); filepath.IsAbs(f) && !Within(dir, f) {
			add("builds with the Dockerfile %s, outside the environment", f)
		}
	} else if svc["build"] != nil {
		add("has a build section that cannot be read")
	}
	if deploy, ok := svc["deploy"].(map[string]any); ok {
		res, _ := deploy["resources"].(map[string]any)
		resv, _ := res["reservations"].(map[string]any)
		if notEmpty(resv["devices"]) || notEmpty(resv["generic_resources"]) {
			add("reserves host devices")
		}
		if n, ok := deploy["replicas"].(float64); ok && n > 1 {
			add("runs %v replicas", n)
		}
	}
	if n, ok := svc["scale"].(float64); ok && n > 1 {
		add("runs %v replicas", n)
	}
	return out
}

// volumeWarning checks one service volume in its long or short form.
func volumeWarning(v any, dir string) string {
	m, ok := v.(map[string]any)
	if !ok {
		source, _, _ := strings.Cut(str(v), ":")
		m = map[string]any{"type": "volume", "source": source}
		if strings.HasPrefix(source, "/") || strings.HasPrefix(source, ".") {
			m["type"] = "bind"
		}
	}
	source := str(m["source"])
	switch str(m["type"]) {
	case "volume", "tmpfs", "image":
		return ""
	case "bind":
		if strings.HasSuffix(source, "docker.sock") {
			return "mounts the Docker socket"
		}
		if !Within(dir, source) {
			return fmt.Sprintf("mounts %s from the host, outside the environment", source)
		}
		bind, _ := m["bind"].(map[string]any)
		if p := str(bind["propagation"]); p != "" && p != "private" && p != "rprivate" {
			return fmt.Sprintf("mounts %s with %s propagation", source, p)
		}
		return ""
	}
	return fmt.Sprintf("mounts %q as %q", source, str(m["type"]))
}

// nestedBinds reports bind mounts that lie inside another, writable, bind
// mount: a lab could replace their source with a symbolic link, and the
// daemon would follow it on the host the next time the container starts.
func nestedBinds(svcs map[string]map[string]any) []string {
	type bind struct {
		service, source string
		readOnly        bool
	}
	var binds []bind
	for _, name := range sortedKeys(svcs) {
		for _, v := range list(svcs[name]["volumes"]) {
			if m, ok := v.(map[string]any); ok && str(m["type"]) == "bind" {
				ro, _ := m["read_only"].(bool)
				binds = append(binds, bind{name, filepath.Clean(str(m["source"])), ro})
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, outer := range binds {
		for _, inner := range binds {
			if outer.readOnly || !strings.HasPrefix(inner.source, outer.source+"/") || seen[inner.source] {
				continue
			}
			seen[inner.source] = true
			out = append(out, fmt.Sprintf("service %q mounts %s, which service %q can change through its writable mount of %s",
				inner.service, inner.source, outer.service, outer.source))
		}
	}
	return out
}

// Within reports whether path, with symbolic links resolved, is dir or
// inside it. A path that does not exist yet is judged by its deepest
// existing parent (Docker creates missing bind sources). An empty dir
// contains nothing.
func Within(dir, path string) bool {
	if dir == "" || !filepath.IsAbs(path) {
		return false
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	resolved, err := resolveExisting(filepath.Clean(path))
	if err != nil {
		return false
	}
	return resolved == root || strings.HasPrefix(resolved, root+string(filepath.Separator))
}

// resolveExisting resolves the symbolic links of path's deepest existing
// part and appends the rest.
func resolveExisting(path string) (string, error) {
	rest := ""
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Join(resolved, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if _, lerr := os.Lstat(path); lerr == nil {
			return "", err // a dangling symbolic link
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", err
		}
		rest = filepath.Join(filepath.Base(path), rest)
		path = parent
	}
}

func strList(v any) []string {
	var out []string
	for _, x := range list(v) {
		out = append(out, str(x))
	}
	if s, ok := v.(string); ok && s != "" {
		out = append(out, s)
	}
	return out
}

func notEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case map[string]any:
		return len(x) > 0
	case []any:
		return len(x) > 0
	case string:
		return x != ""
	}
	return true
}
