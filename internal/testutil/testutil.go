// Package testutil holds fixtures shared by tests.
package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

// Registry is a small environments.toml.
const Registry = `tags = ["RCE", "SSRF"]

[[environment]]
name = "Gotenberg Argument Injection"
cve = ["CVE-2026-40281"]
app = "Gotenberg"
path = "gotenberg/CVE-2026-40281"
dockerfile = {}
tags = ["RCE"]

[[environment]]
name = "Docker Unauthorized RCE"
cve = []
app = "Docker"
path = "docker/unauthorized-rce"
dockerfile = {}
tags = ["RCE"]

[[environment]]
name = "Redis Unauthorized RCE"
cve = []
app = "Redis"
path = "redis/unauthorized-rce"
dockerfile = {}
tags = ["RCE", "Database"]
`

// Vulhub writes a fake Vulhub checkout and returns its directory.
func Vulhub(t *testing.T, registry string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "environments.toml"), []byte(registry), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"gotenberg/CVE-2026-40281", "docker/unauthorized-rce", "redis/unauthorized-rce"} {
		_ = os.MkdirAll(filepath.Join(dir, p), 0o755)
		_ = os.WriteFile(filepath.Join(dir, p, "README.md"), []byte("# Example\n\nVisit http://your-ip:8080\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, p, "docker-compose.yml"),
			[]byte("services:\n  web:\n    image: example/web:1\n    ports:\n      - \"8080:8080\"\n"), 0o644)
	}
	return dir
}
