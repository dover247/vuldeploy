package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/dover247/vuldeploy/internal/docker"
	"github.com/dover247/vuldeploy/internal/vulhub"
)

// ensureVulhub clones vulhub_repo into vulhub_dir when that is missing or
// empty, so a fresh install works without a manual 'vuldeploy update'.
func (a *app) ensureVulhub(ctx context.Context) error {
	dir := a.s.VulhubDir
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return nil
	}
	a.info("no Vulhub checkout in %s: cloning %s (this takes a minute)", dir, a.s.VulhubRepo)
	if err := vulhub.Clone(ctx, a.s.VulhubRepo, dir); err != nil {
		return err
	}
	if cat, err := a.catalog(); err == nil {
		a.info("%d environments available", len(cat.Environments))
	}
	return nil
}

type mount struct{ Source, Destination string }

// checkMounts warns when vuldeploy runs in a container whose Vulhub
// checkout is not mounted at the same path as on the host. Labs are
// started by the host's Docker daemon, which resolves their bind mounts
// on the host, so the two paths must match.
func (a *app) checkMounts(ctx context.Context) {
	if _, err := os.Stat("/.dockerenv"); err != nil {
		return
	}
	self, err := os.Hostname()
	if err != nil {
		return
	}
	out, err := docker.Run(ctx, nil, "inspect", "--format", "{{json .Mounts}}", self)
	if err != nil {
		return // a custom hostname: nothing to check against
	}
	var mounts []mount
	if json.Unmarshal([]byte(out), &mounts) != nil {
		return
	}
	dir := filepath.Clean(a.s.VulhubDir)
	var best *mount
	for i, m := range mounts {
		d := filepath.Clean(m.Destination)
		if (dir == d || strings.HasPrefix(dir, d+"/")) && (best == nil || len(d) > len(best.Destination)) {
			best = &mounts[i]
		}
	}
	switch {
	case best == nil:
		warn("%s is not a bind mount from the host: labs that mount files from Vulhub will fail. "+
			"Mount it at the same path, e.g. -v %s:%s", dir, dir, dir)
	case filepath.Clean(best.Source) != filepath.Clean(best.Destination):
		warn("%s is mounted from %s on the host: labs that mount files from Vulhub will fail. "+
			"Mount it at the same path on both sides, e.g. -v %s:%s", best.Destination, best.Source, best.Source, best.Source)
	}
}
