// Package vulhub keeps the Vulhub checkout up to date with git.
package vulhub

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/dover247/vuldeploy/internal/catalog"
)

// Error is a git failure or an update that cannot be applied.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

// Result describes the changes between two revisions.
type Result struct {
	OldRev  string   `json:"old_rev"`
	NewRev  string   `json:"new_rev"`
	Commits int      `json:"commits"`
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
}

// Updated reports whether the checkout moved.
func (r *Result) Updated() bool { return r.OldRev != r.NewRev }

// Git runs git in repo and returns its trimmed standard output.
func Git(ctx context.Context, repo string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", &Error{"git is not installed or not on PATH"}
		}
		detail := strings.TrimSpace(errOut.String() + out.String())
		return "", &Error{fmt.Sprintf("git %s failed: %s", args[0], detail)}
	}
	return strings.TrimSpace(out.String()), nil
}

// IsCheckout reports whether path is the top of a git working tree.
func IsCheckout(ctx context.Context, path string) bool {
	if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
		return false
	}
	top, err := Git(ctx, path, "rev-parse", "--show-toplevel")
	if err != nil {
		return false
	}
	a, _ := filepath.EvalSymlinks(top)
	b, _ := filepath.EvalSymlinks(path)
	return a == b
}

// Clone clones url into path, which must be missing or empty.
func Clone(ctx context.Context, url, path string) error {
	if entries, err := os.ReadDir(path); err == nil && len(entries) > 0 {
		return &Error{path + " exists and is not empty"}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	_, err := Git(ctx, filepath.Dir(path), "clone", "--quiet", url, path)
	return err
}

func registryPaths(ctx context.Context, repo, rev string) (map[string]bool, error) {
	text, err := Git(ctx, repo, "show", rev+":"+catalog.RegistryFile)
	if err != nil {
		return nil, err
	}
	paths, err := catalog.RegistryPaths(text)
	if err != nil {
		return nil, &Error{fmt.Sprintf("%s at %.8s: %v", catalog.RegistryFile, rev, err)}
	}
	set := map[string]bool{}
	for _, p := range paths {
		set[p] = true
	}
	return set, nil
}

// ChangedEnvironments returns the environment paths containing any of the
// changed files.
func ChangedEnvironments(files []string, paths map[string]bool) []string {
	changed := map[string]bool{}
	for _, f := range files {
		for p := range paths {
			if strings.HasPrefix(f, p+"/") {
				changed[p] = true
			}
		}
	}
	return sortedSet(changed)
}

func sortedSet(m map[string]bool) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Compare describes the changes between two revisions.
func Compare(ctx context.Context, repo, old, new string) (*Result, error) {
	count, err := Git(ctx, repo, "rev-list", "--count", old+".."+new)
	if err != nil {
		return nil, err
	}
	n, _ := strconv.Atoi(count)
	r := &Result{OldRev: old, NewRev: new, Commits: n, Added: []string{}, Removed: []string{}, Changed: []string{}}
	if old == new {
		return r, nil
	}
	before, err := registryPaths(ctx, repo, old)
	if err != nil {
		return nil, err
	}
	after, err := registryPaths(ctx, repo, new)
	if err != nil {
		return nil, err
	}
	both := map[string]bool{}
	added, removed := map[string]bool{}, map[string]bool{}
	for p := range after {
		if before[p] {
			both[p] = true
		} else {
			added[p] = true
		}
	}
	for p := range before {
		if !after[p] {
			removed[p] = true
		}
	}
	r.Added, r.Removed = sortedSet(added), sortedSet(removed)
	files, err := Git(ctx, repo, "diff", "--name-only", old, new)
	if err != nil {
		return nil, err
	}
	r.Changed = ChangedEnvironments(strings.Split(files, "\n"), both)
	return r, nil
}

// Update fast-forwards the checkout to its upstream branch. With checkOnly
// it only fetches and reports. Local commits or conflicting edits make git
// refuse, and that error is returned.
func Update(ctx context.Context, repo string, checkOnly bool) (*Result, error) {
	if !IsCheckout(ctx, repo) {
		return nil, &Error{repo + " is not a git checkout"}
	}
	old, err := Git(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	if _, err := Git(ctx, repo, "fetch", "--quiet"); err != nil {
		return nil, err
	}
	upstream, err := Git(ctx, repo, "rev-parse", "@{upstream}")
	if err != nil {
		return nil, &Error{err.Error() + " (does the branch track a remote?)"}
	}
	if checkOnly {
		return Compare(ctx, repo, old, upstream)
	}
	if old != upstream {
		if _, err := Git(ctx, repo, "merge", "--ff-only", "--quiet", "@{upstream}"); err != nil {
			return nil, err
		}
	}
	head, err := Git(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	return Compare(ctx, repo, old, head)
}

// Head returns the checkout's revision and last commit line ("" if none).
func Head(ctx context.Context, repo string) (rev, subject string) {
	rev, err := Git(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		return "", ""
	}
	subject, _ = Git(ctx, repo, "log", "-1", "--format=%cs %s")
	return rev, subject
}
