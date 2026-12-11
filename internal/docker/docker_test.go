package docker

import "testing"

func TestHostPath(t *testing.T) {
	mounts := []Mount{
		{Source: "/var/lib/docker/volumes/vuldeploy/_data", Destination: "/data"},
		{Source: "/srv/vulhub", Destination: "/data/vulhub"},
		{Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"},
	}
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"/data/config.toml", "/var/lib/docker/volumes/vuldeploy/_data/config.toml", true},
		{"/data/vulhub/php/x/www", "/srv/vulhub/php/x/www", true},
		{"/data", "/var/lib/docker/volumes/vuldeploy/_data", true},
		{"/database/x", "/database/x", false},
		{"/opt/x", "/opt/x", false},
	} {
		if got, ok := HostPath(mounts, c.in); got != c.want || ok != c.ok {
			t.Errorf("HostPath(%s) = %s, %v; want %s, %v", c.in, got, ok, c.want, c.ok)
		}
	}
	if got, ok := HostPath(nil, "/opt/x"); got != "/opt/x" || !ok {
		t.Errorf("outside a container: %s %v", got, ok)
	}
}
