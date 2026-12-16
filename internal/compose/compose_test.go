package compose

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func sample() Config {
	var c Config
	_ = json.Unmarshal([]byte(`{
	  "name": "vd-next-js-cve-2025-1",
	  "networks": {"default": {"name": "vd-next-js-cve-2025-1_default"}},
	  "services": {
	    "web": {"image": "vulhub/nextjs:1", "container_name": "fixed", "networks": {"default": null},
	            "ports": [{"target": 3000, "published": "3000", "protocol": "tcp"},
	                      {"target": 5005, "published": "5005", "protocol": "tcp"}],
	            "labels": {"keep": "me"}},
	    "db": {"image": "mysql:8", "networks": {"default": null}}
	  }}`), &c)
	return c
}

func build(t *testing.T, cfg Config, o Options) Config {
	t.Helper()
	if o.Network == "" {
		o.Network = "range"
	}
	if o.Alias == "" {
		o.Alias = "next-js-cve-2025-1"
	}
	o.Project = "vd-" + o.Alias
	out, err := BuildRangeConfig(cfg, "next.js/CVE-2025-1", o)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func svc(c Config, name string) map[string]any {
	return c["services"].(map[string]any)[name].(map[string]any)
}
func nets(c Config, name string) map[string]any {
	n, _ := svc(c, name)["networks"].(map[string]any)
	return n
}
func lbl(c Config, name, key string) string {
	return svc(c, name)["labels"].(map[string]any)[key].(string)
}

func TestPublishedPorts(t *testing.T) {
	got := PublishedPorts(sample())
	if !reflect.DeepEqual(got, map[string][]string{"web": {"3000/tcp", "5005/tcp"}}) {
		t.Fatalf("got %v", got)
	}
	short := Config{"services": map[string]any{"a": map[string]any{"ports": []any{"8080:80", "9000:9000/udp"}}}}
	if got := PublishedPorts(short)["a"]; !reflect.DeepEqual(got, []string{"80/tcp", "9000/udp"}) {
		t.Fatalf("short syntax: %v", got)
	}
}

func TestPrimaryService(t *testing.T) {
	cfg := Config{"services": map[string]any{"db": map[string]any{"ports": []any{"3306:3306"}}, "web": map[string]any{"ports": []any{"80:80"}}}}
	if p, _ := PrimaryService(cfg); p != "web" {
		t.Errorf("prefers web: %s", p)
	}
	cfg = Config{"services": map[string]any{"db": map[string]any{}, "zz": map[string]any{"ports": []any{"1:1"}}}}
	if p, _ := PrimaryService(cfg); p != "zz" {
		t.Errorf("first exposed: %s", p)
	}
	if _, err := PrimaryService(Config{"services": map[string]any{}}); err == nil {
		t.Error("no services: want an error")
	}
}

func TestBuildRemovesPortsAndKeepsInput(t *testing.T) {
	cfg := sample()
	out := build(t, cfg, Options{})
	web := svc(out, "web")
	if _, ok := web["ports"]; ok {
		t.Error("ports kept")
	}
	if _, ok := web["container_name"]; ok {
		t.Error("container_name kept")
	}
	if _, ok := svc(cfg, "web")["ports"]; !ok {
		t.Error("input modified")
	}
}

func TestBuildNetworks(t *testing.T) {
	out := build(t, sample(), Options{})
	n := out["networks"].(map[string]any)
	if n["default"].(map[string]any)["internal"] != true {
		t.Error("default network not internal")
	}
	if !reflect.DeepEqual(n[RangeNetworkKey], map[string]any{"name": "range", "external": true}) {
		t.Errorf("range network = %v", n[RangeNetworkKey])
	}
	if _, ok := build(t, sample(), Options{Egress: true})["networks"].(map[string]any)["default"].(map[string]any)["internal"]; ok {
		t.Error("egress: network still internal")
	}
	web := nets(out, "web")
	if got := web[RangeNetworkKey].(map[string]any)["aliases"]; !reflect.DeepEqual(got, []string{"next-js-cve-2025-1", "web.next-js-cve-2025-1"}) {
		t.Errorf("aliases = %v", got)
	}
	if _, ok := nets(out, "db")[RangeNetworkKey]; ok {
		t.Error("db joined the range")
	}
}

func TestBuildLabels(t *testing.T) {
	out := build(t, sample(), Options{Owner: "alice"})
	for k, want := range map[string]string{"keep": "me", LabelEnv: "next.js/CVE-2025-1", LabelNetwork: "range",
		LabelPorts: "3000/tcp,5005/tcp", LabelPrimary: "true", LabelOwner: "alice", LabelHidden: "false",
		LabelAliases: "next-js-cve-2025-1,web.next-js-cve-2025-1"} {
		if got := lbl(out, "web", k); got != want {
			t.Errorf("label %s = %q, want %q", k, got, want)
		}
	}
	if lbl(out, "db", LabelPrimary) != "false" {
		t.Error("db primary")
	}
}

func TestBuildMemory(t *testing.T) {
	cfg := sample()
	svc(cfg, "db")["mem_limit"] = "4g"
	svc(cfg, "db")["memswap_limit"] = "8g"
	out := build(t, cfg, Options{Memory: "1g"})
	if svc(out, "db")["mem_limit"] != "4g" || svc(out, "web")["mem_limit"] != "1g" {
		t.Error("memory should only fill in missing limits")
	}
	out = build(t, cfg, Options{Memory: "1g", ForceMemory: true})
	if svc(out, "db")["mem_limit"] != "1g" {
		t.Error("ForceMemory did not override")
	}
	if svc(out, "db")["memswap_limit"] != "1g" {
		t.Error("ForceMemory must turn off swap (memswap_limit = mem_limit)")
	}
}

func TestBuildPidsAndCPUs(t *testing.T) {
	cfg := sample()
	svc(cfg, "db")["pids_limit"] = 100000.0
	svc(cfg, "db")["cpus"] = 16.0
	svc(cfg, "db")["deploy"] = map[string]any{"resources": map[string]any{"limits": map[string]any{"pids": 99999.0}}}
	out := build(t, cfg, Options{Memory: "1g", ForceMemory: true, PidsLimit: 512, CPUs: "1.0"})
	for _, name := range []string{"web", "db"} {
		s := svc(out, name)
		if s["pids_limit"] != 512 || s["cpus"] != 1.0 || s["memswap_limit"] != "1g" {
			t.Errorf("%s limits = pids %v, cpus %v, memswap %v", name, s["pids_limit"], s["cpus"], s["memswap_limit"])
		}
	}
	if d := svc(out, "db")["deploy"].(map[string]any); d["resources"] != nil {
		t.Error("deploy.resources kept with ForceMemory")
	}
	out = build(t, cfg, Options{PidsLimit: 512, CPUs: "0"})
	if svc(out, "db")["pids_limit"] != 100000.0 || svc(out, "web")["pids_limit"] != 512 {
		t.Error("without ForceMemory, pids should only fill in missing limits")
	}
	if _, ok := svc(out, "web")["cpus"]; ok {
		t.Error("CPUs 0 must set no limit")
	}
	if _, err := BuildRangeConfig(cfg, "x/y", Options{Project: "p", Network: "n", Alias: "a", CPUs: "lots"}); err == nil {
		t.Error("invalid CPUs accepted")
	}
}

func TestBuildLogRotation(t *testing.T) {
	cfg := sample()
	svc(cfg, "db")["logging"] = map[string]any{"driver": "none"}
	out := build(t, cfg, Options{User: true, LogSize: "10m"})
	for _, name := range []string{"web", "db"} {
		l, _ := svc(out, name)["logging"].(map[string]any)
		opts, _ := l["options"].(map[string]any)
		if l["driver"] != "json-file" || opts["max-size"] != "10m" || opts["max-file"] != "3" {
			t.Errorf("%s logging = %v", name, svc(out, name)["logging"])
		}
	}
	for _, size := range []string{"", "0"} {
		out = build(t, sample(), Options{LogSize: size})
		if _, ok := svc(out, "web")["logging"]; ok {
			t.Errorf("LogSize %q must leave logging alone", size)
		}
	}
}

func TestBuildForUser(t *testing.T) {
	cfg := sample()
	svc(cfg, "web")["labels"] = map[string]any{"traefik.enable": "true", LabelProject: "vdu-bob-x"}
	out := build(t, cfg, Options{User: true, Egress: true, Owner: "alice"})
	if out["networks"].(map[string]any)["default"].(map[string]any)["internal"] != true {
		t.Error("a user's lab network must be internal even with Egress")
	}
	l := svc(out, "web")["labels"].(map[string]any)
	if _, ok := l["traefik.enable"]; ok || l[LabelProject] != nil || l[LabelOwner] != "alice" {
		t.Errorf("user labels = %v", l)
	}
	cfg["networks"] = map[string]any{"default": map[string]any{"name": "frontend", "external": true}}
	if _, err := BuildRangeConfig(cfg, "x/y", Options{Project: "p", Network: "n", Alias: "a", User: true}); err == nil {
		t.Error("external network accepted for a user")
	}
}

func TestBuildCustomNetworksAndNoPorts(t *testing.T) {
	cfg := Config{"networks": map[string]any{"jumpnet": map[string]any{}},
		"services": map[string]any{"core": map[string]any{"networks": []any{"jumpnet"}, "ports": []any{"8080:80"}}}}
	out := build(t, cfg, Options{})
	if out["networks"].(map[string]any)["jumpnet"].(map[string]any)["internal"] != true {
		t.Error("jumpnet not internal")
	}
	if _, ok := nets(out, "core")["jumpnet"]; !ok {
		t.Error("core left jumpnet")
	}
	out = build(t, Config{"services": map[string]any{"app": map[string]any{"image": "x"}}}, Options{})
	if _, ok := nets(out, "app")[RangeNetworkKey]; !ok {
		t.Error("a service without ports must still join the range")
	}
}

func TestHostNetworkRejected(t *testing.T) {
	cfg := Config{"services": map[string]any{"web": map[string]any{"network_mode": "host"}}}
	_, err := BuildRangeConfig(cfg, "x/y", Options{Project: "vd-x", Network: "range", Alias: "x"})
	if err == nil || !strings.Contains(err.Error(), "network_mode") {
		t.Fatalf("err = %v", err)
	}
}

func TestHiddenAliases(t *testing.T) {
	cfg := sample()
	svc(cfg, "db")["ports"] = []any{"3306:3306"}
	out := build(t, cfg, Options{Alias: "mystery-1", Hidden: true})
	if got := lbl(out, "web", LabelAliases); got != "mystery-1,svc2.mystery-1" {
		t.Errorf("web aliases = %q", got)
	}
	if got := lbl(out, "db", LabelAliases); got != "svc1.mystery-1" {
		t.Errorf("db aliases = %q", got)
	}
	if lbl(out, "db", LabelHidden) != "true" {
		t.Error("hidden label")
	}
}

func TestPublishedMap(t *testing.T) {
	cfg := Config{"services": map[string]any{
		"web": map[string]any{"ports": []any{map[string]any{"target": 80.0, "published": "8080"}, "10022:22", "127.0.0.1:9000:9000/udp"}},
		"db":  map[string]any{"ports": []any{map[string]any{"target": 3306.0, "published": ""}}},
	}}
	want := map[string]Published{"8080": {"web", "80"}, "10022": {"web", "22"}, "9000": {"web", "9000"}}
	if got := PublishedMap(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestMapBindSources(t *testing.T) {
	var c Config
	_ = json.Unmarshal([]byte(`{
	  "services": {"web": {"volumes": [
	    {"type": "bind", "source": "/data/vulhub/x/www", "target": "/var/www"},
	    {"type": "volume", "source": "dbdata", "target": "/var/lib/mysql"}]}},
	  "configs": {"conf": {"file": "/data/vulhub/x/app.conf"}}
	}`), &c)
	MapBindSources(c, func(p string) string { return "/host" + p })
	vols := c["services"].(map[string]any)["web"].(map[string]any)["volumes"].([]any)
	if got := vols[0].(map[string]any)["source"]; got != "/host/data/vulhub/x/www" {
		t.Errorf("bind source: %v", got)
	}
	if got := vols[1].(map[string]any)["source"]; got != "dbdata" {
		t.Errorf("named volume changed: %v", got)
	}
	if got := c["configs"].(map[string]any)["conf"].(map[string]any)["file"]; got != "/host/data/vulhub/x/app.conf" {
		t.Errorf("config file: %v", got)
	}
}

func TestAddressVarsSetToAlias(t *testing.T) {
	cfg := Config{"services": map[string]any{"rmi": map[string]any{
		"image": "x", "environment": map[string]any{"RMIIP": "127.0.0.1", "OTHER": "127.0.0.1"},
	}}}
	env := build(t, cfg, Options{Alias: "rmi-lab"})["services"].(map[string]any)["rmi"].(map[string]any)["environment"].(map[string]any)
	if env["RMIIP"] != "rmi-lab" || env["OTHER"] != "127.0.0.1" {
		t.Errorf("environment = %v", env)
	}
	if got := AddressEnv("a"); len(got) != len(AddressVars) || got[0] != AddressVars[0]+"=a" {
		t.Errorf("AddressEnv = %v", got)
	}
}

func TestInitServicesRunFirst(t *testing.T) {
	cfg := Config{"services": map[string]any{
		"postgres":     map[string]any{"image": "pg"},
		"airflow-init": map[string]any{"image": "af", "depends_on": map[string]any{"postgres": map[string]any{"condition": "service_healthy"}}},
		"webserver":    map[string]any{"image": "af", "ports": []any{map[string]any{"target": 8080, "published": "8080"}}},
	}}
	svcs := build(t, cfg, Options{})["services"].(map[string]any)
	dep := func(svc string) map[string]any {
		d, _ := svcs[svc].(map[string]any)["depends_on"].(map[string]any)
		return d
	}
	if c, _ := dep("webserver")["airflow-init"].(map[string]any); c["condition"] != "service_completed_successfully" {
		t.Errorf("webserver must wait for airflow-init: %v", dep("webserver"))
	}
	if _, ok := dep("postgres")["airflow-init"]; ok {
		t.Error("postgres is needed by airflow-init and must not wait for it")
	}
}
