package cli

import (
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dover247/vuldeploy/internal/docker"
	"github.com/dover247/vuldeploy/internal/lab"
	"github.com/dover247/vuldeploy/internal/vulhub"
	"github.com/dover247/vuldeploy/internal/web"
)

func (a *app) cmdDoctor() *cobra.Command {
	return &cobra.Command{
		Use: "doctor", Short: "Check that everything vuldeploy needs is in place", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			failed := false
			report := func(level, what, fix string) {
				fmt.Printf("%-5s %s\n", level, what)
				if fix != "" {
					fmt.Printf("      → %s\n", fix)
				}
				failed = failed || level == "FAIL"
			}

			if v, err := docker.Run(ctx, nil, "version", "--format", "{{.Server.Version}}"); err != nil {
				report("FAIL", "Docker: cannot reach the daemon", "run the container with -v /var/run/docker.sock:/var/run/docker.sock")
			} else {
				report("ok", "Docker "+strings.TrimSpace(v), "")
			}
			if v, err := docker.Run(ctx, nil, "compose", "version", "--short"); err != nil {
				report("FAIL", "Docker Compose plugin not found", "install docker-compose-plugin")
			} else {
				report("ok", "Docker Compose "+strings.TrimSpace(v), "")
			}

			if cat, err := a.catalog(); err != nil {
				report("FAIL", "Vulhub: "+err.Error(), "on a first start, wait a minute for the download; else run 'vuldeploy update' to clone it into "+a.s.VulhubDir)
			} else {
				report("ok", fmt.Sprintf("Vulhub: %d environments in %s", len(cat.Environments), a.s.VulhubDir), "")
				if !vulhub.IsCheckout(ctx, a.s.VulhubDir) {
					report("warn", "Vulhub is not a git checkout, so it cannot be updated", "move it away and run 'vuldeploy update' to clone it")
				}
			}
			if msg := a.mountProblem(ctx); msg != "" {
				report("FAIL", "Vulhub mount", msg)
			}

			if f, err := os.CreateTemp(a.s.StateDir, ".doctor-*"); err != nil {
				report("FAIL", "State directory "+a.s.StateDir+" is not writable", "make it owned by the user vuldeploy runs as")
			} else {
				f.Close()
				os.Remove(f.Name())
				report("ok", "State directory "+a.s.StateDir, "")
			}

			if total, avail := web.HostMemory(); total > 0 {
				msg := fmt.Sprintf("Memory: %d MB free of %d MB", avail>>20, total>>20)
				if avail>>20 < int64(a.s.MinFreeMemoryMB) {
					report("warn", msg, fmt.Sprintf("users cannot deploy below %d MB free (min_free_memory_mb)", a.s.MinFreeMemoryMB))
				} else {
					report("ok", msg, "")
				}
			}

			if db, err := a.store(); err != nil {
				report("FAIL", "Database: "+err.Error(), "")
			} else if n, err := db.CountUsers(); err == nil && n == 0 {
				report("warn", "No accounts yet", "open the web page to create the admin (restart vuldeploy if setup has closed)")
			} else if err == nil {
				report("ok", fmt.Sprintf("Accounts: %d", n), "")
			}

			switch {
			case a.s.LabListen == "":
				report("warn", "Opening labs in the browser is off (lab_listen is empty)", "")
			case docker.Self() == "":
				report("warn", "Opening labs in the browser needs vuldeploy to run in its container", "")
			default:
				_, port, _ := net.SplitHostPort(a.s.LabListen)
				report("ok", "Labs open in the browser on port "+port, "")
			}

			if failed {
				return lab.Errorf("some checks failed")
			}
			return nil
		},
	}
}
