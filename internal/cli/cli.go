// Package cli is the vuldeploy command line.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/dover247/vuldeploy/internal/catalog"
	"github.com/dover247/vuldeploy/internal/compose"
	"github.com/dover247/vuldeploy/internal/config"
	"github.com/dover247/vuldeploy/internal/docker"
	"github.com/dover247/vuldeploy/internal/lab"
	"github.com/dover247/vuldeploy/internal/store"
	"github.com/dover247/vuldeploy/internal/vulhub"
	"github.com/dover247/vuldeploy/internal/web"
)

// Exit statuses.
const (
	ExitOK          = 0
	ExitError       = 1
	ExitUsage       = 2
	ExitInterrupted = 130
	confirmAbove    = 10
)

// Version is set at build time.
var Version = "dev"

type app struct {
	opts    config.Options
	user    string // act on this web user's range
	quiet   bool
	verbose bool

	s  *config.Settings
	e  *lab.Engine
	db *store.Store
}

func (a *app) setup() error {
	docker.Verbose = a.verbose
	s, err := config.Load(a.opts, nil)
	if err != nil {
		return err
	}
	a.s, a.e = s, lab.New(s)
	return nil
}

func (a *app) store() (*store.Store, error) {
	if a.db == nil {
		db, err := store.Open(a.s.StateDir)
		if err != nil {
			return nil, err
		}
		a.db = db
	}
	return a.db, nil
}

// rng is the range commands act on: --user's, else the admin range.
func (a *app) rng() lab.Range {
	if a.user != "" {
		return lab.UserRange(a.user)
	}
	return lab.AdminRange(a.s.Network, "")
}

func (a *app) info(format string, args ...any) {
	if !a.quiet {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}
}

func warn(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "vuldeploy: warning: "+format+"\n", args...)
}

func errorf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "vuldeploy: error: "+format+"\n", args...)
}

// progress is where docker output goes: stderr unless quiet.
func (a *app) progress() io.Writer {
	if a.quiet {
		return nil
	}
	return os.Stderr
}

func (a *app) catalog() (*catalog.Catalog, error) { return a.e.Catalog() }

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func table(headers []string, rows [][]string) {
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(headers, "\t"))
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	tw.Flush()
}

func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

func confirm(prompt string, yes bool) error {
	if yes {
		return nil
	}
	if !isTerminal(os.Stdin) {
		return lab.Errorf("refusing to continue without --yes (standard input is not a terminal)")
	}
	fmt.Fprintf(os.Stderr, "%s [y/N] ", prompt)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	return lab.Errorf("aborted")
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

const envHelp = `ENV is an ID from 'vuldeploy list' (106), a path (gotenberg/CVE-2026-40281),
a CVE ID, an alias (gotenberg-cve-2026-40281) or a unique directory name.
Give several separated by spaces or commas, or ID ranges: 1-10  11,12  1-3,7`

// Main runs the command line and returns the exit status.
func Main(args []string) int {
	a := &app{}
	root := a.rootCommand()
	root.SetArgs(args)
	ctx, stop := signalContext()
	defer stop()
	err := root.ExecuteContext(ctx)
	if a.db != nil {
		a.db.Close()
	}
	if err == nil {
		return ExitOK
	}
	var exit exitError
	switch {
	case errors.As(err, &exit):
		return int(exit)
	case errors.Is(err, context.Canceled):
		return ExitInterrupted
	case isUsage(err):
		errorf("%v", err)
		fmt.Fprintln(os.Stderr, "Run 'vuldeploy --help' for usage.")
		return ExitUsage
	}
	errorf("%v", err)
	return ExitError
}

type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func isUsage(err error) bool {
	msg := err.Error()
	for _, p := range []string{"unknown command", "unknown flag", "unknown shorthand", "accepts ", "requires at least",
		"invalid argument", "flag needs an argument", "required flag"} {
		if strings.Contains(msg, p) {
			return true
		}
	}
	return false
}

func (a *app) rootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "vuldeploy",
		Short: "Deploy Vulhub environments into isolated Docker ranges",
		Long: `Deploy Vulhub environments into isolated Docker range networks.
No ports are published on the host; labs are reached from the range.
'vuldeploy serve' runs the web platform, where every user has a range.`,
		Version:           Version,
		SilenceUsage:      true,
		SilenceErrors:     true,
		CompletionOptions: cobra.CompletionOptions{HiddenDefaultCmd: false},
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Name() == "completion" || (cmd.Parent() != nil && cmd.Parent().Name() == "completion") ||
				cmd.Name() == cobra.ShellCompRequestCmd {
				return a.setup() // completion still wants the catalog
			}
			if a.quiet && a.verbose {
				return fmt.Errorf("invalid argument: -q and -v cannot be combined")
			}
			if a.user != "" {
				if err := store.ValidUsername(a.user); err != nil {
					return err
				}
			}
			return a.setup()
		},
	}
	f := root.PersistentFlags()
	f.StringVar(&a.opts.Config, "config", "", "config file (env: VULDEPLOY_CONFIG)")
	f.StringVar(&a.opts.VulhubDir, "vulhub-dir", "", "Vulhub checkout (env: VULDEPLOY_VULHUB_DIR, default: ~/.local/share/vuldeploy/vulhub)")
	f.StringVar(&a.opts.Network, "network", "", "admin range network (env: VULDEPLOY_NETWORK, default: "+config.DefaultNetwork+")")
	f.StringVar(&a.opts.StateDir, "state-dir", "", "state directory (env: VULDEPLOY_STATE_DIR, default: ~/.local/state/vuldeploy)")
	f.StringVar(&a.user, "user", "", "act on this web user's range instead of the admin range")
	f.BoolVarP(&a.quiet, "quiet", "q", false, "only print results, errors and warnings")
	f.BoolVarP(&a.verbose, "verbose", "v", false, "print the docker commands being run")
	_ = root.RegisterFlagCompletionFunc("user", a.completeUsers)

	groups := []*cobra.Group{
		{ID: "catalog", Title: "Catalog:"}, {ID: "range", Title: "Range:"},
		{ID: "practice", Title: "Practice:"}, {ID: "access", Title: "Access:"},
		{ID: "platform", Title: "Web platform:"}, {ID: "maint", Title: "Maintenance:"},
	}
	root.AddGroup(groups...)
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			root.AddCommand(c)
		}
	}
	add("catalog", a.cmdList(), a.cmdTags(), a.cmdInfo(), a.cmdReadme(), a.cmdUpdate())
	add("range", a.cmdInit(), a.cmdUp(), a.cmdDown(), a.cmdLifecycle("stop"), a.cmdLifecycle("start"),
		a.cmdReset(), a.cmdStatus(), a.cmdHosts(), a.cmdApply(), a.cmdDestroy())
	add("practice", a.cmdRandom(), a.cmdReveal())
	add("access", a.cmdExec(), a.cmdLogs())
	add("platform", a.cmdServe(), a.cmdUser(), a.cmdAudit())
	add("maint", a.cmdDoctor(), a.cmdPull(), a.cmdPrune(), a.cmdConfig())
	root.SetHelpCommandGroupID("maint")
	root.SetCompletionCommandGroupID("maint")
	return root
}

// Completion ------------------------------------------------------------------

func (a *app) completeEnvs(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	cat, err := a.catalog()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []string
	for _, e := range cat.Environments {
		out = append(out, fmt.Sprintf("%d\t%s", e.ID, e.Path), e.Path+"\t"+e.Name)
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completeLabs(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	labs, err := a.e.Labs(cmd.Context(), a.rng().Network)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []string
	for _, l := range labs {
		if l.Hidden {
			out = append(out, l.Alias+"\thidden lab")
			continue
		}
		if l.Env != nil {
			out = append(out, fmt.Sprintf("%d\t%s", l.Env.ID, l.Path))
		}
		out = append(out, l.Alias)
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completeTags(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	cat, err := a.catalog()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	_, order := cat.Tags()
	out := make([]string, len(order))
	for i, t := range order {
		out[i] = strings.ReplaceAll(strings.ToLower(t), " ", "-")
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completeUsers(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	if a.s == nil {
		if err := a.setup(); err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
	}
	db, err := a.store()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	users, _ := db.Users()
	var out []string
	for _, u := range users {
		out = append(out, u.Username+"\t"+u.Role)
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completeContainers(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	out, err := docker.Run(cmd.Context(), nil, "ps", "--format", "{{.Names}}")
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return strings.Fields(out), cobra.ShellCompDirectiveNoFileComp
}

// Catalog commands ------------------------------------------------------------

type filters struct{ tag, app, search string }

func (a *app) addFilters(c *cobra.Command, f *filters) {
	c.Flags().StringVarP(&f.tag, "tag", "t", "", "only environments with this tag (e.g. rce, auth-bypass)")
	c.Flags().StringVarP(&f.app, "app", "a", "", "only environments whose app name contains APP")
	c.Flags().StringVarP(&f.search, "search", "s", "", "match TEXT in name, path, app or CVE ID")
	_ = c.RegisterFlagCompletionFunc("tag", a.completeTags)
}

func readLastUpdate(stateDir string) map[string]any {
	out := map[string]any{}
	if data, err := os.ReadFile(filepath.Join(stateDir, lab.LastUpdateFile)); err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

func (a *app) cmdList() *cobra.Command {
	var f filters
	var deployed, onlyNew, asJSON bool
	c := &cobra.Command{
		Use: "list", Short: "List available environments", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cat, err := a.catalog()
			if err != nil {
				return err
			}
			envs := cat.Filter(f.tag, f.app, f.search)
			if deployed {
				labs, err := a.e.Labs(cmd.Context(), a.rng().Network)
				if err != nil {
					return err
				}
				live := map[string]bool{}
				for _, l := range labs {
					if !l.Hidden {
						live[l.Path] = true
					}
				}
				envs = filterEnvs(envs, func(e *catalog.Environment) bool { return live[e.Path] })
			}
			if onlyNew {
				added := map[string]bool{}
				if list, ok := readLastUpdate(a.s.StateDir)["added"].([]any); ok {
					for _, p := range list {
						added[fmt.Sprint(p)] = true
					}
				}
				envs = filterEnvs(envs, func(e *catalog.Environment) bool { return added[e.Path] })
			}
			if asJSON {
				return printJSON(nonNilEnvs(envs))
			}
			var rows [][]string
			for _, e := range envs {
				cve := "-"
				if len(e.CVEs) > 0 {
					cve = e.CVEs[0]
					if len(e.CVEs) > 1 {
						cve += fmt.Sprintf(" +%d", len(e.CVEs)-1)
					}
				}
				rows = append(rows, []string{strconv.Itoa(e.ID), e.Path, cve, e.Name})
			}
			if len(rows) > 0 {
				table([]string{"ID", "PATH", "CVE", "NAME"}, rows)
			}
			a.info("%d environment(s)", len(envs))
			return nil
		},
	}
	a.addFilters(c, &f)
	c.Flags().BoolVar(&deployed, "deployed", false, "only environments deployed on the range")
	c.Flags().BoolVar(&onlyNew, "new", false, "only environments added by the last update")
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

func nonNilEnvs(e []*catalog.Environment) []*catalog.Environment {
	if e == nil {
		return []*catalog.Environment{}
	}
	return e
}

func filterEnvs(envs []*catalog.Environment, keep func(*catalog.Environment) bool) []*catalog.Environment {
	var out []*catalog.Environment
	for _, e := range envs {
		if keep(e) {
			out = append(out, e)
		}
	}
	return out
}

func (a *app) cmdTags() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use: "tags", Short: "List tags with environment counts", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cat, err := a.catalog()
			if err != nil {
				return err
			}
			counts, order := cat.Tags()
			if asJSON {
				return printJSON(counts)
			}
			rows := make([][]string, len(order))
			for i, t := range order {
				rows[i] = []string{t, strconv.Itoa(counts[t])}
			}
			table([]string{"TAG", "COUNT"}, rows)
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

func (a *app) cmdInfo() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use: "info ENV", Short: "Show details of one environment", Long: "Show details of one environment.\n\n" + envHelp,
		Args: cobra.ExactArgs(1), ValidArgsFunction: a.completeEnvs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cat, err := a.catalog()
			if err != nil {
				return err
			}
			env, err := cat.Resolve(args[0])
			if err != nil {
				return err
			}
			cfg, err := docker.ComposeConfig(cmd.Context(), cat.ComposeFile(env), "vd-"+env.Alias)
			if err != nil {
				return err
			}
			exposed := compose.PublishedPorts(cfg)
			warnings := compose.SecurityWarnings(cfg, cat.Dir(env))
			labs, err := a.e.Labs(cmd.Context(), "")
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(map[string]any{"environment": env, "directory": cat.Dir(env),
					"ports": exposed, "warnings": warnings})
			}
			fmt.Printf("id:       %d\nname:     %s\npath:     %s\napp:      %s\n", env.ID, env.Name, env.Path, env.App)
			fmt.Printf("cve:      %s\ntags:     %s\nalias:    %s\nreadme:   vuldeploy readme %d\n",
				orDash(strings.Join(env.CVEs, ", ")), strings.Join(env.Tags, ", "), env.Alias, env.ID)
			fmt.Println("services:")
			services, _ := cfg["services"].(map[string]any)
			names := make([]string, 0, len(services))
			for n := range services {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				m, _ := services[n].(map[string]any)
				image, _ := m["image"].(string)
				if image == "" {
					image = "(built locally)"
				}
				ports := strings.Join(exposed[n], ", ")
				if ports == "" {
					ports = "no ports"
				}
				fmt.Printf("  %s: %s (%s)\n", n, image, ports)
			}
			for _, w := range warnings {
				fmt.Printf("warning:  %s\n", w)
			}
			n := 0
			for _, l := range labs {
				if l.Path == env.Path {
					n++
					kind := "yes"
					if l.Hidden {
						kind = "as hidden lab " + l.Alias
					}
					fmt.Printf("deployed: %s, on range %s (%s)\n", kind, l.Network, l.State())
				}
			}
			if n == 0 {
				fmt.Println("deployed: no")
			}
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (a *app) cmdReadme() *cobra.Command {
	var raw bool
	c := &cobra.Command{
		Use: "readme ENV", Short: "Show an environment's walkthrough, with range addresses",
		Long: "Show an environment's README. Addresses such as http://your-ip:8080 are\n" +
			"rewritten to the deployed lab's IP:port, or to its name on the range when it\n" +
			"is not deployed.\n\n" + envHelp,
		Args: cobra.ExactArgs(1), ValidArgsFunction: a.completeEnvs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cat, err := a.catalog()
			if err != nil {
				return err
			}
			env, err := cat.Resolve(args[0])
			if err != nil {
				return err
			}
			var ips map[string]string
			if !raw {
				if l, err := a.e.DeployedLab(cmd.Context(), a.rng(), env); err == nil && l != nil {
					ips = l.ServiceIPs()
				}
			}
			text, err := a.e.Readme(cmd.Context(), env, raw, ips)
			if err != nil {
				return err
			}
			if !raw {
				note := "names on the range (deploy it to see IPs)"
				if len(ips) > 0 {
					note = "the deployed lab's IPs"
				}
				text = "> vuldeploy: addresses are rewritten to " + note + "; --raw shows the original.\n\n" + text
			}
			_, err = io.WriteString(os.Stdout, text)
			return err
		},
	}
	c.Flags().BoolVar(&raw, "raw", false, "do not rewrite addresses")
	return c
}

func (a *app) cmdUpdate() *cobra.Command {
	var check, asJSON bool
	var url string
	c := &cobra.Command{
		Use: "update", Short: "Pull the latest Vulhub changes and report what is new", Args: cobra.NoArgs,
		Long: `Fast-forward the Vulhub checkout to its upstream branch and report new,
changed and removed environments. New environments get the next free IDs.
Clones Vulhub first if the directory is missing. Labs keep running;
redeploy changed ones with 'vuldeploy reset'.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			repo := a.s.VulhubDir
			if entries, err := os.ReadDir(repo); err != nil || len(entries) == 0 {
				if check {
					return lab.Errorf("%s does not exist; run 'vuldeploy update' to clone Vulhub there", repo)
				}
				if url == "" {
					url = a.s.VulhubRepo
				}
				a.info("cloning %s into %s", url, repo)
				if err := vulhub.Clone(ctx, url, repo); err != nil {
					return err
				}
				cat, err := a.catalog()
				if err != nil {
					return err
				}
				a.info("%d environments available", len(cat.Environments))
				return nil
			}
			res, err := vulhub.Update(ctx, repo, check)
			if err != nil {
				return err
			}
			cat, err := a.catalog()
			if err != nil {
				return err
			}
			if res.Updated() && !check {
				record := map[string]any{"date": time.Now().UTC().Format(time.RFC3339), "old_rev": res.OldRev,
					"new_rev": res.NewRev, "commits": res.Commits, "added": res.Added,
					"removed": res.Removed, "changed": res.Changed}
				data, _ := json.MarshalIndent(record, "", "  ")
				if err := os.WriteFile(filepath.Join(a.s.StateDir, lab.LastUpdateFile), append(data, '\n'), 0o600); err != nil {
					return err
				}
				a.event(web.Event{Name: "vulhub.update", Detail: map[string]any{"old_rev": res.OldRev, "new_rev": res.NewRev,
					"commits": res.Commits, "added": len(res.Added)}})
			}
			if asJSON {
				return printJSON(map[string]any{"result": res, "check": check})
			}
			if !res.Updated() {
				fmt.Printf("Vulhub is up to date (%.8s)\n", res.OldRev)
				return nil
			}
			verb := "pulled"
			if check {
				verb = "available"
			}
			fmt.Printf("%d commit(s) %s: %.8s -> %.8s\n", res.Commits, verb, res.OldRev, res.NewRev)
			labs, _ := a.e.Labs(ctx, "")
			deployed := map[string]bool{}
			for _, l := range labs {
				deployed[l.Path] = true
			}
			if len(res.Added) > 0 {
				fmt.Printf("\nnew environments (%d):\n", len(res.Added))
				var rows [][]string
				for _, p := range res.Added {
					if e := cat.Get(p); e != nil {
						rows = append(rows, []string{strconv.Itoa(e.ID), e.Path, e.Name})
					}
				}
				table([]string{"ID", "PATH", "NAME"}, rows)
			}
			var stale []string
			if len(res.Changed) > 0 {
				fmt.Printf("\nchanged environments (%d, * = deployed):\n", len(res.Changed))
				for _, p := range res.Changed {
					mark, id := " ", "?"
					if e := cat.Get(p); e != nil {
						id = strconv.Itoa(e.ID)
						if deployed[p] {
							mark = "*"
							stale = append(stale, id)
						}
					}
					fmt.Printf(" %s [%s] %s\n", mark, id, p)
				}
			}
			if len(res.Removed) > 0 {
				fmt.Printf("\nremoved environments (%d):\n", len(res.Removed))
				for _, p := range res.Removed {
					fmt.Printf("   %s\n", p)
				}
			}
			if check {
				fmt.Println("\nrun 'vuldeploy update' to apply")
				return nil
			}
			if len(stale) > 0 {
				fmt.Printf("\nredeploy changed labs with 'vuldeploy reset %s'\n", strings.Join(stale, ","))
			}
			if len(res.Added) > 0 {
				fmt.Println("\n'vuldeploy list --new' shows the new environments again")
			}
			return nil
		},
	}
	c.Flags().BoolVar(&check, "check", false, "only show what an update would bring")
	c.Flags().StringVar(&url, "url", "", "repository to clone if the checkout is missing (default: the vulhub_repo setting)")
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

func cliUser() string {
	if u := os.Getenv("USER"); u != "" {
		return "cli:" + u
	}
	return "cli"
}

// event records a command line action as the web records its own: the same
// event names, results and audit columns. The JSON event line goes to
// standard error when that is not a terminal (a script, a log collector) or
// with -v, and never with -q.
func (a *app) event(e web.Event) {
	db, err := a.store()
	if err != nil {
		return
	}
	e.Actor = cliUser()
	var w io.Writer
	if !a.quiet && (a.verbose || !isTerminal(os.Stderr)) {
		w = os.Stderr
	}
	if err := web.EmitEvent(db, w, e); err != nil {
		warn("audit log: %v", err)
	}
}

// labEvent records an action on a lab; err nil means it worked.
func (a *app) labEvent(name string, l *lab.Lab, err error, detail map[string]any) {
	e := web.Event{Name: name, Target: l.Label(), Lab: l.Project, Network: l.Network, Owner: rangeOwnerName(l.Network),
		Env: l.Path, Hidden: l.Hidden, Detail: detail}
	if err != nil {
		if e.Detail == nil {
			e.Detail = map[string]any{}
		}
		e.Result, e.Detail["error"] = web.Failure, err.Error()
	}
	a.event(e)
}

// rangeOwnerName names whose range a network is, as the web does.
func rangeOwnerName(network string) string {
	if name, ok := strings.CutPrefix(network, lab.UserRange("").Network); ok {
		return name
	}
	return "admin range"
}

// Range commands ---------------------------------------------------------------

func (a *app) cmdInit() *cobra.Command {
	var subnet string
	var egress bool
	c := &cobra.Command{
		Use: "init", Short: "Create the range network", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r := a.rng()
			n, err := docker.NetworkInspect(cmd.Context(), r.Network)
			if err != nil {
				return err
			}
			if n != nil {
				kind := "internal"
				if !n.Internal {
					kind = "with egress"
				}
				a.info("range network %s already exists (%s, %s)", r.Network, strings.Join(n.Subnets(), ", "), kind)
				return nil
			}
			_, err = a.e.CreateNetwork(cmd.Context(), r, subnet, !egress, a.progress())
			return err
		},
	}
	c.Flags().StringVar(&subnet, "subnet", "", "range subnet (default: from config, else the next free one)")
	c.Flags().BoolVar(&egress, "egress", false, "let the range network reach the internet")
	return c
}

type deployFlags struct {
	egress, noEgress, wait, yes bool
	memory                      string
	jobs                        int
}

func addDeployFlags(c *cobra.Command, d *deployFlags, parallel bool) {
	c.Flags().BoolVar(&d.egress, "egress", false, "let labs reach the internet (default: from config, else no)")
	c.Flags().BoolVar(&d.noEgress, "no-egress", false, "keep labs offline even if the config enables egress")
	c.Flags().StringVar(&d.memory, "memory", "", "memory limit per container, e.g. 2g")
	c.Flags().BoolVar(&d.wait, "wait", false, "wait until containers are running/healthy")
	if parallel {
		c.Flags().IntVarP(&d.jobs, "jobs", "j", 0, "deploy N environments in parallel (default: from config)")
	}
	c.MarkFlagsMutuallyExclusive("egress", "no-egress")
}

// request is what the deploy flags ask for.
func (d *deployFlags) request() (web.DeployRequest, error) {
	var req web.DeployRequest
	if d.egress || d.noEgress {
		req.Egress = &d.egress
	}
	if d.memory != "" {
		if !config.ValidMemory(d.memory) {
			return req, fmt.Errorf("invalid argument %q for --memory: use e.g. 512m or 2g", d.memory)
		}
		req.Memory = d.memory
	}
	return req, nil
}

// deployOptions returns the options to deploy with: as asked on the admin
// range; held to the user's limits on a user's range (u from targetUser),
// exactly as when they deploy on the web.
func (a *app) deployOptions(req web.DeployRequest, u *store.User, wait bool) (lab.Options, error) {
	as := u
	if as == nil {
		as = &store.User{Role: store.RoleAdmin}
	}
	o, err := web.DeployOptions(a.s, as, req)
	if err != nil {
		return o, err
	}
	o.Wait = wait
	return o, nil
}

// targetUser returns the account whose range --user names, for commands
// that deploy there (nil without --user). It must be an existing account
// that is not an admin: its limits and lab lifetime apply.
func (a *app) targetUser() (*store.User, error) {
	if a.user == "" {
		return nil, nil
	}
	db, err := a.store()
	if err != nil {
		return nil, err
	}
	u, err := db.UserByName(a.user)
	if errors.Is(err, store.ErrNotFound) {
		return nil, lab.Errorf("no user %q", a.user)
	}
	if err != nil {
		return nil, err
	}
	if u.IsAdmin() {
		return nil, lab.Errorf("%s is an admin and deploys on the admin range: leave out --user", u.Username)
	}
	return u, nil
}

// allowedFor refuses an environment needing weakened isolation on the
// range of a user who may not deploy such environments.
func (a *app) allowedFor(ctx context.Context, u *store.User, env *catalog.Environment) error {
	if u == nil || web.QuotaFor(a.s, u).Risky {
		return nil
	}
	warnings, err := a.e.Warnings(ctx, env)
	if err != nil {
		return err
	}
	if len(warnings) > 0 {
		return lab.Errorf("[%d] is not allowed for users: %s", env.ID, strings.Join(warnings, "; "))
	}
	return nil
}

// recordDeploy notes a deployed lab: on a user's range, as theirs, with
// their lab lifetime (lab_ttl), as on the web.
func (a *app) recordDeploy(db *store.Store, u *store.User, project string, env *catalog.Environment, o lab.Options, warnings []string) {
	meta := store.LabMeta{Project: project, EnvPath: env.Path, Egress: o.Egress, Risky: len(warnings) > 0}
	var uid int64
	var ttl time.Duration
	if u != nil {
		meta.OwnerName, uid, ttl = u.Username, u.ID, web.QuotaFor(a.s, u).TTL
	}
	if err := db.RecordDeploy(meta, uid, ttl); err != nil {
		warn("%s: cannot record the lab: %v", project, err)
	}
}

// rearm gives a started or reset lab that expires its owner's lifetime
// from now, as the web does.
func (a *app) rearm(l *lab.Lab) error {
	db, err := a.store()
	if err != nil {
		return nil // no database: nothing expires
	}
	return web.RearmLab(db, a.s, l.Project, web.RangeOwner(db, l.Network))
}

// deployEvent records a deployment as the web does.
func (a *app) deployEvent(r lab.Range, env *catalog.Environment, o lab.Options, warnings []string, err error) {
	alias := o.Alias
	if alias == "" {
		alias = env.Alias
	}
	e := web.Event{Name: "lab.deploy", Target: fmt.Sprintf("[%d] %s", env.ID, env.Path), Lab: r.Project(alias),
		Network: r.Network, Env: env.Path, Owner: rangeOwnerName(r.Network),
		Detail: map[string]any{"egress": o.Egress, "memory": o.Memory, "hidden": o.Hidden}}
	if len(warnings) > 0 {
		e.Detail["risky"] = warnings
	}
	if o.Hidden {
		e.Name, e.Target, e.Hidden = "lab.deploy_hidden", alias, true
	}
	if err != nil {
		e.Result, e.Detail["error"] = web.Failure, err.Error()
	}
	a.event(e)
}

// deployMany deploys environments in parallel and returns the failures. u
// is the user whose range it is (nil: the admin range).
func (a *app) deployMany(ctx context.Context, envs []*catalog.Environment, o lab.Options, jobs int, u *store.User) int {
	r := a.rng()
	for _, env := range envs {
		if err := a.e.CheckDeployable(ctx, r, env); err != nil {
			errorf("%v", err)
			return len(envs)
		}
		if err := a.allowedFor(ctx, u, env); err != nil {
			errorf("%v", err)
			return len(envs)
		}
	}
	if _, err := a.e.EnsureNetwork(ctx, r, true, a.progress()); err != nil {
		errorf("%v", err)
		return len(envs)
	}
	if jobs < 1 {
		jobs = a.s.Jobs
	}
	stream := (len(envs) == 1 || jobs == 1) && !a.quiet
	if stream {
		jobs = 1
	}
	db, _ := a.store()
	var mu sync.Mutex
	failed := 0
	sem := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	for _, env := range envs {
		wg.Add(1)
		sem <- struct{}{}
		go func(env *catalog.Environment) {
			defer wg.Done()
			defer func() { <-sem }()
			var out io.Writer
			if stream {
				a.info("deploying [%d] %s", env.ID, env.Path)
				out = a.progress()
			}
			warnings, err := a.e.Deploy(ctx, r, env, o, out)
			mu.Lock()
			defer mu.Unlock()
			a.deployEvent(r, env, o, warnings, err)
			if err != nil {
				failed++
				errorf("[%d] %s: %v", env.ID, env.Path, err)
				// What did start stays for its logs; record it so it still expires.
				if cs, _ := docker.Containers(context.WithoutCancel(ctx), compose.LabelProject+"="+r.Project(env.Alias)); len(cs) > 0 && db != nil {
					a.recordDeploy(db, u, r.Project(env.Alias), env, o, warnings)
				}
				return
			}
			for _, w := range warnings {
				warn("%s: %s", env.Path, w)
			}
			if db != nil {
				a.recordDeploy(db, u, r.Project(env.Alias), env, o, warnings)
			}
			a.info("deployed [%d] %s (alias %s)", env.ID, env.Path, env.Alias)
		}(env)
	}
	wg.Wait()
	if failed > 0 {
		errorf("%d of %d environment(s) failed to deploy", failed, len(envs))
	}
	return failed
}

func (a *app) cmdUp() *cobra.Command {
	var d deployFlags
	c := &cobra.Command{
		Use: "up ENV...", Short: "Deploy one or more environments",
		Long: fmt.Sprintf("Deploy environments. Creates the range network first if needed.\n"+
			"Asks for confirmation above %d environments.\n\n%s", confirmAbove, envHelp),
		Args: cobra.MinimumNArgs(1), ValidArgsFunction: a.completeEnvs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cat, err := a.catalog()
			if err != nil {
				return err
			}
			envs, err := cat.ResolveMany(args)
			if err != nil {
				return err
			}
			u, err := a.targetUser()
			if err != nil {
				return err
			}
			req, err := d.request()
			if err != nil {
				return err
			}
			o, err := a.deployOptions(req, u, d.wait)
			if err != nil {
				return err
			}
			if len(envs) > confirmAbove {
				if err := confirm(fmt.Sprintf("Deploy %d environments on range %s?", len(envs), a.rng().Network), d.yes); err != nil {
					return err
				}
			}
			if a.deployMany(cmd.Context(), envs, o, d.jobs, u) > 0 {
				return exitError(ExitError)
			}
			return nil
		},
	}
	addDeployFlags(c, &d, true)
	c.Flags().BoolVarP(&d.yes, "yes", "y", false, "do not ask for confirmation")
	return c
}

// targets resolves lab identifiers or --all on the current range.
func (a *app) targets(ctx context.Context, idents []string, all bool, verb string) ([]*lab.Lab, error) {
	if all && len(idents) > 0 {
		return nil, fmt.Errorf("invalid argument: give environments or --all, not both")
	}
	if !all && len(idents) == 0 {
		return nil, fmt.Errorf("requires at least 1 arg (or --all to %s all)", verb)
	}
	r := a.rng()
	if all {
		return a.e.Labs(ctx, r.Network)
	}
	found, missing, err := a.e.FindLabs(ctx, r, idents)
	if err != nil {
		return nil, err
	}
	if len(missing) == 1 && len(found) == 0 {
		warn("%s is not deployed on range %s", missing[0], r.Network)
	} else if len(missing) > 0 {
		a.info("skipping %d environment(s) not deployed on range %s", len(missing), r.Network)
	}
	return found, nil
}

func (a *app) cmdDown() *cobra.Command {
	var all, keep, yes bool
	c := &cobra.Command{
		Use: "down [ENV...]", Short: "Remove labs", Long: "Remove labs.\n\n" + envHelp + "\nName hidden labs by their alias (mystery-1a2b).",
		ValidArgsFunction: a.completeLabs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			targets, err := a.targets(ctx, args, all, "remove")
			if err != nil {
				return err
			}
			if all {
				if len(targets) == 0 {
					a.info("nothing deployed on range %s", a.rng().Network)
					return nil
				}
				if err := confirm(fmt.Sprintf("Remove %d lab(s) from range %s?", len(targets), a.rng().Network), yes); err != nil {
					return err
				}
			}
			db, _ := a.store()
			status := 0
			var out io.Writer
			if len(targets) == 1 {
				out = a.progress()
			}
			for _, l := range targets {
				err := a.e.Remove(ctx, l.Project, !keep, out)
				a.labEvent("lab.remove", l, err, nil)
				if err != nil {
					errorf("%s: %v", l.Label(), err)
					status = ExitError
					continue
				}
				if db != nil {
					_ = db.ForgetLab(l.Project)
				}
				a.info("removed %s", l.Label())
			}
			if status != 0 {
				return exitError(status)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&all, "all", false, "remove every lab on the range")
	c.Flags().BoolVar(&keep, "keep-volumes", false, "keep named volumes")
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return c
}

func (a *app) cmdLifecycle(action string) *cobra.Command {
	var all bool
	short := map[string]string{"stop": "Stop labs without removing them", "start": "Start stopped labs"}[action]
	done := map[string]string{"stop": "stopped", "start": "started"}[action]
	c := &cobra.Command{
		Use: action + " [ENV...]", Short: short, Long: short + ".\n\n" + envHelp, ValidArgsFunction: a.completeLabs,
		RunE: func(cmd *cobra.Command, args []string) error {
			targets, err := a.targets(cmd.Context(), args, all, action)
			if err != nil {
				return err
			}
			status := 0
			for _, l := range targets {
				err := a.e.Lifecycle(cmd.Context(), l.Project, action, nil)
				if err == nil && action == "start" {
					err = a.rearm(l)
				}
				a.labEvent("lab."+action, l, err, nil)
				if err != nil {
					errorf("%s: %v", l.Label(), err)
					status = ExitError
					continue
				}
				a.info("%s %s", done, l.Label())
			}
			if status != 0 {
				return exitError(status)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&all, "all", false, action+" every lab on the range")
	return c
}

func (a *app) cmdReset() *cobra.Command {
	var all bool
	var d deployFlags
	c := &cobra.Command{
		Use: "reset [ENV...]", Short: "Redeploy labs from scratch",
		Long:              "Remove labs with their volumes and deploy them again with the same alias\nand options.\n\n" + envHelp,
		ValidArgsFunction: a.completeLabs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			targets, err := a.targets(ctx, args, all, "reset")
			if err != nil {
				return err
			}
			if all && len(targets) > 0 {
				if err := confirm(fmt.Sprintf("Reset %d lab(s)? Their data is lost.", len(targets)), d.yes); err != nil {
					return err
				}
			}
			req, err := d.request()
			if err != nil {
				return err
			}
			// On a user's range, their limits apply whatever the flags say.
			var limits *lab.Options
			if db, err := a.store(); err == nil {
				if owner := web.RangeOwner(db, a.rng().Network); owner != nil {
					o, err := web.DeployOptions(a.s, owner, req)
					if err != nil {
						return err
					}
					limits = &o
				}
			}
			status := 0
			var out io.Writer
			if len(targets) == 1 {
				out = a.progress()
			}
			for _, l := range targets {
				err := a.e.Reset(ctx, a.rng(), l, func(o *lab.Options) {
					if req.Egress != nil {
						o.Egress = *req.Egress
					}
					if req.Memory != "" {
						o.Memory = req.Memory
					}
					if limits != nil {
						o.Egress, o.Memory, o.ForceMemory = limits.Egress, limits.Memory, limits.ForceMemory
						o.PidsLimit, o.CPUs = limits.PidsLimit, limits.CPUs
					}
					o.Wait = d.wait
				}, out)
				if err == nil {
					err = a.rearm(l)
				}
				a.labEvent("lab.reset", l, err, nil)
				if err != nil {
					errorf("%s: %v", l.Label(), err)
					status = ExitError
					continue
				}
				a.info("reset %s", l.Label())
			}
			if status != 0 {
				return exitError(status)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&all, "all", false, "reset every lab on the range")
	addDeployFlags(c, &d, false)
	c.Flags().BoolVarP(&d.yes, "yes", "y", false, "do not ask for confirmation")
	return c
}

func (a *app) cmdStatus() *cobra.Command {
	var asJSON, everyRange bool
	c := &cobra.Command{
		Use: "status", Short: "Show labs, IPs and ports", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			network := a.rng().Network
			if everyRange {
				network = ""
			}
			labs, err := a.e.Labs(cmd.Context(), network)
			if err != nil {
				return err
			}
			var items []lab.Item
			for _, l := range labs {
				for _, c := range l.Containers {
					items = append(items, lab.Describe(l, c))
				}
			}
			if asJSON {
				if items == nil {
					items = []lab.Item{}
				}
				return printJSON(items)
			}
			if len(items) == 0 {
				a.info("nothing deployed on range %s", orDash(network))
				return nil
			}
			headers := []string{"ID", "ENVIRONMENT", "SERVICE", "STATE", "IP", "ALIAS", "PORTS"}
			if everyRange {
				headers = append([]string{"RANGE"}, headers...)
			}
			var rows [][]string
			running := 0
			for _, it := range items {
				id, env := "-", it.Environment
				if it.Hidden {
					id, env = "?", "(hidden)"
				} else if it.ID > 0 {
					id = strconv.Itoa(it.ID)
				}
				alias := "-"
				if len(it.Aliases) > 0 {
					alias = it.Aliases[0]
				}
				row := []string{id, env, it.Service, it.State, orDash(it.IP), alias, orDash(strings.Join(it.Ports, ", "))}
				if everyRange {
					row = append([]string{it.Network}, row...)
				}
				rows = append(rows, row)
				if it.Running {
					running++
				}
			}
			table(headers, rows)
			a.info("%d lab(s), %d of %d container(s) running", len(labs), running, len(items))
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	c.Flags().BoolVarP(&everyRange, "all-ranges", "A", false, "show the labs of every range")
	return c
}

func (a *app) cmdHosts() *cobra.Command {
	return &cobra.Command{
		Use: "hosts", Short: "Print /etc/hosts lines for the labs", Args: cobra.NoArgs,
		Long: "Print /etc/hosts lines for the labs, for containers that do not use Docker\nDNS (e.g. a gluetun VPN container).",
		RunE: func(cmd *cobra.Command, args []string) error {
			labs, err := a.e.Labs(cmd.Context(), a.rng().Network)
			if err != nil {
				return err
			}
			for _, l := range labs {
				for _, c := range l.Containers {
					if it := lab.Describe(l, c); it.IP != "" && len(it.Aliases) > 0 {
						fmt.Printf("%s\t%s\n", it.IP, strings.Join(it.Aliases, " "))
					}
				}
			}
			return nil
		},
	}
}

func (a *app) cmdDestroy() *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use: "destroy", Short: "Remove every lab and the range network", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			r := a.rng()
			n, err := docker.NetworkInspect(ctx, r.Network)
			if err != nil {
				return err
			}
			labs, err := a.e.Labs(ctx, r.Network)
			if err != nil {
				return err
			}
			if n == nil && len(labs) == 0 {
				a.info("range %s does not exist", r.Network)
				return nil
			}
			if err := confirm(fmt.Sprintf("Remove %d lab(s) and the network %s?", len(labs), r.Network), yes); err != nil {
				return err
			}
			db, _ := a.store()
			for _, l := range labs {
				if err := a.e.Remove(ctx, l.Project, true, nil); err != nil {
					a.event(web.Event{Name: "range.destroy", Result: web.Failure, Target: r.Network, Network: r.Network,
						Detail: map[string]any{"error": err.Error()}})
					return fmt.Errorf("%s: %w", l.Label(), err)
				}
				if db != nil {
					_ = db.ForgetLab(l.Project)
				}
				a.info("removed %s", l.Label())
			}
			if n, _ = docker.NetworkInspect(ctx, r.Network); n != nil {
				for _, c := range n.Containers {
					_ = docker.NetworkDisconnect(ctx, r.Network, c.Name)
					a.info("disconnected %s", c.Name)
				}
				if err := docker.NetworkRemove(ctx, r.Network); err != nil {
					return err
				}
				a.info("removed range network %s", r.Network)
			}
			a.event(web.Event{Name: "range.destroy", Target: r.Network, Network: r.Network, Detail: map[string]any{"labs": len(labs)}})
			return nil
		},
	}
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return c
}

// Range file ------------------------------------------------------------------

func (a *app) cmdApply() *cobra.Command {
	var prune, dryRun, yes bool
	var d deployFlags
	c := &cobra.Command{
		Use: "apply FILE", Short: "Make the range match a range file (Ludus-style)",
		Long: `Deploy everything listed in a range file. Labs already deployed are updated
in place. Hidden labs are never pruned.

example range file (TOML):
  [range]
  egress = false
  memory = "2g"
  environments = ["gotenberg/CVE-2026-40281", "35-36", 106]`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			spec, err := loadRangeFile(args[0])
			if err != nil {
				return err
			}
			if spec.Network != "" && !strings.HasPrefix(a.s.Origins["network"], "option") &&
				!strings.HasPrefix(a.s.Origins["network"], "environment") && a.user == "" {
				a.s.Network = spec.Network
			}
			cat, err := a.catalog()
			if err != nil {
				return err
			}
			var envs []*catalog.Environment
			if len(spec.Environments) > 0 {
				if envs, err = cat.ResolveMany(spec.Environments); err != nil {
					return err
				}
			}
			wanted := map[string]bool{}
			for _, e := range envs {
				wanted[e.Path] = true
			}
			current, err := a.e.Labs(ctx, a.rng().Network)
			if err != nil {
				return err
			}
			live := map[string]bool{}
			var extra []*lab.Lab
			for _, l := range current {
				if l.Hidden {
					continue
				}
				live[l.Path] = true
				if !wanted[l.Path] {
					extra = append(extra, l)
				}
			}
			if dryRun {
				for _, e := range envs {
					action := "deploy"
					if live[e.Path] {
						action = "update"
					}
					fmt.Printf("%s [%d] %s\n", action, e.ID, e.Path)
				}
				for _, l := range extra {
					if prune {
						fmt.Printf("remove %s\n", l.Label())
					} else {
						fmt.Printf("keep   %s (not in file; --prune removes it)\n", l.Label())
					}
				}
				return nil
			}
			status := 0
			if prune && len(extra) > 0 {
				if err := confirm(fmt.Sprintf("Remove %d lab(s) not listed in %s?", len(extra), args[0]), yes); err != nil {
					return err
				}
				db, _ := a.store()
				for _, l := range extra {
					err := a.e.Remove(ctx, l.Project, true, nil)
					a.labEvent("lab.remove", l, err, map[string]any{"by": "apply"})
					if err != nil {
						errorf("%s: %v", l.Label(), err)
						status = ExitError
						continue
					}
					if db != nil {
						_ = db.ForgetLab(l.Project)
					}
					a.info("removed %s", l.Label())
				}
			}
			if len(envs) > 0 {
				u, err := a.targetUser()
				if err != nil {
					return err
				}
				req, err := d.request()
				if err != nil {
					return err
				}
				if spec.Egress != nil && req.Egress == nil {
					req.Egress = spec.Egress
				}
				if spec.Memory != "" && req.Memory == "" {
					req.Memory = spec.Memory
				}
				o, err := a.deployOptions(req, u, d.wait)
				if err != nil {
					return err
				}
				if a.deployMany(ctx, envs, o, d.jobs, u) > 0 {
					status = ExitError
				}
			}
			if status != 0 {
				return exitError(status)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&prune, "prune", false, "also remove labs not listed in FILE")
	c.Flags().BoolVar(&dryRun, "dry-run", false, "show what would change and exit")
	addDeployFlags(c, &d, true)
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return c
}

// Practice ----------------------------------------------------------------------

func (a *app) cmdRandom() *cobra.Command {
	var f filters
	var count int
	var d deployFlags
	c := &cobra.Command{
		Use: "random", Short: "Deploy random hidden labs for blind practice", Args: cobra.NoArgs,
		Long: `Deploy random environments as hidden labs named mystery-XXXX, for blind
practice: 'status' shows only the alias and ports. Prints one line per lab:
alias and ports. Environments that fail to start are replaced by others.

examples:
  vuldeploy random                 # any environment
  vuldeploy random -t rce -n 3     # three random RCE labs
  vuldeploy reveal mystery-1a2b    # what was it?`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if count < 1 {
				return fmt.Errorf("invalid argument: --count must be at least 1")
			}
			cat, err := a.catalog()
			if err != nil {
				return err
			}
			u, err := a.targetUser()
			if err != nil {
				return err
			}
			r := a.rng()
			current, err := a.e.Labs(ctx, r.Network)
			if err != nil {
				return err
			}
			deployed, taken := map[string]bool{}, map[string]bool{}
			for _, l := range current {
				deployed[l.Path], taken[l.Alias] = true, true
			}
			candidates := filterEnvs(cat.Filter(f.tag, f.app, f.search), func(e *catalog.Environment) bool { return !deployed[e.Path] })
			if len(candidates) == 0 {
				return lab.Errorf("no undeployed environment matches the filters")
			}
			if count > confirmAbove {
				if err := confirm(fmt.Sprintf("Deploy %d hidden labs?", count), d.yes); err != nil {
					return err
				}
			}
			shuffleEnvs(candidates)
			if _, err := a.e.EnsureNetwork(ctx, r, true, a.progress()); err != nil {
				return err
			}
			req, err := d.request()
			if err != nil {
				return err
			}
			o, err := a.deployOptions(req, u, d.wait)
			if err != nil {
				return err
			}
			db, _ := a.store()
			var aliases []string
			failures := 0
			for _, env := range candidates {
				if len(aliases) == count || failures > count+4 || ctx.Err() != nil {
					break
				}
				alias := ""
				for alias == "" || taken[alias] {
					alias = lab.HiddenPrefix + randomHex(2)
				}
				taken[alias] = true
				if a.allowedFor(ctx, u, env) != nil {
					continue // needs weakened isolation, which the user may not have
				}
				a.info("deploying hidden lab %s", alias)
				lo := o
				lo.Alias, lo.Hidden = alias, true
				warnings, err := a.e.Deploy(ctx, r, env, lo, nil)
				a.deployEvent(r, env, lo, warnings, err)
				if err != nil {
					failures++
					a.info("  it failed to start; removing it and trying another")
					_ = a.e.Remove(context.WithoutCancel(ctx), r.Project(alias), true, nil)
					continue
				}
				if len(warnings) > 0 {
					warn("%s runs with weakened isolation (privileged, extra capabilities or the Docker socket)", alias)
				}
				if db != nil {
					a.recordDeploy(db, u, r.Project(alias), env, lo, warnings)
				}
				aliases = append(aliases, alias)
			}
			labs, _ := a.e.Labs(ctx, r.Network)
			for _, l := range labs {
				for _, alias := range aliases {
					if l.Alias == alias {
						fmt.Printf("%s\t%s\n", alias, orDash(strings.Join(l.Ports(), ", ")))
					}
				}
			}
			if len(aliases) < count {
				errorf("deployed %d of %d hidden lab(s)", len(aliases), count)
				return exitError(ExitError)
			}
			a.info("'vuldeploy reveal <alias>' shows what a lab is")
			return nil
		},
	}
	a.addFilters(c, &f)
	c.Flags().IntVarP(&count, "count", "n", 1, "number of labs")
	addDeployFlags(c, &d, false)
	c.Flags().BoolVarP(&d.yes, "yes", "y", false, "do not ask for confirmation")
	return c
}

func (a *app) cmdReveal() *cobra.Command {
	var all, asJSON bool
	c := &cobra.Command{
		Use: "reveal [ALIAS...]", Short: "Show which environment a hidden lab is", ValidArgsFunction: a.completeHidden,
		RunE: func(cmd *cobra.Command, args []string) error {
			var found []*lab.Lab
			if all {
				labs, err := a.e.Labs(cmd.Context(), a.rng().Network)
				if err != nil {
					return err
				}
				for _, l := range labs {
					if l.Hidden {
						found = append(found, l)
					}
				}
			} else {
				if len(args) == 0 {
					return fmt.Errorf("requires at least 1 arg (or --all)")
				}
				var err error
				if found, _, err = a.e.FindLabs(cmd.Context(), a.rng(), args); err != nil {
					return err
				}
			}
			if len(found) == 0 {
				return lab.Errorf("no matching labs")
			}
			type item struct {
				Alias string               `json:"alias"`
				Path  string               `json:"path"`
				Env   *catalog.Environment `json:"environment"`
			}
			var items []item
			for _, l := range found {
				items = append(items, item{l.Alias, l.Path, l.Env})
				a.event(web.Event{Name: "lab.reveal", Target: l.Alias, Lab: l.Project, Network: l.Network,
					Owner: rangeOwnerName(l.Network), Env: l.Path, Detail: map[string]any{"env": l.Path}})
			}
			if asJSON {
				return printJSON(items)
			}
			for _, it := range items {
				if it.Env == nil {
					fmt.Printf("%s: %s (no longer in the catalog)\n", it.Alias, it.Path)
					continue
				}
				fmt.Printf("%s: [%d] %s\n  %s\n  cve: %s; tags: %s\n  walkthrough: vuldeploy readme %d\n",
					it.Alias, it.Env.ID, it.Path, it.Env.Name, orDash(strings.Join(it.Env.CVEs, ", ")),
					strings.Join(it.Env.Tags, ", "), it.Env.ID)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&all, "all", false, "reveal every hidden lab")
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

func (a *app) completeHidden(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	labs, err := a.e.Labs(cmd.Context(), a.rng().Network)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []string
	for _, l := range labs {
		if l.Hidden {
			out = append(out, l.Alias)
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

// Access -------------------------------------------------------------------------

const shellCommand = "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi"

func (a *app) singleLab(ctx context.Context, ident string) (*lab.Lab, error) {
	found, _, err := a.e.FindLabs(ctx, a.rng(), []string{ident})
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, lab.Errorf("%s is not deployed on range %s", ident, a.rng().Network)
	}
	if len(found) > 1 {
		return nil, lab.Errorf("%s matches several labs", ident)
	}
	return found[0], nil
}

func labContainer(l *lab.Lab, service string) (*docker.Container, error) {
	if service == "" {
		return l.Primary(), nil
	}
	var names []string
	for i := range l.Containers {
		s := l.Containers[i].Config.Labels[compose.LabelService]
		if s == service {
			return &l.Containers[i], nil
		}
		names = append(names, s)
	}
	return nil, lab.Errorf("%s has no service %q (services: %s)", l.Label(), service, strings.Join(names, ", "))
}

func (a *app) cmdExec() *cobra.Command {
	var service, user string
	c := &cobra.Command{
		Use: "exec ENV [-- COMMAND...]", Short: "Open a shell or run a command inside a lab",
		Long: `Open a shell inside a lab's main container (bash if present, else sh), or
run a command there. Useful to check that an exploit worked.

examples:
  vuldeploy exec 106
  vuldeploy exec 106 -- ls -l /tmp
  vuldeploy exec 305 --service tomcat -u root`,
		Args: cobra.MinimumNArgs(1), ValidArgsFunction: a.completeLabs,
		RunE: func(cmd *cobra.Command, args []string) error {
			l, err := a.singleLab(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, err := labContainer(l, service)
			if err != nil {
				return err
			}
			if !c.State.Running {
				return lab.Errorf("%s is not running; start it with 'vuldeploy start %s'", c.ShortName(), l.Alias)
			}
			ex := []string{"exec", "--interactive"}
			if isTerminal(os.Stdin) && isTerminal(os.Stdout) {
				ex = append(ex, "--tty")
			}
			if user != "" {
				ex = append(ex, "--user", user)
			}
			command := args[1:]
			if len(command) == 0 {
				command = []string{"sh", "-c", shellCommand}
			}
			if code := docker.Interactive(append(append(ex, c.ShortName()), command...)...); code != 0 {
				return exitError(code)
			}
			return nil
		},
	}
	c.Flags().StringVar(&service, "service", "", "service to enter (default: main)")
	c.Flags().StringVarP(&user, "user-name", "u", "", "user to run as")
	return c
}

func (a *app) cmdLogs() *cobra.Command {
	var follow, timestamps bool
	var tail int
	var service string
	c := &cobra.Command{
		Use: "logs ENV", Short: "Show a lab's logs", Long: "Show a lab's logs.\n\n" + envHelp,
		Args: cobra.ExactArgs(1), ValidArgsFunction: a.completeLabs,
		RunE: func(cmd *cobra.Command, args []string) error {
			l, err := a.singleLab(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			action := []string{"logs", "--tail", strconv.Itoa(tail)}
			if follow {
				action = append(action, "--follow")
			}
			if timestamps {
				action = append(action, "--timestamps")
			}
			if service != "" {
				if _, err := labContainer(l, service); err != nil {
					return err
				}
				action = append(action, service)
			}
			_, err = docker.ComposeRun(cmd.Context(), os.Stdout, l.Project, action...)
			return err
		},
	}
	c.Flags().BoolVarP(&follow, "follow", "f", false, "keep following new output")
	c.Flags().IntVarP(&tail, "tail", "n", 100, "lines from the end of each log")
	c.Flags().BoolVar(&timestamps, "timestamps", false, "show timestamps")
	c.Flags().StringVar(&service, "service", "", "only this service")
	return c
}

func (a *app) cmdPull() *cobra.Command {
	var jobs int
	c := &cobra.Command{
		Use: "pull ENV...", Short: "Download images ahead of time",
		Long: "Download the images of environments now, so that 'up' is fast later.\n" +
			"Images that are built locally are skipped.\n\n" + envHelp,
		Args: cobra.MinimumNArgs(1), ValidArgsFunction: a.completeEnvs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cat, err := a.catalog()
			if err != nil {
				return err
			}
			envs, err := cat.ResolveMany(args)
			if err != nil {
				return err
			}
			if jobs < 1 {
				jobs = a.s.Jobs
			}
			stream := len(envs) == 1 && !a.quiet
			var mu sync.Mutex
			failed := 0
			sem := make(chan struct{}, jobs)
			var wg sync.WaitGroup
			for _, env := range envs {
				wg.Add(1)
				sem <- struct{}{}
				go func(env *catalog.Environment) {
					defer wg.Done()
					defer func() { <-sem }()
					var out io.Writer
					if stream {
						out = a.progress()
					}
					err := docker.ComposePull(cmd.Context(), out, cat.ComposeFile(env))
					mu.Lock()
					defer mu.Unlock()
					if err != nil {
						failed++
						errorf("[%d] %s: %v", env.ID, env.Path, err)
						return
					}
					a.info("pulled [%d] %s", env.ID, env.Path)
				}(env)
			}
			wg.Wait()
			if failed > 0 {
				return exitError(ExitError)
			}
			return nil
		},
	}
	c.Flags().IntVarP(&jobs, "jobs", "j", 0, "pull N environments in parallel")
	return c
}

func (a *app) cmdPrune() *cobra.Command {
	var dryRun, yes bool
	c := &cobra.Command{
		Use: "prune", Short: "Remove Vulhub images that no container uses", Args: cobra.NoArgs,
		Long: "Remove vulhub/* images, and images built for labs, that no container\n(running or stopped) uses. Other images are not touched.",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			used, err := docker.UsedImageIDs(ctx)
			if err != nil {
				return err
			}
			var unused []docker.Image
			seen := map[string]bool{}
			for _, ref := range []string{"vulhub/*", "vd-*", "vdu-*"} {
				imgs, err := docker.Images(ctx, ref)
				if err != nil {
					return err
				}
				for _, img := range imgs {
					inUse := false
					for id := range used {
						inUse = inUse || strings.HasPrefix(id, img.ID)
					}
					if !inUse && !seen[img.Ref()] {
						seen[img.Ref()] = true
						unused = append(unused, img)
					}
				}
			}
			if len(unused) == 0 {
				a.info("no unused Vulhub images")
				return nil
			}
			rows := make([][]string, len(unused))
			for i, img := range unused {
				rows[i] = []string{img.Ref(), img.Size}
			}
			table([]string{"IMAGE", "SIZE"}, rows)
			if dryRun {
				a.info("%d unused image(s); run without --dry-run to remove them", len(unused))
				return nil
			}
			if err := confirm(fmt.Sprintf("Remove %d image(s)?", len(unused)), yes); err != nil {
				return err
			}
			status := 0
			for _, img := range unused {
				if err := docker.ImageRemove(ctx, img.Ref()); err != nil {
					errorf("%v", err)
					status = ExitError
					continue
				}
				a.info("removed %s", img.Ref())
			}
			if status != 0 {
				return exitError(status)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&dryRun, "dry-run", false, "only list the images")
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return c
}

func (a *app) cmdConfig() *cobra.Command {
	var initFile, force, path, asJSON bool
	c := &cobra.Command{
		Use: "config", Short: "Show settings or create the config file", Args: cobra.NoArgs,
		Long: "Show the effective settings and where each comes from: option, environment\n" +
			"variable, config file or default. 'vuldeploy config --init' writes a\ncommented config file.",
		RunE: func(cmd *cobra.Command, args []string) error {
			file := a.s.ConfigFile
			if initFile {
				if err := config.WriteTemplate(file, force); err != nil {
					return err
				}
				a.info("wrote %s", file)
				return nil
			}
			if path {
				fmt.Println(file)
				return nil
			}
			values := a.s.Values()
			if asJSON {
				return printJSON(map[string]any{"config_file": file, "settings": values, "origins": a.s.Origins})
			}
			note := ""
			if _, err := os.Stat(file); err != nil {
				note = " (not created; 'vuldeploy config --init' writes a template)"
			}
			fmt.Printf("config file: %s%s\n", file, note)
			var rows [][]string
			for _, k := range config.Keys() {
				rows = append(rows, []string{k, orDash(values[k]), a.s.Origins[k]})
			}
			table([]string{"SETTING", "VALUE", "FROM"}, rows)
			return nil
		},
	}
	c.Flags().BoolVar(&initFile, "init", false, "write a commented config file template")
	c.Flags().BoolVar(&force, "force", false, "with --init, overwrite an existing file")
	c.Flags().BoolVar(&path, "path", false, "print the config file path and exit")
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

// Web platform ---------------------------------------------------------------------

func (a *app) cmdServe() *cobra.Command {
	var listen string
	c := &cobra.Command{
		Use: "serve", Short: "Run the web platform", Args: cobra.NoArgs,
		Long: `Run the web platform: every user has their own isolated range, a catalog
with progress tracking, practice labs, quotas and expiry; admins manage users,
see every range, update Vulhub and read the audit log.

Clones Vulhub into vulhub_dir in the background if it is missing or empty.
Create the first admin on the web page, or with 'vuldeploy user add NAME --admin'.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if listen == "" {
				listen = a.s.Listen
			}
			db, err := a.store()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			a.checkMounts(ctx)
			// On the first start Vulhub is cloned while the web page is
			// already up: the catalog answers "still downloading" until then.
			if entries, err := os.ReadDir(a.s.VulhubDir); err != nil || len(entries) == 0 {
				a.e.Preparing.Store(true)
				go func() {
					err := a.ensureVulhub(ctx)
					a.e.Preparing.Store(false)
					if err != nil {
						warn("cloning Vulhub failed: %v (restart vuldeploy to retry)", err)
					} else if cat, err := a.catalog(); err == nil {
						a.info("%d environments available", len(cat.Environments))
					}
				}()
			} else if _, err := a.catalog(); err != nil {
				return err
			}
			web.Version = Version
			srv := web.New(a.s, a.e, db)
			url := a.s.PublicURL
			if url == "" {
				url = "http://" + strings.Replace(listen, "0.0.0.0", "localhost", 1) + "/"
			}
			a.info("vuldeploy %s web platform on %s (open %s)", Version, listen, url)
			if srv.SetupOpen() {
				a.info("no accounts yet: open %s within %d minutes to create the admin", url, int(web.SetupWindow.Minutes()))
			}
			return srv.Run(ctx, listen)
		},
	}
	c.Flags().StringVar(&listen, "listen", "", "address to listen on (default: from config, else "+config.DefaultListen+")")
	return c
}

func readPassword(stdin bool) (string, error) {
	if stdin {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	if !isTerminal(os.Stdin) {
		return "", lab.Errorf("standard input is not a terminal; use --password-stdin")
	}
	fmt.Fprint(os.Stderr, "Password: ")
	p1, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Repeat it: ")
	p2, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(p1) != string(p2) {
		return "", lab.Errorf("the passwords do not match")
	}
	return string(p1), nil
}

func (a *app) cmdUser() *cobra.Command {
	c := &cobra.Command{Use: "user", Short: "Manage web platform users"}
	var admin, stdin bool
	add := &cobra.Command{
		Use: "add NAME", Short: "Create a user (asks for the password)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := a.store()
			if err != nil {
				return err
			}
			if err := store.ValidUsername(args[0]); err != nil {
				return err
			}
			pass, err := readPassword(stdin)
			if err != nil {
				return err
			}
			role := store.RoleUser
			if admin {
				role = store.RoleAdmin
			}
			err = web.LeftoverRange(cmd.Context(), a.e, args[0])
			var u *store.User
			if err == nil {
				u, err = db.CreateUser(args[0], pass, role, false)
			}
			if err != nil {
				a.event(web.Event{Name: "user.create", Result: web.Failure, Reason: "invalid", Target: args[0],
					Detail: map[string]any{"error": err.Error()}})
				return err
			}
			a.event(web.Event{Name: "user.create", Target: u.Username, Owner: u.Username, Detail: map[string]any{"role": u.Role}})
			a.info("created %s %q", role, u.Username)
			return nil
		},
	}
	add.Flags().BoolVar(&admin, "admin", false, "make the user an admin")
	add.Flags().BoolVar(&stdin, "password-stdin", false, "read the password from standard input")

	var asJSON bool
	list := &cobra.Command{
		Use: "list", Short: "List users", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := a.store()
			if err != nil {
				return err
			}
			users, err := db.Users()
			if err != nil {
				return err
			}
			if asJSON {
				if users == nil {
					users = []*store.User{}
				}
				return printJSON(users)
			}
			var rows [][]string
			for _, u := range users {
				state := "active"
				if u.Disabled {
					state = "disabled"
				}
				last := "never"
				if u.LastLogin != nil {
					last = time.Unix(*u.LastLogin, 0).Format("2006-01-02 15:04")
				}
				maxLabs, mem := "default", "default"
				if u.MaxLabs != nil {
					maxLabs = strconv.Itoa(*u.MaxLabs)
				}
				if u.Memory != nil {
					mem = *u.Memory
				}
				rng := lab.UserRange(u.Username).Network
				if u.IsAdmin() {
					rng = a.s.Network
				}
				rows = append(rows, []string{u.Username, u.Role, state, rng, maxLabs, mem, last})
			}
			if len(rows) > 0 {
				table([]string{"USER", "ROLE", "STATE", "RANGE", "MAX LABS", "MEMORY", "LAST LOGIN"}, rows)
			}
			a.info("%d user(s)", len(rows))
			return nil
		},
	}
	list.Flags().BoolVar(&asJSON, "json", false, "print JSON")

	var pwStdin bool
	passwd := &cobra.Command{
		Use: "passwd NAME", Short: "Set a user's password (logs them out)", Args: cobra.ExactArgs(1),
		ValidArgsFunction: a.completeUsers,
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := a.store()
			if err != nil {
				return err
			}
			u, err := db.UserByName(args[0])
			if err != nil {
				return lab.Errorf("no user %q", args[0])
			}
			pass, err := readPassword(pwStdin)
			if err != nil {
				return err
			}
			if err := db.SetPassword(u.ID, pass); err != nil {
				a.event(web.Event{Name: "user.password_reset", Result: web.Failure, Reason: "invalid", Target: u.Username, Owner: u.Username})
				return err
			}
			a.event(web.Event{Name: "user.password_reset", Target: u.Username, Owner: u.Username,
				Detail: map[string]any{"sessions_revoked": true}})
			a.info("password changed for %q; their sessions ended", u.Username)
			return nil
		},
	}
	passwd.Flags().BoolVar(&pwStdin, "password-stdin", false, "read the password from standard input")

	var role, memory string
	var maxLabs int
	var enable, disable bool
	set := &cobra.Command{
		Use: "set NAME", Short: "Change a user's role, state or quota", Args: cobra.ExactArgs(1),
		ValidArgsFunction: a.completeUsers,
		Example: `  vuldeploy user set alice --role admin
  vuldeploy user set bob --max-labs 5 --memory 1g
  vuldeploy user set bob --max-labs -1        # back to the default
  vuldeploy user set eve --disable`,
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := a.store()
			if err != nil {
				return err
			}
			u, err := db.UserByName(args[0])
			if err != nil {
				return lab.Errorf("no user %q", args[0])
			}
			var up store.UserUpdate
			if cmd.Flags().Changed("role") {
				up.Role = &role
			}
			if enable || disable {
				d := disable
				up.Disabled = &d
			}
			if cmd.Flags().Changed("max-labs") {
				if maxLabs < 0 {
					up.ClearMaxLabs = true
				} else {
					up.MaxLabs = &maxLabs
				}
			}
			if cmd.Flags().Changed("memory") {
				if memory == "default" {
					up.ClearMemory = true
				} else if !config.ValidMemory(memory) {
					return fmt.Errorf("invalid argument %q for --memory", memory)
				} else {
					up.Memory = &memory
				}
			}
			// All of it or nothing, and never the last enabled admin.
			ch, err := db.ChangeUser(u.ID, up)
			if errors.Is(err, store.ErrLastAdmin) {
				name := "user.role_change"
				if disable {
					name = "user.disable"
				}
				a.event(web.LastAdminEvent(name, u.Username))
				return lab.Errorf("%s is the last admin", u.Username)
			}
			if err != nil {
				a.event(web.Event{Name: "user.update", Result: web.Failure, Reason: "invalid", Target: u.Username, Owner: u.Username,
					Detail: map[string]any{"error": err.Error()}})
				return err
			}
			for _, e := range web.UserChangeEvents(ch) {
				a.event(e)
			}
			a.info("updated %q", u.Username)
			return nil
		},
	}
	set.Flags().StringVar(&role, "role", "", "admin or user")
	set.Flags().IntVar(&maxLabs, "max-labs", 0, "running labs at a time (0 = unlimited, -1 = the default)")
	set.Flags().StringVar(&memory, "memory", "", `memory per container, e.g. 1g ("default" = the default)`)
	set.Flags().BoolVar(&enable, "enable", false, "allow logging in again")
	set.Flags().BoolVar(&disable, "disable", false, "block logging in and end sessions")
	set.MarkFlagsMutuallyExclusive("enable", "disable")
	_ = set.RegisterFlagCompletionFunc("role", cobra.FixedCompletions([]string{"admin", "user"}, cobra.ShellCompDirectiveNoFileComp))

	var yes, keepLabs bool
	rm := &cobra.Command{
		Use: "rm NAME", Short: "Delete a user and remove their range", Args: cobra.ExactArgs(1),
		ValidArgsFunction: a.completeUsers,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			db, err := a.store()
			if err != nil {
				return err
			}
			u, err := db.UserByName(args[0])
			if err != nil {
				return lab.Errorf("no user %q", args[0])
			}
			r := lab.UserRange(u.Username)
			labs, err := a.e.Labs(ctx, r.Network)
			if err != nil {
				return err
			}
			if err := confirm(fmt.Sprintf("Delete user %s and their %d lab(s)?", u.Username, len(labs)), yes); err != nil {
				return err
			}
			if err := db.DeleteUser(u.ID); err != nil {
				if errors.Is(err, store.ErrLastAdmin) {
					a.event(web.LastAdminEvent("user.delete", u.Username))
					return lab.Errorf("%s is the last admin", u.Username)
				}
				return err
			}
			removing := len(labs)
			if keepLabs || u.IsAdmin() {
				removing = 0
			}
			a.event(web.Event{Name: "user.delete", Target: u.Username, Owner: u.Username, Network: r.Network,
				Detail: map[string]any{"labs_removed": removing}})
			a.info("deleted %q", u.Username)
			if keepLabs || u.IsAdmin() {
				return nil
			}
			for _, l := range labs {
				if err := a.e.Remove(ctx, l.Project, true, nil); err != nil {
					return err
				}
				_ = db.ForgetLab(l.Project)
				a.info("removed %s", l.Label())
			}
			if n, _ := docker.NetworkInspect(ctx, r.Network); n != nil {
				if err := docker.NetworkRemove(ctx, r.Network); err != nil {
					return err
				}
				a.info("removed range network %s", r.Network)
			}
			return nil
		},
	}
	rm.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	rm.Flags().BoolVar(&keepLabs, "keep-labs", false, "leave the user's labs running")
	c.AddCommand(add, list, passwd, set, rm)
	return c
}

func (a *app) cmdAudit() *cobra.Command {
	var q store.AuditQuery
	var since, until string
	var asJSON, jsonl bool
	c := &cobra.Command{
		Use: "audit", Short: "Show or export the audit log", Args: cobra.NoArgs,
		Long: `Show the newest audit events (web and command line), oldest first, with the
filters of the web Audit page. --jsonl exports every matching event instead,
oldest first, one JSON object per line (as the page's Export does).

Event names are exact, e.g. auth.login, lab.deploy, user.role_change; see
docs/monitoring.md. Times are Unix seconds, RFC 3339 (2026-12-01T00:00:00Z)
or an age such as 24h or 7d (that long ago).

examples:
  vuldeploy audit --action auth.login --result failure
  vuldeploy audit --for alice --since 7d
  vuldeploy audit --since 2026-12-01T00:00:00Z --jsonl > audit.jsonl`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if asJSON && jsonl {
				return fmt.Errorf("invalid argument: give --json or --jsonl, not both")
			}
			var err error
			if q.Since, err = auditTime(since); err != nil {
				return fmt.Errorf("invalid argument %q for --since: %v", since, err)
			}
			if q.Until, err = auditTime(until); err != nil {
				return fmt.Errorf("invalid argument %q for --until: %v", until, err)
			}
			switch q.Result {
			case "", web.Success, web.Failure, web.Denied:
			default:
				return fmt.Errorf("invalid argument %q for --result: success, failure or denied", q.Result)
			}
			db, err := a.store()
			if err != nil {
				return err
			}
			if jsonl {
				enc := json.NewEncoder(os.Stdout)
				return db.EachEvent(q, func(e store.Event) error { return enc.Encode(e) })
			}
			events, err := db.Audit(q)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(events)
			}
			var rows [][]string
			for i := len(events) - 1; i >= 0; i-- {
				e := events[i]
				rows = append(rows, []string{time.Unix(e.Time, 0).Format("2006-01-02 15:04:05"), e.User,
					orDash(e.IP), e.Action, orDash(e.Result), orDash(e.Target), e.Detail})
			}
			if len(rows) > 0 {
				table([]string{"TIME", "USER", "IP", "ACTION", "RESULT", "TARGET", "DETAIL"}, rows)
			}
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&q.User, "for", "", "only events by this user (as logged: a username, cli:NAME, system ...)")
	f.StringVar(&q.Action, "action", "", "only this event, e.g. auth.login or lab.deploy (exact name)")
	f.StringVar(&q.IP, "ip", "", "only events from this client address")
	f.StringVar(&q.Result, "result", "", "only success, failure or denied")
	f.StringVar(&q.Target, "target", "", "only events whose target contains this text")
	f.StringVar(&since, "since", "", "only events at or after this time")
	f.StringVar(&until, "until", "", "only events at or before this time")
	f.IntVarP(&q.Limit, "limit", "n", 50, "number of events (at most 500; not with --jsonl)")
	f.BoolVar(&asJSON, "json", false, "print the events as a JSON array")
	f.BoolVar(&jsonl, "jsonl", false, "export every matching event as JSON lines, oldest first")
	_ = c.RegisterFlagCompletionFunc("result", cobra.FixedCompletions([]string{web.Success, web.Failure, web.Denied}, cobra.ShellCompDirectiveNoFileComp))
	return c
}

// auditTime reads a time as the web's audit filters do (Unix seconds or RFC
// 3339), or an age such as 24h or 7d meaning that long ago. "" is 0 (any).
func auditTime(v string) (int64, error) {
	if v == "" {
		return 0, nil
	}
	if _, err := strconv.ParseInt(v, 10, 64); err != nil && !strings.Contains(v, "T") {
		d, err := config.ParseDays(v)
		if err != nil {
			return 0, fmt.Errorf("use Unix seconds, RFC 3339 or an age such as 24h or 7d")
		}
		return time.Now().Add(-d).Unix(), nil
	}
	return web.ParseTime(v)
}
