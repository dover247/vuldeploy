package lab

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dover247/vuldeploy/internal/compose"
)

func TestCandidateSubnets(t *testing.T) {
	got := CandidateSubnets("", 24, []string{"10.250.0.0/20", "10.250.16.0/24"})
	if len(got) == 0 || got[0] != "10.250.17.0/24" {
		t.Fatalf("first free /24 = %v", got[:min(3, len(got))])
	}
	if got := CandidateSubnets("10.250.0.0/20", 20, nil); got[0] != "10.250.0.0/20" {
		t.Fatalf("preferred first: %v", got[0])
	}
	for _, s := range CandidateSubnets("", 24, []string{"10.250.0.0/16"}) {
		if strings.HasPrefix(s, "10.250.") {
			t.Fatalf("overlapping candidate %s", s)
		}
	}
}

func TestCopyEnv(t *testing.T) {
	src := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(src, "www", "sub"), 0o755))
	must(os.WriteFile(filepath.Join(src, "docker-compose.yml"), []byte("services: {}\n"), 0o644))
	must(os.WriteFile(filepath.Join(src, "www", "run.sh"), []byte("#!/bin/sh\n"), 0o755))
	must(os.Chmod(filepath.Join(src, "www", "run.sh"), 0o755|os.ModeSetuid))
	must(os.Symlink("../docker-compose.yml", filepath.Join(src, "www", "link.yml")))
	dst := t.TempDir()
	must(CopyEnv(src, dst))
	if data, err := os.ReadFile(filepath.Join(dst, "www", "link.yml")); err != nil || string(data) != "services: {}\n" {
		t.Fatalf("inside link: %q %v", data, err)
	}
	if to, _ := os.Readlink(filepath.Join(dst, "www", "link.yml")); filepath.IsAbs(to) {
		t.Errorf("links must be relative: %s", to)
	}
	info, err := os.Stat(filepath.Join(dst, "www", "run.sh"))
	if err != nil || info.Mode()&os.ModeSetuid != 0 || info.Mode().Perm() != 0o755 {
		t.Errorf("run.sh mode = %v, %v", info.Mode(), err)
	}
	if _, err := os.Stat(filepath.Join(dst, "www", "sub")); err != nil {
		t.Error(err)
	}

	for _, target := range []string{t.TempDir(), "/etc/passwd", "../../outside", "missing"} {
		bad := t.TempDir()
		must(os.WriteFile(filepath.Join(bad, "docker-compose.yml"), nil, 0o644))
		must(os.Symlink(target, filepath.Join(bad, "escape")))
		err := CopyEnv(bad, t.TempDir())
		var ue *UserError
		if !errors.As(err, &ue) || !strings.Contains(err.Error(), "escape links outside") {
			t.Errorf("link to %s: err = %v", target, err)
		}
	}
}

func TestCopySourceIsFreshEachTime(t *testing.T) {
	env := t.TempDir()
	if err := os.WriteFile(filepath.Join(env, "a"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := &Engine{}
	project := filepath.Join(t.TempDir(), "vdu-x-y")
	first, err := e.copySource(env, project)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(first, "a"), []byte("tampered"), 0o644)
	second, err := e.copySource(env, project)
	if err != nil || second == first {
		t.Fatalf("second copy %s, %v", second, err)
	}
	if data, _ := os.ReadFile(filepath.Join(second, "a")); string(data) != "1" {
		t.Errorf("copy = %q", data)
	}
	removeOldSources(project, second)
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Error("old copy kept")
	}
}

func TestRanges(t *testing.T) {
	u := UserRange("alice")
	if u.Network != "vdu-alice" || u.Project("tomcat") != "vdu-alice-tomcat" || u.Owner != "alice" {
		t.Fatalf("user range = %+v", u)
	}
	a := AdminRange("vuldeploy", "")
	if a.Project("tomcat") != "vd-tomcat" {
		t.Fatalf("admin project = %s", a.Project("tomcat"))
	}
}

func TestRewriteAddressesPrefersIPs(t *testing.T) {
	pub := map[string]compose.Published{"8080": {Service: "web", Target: "8080"}, "3307": {Service: "db", Target: "3306"}}
	text := "open http://your-ip:8080 and your-ip:3307, then your-ip"
	got := RewriteAddresses(text, "app", pub, "web", nil)
	if got != "open http://app:8080 and db.app:3306, then app" {
		t.Fatalf("names: %q", got)
	}
	got = RewriteAddresses(text, "app", pub, "web", map[string]string{"web": "10.250.3.2", "db": "10.250.3.3"})
	if got != "open http://10.250.3.2:8080 and 10.250.3.3:3306, then 10.250.3.2" {
		t.Fatalf("ips: %q", got)
	}
}
