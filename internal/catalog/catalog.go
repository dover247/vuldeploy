// Package catalog reads the Vulhub environment registry (environments.toml)
// and gives every environment a stable numeric ID.
package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

const (
	// ComposeFile is the compose file name inside an environment.
	ComposeFile = "docker-compose.yml"
	// RegistryFile lists every environment.
	RegistryFile = "environments.toml"
)

var (
	slugInvalid = regexp.MustCompile(`[^a-z0-9]+`)
	idRange     = regexp.MustCompile(`^#?(\d+)\s*-\s*#?(\d+)$`)
)

// Error is a catalog lookup or registry error.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func errorf(format string, args ...any) error {
	return &Error{fmt.Sprintf(format, args...)}
}

// Slugify returns a DNS-label-safe slug: next.js/CVE-1 -> next-js-cve-1.
func Slugify(s string) string {
	return strings.Trim(slugInvalid.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// Environment is one vulnerable environment from the registry.
type Environment struct {
	ID    int      `json:"id"`
	Name  string   `json:"name"`
	Path  string   `json:"path"`
	App   string   `json:"app"`
	CVEs  []string `json:"cves"`
	Tags  []string `json:"tags"`
	Alias string   `json:"alias"`
}

type registry struct {
	Environment []struct {
		Name string   `toml:"name"`
		Path string   `toml:"path"`
		App  string   `toml:"app"`
		CVE  []string `toml:"cve"`
		Tags []string `toml:"tags"`
	} `toml:"environment"`
}

// RegistryPaths parses registry text and returns the environment paths.
func RegistryPaths(text string) ([]string, error) {
	var reg registry
	if _, err := toml.Decode(text, &reg); err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(reg.Environment))
	for _, e := range reg.Environment {
		paths = append(paths, strings.Trim(e.Path, "/"))
	}
	return paths, nil
}

// Catalog is every environment in a Vulhub checkout.
type Catalog struct {
	Root         string
	Environments []*Environment
	byID         map[int]*Environment
	byPath       map[string]*Environment
	maxID        int
}

type idFile struct {
	Version int            `json:"version"`
	IDs     map[string]int `json:"ids"`
}

func loadIDs(path string) (map[string]int, error) {
	if path == "" {
		return map[string]int{}, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]int{}, nil
	}
	if err != nil {
		return nil, errorf("cannot read %s: %v", path, err)
	}
	var f idFile
	if err := json.Unmarshal(data, &f); err != nil || f.IDs == nil {
		return nil, errorf("%s: invalid ID map; delete it to rebuild", path)
	}
	for _, id := range f.IDs {
		if id < 1 {
			return nil, errorf("%s: invalid ID map; delete it to rebuild", path)
		}
	}
	return f.IDs, nil
}

func saveIDs(path string, ids map[string]int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errorf("cannot write %s: %v", path, err)
	}
	data, _ := json.MarshalIndent(idFile{Version: 1, IDs: ids}, "", "  ")
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return errorf("cannot write %s: %v", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return errorf("cannot write %s: %v", path, err)
	}
	return nil
}

// AssignIDs returns known plus new IDs for unseen paths, in order. IDs are
// never reused, so an environment keeps its ID across registry changes.
func AssignIDs(paths []string, known map[string]int) map[string]int {
	ids := make(map[string]int, len(known)+len(paths))
	next := 0
	for p, id := range known {
		ids[p] = id
		next = max(next, id)
	}
	for _, p := range paths {
		if _, ok := ids[p]; !ok {
			next++
			ids[p] = next
		}
	}
	return ids
}

// Load reads the registry in root. With a non-empty idPath the IDs are kept
// there so that they stay stable across registry updates.
func Load(root, idPath string) (*Catalog, error) {
	file := filepath.Join(root, RegistryFile)
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errorf("%s not found; set --vulhub-dir or VULDEPLOY_VULHUB_DIR", file)
	} else if err != nil {
		return nil, errorf("cannot read %s: %v", file, err)
	}
	var reg registry
	if _, err := toml.Decode(string(data), &reg); err != nil {
		return nil, errorf("cannot parse %s: %v", file, err)
	}
	known, err := loadIDs(idPath)
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(reg.Environment))
	for i, e := range reg.Environment {
		paths[i] = strings.Trim(e.Path, "/")
	}
	ids := AssignIDs(paths, known)
	if idPath != "" && len(ids) != len(known) {
		if err := saveIDs(idPath, ids); err != nil {
			return nil, err
		}
	}
	c := &Catalog{Root: root, byID: map[int]*Environment{}, byPath: map[string]*Environment{}}
	for i, e := range reg.Environment {
		env := &Environment{
			ID: ids[paths[i]], Name: e.Name, Path: paths[i], App: e.App,
			CVEs: nonNil(e.CVE), Tags: nonNil(e.Tags), Alias: Slugify(paths[i]),
		}
		c.Environments = append(c.Environments, env)
		c.byID[env.ID] = env
		c.byPath[env.Path] = env
		c.maxID = max(c.maxID, env.ID)
	}
	return c, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Get returns the environment at path, or nil.
func (c *Catalog) Get(path string) *Environment { return c.byPath[path] }

// ByID returns the environment with this ID, or nil.
func (c *Catalog) ByID(id int) *Environment { return c.byID[id] }

// ComposeFile returns the path of an environment's compose file.
func (c *Catalog) ComposeFile(e *Environment) string {
	return filepath.Join(c.Root, e.Path, ComposeFile)
}

// Dir returns an environment's directory.
func (c *Catalog) Dir(e *Environment) string { return filepath.Join(c.Root, e.Path) }

func norm(s string) string {
	return strings.NewReplacer("_", " ", "-", " ").Replace(strings.ToLower(s))
}

// Filter returns environments matching every non-empty criterion.
func (c *Catalog) Filter(tag, app, text string) []*Environment {
	var out []*Environment
	for _, e := range c.Environments {
		if tag != "" && !hasTag(e, tag) {
			continue
		}
		if app != "" && !strings.Contains(strings.ToLower(e.App), strings.ToLower(app)) {
			continue
		}
		if text != "" {
			hay := strings.ToLower(strings.Join(append([]string{e.Name, e.Path, e.App}, e.CVEs...), " "))
			if !strings.Contains(hay, strings.ToLower(text)) {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

func hasTag(e *Environment, tag string) bool {
	for _, t := range e.Tags {
		if norm(t) == norm(tag) {
			return true
		}
	}
	return false
}

// Tags returns tag -> count, sorted by count descending in TagOrder.
func (c *Catalog) Tags() (map[string]int, []string) {
	counts := map[string]int{}
	for _, e := range c.Environments {
		for _, t := range e.Tags {
			counts[t]++
		}
	}
	order := make([]string, 0, len(counts))
	for t := range counts {
		order = append(order, t)
	}
	sort.Slice(order, func(i, j int) bool {
		if counts[order[i]] != counts[order[j]] {
			return counts[order[i]] > counts[order[j]]
		}
		return order[i] < order[j]
	})
	return counts, order
}

// Resolve finds one environment by ID, path, alias, CVE ID or directory
// name. It fails when nothing or more than one environment matches.
func (c *Catalog) Resolve(ident string) (*Environment, error) {
	key := strings.TrimPrefix(strings.ToLower(strings.Trim(strings.TrimSpace(ident), "/")), "#")
	if n, err := strconv.Atoi(key); err == nil {
		if e := c.byID[n]; e != nil {
			return e, nil
		}
		return nil, errorf("no environment with ID %d; see 'vuldeploy list'", n)
	}
	slug := strings.TrimPrefix(key, "vd-")
	matchers := []func(e *Environment) bool{
		func(e *Environment) bool { return strings.ToLower(e.Path) == key },
		func(e *Environment) bool { return e.Alias == slug },
		func(e *Environment) bool {
			for _, cve := range e.CVEs {
				if strings.ToLower(cve) == key {
					return true
				}
			}
			return false
		},
		func(e *Environment) bool { return strings.ToLower(filepath.Base(e.Path)) == key },
	}
	for _, match := range matchers {
		var found []*Environment
		for _, e := range c.Environments {
			if match(e) {
				found = append(found, e)
			}
		}
		if len(found) == 1 {
			return found[0], nil
		}
		if len(found) > 1 {
			names := make([]string, len(found))
			for i, e := range found {
				names[i] = e.Path
			}
			return nil, errorf("%q is ambiguous; use one of: %s", ident, strings.Join(names, ", "))
		}
	}
	return nil, errorf("unknown environment %q; try 'vuldeploy list -s %s'", ident, ident)
}

// ResolveMany resolves identifiers, expanding comma lists and ID ranges
// ("1-3,7"). Order is kept, duplicates dropped, and IDs in a range that no
// longer exist are skipped.
func (c *Catalog) ResolveMany(idents []string) ([]*Environment, error) {
	var out []*Environment
	seen := map[*Environment]bool{}
	add := func(e *Environment) {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	for _, ident := range idents {
		for _, part := range strings.Split(ident, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if m := idRange.FindStringSubmatch(part); m != nil {
				lo, err1 := strconv.Atoi(m[1])
				hi, err2 := strconv.Atoi(m[2])
				if err1 != nil || err2 != nil {
					return nil, errorf("invalid ID range %q: the numbers are too large", part)
				}
				if lo > hi {
					return nil, errorf("invalid ID range %q: start is after end", part)
				}
				// No ID is above maxID, so the loop is bounded by the catalog
				// size, not by what the request asks for.
				n := 0
				for i := lo; i <= min(hi, c.maxID); i++ {
					if e := c.byID[i]; e != nil {
						add(e)
						n++
					}
				}
				if n == 0 {
					return nil, errorf("no environments with IDs %s", part)
				}
				continue
			}
			e, err := c.Resolve(part)
			if err != nil {
				return nil, err
			}
			add(e)
		}
	}
	if len(out) == 0 {
		return nil, errorf("no environments given")
	}
	return out, nil
}
