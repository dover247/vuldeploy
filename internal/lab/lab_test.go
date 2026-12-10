package lab

import (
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
