package cli

import (
	"context"
	"fmt"
	"os"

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
	return vulhub.Clone(ctx, a.s.VulhubRepo, dir)
}

// checkMounts warns when labs could not use the Vulhub checkout.
func (a *app) checkMounts(ctx context.Context) {
	if msg := a.mountProblem(ctx); msg != "" {
		warn("%s", msg)
	}
}

// mountProblem explains why labs cannot use the Vulhub checkout, or is "".
// Labs are started by the host's Docker daemon, so in a container the
// checkout must be on a volume or bind mount the host can see.
func (a *app) mountProblem(ctx context.Context) string {
	if _, ok := docker.HostPath(docker.SelfMounts(ctx), a.s.VulhubDir); !ok {
		return fmt.Sprintf("%s is not on a volume, so labs that mount files from Vulhub fail. "+
			"Run the container with a volume on /data: -v vuldeploy:/data", a.s.VulhubDir)
	}
	return ""
}
