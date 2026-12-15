package compose

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// envDir returns an environment directory with a www folder and a file.
func envDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "env")
	if err := os.MkdirAll(filepath.Join(dir, "www"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.conf"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func decode(t *testing.T, text string) Config {
	t.Helper()
	var c Config
	if err := json.Unmarshal([]byte(text), &c); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return c
}

// withService is a normal configuration whose "web" service gets extra.
func withService(t *testing.T, dir, extra string) Config {
	if extra != "" {
		extra = ", " + extra
	}
	return decode(t, `{"name": "p", "networks": {"default": {"name": "p_default"}},
	  "services": {
	    "web": {"image": "x", "networks": {"default": null},
	      "volumes": [{"type": "bind", "source": "`+dir+`/www", "target": "/var/www"}]`+extra+`},
	    "db": {"image": "mysql", "volumes": [{"type": "volume", "source": "data", "target": "/var/lib/mysql"}]}
	  },
	  "volumes": {"data": {"name": "p_data"}}}`)
}

func TestSecurityWarningsAllowsNormalEnvironments(t *testing.T) {
	dir := envDir(t)
	cfg := withService(t, dir, `"build": {"context": "`+dir+`", "dockerfile": "Dockerfile"},
	  "environment": {"A": "b"}, "user": "1000", "pid": "service:db", "ipc": "shareable",
	  "cap_drop": ["ALL"], "ulimits": {"nofile": 1024}, "init": true, "x-vulhub": 1,
	  "deploy": {"resources": {"limits": {"memory": "1g"}}}`)
	cfg["configs"] = map[string]any{"conf": map[string]any{"file": dir + "/app.conf"}}
	if w := SecurityWarnings(cfg, dir); len(w) != 0 {
		t.Fatalf("warnings = %v", w)
	}
	if w := SecurityWarnings(sample(), dir); len(w) != 0 {
		t.Fatalf("sample warnings = %v", w)
	}
	// A bind source Docker will create inside the environment is fine.
	cfg = withService(t, dir, `"volumes": [{"type": "bind", "source": "`+dir+`/new/dir", "target": "/x"}]`)
	if w := SecurityWarnings(cfg, dir); len(w) != 0 {
		t.Fatalf("missing source inside: %v", w)
	}
}

func TestSecurityWarningsRefuses(t *testing.T) {
	dir := envDir(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	bind := func(source string) string {
		return `"volumes": [{"type": "bind", "source": "` + source + `", "target": "/x"}]`
	}
	for _, c := range []struct{ name, service, want string }{
		{"privileged", `"privileged": true`, "runs privileged"},
		{"cap_add", `"cap_add": ["SYS_ADMIN"]`, "adds capabilities: SYS_ADMIN"},
		{"security_opt", `"security_opt": ["seccomp=unconfined"]`, "changes security options"},
		{"devices", `"devices": [{"source": "/dev/sda", "target": "/dev/sda"}]`, "uses host devices"},
		{"device_cgroup_rules", `"device_cgroup_rules": ["c 1:3 mr"]`, "device cgroup rules"},
		{"sysctls", `"sysctls": {"net.ipv4.ip_forward": "1"}`, "sysctls"},
		{"cgroup_parent", `"cgroup_parent": "/"`, `sets cgroup_parent "/"`},
		{"runtime", `"runtime": "runc-dev"`, `sets runtime`},
		{"isolation", `"isolation": "process"`, `sets isolation`},
		{"volumes_from", `"volumes_from": ["container:other"]`, "mounts the volumes of"},
		{"oom_kill_disable", `"oom_kill_disable": true`, "disables the OOM killer"},
		{"oom_score_adj", `"oom_score_adj": -1000`, "OOM killer"},
		{"pid host", `"pid": "host"`, "shares the host's pid namespace"},
		{"pid container", `"pid": "container:vuldeploy"`, `sets pid "container:vuldeploy"`},
		{"ipc host", `"ipc": "host"`, "host's ipc namespace"},
		{"uts host", `"uts": "host"`, "host's uts namespace"},
		{"userns host", `"userns_mode": "host"`, "host's userns namespace"},
		{"cgroup host", `"cgroup": "host"`, "host's cgroup namespace"},
		{"pid foreign service", `"pid": "service:nope"`, `sets pid "service:nope"`},
		{"network host", `"network_mode": "host"`, "uses the host's network"},
		{"network container", `"network_mode": "container:vuldeploy"`, `uses network_mode "container:vuldeploy"`},
		{"bind outside", bind("/etc"), "mounts /etc from the host"},
		{"bind root", bind("/"), "mounts / from the host"},
		{"bind dotdot", bind(dir + "/../.."), "outside the environment"},
		{"bind symlink", bind(dir + "/escape"), "outside the environment"},
		{"bind through symlink", bind(dir + "/escape/sub"), "outside the environment"},
		{"docker socket", bind("/var/run/docker.sock"), "mounts the Docker socket"},
		{"npipe", `"volumes": [{"type": "npipe", "source": "\\\\.\\pipe\\docker_engine", "target": "/x"}]`, `as "npipe"`},
		{"propagation", `"volumes": [{"type": "bind", "source": "` + dir + `/www", "target": "/x", "bind": {"propagation": "rshared"}}]`, "rshared propagation"},
		{"build network", `"build": {"context": "` + dir + `", "network": "host"}`, `builds with "network"`},
		{"build privileged", `"build": {"context": "` + dir + `", "privileged": true}`, `builds with "privileged"`},
		{"build entitlements", `"build": {"context": "` + dir + `", "entitlements": ["security.insecure"]}`, `builds with "entitlements"`},
		{"build outside", `"build": {"context": "/data"}`, "builds from /data"},
		{"build remote", `"build": {"context": "https://example.com/x.git"}`, "builds from"},
		{"unknown key", `"gpus": "all"`, `uses "gpus"`},
		{"reserved devices", `"deploy": {"resources": {"reservations": {"devices": [{"capabilities": ["gpu"]}]}}}`, "reserves host devices"},
		{"replicas", `"scale": 50`, "replicas"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := SecurityWarnings(withService(t, dir, c.service), dir)
			if !strings.Contains(strings.Join(w, "; "), c.want) {
				t.Errorf("warnings = %v, want %q", w, c.want)
			}
		})
	}
}

func TestSecurityWarningsTopLevel(t *testing.T) {
	dir := envDir(t)
	for _, c := range []struct{ name, key, def, want string }{
		{"volume driver", "volumes", `{"driver": "nfs"}`, `uses the driver "nfs"`},
		{"volume driver_opts", "volumes", `{"driver_opts": {"type": "none", "o": "bind", "device": "/"}}`, "sets driver options"},
		{"volume external", "volumes", `{"external": true, "name": "vuldeploy"}`, "is external"},
		{"volume fixed name", "volumes", `{"name": "vuldeploy"}`, `uses the fixed name "vuldeploy"`},
		{"network external", "networks", `{"external": true, "name": "frontend"}`, "is external"},
		{"network driver", "networks", `{"driver": "macvlan"}`, `uses the driver "macvlan"`},
		{"network fixed name", "networks", `{"name": "vdu-bob"}`, `uses the fixed name "vdu-bob"`},
		{"network ipam", "networks", `{"ipam": {"config": [{"subnet": "10.69.0.0/16"}]}}`, "sets its own addresses"},
		{"config outside", "configs", `{"file": "/etc/shadow"}`, "reads /etc/shadow"},
		{"secret outside", "secrets", `{"file": "/data/vuldeploy.db"}`, "reads /data/vuldeploy.db"},
		{"secret external", "secrets", `{"external": true}`, "is external"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := withService(t, dir, "")
			cfg[c.key] = map[string]any{"x": decode(t, c.def)}
			w := SecurityWarnings(cfg, dir)
			if !strings.Contains(strings.Join(w, "; "), c.want) {
				t.Errorf("warnings = %v, want %q", w, c.want)
			}
		})
	}
}

func TestSecurityWarningsNestedBinds(t *testing.T) {
	dir := envDir(t)
	cfg := withService(t, dir, "")
	svc(cfg, "db")["volumes"] = []any{map[string]any{"type": "bind", "source": dir, "target": "/app"}}
	if w := SecurityWarnings(cfg, dir); len(w) != 1 || !strings.Contains(w[0], "writable mount") {
		t.Fatalf("warnings = %v", w)
	}
	svc(cfg, "db")["volumes"] = []any{map[string]any{"type": "bind", "source": dir, "target": "/app", "read_only": true}}
	if w := SecurityWarnings(cfg, dir); len(w) != 0 {
		t.Fatalf("read-only outer mount: %v", w)
	}
}

func TestSecurityWarningsNeedsADirectory(t *testing.T) {
	dir := envDir(t)
	if w := SecurityWarnings(withService(t, dir, ""), ""); len(w) == 0 {
		t.Fatal("no directory: bind mounts must be refused")
	}
}
