// Package docker is a thin wrapper around the docker command line.
package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Verbose prints every docker command to stderr.
var Verbose bool

// Error is a failed docker command.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

// Run runs docker with args and returns its standard output. With out set,
// stdout and stderr are streamed there instead and the result is empty.
func Run(ctx context.Context, out io.Writer, args ...string) (string, error) {
	return RunIn(ctx, "", out, args...)
}

// RunIn is Run in directory dir.
func RunIn(ctx context.Context, dir string, out io.Writer, args ...string) (string, error) {
	return runEnv(ctx, dir, nil, out, args...)
}

// runEnv is RunIn with extra environment variables (KEY=value).
func runEnv(ctx context.Context, dir string, env []string, out io.Writer, args ...string) (string, error) {
	if Verbose {
		fmt.Fprintln(os.Stderr, "+ docker "+strings.Join(args, " "))
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stdout, stderr bytes.Buffer
	if out != nil {
		cmd.Stdout, cmd.Stderr = out, out
	} else {
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
	}
	err := cmd.Run()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", &Error{"docker is not installed or not on PATH"}
		}
		if ctx.Err() != nil {
			return "", &Error{"cancelled"}
		}
		msg := fmt.Sprintf("'docker %s' failed: %v", args[0], err)
		if detail := strings.TrimSpace(stderr.String() + stdout.String()); detail != "" && out == nil {
			msg = fmt.Sprintf("'docker %s' failed: %s", args[0], detail)
		}
		return "", &Error{msg}
	}
	return stdout.String(), nil
}

// Interactive runs docker attached to the terminal; returns the exit code.
func Interactive(args ...string) int {
	cmd := exec.Command("docker", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		fmt.Fprintln(os.Stderr, "vuldeploy: error:", err)
		return 1
	}
	return 0
}

// ServerArch returns the daemon's CPU architecture, e.g. amd64.
func ServerArch(ctx context.Context) string {
	out, _ := Run(ctx, nil, "version", "--format", "{{.Server.Arch}}")
	return strings.TrimSpace(out)
}

// Networks ------------------------------------------------------------------

// Network is the part of 'docker network inspect' vuldeploy uses.
type Network struct {
	Name     string            `json:"Name"`
	Internal bool              `json:"Internal"`
	Labels   map[string]string `json:"Labels"`
	IPAM     struct {
		Config []struct {
			Subnet string `json:"Subnet"`
		} `json:"Config"`
	} `json:"IPAM"`
	Containers map[string]struct {
		Name string `json:"Name"`
	} `json:"Containers"`
}

// Subnets returns the network's subnets.
func (n *Network) Subnets() []string {
	var out []string
	for _, c := range n.IPAM.Config {
		if c.Subnet != "" {
			out = append(out, c.Subnet)
		}
	}
	return out
}

// NetworkInspect returns a network, or nil if it does not exist.
func NetworkInspect(ctx context.Context, name string) (*Network, error) {
	out, err := Run(ctx, nil, "network", "ls", "--quiet", "--filter", "name=^"+name+"$")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	out, err = Run(ctx, nil, "network", "inspect", name)
	if err != nil {
		return nil, err
	}
	var nets []Network
	if err := json.Unmarshal([]byte(out), &nets); err != nil || len(nets) == 0 {
		return nil, &Error{"cannot parse 'docker network inspect' output"}
	}
	return &nets[0], nil
}

// AllSubnets returns the subnets of every Docker network.
func AllSubnets(ctx context.Context) ([]string, error) {
	out, err := Run(ctx, nil, "network", "ls", "--quiet")
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(out)
	if len(ids) == 0 {
		return nil, nil
	}
	out, err = Run(ctx, nil, append([]string{"network", "inspect"}, ids...)...)
	if err != nil {
		return nil, err
	}
	var nets []Network
	if err := json.Unmarshal([]byte(out), &nets); err != nil {
		return nil, &Error{"cannot parse 'docker network inspect' output"}
	}
	var subnets []string
	for i := range nets {
		subnets = append(subnets, nets[i].Subnets()...)
	}
	return subnets, nil
}

// NetworkCreate creates a bridge network managed by vuldeploy.
func NetworkCreate(ctx context.Context, name, subnet string, internal bool, labels map[string]string) error {
	args := []string{"network", "create", "--driver", "bridge", "--subnet", subnet,
		"--label", "vuldeploy.managed=true"}
	for k, v := range labels {
		args = append(args, "--label", k+"="+v)
	}
	if internal {
		args = append(args, "--internal")
	}
	_, err := Run(ctx, nil, append(args, name)...)
	return err
}

// Self returns vuldeploy's own container (its hostname) when it runs in
// one, else "".
func Self() string {
	if _, err := os.Stat("/.dockerenv"); err != nil {
		return ""
	}
	h, _ := os.Hostname()
	return h
}

// Mount is one mount of a container: Source is the path on the host.
type Mount struct{ Source, Destination string }

// SelfMounts returns the mounts of vuldeploy's own container, or nil when
// it does not run in one (or cannot inspect itself).
func SelfMounts(ctx context.Context) []Mount {
	self := Self()
	if self == "" {
		return nil
	}
	out, err := Run(ctx, nil, "inspect", "--format", "{{json .Mounts}}", self)
	if err != nil {
		return nil
	}
	var mounts []Mount
	if json.Unmarshal([]byte(out), &mounts) != nil {
		return nil
	}
	return mounts
}

// HostPath returns where path, as this process sees it, is on the host:
// labs are started by the host's daemon, which resolves bind mounts there.
// With no mounts (not in a container) the path is the same; ok is false
// when the path is in the container's own filesystem, which the host
// cannot mount.
func HostPath(mounts []Mount, path string) (string, bool) {
	if mounts == nil {
		return path, true
	}
	path = filepath.Clean(path)
	best := ""
	source := ""
	for _, m := range mounts {
		d := filepath.Clean(m.Destination)
		if (path == d || strings.HasPrefix(path, d+"/")) && len(d) > len(best) {
			best, source = d, m.Source
		}
	}
	if best == "" {
		return path, false
	}
	return filepath.Join(source, strings.TrimPrefix(path, best)), true
}

// NetworkRemove removes a network, first detaching vuldeploy's own
// container if it is attached (versions before 1.6.1 joined ranges to open labs).
func NetworkRemove(ctx context.Context, name string) error {
	if self := Self(); self != "" {
		_, _ = Run(ctx, nil, "network", "disconnect", "--force", name, self)
	}
	_, err := Run(ctx, nil, "network", "rm", name)
	return err
}

// NetworkConnect attaches a container to a network.
func NetworkConnect(ctx context.Context, network, container string) error {
	_, err := Run(ctx, nil, "network", "connect", network, container)
	return err
}

// NetworkDisconnect detaches a container from a network.
func NetworkDisconnect(ctx context.Context, network, container string) error {
	_, err := Run(ctx, nil, "network", "disconnect", network, container)
	return err
}

// Containers -----------------------------------------------------------------

// LogTail returns the last n lines a container wrote, on one line, or "".
func LogTail(ctx context.Context, id string, n int) string {
	// Containers write to both streams; take them together.
	raw, err := exec.CommandContext(ctx, "docker", "logs", "--tail", fmt.Sprint(n), id).CombinedOutput()
	if err != nil {
		return ""
	}
	var lines []string
	for _, l := range strings.Split(string(raw), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	s := strings.Join(lines, " | ")
	if len(s) > 400 {
		s = s[len(s)-400:]
	}
	return s
}

// Container is the part of 'docker inspect' vuldeploy uses.
type Container struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	Image string `json:"Image"`
	State struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		Restarting bool   `json:"Restarting"`
		ExitCode   int    `json:"ExitCode"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
		StartedAt string `json:"StartedAt"`
	} `json:"State"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		NetworkMode string `json:"NetworkMode"`
		Memory      int64  `json:"Memory"`
	} `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string `json:"IPAddress"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

// ShortName is the container name without the leading slash.
func (c *Container) ShortName() string { return strings.TrimPrefix(c.Name, "/") }

// Inspect returns inspect data for containers, skipping ones that vanish.
func Inspect(ctx context.Context, ids ...string) ([]Container, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	cmd := exec.CommandContext(ctx, "docker", append([]string{"inspect", "--type", "container"}, ids...)...)
	out, _ := cmd.Output() // exits 1 if one of them vanished; output still holds the rest
	var cs []Container
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(out, &cs); err != nil {
		return nil, &Error{"cannot parse 'docker inspect' output"}
	}
	return cs, nil
}

// Containers returns every container (running or not) with all labels.
func Containers(ctx context.Context, labels ...string) ([]Container, error) {
	args := []string{"ps", "--all", "--quiet", "--no-trunc"}
	for _, l := range labels {
		args = append(args, "--filter", "label="+l)
	}
	out, err := Run(ctx, nil, args...)
	if err != nil {
		return nil, err
	}
	return Inspect(ctx, strings.Fields(out)...)
}

// ContainerInspect returns one container, or nil if it does not exist.
func ContainerInspect(ctx context.Context, name string) (*Container, error) {
	cs, err := Inspect(ctx, name)
	if err != nil || len(cs) == 0 {
		return nil, err
	}
	return &cs[0], nil
}

// ImageArch returns an image's architecture, or "".
func ImageArch(ctx context.Context, image string) string {
	out, err := Run(ctx, nil, "image", "inspect", "--format", "{{.Architecture}}", image)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// Image is one line of 'docker image ls'.
type Image struct {
	ID         string `json:"ID"`
	Repository string `json:"Repository"`
	Tag        string `json:"Tag"`
	Size       string `json:"Size"`
}

// Ref is repository:tag, or the ID for untagged images.
func (i Image) Ref() string {
	if i.Tag == "" || i.Tag == "<none>" {
		return i.ID
	}
	return i.Repository + ":" + i.Tag
}

// Images lists images matching a reference pattern such as vulhub/*.
func Images(ctx context.Context, reference string) ([]Image, error) {
	out, err := Run(ctx, nil, "image", "ls", "--format", "{{json .}}", "--filter", "reference="+reference)
	if err != nil {
		return nil, err
	}
	var imgs []Image
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		var img Image
		if json.Unmarshal(sc.Bytes(), &img) == nil {
			imgs = append(imgs, img)
		}
	}
	return imgs, nil
}

// UsedImageIDs returns the image IDs of all containers.
func UsedImageIDs(ctx context.Context) (map[string]bool, error) {
	out, err := Run(ctx, nil, "ps", "--all", "--quiet")
	if err != nil {
		return nil, err
	}
	cs, err := Inspect(ctx, strings.Fields(out)...)
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	for _, c := range cs {
		used[strings.TrimPrefix(c.Image, "sha256:")] = true
	}
	return used, nil
}

// ImageRemove removes an image.
func ImageRemove(ctx context.Context, ref string) error {
	_, err := Run(ctx, nil, "image", "rm", ref)
	return err
}

// Stat is one line of 'docker stats --no-stream'.
type Stat struct {
	Name     string `json:"Name"`
	CPUPerc  string `json:"CPUPerc"`
	MemUsage string `json:"MemUsage"`
	MemPerc  string `json:"MemPerc"`
}

// Stats returns live usage of the given running containers.
func Stats(ctx context.Context, names ...string) (map[string]Stat, error) {
	out := map[string]Stat{}
	if len(names) == 0 {
		return out, nil
	}
	text, err := Run(ctx, nil, append([]string{"stats", "--no-stream", "--format", "{{json .}}"}, names...)...)
	if err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		var s Stat
		if json.Unmarshal(sc.Bytes(), &s) == nil {
			out[s.Name] = s
		}
	}
	return out, nil
}

// DiskUsage is one line of 'docker system df'.
type DiskUsage struct {
	Type        string `json:"Type"`
	TotalCount  string `json:"TotalCount"`
	Active      string `json:"Active"`
	Size        string `json:"Size"`
	Reclaimable string `json:"Reclaimable"`
}

// SystemDF returns Docker's disk usage summary.
func SystemDF(ctx context.Context) ([]DiskUsage, error) {
	text, err := Run(ctx, nil, "system", "df", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	var out []DiskUsage
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		var d DiskUsage
		if json.Unmarshal(sc.Bytes(), &d) == nil {
			out = append(out, d)
		}
	}
	return out, nil
}

// Compose --------------------------------------------------------------------

// ComposeConfig returns the normalised configuration of a compose file.
// env sets variables the file interpolates (KEY=value).
func ComposeConfig(ctx context.Context, file, project string, env ...string) (map[string]any, error) {
	dir := file[:strings.LastIndex(file, "/")]
	out, err := runEnv(ctx, "", env, nil, "compose", "--project-name", project, "--project-directory", dir,
		"--file", file, "config", "--format", "json")
	if err != nil {
		return nil, err
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		return nil, &Error{"cannot parse 'docker compose config' output"}
	}
	return cfg, nil
}

// ComposeUp creates or updates a project from a generated compose file.
func ComposeUp(ctx context.Context, out io.Writer, project, file string, wait bool) error {
	args := []string{"compose", "--project-name", project, "--file", file, "up", "--detach", "--remove-orphans"}
	if wait {
		args = append(args, "--wait")
	}
	_, err := Run(ctx, out, args...)
	return err
}

// ComposePull pulls the images of an original Vulhub compose file.
func ComposePull(ctx context.Context, out io.Writer, file string) error {
	dir := file[:strings.LastIndex(file, "/")]
	_, err := Run(ctx, out, "compose", "--project-directory", dir, "--file", file, "pull", "--ignore-buildable")
	return err
}

// ComposeRun runs a compose action (stop, start, logs ...) on a project by
// name, from an empty directory so no compose file there is picked up.
func ComposeRun(ctx context.Context, out io.Writer, project string, action ...string) (string, error) {
	dir, err := os.MkdirTemp("", "vuldeploy-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	return RunIn(ctx, dir, out, append([]string{"compose", "--project-name", project}, action...)...)
}

// ComposeDown removes a project's containers and networks (and volumes).
func ComposeDown(ctx context.Context, out io.Writer, project, file string, volumes bool) error {
	action := []string{"down", "--remove-orphans"}
	if volumes {
		action = append(action, "--volumes")
	}
	if file != "" {
		if _, err := os.Stat(file); err == nil {
			_, err := Run(ctx, out, append([]string{"compose", "--project-name", project, "--file", file}, action...)...)
			return err
		}
	}
	_, err := ComposeRun(ctx, out, project, action...)
	return err
}
