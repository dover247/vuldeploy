package cli

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dover247/vuldeploy/internal/config"
	"github.com/dover247/vuldeploy/internal/store"
	"github.com/dover247/vuldeploy/internal/testutil"
	"github.com/dover247/vuldeploy/internal/web"
)

// cliEnv points the command line at a fresh state directory, a fake Vulhub
// and a docker command that knows no containers; it returns the state dir.
func cliEnv(t *testing.T) string {
	t.Helper()
	state := t.TempDir()
	t.Setenv("VULDEPLOY_STATE_DIR", state)
	t.Setenv("VULDEPLOY_VULHUB_DIR", testutil.Vulhub(t, testutil.Registry))
	t.Setenv("VULDEPLOY_CONFIG", filepath.Join(t.TempDir(), "none.toml"))
	t.Setenv("USER", "op")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return state
}

// run runs the command line with stdin and returns the exit status, stdout
// and stderr.
func run(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	_ = os.WriteFile(in, []byte(stdin), 0o600)
	fin, _ := os.Open(in)
	fout, _ := os.Create(filepath.Join(dir, "out"))
	ferr, _ := os.Create(filepath.Join(dir, "err"))
	oldIn, oldOut, oldErr := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = fin, fout, ferr
	code := Main(args)
	os.Stdin, os.Stdout, os.Stderr = oldIn, oldOut, oldErr
	fin.Close()
	fout.Close()
	ferr.Close()
	out, _ := os.ReadFile(filepath.Join(dir, "out"))
	errs, _ := os.ReadFile(filepath.Join(dir, "err"))
	return code, string(out), string(errs)
}

func openDB(t *testing.T, state string) *store.Store {
	t.Helper()
	db, err := store.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// Command line account changes log the web's events, and the last admin
// is kept.
func TestCLIUserEvents(t *testing.T) {
	state := cliEnv(t)
	if code, _, errs := run(t, "admin-pass-2026x\n", "user", "add", "boss", "--admin", "--password-stdin"); code != 0 {
		t.Fatalf("add boss: %d %s", code, errs)
	}
	code, _, errs := run(t, "user-pass-2026x\n", "user", "add", "amy", "--password-stdin")
	if code != 0 || !strings.Contains(errs, `"event":"user.create"`) || !strings.Contains(errs, `"actor":"cli:op"`) {
		t.Fatalf("add amy: %d %s", code, errs)
	}
	if code, _, _ := run(t, "", "user", "set", "boss", "--role", "user"); code != ExitError {
		t.Errorf("demoted the last admin: %d", code)
	}
	if code, _, _ := run(t, "", "user", "rm", "boss", "--yes"); code != ExitError {
		t.Errorf("deleted the last admin: %d", code)
	}
	if code, _, errs := run(t, "", "user", "set", "amy", "--disable", "--max-labs", "3"); code != 0 {
		t.Fatalf("set amy: %d %s", code, errs)
	}
	db := openDB(t, state)
	count := func(action, result string) int {
		ev, _ := db.Audit(store.AuditQuery{Action: action, Result: result, User: "cli:op"})
		return len(ev)
	}
	for _, c := range []struct {
		action, result string
		want           int
	}{
		{"user.create", web.Success, 2}, {"user.role_change", web.Denied, 1}, {"user.delete", web.Denied, 1},
		{"user.disable", web.Success, 1}, {"user.quota_change", web.Success, 1},
		{"user-update", "", 0}, {"user-add", "", 0},
	} {
		if got := count(c.action, c.result); got != c.want {
			t.Errorf("%s %s: %d events, want %d", c.action, c.result, got, c.want)
		}
	}
	if u, _ := db.UserByName("boss"); !u.IsAdmin() || u.Disabled {
		t.Errorf("boss changed: %+v", u)
	}
	// An invalid update changes nothing.
	if code, _, _ := run(t, "", "user", "set", "amy", "--enable", "--role", "root"); code == 0 {
		t.Error("invalid role accepted")
	}
	if u, _ := db.UserByName("amy"); !u.Disabled || u.Role != store.RoleUser {
		t.Errorf("a refused update changed amy: %+v", u)
	}
}

func TestCLIAuditFilters(t *testing.T) {
	state := cliEnv(t)
	db := openDB(t, state)
	old := time.Now().Add(-48 * time.Hour).Unix()
	_ = db.Record(store.Event{Time: old, User: "amy", IP: "10.0.0.1", Action: "auth.login", Result: "failure"})
	_ = db.Record(store.Event{User: "amy", IP: "10.0.0.2", Action: "auth.login", Result: "success"})
	_ = db.Record(store.Event{User: "boss", IP: "10.0.0.2", Action: "lab.deploy", Target: "[1] gotenberg/x"})
	events := func(args ...string) []store.Event {
		t.Helper()
		code, out, errs := run(t, "", append([]string{"audit", "--json"}, args...)...)
		if code != 0 {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
		var ev []store.Event
		if err := json.Unmarshal([]byte(out), &ev); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return ev
	}
	for _, c := range []struct {
		args []string
		want int
	}{
		{nil, 3}, {[]string{"--ip", "10.0.0.2"}, 2}, {[]string{"--result", "failure"}, 1},
		{[]string{"--since", "24h"}, 2}, {[]string{"--until", "1d"}, 1}, {[]string{"--target", "gotenberg"}, 1},
		{[]string{"--since", "0", "--for", "amy", "--action", "auth.login"}, 2},
	} {
		if got := len(events(c.args...)); got != c.want {
			t.Errorf("%v: %d events, want %d", c.args, got, c.want)
		}
	}
	code, out, _ := run(t, "", "audit", "--jsonl", "--for", "amy")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 2 || !strings.Contains(lines[0], "10.0.0.1") {
		t.Errorf("jsonl: %d %q", code, out)
	}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		if !json.Valid(sc.Bytes()) {
			t.Errorf("not JSON: %s", sc.Text())
		}
	}
	for _, bad := range [][]string{{"--result", "ok"}, {"--since", "yesterday"}, {"--json", "--jsonl"}} {
		if code, _, _ := run(t, "", append([]string{"audit"}, bad...)...); code != ExitUsage {
			t.Errorf("%v: exit %d", bad, code)
		}
	}
}

// --user deploys are held to the user's limits, as on the web.
func TestCLIUserDeployOptions(t *testing.T) {
	state := cliEnv(t)
	db := openDB(t, state)
	_, _ = db.CreateUser("amy", "user-pass-2026x", store.RoleUser, false)
	_, _ = db.CreateUser("boss", "admin-pass-2026x", store.RoleAdmin, false)
	for _, c := range []struct{ user, want string }{{"boss", "is an admin"}, {"nobody", `no user "nobody"`}} {
		code, _, errs := run(t, "", "--user", c.user, "up", "1")
		if code != ExitError || !strings.Contains(errs, c.want) {
			t.Errorf("--user %s: %d %s", c.user, code, errs)
		}
	}
	s, err := config.Load(config.Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := &app{s: s, user: "amy"}
	u, err := a.targetUser()
	if err != nil || u.Username != "amy" {
		t.Fatalf("targetUser: %v %v", u, err)
	}
	o, err := a.deployOptions(web.DeployRequest{}, u, true)
	if err != nil || o.Egress || !o.ForceMemory || o.Memory != s.UserMemory || o.PidsLimit != s.UserPids || o.CPUs != s.UserCPUs || !o.Wait {
		t.Errorf("user options: %+v %v", o, err)
	}
	yes := true
	if _, err := a.deployOptions(web.DeployRequest{Egress: &yes}, u, false); err == nil {
		t.Error("--egress allowed on a user's range")
	}
	o, err = a.deployOptions(web.DeployRequest{Egress: &yes}, nil, false)
	if err != nil || !o.Egress || o.ForceMemory || o.PidsLimit != 0 {
		t.Errorf("admin range options: %+v %v", o, err)
	}
	a.db.Close()
}
