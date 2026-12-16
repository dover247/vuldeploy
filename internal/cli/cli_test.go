package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/spf13/cobra"
)

func TestRangeFile(t *testing.T) {
	dir := t.TempDir()
	write := func(text string) string {
		p := filepath.Join(dir, "r.toml")
		_ = os.WriteFile(p, []byte(text), 0o600)
		return p
	}
	spec, err := loadRangeFile(write("[range]\nmemory = \"2g\"\nenvironments = [\"a\", \"b\", \"a\", 87]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(spec.Environments, []string{"a", "b", "87"}) || spec.Memory != "2g" || spec.Egress != nil {
		t.Fatalf("spec = %+v", spec)
	}
	for _, bad := range []string{"x = 1", "[range]\nenvironments = 'a'", "[range]\nmemory = 'lots'",
		"[range]\negress = 'yes'", "[range]\nunknown = 1", "[[["} {
		if _, err := loadRangeFile(write(bad)); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
	if _, err := loadRangeFile(filepath.Join(dir, "missing.toml")); err == nil {
		t.Error("missing file: want an error")
	}
}

func TestEveryCommandDocumented(t *testing.T) {
	root := (&app{}).rootCommand()
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			if sub.Short == "" {
				t.Errorf("%s has no description", sub.CommandPath())
			}
			if c == root && sub.GroupID == "" && sub.Name() != "help" && sub.Name() != "completion" {
				t.Errorf("%s is in no help group", sub.Name())
			}
			walk(sub)
		}
	}
	walk(root)
}

func TestExitStatuses(t *testing.T) {
	t.Setenv("VULDEPLOY_STATE_DIR", t.TempDir())
	t.Setenv("VULDEPLOY_VULHUB_DIR", t.TempDir())
	t.Setenv("VULDEPLOY_CONFIG", filepath.Join(t.TempDir(), "none.toml"))
	devnull, _ := os.Open(os.DevNull)
	stderr := os.Stderr
	os.Stderr = devnull
	defer func() { os.Stderr = stderr }()
	cases := map[int][]string{
		ExitUsage: {"nosuchcommand"},
		ExitError: {"list"}, // no environments.toml
	}
	cases[ExitUsage+0] = []string{"up"}
	for want, args := range cases {
		if got := Main(args); got != want {
			t.Errorf("%v: exit %d, want %d", args, got, want)
		}
	}
	if got := Main([]string{"-q", "-v", "config"}); got != ExitUsage {
		t.Errorf("-q -v: exit %d", got)
	}
}

func TestHealthURL(t *testing.T) {
	for listen, want := range map[string]string{
		"0.0.0.0:5600": "http://127.0.0.1:5600/healthz", ":8080": "http://127.0.0.1:8080/healthz",
		"10.0.0.5:9000": "http://10.0.0.5:9000/healthz", "[::]:5600": "http://[::1]:5600/healthz",
		"localhost:1": "http://localhost:1/healthz",
	} {
		if got, err := healthURL(listen); err != nil || got != want {
			t.Errorf("healthURL(%q) = %q, %v; want %q", listen, got, err, want)
		}
	}
	if _, err := healthURL("5600"); err == nil {
		t.Error("an address without a port was accepted")
	}
}
