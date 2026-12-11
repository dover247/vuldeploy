// Package config loads vuldeploy settings.
//
// Precedence, highest first: command line option, environment variable
// (VULDEPLOY_<KEY>), config file ($XDG_CONFIG_HOME/vuldeploy/config.toml),
// built-in default.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Defaults.
const (
	Prog              = "vuldeploy"
	DefaultVulhubRepo = "https://github.com/vulhub/vulhub.git"
	DefaultNetwork    = "vuldeploy"
	DefaultSubnet     = "10.250.0.0/20"
	DefaultShellImage = "nicolaka/netshoot"
	DefaultJobs       = 4
	DefaultListen     = "0.0.0.0:5600"
	DefaultLabListen  = "0.0.0.0:5601"
	// SubnetPool holds every range subnet; user ranges get a /24 from it.
	SubnetPool = "10.250.0.0/16"
)

var memoryRe = regexp.MustCompile(`(?i)^\d+(\.\d+)?[bkmg]?$`)

// ValidMemory reports whether s is a Docker memory size such as 512m.
func ValidMemory(s string) bool { return memoryRe.MatchString(s) }

// MemoryBytes converts a Docker memory size to bytes (0 if invalid).
func MemoryBytes(s string) int64 {
	if !ValidMemory(s) {
		return 0
	}
	s = strings.ToLower(s)
	mult := 1.0
	switch s[len(s)-1] {
	case 'k':
		mult = 1 << 10
	case 'm':
		mult = 1 << 20
	case 'g':
		mult = 1 << 30
	}
	s = strings.TrimRight(s, "bkmg")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return int64(v * mult)
}

// Settings are the effective settings and where each came from.
type Settings struct {
	VulhubDir  string
	VulhubRepo string
	Network    string
	Subnet     string
	StateDir   string
	Memory     string
	Egress     bool
	Jobs       int
	ShellImage string

	// Web platform.
	Listen          string
	LabListen       string // lab proxy ("" = off)
	PublicURL       string
	UserMemory      string        // memory limit forced on users' containers
	UserMaxLabs     int           // labs per user (0 = unlimited)
	LabTTL          time.Duration // default lifetime of users' labs (0 = none)
	ExpiryAction    string        // "stop" or "remove"
	UserRiskyEnvs   bool          // may users deploy privileged environments
	MinFreeMemoryMB int           // refuse user deploys below this

	ConfigFile string
	Origins    map[string]string
}

type key struct {
	name string
	kind string // str, bool, int, dur
}

var keys = []key{
	{"vulhub_dir", "str"}, {"vulhub_repo", "str"}, {"network", "str"}, {"subnet", "str"},
	{"state_dir", "str"}, {"memory", "str"}, {"egress", "bool"},
	{"jobs", "int"}, {"shell_image", "str"},
	{"listen", "str"}, {"lab_listen", "str"}, {"public_url", "str"}, {"user_memory", "str"},
	{"user_max_labs", "int"}, {"lab_ttl", "dur"}, {"expiry_action", "str"},
	{"user_risky_envs", "bool"}, {"min_free_memory_mb", "int"},
}

// Keys returns the setting names in display order.
func Keys() []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k.name
	}
	return out
}

// EnvVar is the environment variable for a setting.
func EnvVar(name string) string { return "VULDEPLOY_" + strings.ToUpper(name) }

// Options are values given on the command line ("" = not given).
type Options struct {
	Config    string
	VulhubDir string
	Network   string
	StateDir  string
}

func expand(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	return path
}

func getenv(env map[string]string, name string) string { return env[name] }

// DefaultConfigFile returns the config file path from the environment.
func DefaultConfigFile(env map[string]string) string {
	if v := getenv(env, "VULDEPLOY_CONFIG"); v != "" {
		return expand(v)
	}
	base := getenv(env, "XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(homeOf(env), ".config")
	}
	return filepath.Join(base, Prog, "config.toml")
}

func homeOf(env map[string]string) string {
	if h := getenv(env, "HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

func defaults(env map[string]string) map[string]any {
	state := getenv(env, "XDG_STATE_HOME")
	if state == "" {
		state = filepath.Join(homeOf(env), ".local", "state")
	}
	return map[string]any{
		"vulhub_dir": DefaultVulhubDir(env), "vulhub_repo": DefaultVulhubRepo,
		"network": DefaultNetwork,
		"subnet":  DefaultSubnet, "state_dir": filepath.Join(state, Prog),
		"memory": "", "egress": false, "jobs": int64(DefaultJobs),
		"shell_image": DefaultShellImage, "listen": DefaultListen, "lab_listen": DefaultLabListen,
		"public_url": "", "user_memory": "2g", "user_max_labs": int64(3),
		"lab_ttl": "8h", "expiry_action": "stop", "user_risky_envs": false,
		"min_free_memory_mb": int64(1024),
	}
}

// Environ returns the process environment as a map.
func Environ() map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env
}

func parseEnv(name, value, kind string) (any, error) {
	switch kind {
	case "bool":
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "1", "true", "yes", "on":
			return true, nil
		case "0", "false", "no", "off", "":
			return false, nil
		}
		return nil, fmt.Errorf("%s must be true or false, not %q", name, value)
	case "int":
		n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s must be an integer, not %q", name, value)
		}
		return n, nil
	}
	return value, nil
}

// Load builds the settings from options and the environment.
func Load(opts Options, env map[string]string) (*Settings, error) {
	if env == nil {
		env = Environ()
	}
	file := DefaultConfigFile(env)
	if opts.Config != "" {
		file = expand(opts.Config)
	}
	fileValues := map[string]any{}
	if data, err := os.ReadFile(file); err == nil {
		if _, err := toml.Decode(string(data), &fileValues); err != nil {
			return nil, fmt.Errorf("cannot read %s: %v", file, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("cannot read %s: %v", file, err)
	}
	known := map[string]string{}
	for _, k := range keys {
		known[k.name] = k.kind
	}
	var unknown []string
	for k := range fileValues {
		if _, ok := known[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, fmt.Errorf("%s: unknown key(s): %s", file, strings.Join(unknown, ", "))
	}

	values := defaults(env)
	origins := map[string]string{}
	for _, k := range keys {
		origins[k.name] = "default"
		if v, ok := fileValues[k.name]; ok {
			values[k.name], origins[k.name] = v, "config "+file
		}
		if v := getenv(env, EnvVar(k.name)); v != "" {
			parsed, err := parseEnv(EnvVar(k.name), v, k.kind)
			if err != nil {
				return nil, err
			}
			values[k.name], origins[k.name] = parsed, "environment "+EnvVar(k.name)
		}
	}
	// Backwards compatible name for the Vulhub checkout.
	if v := getenv(env, "VULHUB_DIR"); v != "" && !strings.HasPrefix(origins["vulhub_dir"], "environment") {
		values["vulhub_dir"], origins["vulhub_dir"] = v, "environment VULHUB_DIR"
	}
	for name, v := range map[string]string{"vulhub_dir": opts.VulhubDir, "network": opts.Network, "state_dir": opts.StateDir} {
		if v != "" {
			values[name], origins[name] = v, "option"
		}
	}

	s := &Settings{ConfigFile: file, Origins: origins}
	fail := func(name, msg string) error {
		return fmt.Errorf("%s (%s): %s", name, origins[name], msg)
	}
	str := func(name string) (string, error) {
		v, ok := values[name].(string)
		if !ok {
			return "", fail(name, "must be a string")
		}
		return v, nil
	}
	boolean := func(name string) (bool, error) {
		v, ok := values[name].(bool)
		if !ok {
			return false, fail(name, "must be true or false")
		}
		return v, nil
	}
	integer := func(name string) (int, error) {
		v, ok := values[name].(int64)
		if !ok {
			return 0, fail(name, "must be an integer")
		}
		return int(v), nil
	}
	var err error
	set := func(dst *string, name string) {
		if err == nil {
			*dst, err = str(name)
		}
	}
	set(&s.VulhubDir, "vulhub_dir")
	set(&s.VulhubRepo, "vulhub_repo")
	set(&s.Network, "network")
	set(&s.Subnet, "subnet")
	set(&s.StateDir, "state_dir")
	set(&s.Memory, "memory")
	set(&s.ShellImage, "shell_image")
	set(&s.Listen, "listen")
	set(&s.LabListen, "lab_listen")
	set(&s.PublicURL, "public_url")
	set(&s.UserMemory, "user_memory")
	set(&s.ExpiryAction, "expiry_action")
	var ttl string
	set(&ttl, "lab_ttl")
	if err != nil {
		return nil, err
	}
	if s.Egress, err = boolean("egress"); err != nil {
		return nil, err
	}
	if s.UserRiskyEnvs, err = boolean("user_risky_envs"); err != nil {
		return nil, err
	}
	if s.Jobs, err = integer("jobs"); err != nil {
		return nil, err
	}
	if s.UserMaxLabs, err = integer("user_max_labs"); err != nil {
		return nil, err
	}
	if s.MinFreeMemoryMB, err = integer("min_free_memory_mb"); err != nil {
		return nil, err
	}

	s.VulhubDir, s.StateDir = expand(s.VulhubDir), expand(s.StateDir)
	if s.Jobs < 1 {
		return nil, fail("jobs", "must be at least 1")
	}
	if s.UserMaxLabs < 0 {
		return nil, fail("user_max_labs", "must be 0 (unlimited) or more")
	}
	for _, name := range []string{"memory", "user_memory"} {
		v := s.Memory
		if name == "user_memory" {
			v = s.UserMemory
		}
		if v != "" && !ValidMemory(v) {
			return nil, fail(name, "must look like 512m or 2g")
		}
	}
	prefix, perr := netip.ParsePrefix(s.Subnet)
	if perr != nil || prefix.Masked() != prefix {
		return nil, fail("subnet", "must be a network such as 10.250.0.0/20")
	}
	if ttl == "" || ttl == "0" {
		s.LabTTL = 0
	} else if s.LabTTL, perr = time.ParseDuration(ttl); perr != nil || s.LabTTL < 0 {
		return nil, fail("lab_ttl", "must be a duration such as 8h or 30m, or 0")
	}
	if s.ExpiryAction != "stop" && s.ExpiryAction != "remove" {
		return nil, fail("expiry_action", `must be "stop" or "remove"`)
	}
	if !validName(s.Network) {
		return nil, fail("network", "use letters, digits, '-' and '_'")
	}
	return s, nil
}

var nameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)

func validName(s string) bool { return nameRe.MatchString(s) }

// Values returns the settings as display strings, keyed by setting name.
func (s *Settings) Values() map[string]string {
	ttl := "0"
	if s.LabTTL > 0 {
		ttl = ShortDuration(s.LabTTL)
	}
	return map[string]string{
		"vulhub_dir": s.VulhubDir, "vulhub_repo": s.VulhubRepo,
		"network": s.Network, "subnet": s.Subnet,
		"state_dir": s.StateDir, "memory": s.Memory,
		"egress": strconv.FormatBool(s.Egress), "jobs": strconv.Itoa(s.Jobs),
		"shell_image": s.ShellImage, "listen": s.Listen, "lab_listen": s.LabListen,
		"public_url": s.PublicURL, "user_memory": s.UserMemory,
		"user_max_labs": strconv.Itoa(s.UserMaxLabs), "lab_ttl": ttl,
		"expiry_action":      s.ExpiryAction,
		"user_risky_envs":    strconv.FormatBool(s.UserRiskyEnvs),
		"min_free_memory_mb": strconv.Itoa(s.MinFreeMemoryMB),
	}
}

// Template is the commented config file written by 'config --init'.
const Template = `# vuldeploy configuration. Every key is optional; remove the leading '#'
# to change a default. Command line options and VULDEPLOY_<KEY> environment
# variables (e.g. VULDEPLOY_LAB_TTL) take precedence over this file.

# Vulhub checkout used as the catalog ('vuldeploy update' pulls it).
# vulhub_dir = "~/.local/share/vuldeploy/vulhub"

# Repository cloned into vulhub_dir when it is missing or empty.
# vulhub_repo = "https://github.com/vulhub/vulhub.git"

# The admin range: network name and subnet when it is created.
# network = "vuldeploy"
# subnet = "10.250.0.0/20"

# Database, generated compose files and the ID map.
# state_dir = "~/.local/state/vuldeploy"

# Defaults for deployments.
# memory = "2g"        # memory limit per container ("" = none)
# egress = false       # let labs reach the internet
# jobs = 4             # environments deployed in parallel

# Image for 'vuldeploy shell'.
# shell_image = "nicolaka/netshoot"

# Web platform ('vuldeploy serve').
# listen = "0.0.0.0:5600"
# lab_listen = "0.0.0.0:5601"   # opens labs in the browser; "" turns it off
# public_url = "http://lab.example.net:5600"
# user_memory = "2g"         # memory limit forced on users' containers
# user_max_labs = 3          # labs per user, 0 = unlimited (admins: none)
# lab_ttl = "8h"             # users' labs expire after this, 0 = never
# expiry_action = "stop"     # or "remove"
# user_risky_envs = false    # let users deploy privileged environments
# min_free_memory_mb = 1024  # refuse user deploys when the host has less
`

// WriteTemplate writes Template to path.
func WriteTemplate(path string, force bool) error {
	if _, err := os.Stat(path); err == nil && !force {
		return fmt.Errorf("%s already exists (use --force to overwrite)", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(Template), 0o644)
}

// ShortDuration formats 8h0m0s as 8h and 1h30m0s as 1h30m.
func ShortDuration(d time.Duration) string {
	s := d.Round(time.Second).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// DefaultVulhubDir is where the Vulhub checkout lives unless configured:
// $XDG_DATA_HOME/vuldeploy/vulhub, else ~/.local/share/vuldeploy/vulhub.
func DefaultVulhubDir(env map[string]string) string {
	base := getenv(env, "XDG_DATA_HOME")
	if base == "" {
		base = filepath.Join(homeOf(env), ".local", "share")
	}
	return filepath.Join(base, Prog, "vulhub")
}
