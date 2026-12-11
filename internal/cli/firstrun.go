package cli

import (
	"context"
	"encoding/json"
	"fmt"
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

// checkMounts warns when the Vulhub checkout is mounted at another path
// than on the host.
func (a *app) checkMounts(ctx context.Context) {
	if msg := a.mountProblem(ctx); msg != "" {
		warn("%s", msg)
	}
}

// mountProblem explains why labs cannot use the Vulhub checkout, or is "".
// Labs are started by the host's Docker daemon, which resolves their bind
// mounts on the host, so in a container the checkout must be mounted at
// the same path inside and outside.
func (a *app) mountProblem(ctx context.Context) string {
	self := docker.Self()
	if self == "" {
		return ""
	}
	out, err := docker.Run(ctx, nil, "inspect", "--format", "{{json .Mounts}}", self)
	if err != nil {
		return "" // a custom hostname: nothing to check against
	}
	var mounts []mount
	if json.Unmarshal([]byte(out), &mounts) != nil {
		return ""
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
		return fmt.Sprintf("%s is not mounted from the host, so labs that mount files from Vulhub fail. "+
			"Mount it at the same path: -v %s:%s", dir, dir, dir)
	case filepath.Clean(best.Source) != filepath.Clean(best.Destination):
		return fmt.Sprintf("%s is mounted from %s on the host, so labs that mount files from Vulhub fail. "+
			"Use the same path on both sides: -v %s:%s", best.Destination, best.Source, best.Source, best.Source)
	}
	return ""
}
