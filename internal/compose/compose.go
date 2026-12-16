// Package compose turns a Vulhub compose configuration into a range
// deployment. The input is the JSON from 'docker compose config --format
// json'. Nothing here runs Docker.
package compose

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/dover247/vuldeploy/internal/catalog"
)

// Labels set on every lab container.
const (
	RangeNetworkKey = "vuldeploy_range"
	LabelEnv        = "vuldeploy.env"
	LabelNetwork    = "vuldeploy.network"
	LabelPorts      = "vuldeploy.ports"
	LabelPrimary    = "vuldeploy.primary"
	LabelAlias      = "vuldeploy.alias"
	LabelHidden     = "vuldeploy.hidden"
	LabelAliases    = "vuldeploy.aliases"
	LabelOwner      = "vuldeploy.owner"
	LabelService    = "com.docker.compose.service"
	LabelProject    = "com.docker.compose.project"
)

// Config is a decoded compose configuration.
type Config = map[string]any

// Error means an environment cannot be deployed on a range.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return fmt.Sprintf("%d", int64(x))
	case json.Number:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

func services(cfg Config) map[string]map[string]any {
	out := map[string]map[string]any{}
	raw, _ := cfg["services"].(map[string]any)
	for name, s := range raw {
		if m, ok := s.(map[string]any); ok {
			out[name] = m
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func portTarget(p any) string {
	if m, ok := p.(map[string]any); ok {
		proto := str(m["protocol"])
		if proto == "" {
			proto = "tcp"
		}
		return str(m["target"]) + "/" + proto
	}
	text, proto := str(p), "tcp"
	if i := strings.LastIndex(text, "/"); i >= 0 {
		text, proto = text[:i], text[i+1:]
	}
	if i := strings.LastIndex(text, ":"); i >= 0 {
		text = text[i+1:]
	}
	return text + "/" + proto
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

// PublishedPorts maps each service that publishes ports to its container
// ports (e.g. "8080/tcp"), without duplicates.
func PublishedPorts(cfg Config) map[string][]string {
	out := map[string][]string{}
	for name, svc := range services(cfg) {
		seen := map[string]bool{}
		for _, p := range list(svc["ports"]) {
			t := portTarget(p)
			if !seen[t] {
				seen[t] = true
				out[name] = append(out[name], t)
			}
		}
	}
	return out
}

// Published is the service and container port behind a host port.
type Published struct{ Service, Target string }

// PublishedMap maps each published host port to its service and target.
func PublishedMap(cfg Config) map[string]Published {
	out := map[string]Published{}
	for _, name := range sortedKeys(services(cfg)) {
		svc := services(cfg)[name]
		for _, p := range list(svc["ports"]) {
			var published, target string
			if m, ok := p.(map[string]any); ok {
				published, target = str(m["published"]), str(m["target"])
			} else {
				parts := strings.Split(strings.SplitN(str(p), "/", 2)[0], ":")
				target = parts[len(parts)-1]
				if len(parts) > 1 {
					published = parts[len(parts)-2]
				}
			}
			if isDigits(published) {
				if _, ok := out[published]; !ok {
					out[published] = Published{name, target}
				}
			}
		}
	}
	return out
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// PrimaryService picks the service that gets the short alias.
func PrimaryService(cfg Config) (string, error) {
	svcs := services(cfg)
	if len(svcs) == 0 {
		return "", &Error{"compose file defines no services"}
	}
	exposed := PublishedPorts(cfg)
	if _, ok := exposed["web"]; ok {
		return "web", nil
	}
	if len(exposed) > 0 {
		return sortedKeys(exposed)[0], nil
	}
	if _, ok := svcs["web"]; ok {
		return "web", nil
	}
	return sortedKeys(svcs)[0], nil
}

// ServiceAliases are the DNS names a service has on the range.
func ServiceAliases(alias, service string, primary bool) []string {
	names := []string{catalog.Slugify(service) + "." + alias}
	if primary {
		return append([]string{alias}, names...)
	}
	return names
}

func serviceNetworks(svc map[string]any) map[string]any {
	switch n := svc["networks"].(type) {
	case nil:
		return map[string]any{"default": nil}
	case []any:
		out := map[string]any{}
		for _, name := range n {
			out[str(name)] = nil
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k, v := range n {
			out[k] = v
		}
		return out
	}
	return map[string]any{"default": nil}
}

func labels(svc map[string]any) map[string]any {
	out := map[string]any{}
	switch l := svc["labels"].(type) {
	case map[string]any:
		for k, v := range l {
			out[k] = v
		}
	case []any:
		for _, item := range l {
			k, v, _ := strings.Cut(str(item), "=")
			out[k] = v
		}
	}
	return out
}

func deepCopy(cfg Config) Config {
	data, _ := json.Marshal(cfg)
	var out Config
	_ = json.Unmarshal(data, &out)
	return out
}

// Options control how an environment is placed on a range.
type Options struct {
	Project string // Compose project name
	Network string // range network
	Alias   string // DNS alias of the main service
	Owner   string // username owning the range ("" for the CLI)
	Hidden  bool   // practice lab: services are named svcN
	Egress  bool   // let the project's own networks reach the internet
	Memory  string // memory limit per container ("" = none)
	// ForceMemory replaces the memory, pid and CPU limits the environment
	// sets itself, and turns off swap (memswap_limit = Memory).
	ForceMemory bool
	PidsLimit   int    // processes per container (0 = none)
	CPUs        string // CPUs per container, e.g. "1.0" ("" or "0" = none)
	// LogSize rotates each container's log with Docker's json-file driver:
	// LogFiles files of at most this size, e.g. "10m" ("" or "0" = the
	// environment's or daemon's own logging).
	LogSize string
	// User deploys for a range user: every network is internal whatever
	// Egress says, external networks are refused, and the environment's
	// own labels are dropped (they could steer a reverse proxy or pass the
	// lab off as another).
	User bool
}

// LogFiles is how many log files a container keeps when Options.LogSize is set.
const LogFiles = 3

// cpus parses Options.CPUs; 0 means no limit.
func cpus(s string) (float64, error) {
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !(v >= 0) || math.IsInf(v, 0) {
		return 0, &Error{fmt.Sprintf("invalid CPU limit %q; use e.g. 1.5", s)}
	}
	return v, nil
}

// AddressVars are the variables some environments use to learn the address
// attackers reach them at (Vulhub's "your-ip"), for RMI callbacks or a
// frontend's API URL. On the range that is the lab's alias, not 127.0.0.1.
var AddressVars = []string{"TARGET_IP", "CB_HOST", "RMIIP"}

// AddressEnv returns AddressVars set to alias, for interpolation.
func AddressEnv(alias string) []string {
	env := make([]string, len(AddressVars))
	for i, v := range AddressVars {
		env[i] = v + "=" + alias
	}
	return env
}

// BuildRangeConfig returns a compose configuration that deploys an
// environment on the range:
//   - published ports and fixed container names are removed;
//   - the project's own networks become internal unless Egress is set;
//   - services that published ports join the external range network as
//     <service>.<alias>, and the primary one also as <alias>;
//   - every service carries vuldeploy.* labels;
//   - AddressVars in a service's environment are set to the alias;
//   - memory, pid and CPU limits are set (see Options);
//   - services wait for one-shot initialisers to finish (see orderInits).
func BuildRangeConfig(cfg Config, envPath string, o Options) (Config, error) {
	cpuLimit, err := cpus(o.CPUs)
	if err != nil {
		return nil, err
	}
	out := deepCopy(cfg)
	out["name"] = o.Project
	svcs := services(out)
	exposed := PublishedPorts(out)
	primary, err := PrimaryService(out)
	if err != nil {
		return nil, err
	}
	if len(exposed) == 0 {
		exposed = map[string][]string{primary: {}}
	}

	networks, _ := out["networks"].(map[string]any)
	if networks == nil {
		networks = map[string]any{}
	}
	for _, name := range sortedKeys(svcs) {
		svc := svcs[name]
		mode := str(svc["network_mode"])
		if mode != "" && !strings.HasPrefix(mode, "service:") {
			return nil, &Error{fmt.Sprintf("service %q uses network_mode %q, which cannot be isolated on the range", name, mode)}
		}
		if mode == "" {
			for net := range serviceNetworks(svc) {
				if _, ok := networks[net]; !ok {
					networks[net] = map[string]any{}
				}
			}
		}
	}
	for name, def := range networks {
		d, _ := def.(map[string]any)
		if d == nil {
			d = map[string]any{}
		}
		ext, _ := d["external"].(bool)
		if ext && o.User {
			return nil, &Error{fmt.Sprintf("network %q is external, which labs on a user's range cannot join", name)}
		}
		if !ext && (!o.Egress || o.User) {
			d["internal"] = true
		}
		networks[name] = d
	}
	networks[RangeNetworkKey] = map[string]any{"name": o.Network, "external": true}
	out["networks"] = networks

	orderInits(svcs, exposed)

	numbers := map[string]int{}
	for i, name := range sortedKeys(exposed) {
		numbers[name] = i + 1
	}
	for _, name := range sortedKeys(svcs) {
		svc := svcs[name]
		var aliases []string
		if _, ok := exposed[name]; ok && str(svc["network_mode"]) == "" {
			label := name
			if o.Hidden {
				label = fmt.Sprintf("svc%d", numbers[name])
			}
			aliases = ServiceAliases(o.Alias, label, name == primary)
		}
		delete(svc, "ports")
		delete(svc, "container_name")
		if env, ok := svc["environment"].(map[string]any); ok {
			for _, v := range AddressVars {
				if _, set := env[v]; set {
					env[v] = o.Alias
				}
			}
		}
		setLimits(svc, o, cpuLimit)
		if o.LogSize != "" && o.LogSize != "0" {
			// Replaces whatever the environment sets: a lab's output must not
			// be able to fill the host's disk.
			svc["logging"] = map[string]any{"driver": "json-file",
				"options": map[string]any{"max-size": o.LogSize, "max-file": strconv.Itoa(LogFiles)}}
		}
		l := labels(svc)
		if o.User {
			l = map[string]any{}
		}
		l[LabelEnv] = envPath
		l[LabelNetwork] = o.Network
		l[LabelPorts] = strings.Join(exposed[name], ",")
		l[LabelPrimary] = fmt.Sprint(name == primary)
		l[LabelAlias] = o.Alias
		l[LabelHidden] = fmt.Sprint(o.Hidden)
		l[LabelAliases] = strings.Join(aliases, ",")
		if o.Owner != "" {
			l[LabelOwner] = o.Owner
		}
		svc["labels"] = l
		if len(aliases) > 0 {
			nets := serviceNetworks(svc)
			nets[RangeNetworkKey] = map[string]any{"aliases": aliases}
			svc["networks"] = nets
		}
	}
	return out, nil
}

// setLimits applies the memory, pid and CPU limits of o to a service.
func setLimits(svc map[string]any, o Options, cpuLimit float64) {
	if o.ForceMemory {
		delete(svc, "memswap_limit")
		if deploy, ok := svc["deploy"].(map[string]any); ok {
			delete(deploy, "resources")
		}
	}
	if o.Memory != "" && (o.ForceMemory || str(svc["mem_limit"]) == "") {
		svc["mem_limit"] = o.Memory
		if o.ForceMemory {
			svc["memswap_limit"] = o.Memory // no swap on top of the limit
		}
	}
	if o.PidsLimit > 0 && (o.ForceMemory || svc["pids_limit"] == nil) {
		svc["pids_limit"] = o.PidsLimit
	}
	if cpuLimit > 0 && (o.ForceMemory || svc["cpus"] == nil) {
		svc["cpus"] = cpuLimit
	}
}

// initName matches one-shot services that prepare others: airflow-init,
// mongo-init-replica. Vulhub's READMEs run them before 'docker compose up';
// started together, the others crash on an empty database.
var initName = regexp.MustCompile(`(^|[-_])init([-_]|$)`)

// orderInits makes every service that an initialiser does not itself need
// wait until the initialiser has finished successfully.
func orderInits(svcs map[string]map[string]any, exposed map[string][]string) {
	for _, init := range sortedKeys(svcs) {
		if !initName.MatchString(init) || len(exposed[init]) > 0 {
			continue
		}
		needed := map[string]bool{init: true}
		var walk func(string)
		walk = func(name string) {
			for dep := range dependsOn(svcs[name]) {
				if !needed[dep] {
					needed[dep] = true
					walk(dep)
				}
			}
		}
		walk(init)
		for _, name := range sortedKeys(svcs) {
			if needed[name] {
				continue
			}
			deps := dependsOn(svcs[name])
			deps[init] = map[string]any{"condition": "service_completed_successfully", "required": true}
			svcs[name]["depends_on"] = deps
		}
	}
}

// dependsOn returns a service's depends_on in its long form.
func dependsOn(svc map[string]any) map[string]any {
	switch d := svc["depends_on"].(type) {
	case map[string]any:
		return d
	case []any:
		out := map[string]any{}
		for _, name := range d {
			out[str(name)] = map[string]any{"condition": "service_started", "required": true}
		}
		return out
	}
	return map[string]any{}
}

// MapBindSources rewrites the host side of bind mounts, and of configs and
// secrets read from files, with hostPath. 'docker compose config' gives
// them as absolute paths as vuldeploy sees them; the daemon that starts
// the lab needs them as the host sees them.
func MapBindSources(cfg Config, hostPath func(string) string) {
	for _, svc := range services(cfg) {
		for _, v := range list(svc["volumes"]) {
			if m, ok := v.(map[string]any); ok && str(m["type"]) == "bind" && str(m["source"]) != "" {
				m["source"] = hostPath(str(m["source"]))
			}
		}
	}
	for _, key := range []string{"configs", "secrets"} {
		top, _ := cfg[key].(map[string]any)
		for _, def := range top {
			if m, ok := def.(map[string]any); ok && str(m["file"]) != "" {
				m["file"] = hostPath(str(m["file"]))
			}
		}
	}
}
