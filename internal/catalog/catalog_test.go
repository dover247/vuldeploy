package catalog

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dover247/vuldeploy/internal/testutil"
)

func load(t *testing.T, root, idFile string) *Catalog {
	t.Helper()
	c, err := Load(root, idFile)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func ids(envs []*Environment) []int {
	out := []int{}
	for _, e := range envs {
		out = append(out, e.ID)
	}
	return out
}

func TestIDsFollowRegistryOrder(t *testing.T) {
	root := testutil.Vulhub(t, testutil.Registry)
	idFile := filepath.Join(t.TempDir(), "state", "ids.json")
	c := load(t, root, idFile)
	if got := ids(c.Environments); !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Fatalf("ids = %v", got)
	}
	if _, err := os.Stat(idFile); err != nil {
		t.Fatal("ids.json not written")
	}
}

func TestIDsStableWhenRegistryChanges(t *testing.T) {
	root := testutil.Vulhub(t, testutil.Registry)
	idFile := filepath.Join(t.TempDir(), "ids.json")
	load(t, root, idFile)
	entry := "[[environment]]\nname = \"Aaa New\"\ncve = []\napp = \"Aaa\"\npath = \"aaa/new\"\ndockerfile = {}\ntags = [\"RCE\"]\n\n"
	reg := strings.Replace(testutil.Registry, "[[environment]]", entry+"[[environment]]", 1)
	reg = strings.Split(reg, "[[environment]]\nname = \"Redis")[0]
	_ = os.WriteFile(filepath.Join(root, "environments.toml"), []byte(reg), 0o644)
	c := load(t, root, idFile)
	want := map[string]int{"gotenberg/CVE-2026-40281": 1, "docker/unauthorized-rce": 2, "aaa/new": 4}
	for p, id := range want {
		if e := c.Get(p); e == nil || e.ID != id {
			t.Errorf("%s: got %+v, want ID %d", p, e, id)
		}
	}
}

func TestCorruptIDFile(t *testing.T) {
	root := testutil.Vulhub(t, testutil.Registry)
	idFile := filepath.Join(t.TempDir(), "ids.json")
	_ = os.WriteFile(idFile, []byte("not json"), 0o600)
	_, err := Load(root, idFile)
	var ce *Error
	if !errors.As(err, &ce) || !strings.Contains(err.Error(), "delete it to rebuild") {
		t.Fatalf("err = %v", err)
	}
}

func TestMissingRegistry(t *testing.T) {
	if _, err := Load(t.TempDir(), ""); err == nil {
		t.Fatal("want an error")
	}
}

func TestResolve(t *testing.T) {
	c := load(t, testutil.Vulhub(t, testutil.Registry), filepath.Join(t.TempDir(), "ids.json"))
	for ident, app := range map[string]string{
		"1": "Gotenberg", "#3": "Redis", "gotenberg/CVE-2026-40281": "Gotenberg",
		"CVE-2026-40281": "Gotenberg", "cve-2026-40281": "Gotenberg",
		"gotenberg-cve-2026-40281": "Gotenberg",
	} {
		e, err := c.Resolve(ident)
		if err != nil || e.App != app {
			t.Errorf("Resolve(%q) = %v, %v; want %s", ident, e, err, app)
		}
	}
	for ident, msg := range map[string]string{"99": "no environment with ID", "unauthorized-rce": "ambiguous", "nope": "unknown"} {
		if _, err := c.Resolve(ident); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("Resolve(%q) error = %v; want %q", ident, err, msg)
		}
	}
}

func TestResolveMany(t *testing.T) {
	c := load(t, testutil.Vulhub(t, testutil.Registry), filepath.Join(t.TempDir(), "ids.json"))
	cases := []struct {
		in   []string
		want []int
	}{
		{[]string{"1-3"}, []int{1, 2, 3}},
		{[]string{"2,3"}, []int{2, 3}},
		{[]string{"3", "1"}, []int{3, 1}},
		{[]string{"3,3", "3"}, []int{3}},
		{[]string{"#1-#2"}, []int{1, 2}},
		{[]string{"2-2,gotenberg/CVE-2026-40281"}, []int{2, 1}},
		{[]string{"1-99"}, []int{1, 2, 3}},
		{[]string{"2-9223372036854775807"}, []int{2, 3}}, // math.MaxInt64: must not loop forever
		{[]string{"CVE-2026-40281"}, []int{1}},
	}
	for _, tc := range cases {
		got, err := c.ResolveMany(tc.in)
		if err != nil || !reflect.DeepEqual(ids(got), tc.want) {
			t.Errorf("ResolveMany(%v) = %v, %v; want %v", tc.in, ids(got), err, tc.want)
		}
	}
	for in, msg := range map[string]string{"3-1": "start is after end", "50-60": "no environments with IDs",
		",": "no environments given", "1,nope": "unknown environment",
		"1-99999999999999999999": "too large", "99999999999999999999-1": "too large",
		"9223372036854775806-9223372036854775807": "no environments with IDs"} {
		if _, err := c.ResolveMany([]string{in}); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("ResolveMany(%q) error = %v; want %q", in, err, msg)
		}
	}
}

func TestFilterAndTags(t *testing.T) {
	c := load(t, testutil.Vulhub(t, testutil.Registry), "")
	if got := ids(c.Filter("database", "", "")); !reflect.DeepEqual(got, []int{3}) {
		t.Errorf("tag filter = %v", got)
	}
	if got := ids(c.Filter("", "dock", "")); !reflect.DeepEqual(got, []int{2}) {
		t.Errorf("app filter = %v", got)
	}
	if got := ids(c.Filter("", "", "40281")); !reflect.DeepEqual(got, []int{1}) {
		t.Errorf("text filter = %v", got)
	}
	counts, order := c.Tags()
	if counts["RCE"] != 3 || order[0] != "RCE" {
		t.Errorf("tags = %v %v", counts, order)
	}
}

func TestAssignIDsNeverReuses(t *testing.T) {
	got := AssignIDs([]string{"a", "b"}, map[string]int{"x": 5})
	if !reflect.DeepEqual(got, map[string]int{"x": 5, "a": 6, "b": 7}) {
		t.Fatalf("got %v", got)
	}
}

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{"next.js/CVE-2025-29927": "next-js-cve-2025-29927", "Tomcat/tomcat8": "tomcat-tomcat8"} {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}
