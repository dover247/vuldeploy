# vuldeploy

**Spin up hundreds of real-world CVE labs in isolated Docker ranges, one click each.**

vuldeploy is a deployer and multi-user web platform for
[Vulhub](https://github.com/vulhub/vulhub). It deploys Vulhub's 330+ vulnerable
environments into isolated Docker networks ("ranges"), with no ports published
on the host. Each user gets their own range, a catalog with walkthroughs and
progress tracking, blind practice labs, quotas and automatic expiry. Admins
manage users, see every range, update Vulhub and read the audit log. The same
single static Go binary is also the command-line tool.

> vuldeploy is an independent project. It is not affiliated with Vulhub; it
> uses Vulhub's environments as they are published.

> **Security warning.** vuldeploy runs deliberately vulnerable software and
> controls Docker through its socket. **Web admins, and anyone who can exec
> into the container, have root on the host.** Run it on a dedicated, isolated
> machine or VM, never on a host that is exposed to the internet. See
> [SECURITY.md](SECURITY.md).

## Install

You need Linux with Docker Engine 24+ and the Compose plugin, about 2 GB of
free disk for Vulhub, and more for the images of the labs you deploy.
Rootless Docker is not supported.

There is no prebuilt image to pull: Docker Compose builds it on your machine
from this repository, at the branch or tag set by `VULDEPLOY_SOURCE` in `.env`.
Only the public base images (`golang`, `docker`) come from Docker Hub.

### Quick install

```bash
curl -fsSL https://raw.githubusercontent.com/dover247/vuldeploy/main/install.sh | sh
```

The installer:

1. Checks Docker.
2. Writes `compose.yaml` and `.env` into `./vuldeploy` (detecting your docker
   group and user IDs).
3. Creates the Vulhub and data directories.
4. Builds the image from this repository (a few minutes; the build runs the
   tests).
5. Starts the container, which clones Vulhub on first start.
6. Asks for the first admin's password.

Then open <http://localhost:5600>. The installer's options (`--help`) set the
directories, bind address and port.

From a clone, the installer builds from your working copy instead:

```bash
git clone https://github.com/dover247/vuldeploy.git
cd vuldeploy && ./install.sh
```

### Manual install

```bash
mkdir vuldeploy && cd vuldeploy
curl -fsSLO https://raw.githubusercontent.com/dover247/vuldeploy/main/compose.yaml
curl -fsSL  https://raw.githubusercontent.com/dover247/vuldeploy/main/.env.example -o .env
```

Edit `.env`:

- `DOCKER_GID`: the output of `getent group docker | cut -d: -f3`.
- `PUID` and `PGID`: your `id -u` and `id -g`.
- `VULHUB_DIR`: an absolute path.
- `VULDEPLOY_SOURCE`: leave it ending in `#main`, or end it with a release tag
  such as `#v1.1.0`.

Then create the directories and start the container:

```bash
sudo mkdir -p /opt/vuldeploy/vulhub && sudo chown "$(id -u):$(id -g)" /opt/vuldeploy/vulhub
mkdir -p data
docker compose build         # builds the image from VULDEPLOY_SOURCE
docker compose up -d
docker compose logs -f        # first start: cloning Vulhub, then "web platform on ..."
docker compose exec vuldeploy vuldeploy user add admin --admin
```

**Why the same path?** `VULHUB_DIR` is mounted at the same path inside the
container and on the host. Labs are started by the host's Docker daemon,
which resolves their bind mounts on the host. vuldeploy warns at start if the
paths differ.

**Reaching it from other machines:** the web platform listens on
`127.0.0.1:5600` by default. To open it up, set `BIND_ADDR=0.0.0.0` in `.env`,
or put it behind a reverse proxy with HTTPS, or use an SSH tunnel:
`ssh -L 5600:127.0.0.1:5600 your-server`.

### Update

```bash
docker compose build && docker compose up -d
```

This rebuilds from the branch or tag in `VULDEPLOY_SOURCE`. To move to a
release, set it to that tag (and `VULDEPLOY_VERSION` to match) first.

Vulhub itself is updated from the web (Admin, System) or with
`docker compose exec vuldeploy vuldeploy update`.

### Uninstall

```bash
docker compose down
docker ps -aq --filter label=vuldeploy.env | xargs -r docker rm -f -v      # every lab
docker network ls --format "{{.Name}}" | grep -E "^(vuldeploy$|vdu?-)" | xargs -r docker network rm
docker image rm vuldeploy:local
rm -rf data /opt/vuldeploy/vulhub
```

### Without Docker Compose

Release binaries for linux/amd64 and arm64 are on the
[releases page](https://github.com/dover247/vuldeploy/releases). The binary needs
the `docker` CLI with the Compose plugin, and `git`:

```bash
vuldeploy update              # clone Vulhub into ~/.local/share/vuldeploy/vulhub
vuldeploy user add admin --admin
vuldeploy serve               # http://localhost:5600
```

## Web platform

| Page | What it does |
|---|---|
| Dashboard | Your labs as cards: state, each port's container IP (`10.250.16.2:8000`, click to copy) and range name, a live expiry countdown; start, stop, reset, logs (with follow), extend, remove; copy `/etc/hosts` lines; your quota; host memory; CPU and memory of your containers. Refreshes on its own. |
| Catalog | Search (press `/`) by name, app, CVE or ID; filter by tag, deployed, new since the last update, favorites, solved, notes. Select several to deploy at once. Each environment opens in a side panel: its walkthrough (README with `your-ip` rewritten to your deployed lab's IP, or to its range name before you deploy; code blocks have a copy button), services and ports, isolation warnings, and your notes, solved and favorite marks. |
| Practice | Mystery labs: random environments under a codename (`mystery-1a2b`), filtered by category; reveal them when done. "Surprise me" opens a random unsolved walkthrough. |
| Progress | Solved per category, recently solved, favorites, and your history. |
| Jobs | Deploys and other long actions run in the background; follow their output live, or cancel them. |
| Account | Change your password; see and end your sessions. |
| Admin: Users | Create users (password generator), set role, quota (labs at a time, memory per container), reset passwords, disable, delete (removes their range). |
| Admin: All labs | Every range's labs with owner, and their resource use. |
| Admin: Audit log | Logins, failed logins, deploys, reveals, user changes, expiries; filter by user and action. |
| Admin: System | Check for and pull Vulhub updates, list and remove unused images, disk use, the effective settings. |

Everywhere: **Ctrl K** opens a palette to jump to any page, lab or
environment (by name, CVE or ID); `/` focuses the catalog search; light and
dark themes; confirmations are in-page dialogs. Copy buttons work over plain
HTTP (browsers only allow the clipboard API on HTTPS, so the page falls back
to the older copy command).

There is no in-browser terminal yet: labs are reached from inside the range
network (see `vuldeploy shell`).

### Users, ranges and limits

- Admins share the admin range (`vuldeploy`, projects `vd-<alias>`), the one
  the CLI uses.
- Each user has a range network `vdu-<user>` with its own `/24` from
  `10.250.0.0/16`, created on first deploy; projects are `vdu-<user>-<alias>`.
  Users cannot see or touch other ranges.
- For users: at most `user_max_labs` labs; every container limited to
  `user_memory` (replacing the environment's own limits); no internet access;
  labs expire after `lab_ttl` (`expiry_action`: stop or remove), and can be
  extended up to `lab_ttl` at a time; environments that need privileged
  mode, extra capabilities or the Docker socket are refused unless
  `user_risky_envs` is true; deploys are refused when the host has less than
  `min_free_memory_mb` free. Admins can override the lab count and memory
  per user.
- Sessions last 30 days (HttpOnly, SameSite=Strict cookie; only a hash is
  stored). Ten failed logins from one address in five minutes lock it out for
  a while. Cross-origin writes are refused. Scripts can use HTTP Basic auth:
  `curl -u admin:… http://host:5600/api/labs`.

## Command line

```bash
docker compose exec vuldeploy vuldeploy --help
```

```
Catalog:      list, tags, info, readme, update
Range:        init, up, down, stop, start, reset, status, hosts, apply, destroy
Practice:     random, reveal
Access:       shell, exec, logs, connect, disconnect
Web platform: serve, user (add/list/passwd/set/rm), audit
Maintenance:  pull, prune, config, completion
```

Environments are named by ID (`vuldeploy list`), path, CVE, alias or
directory, several at once and as ranges: `vuldeploy up 1-10 11,12 106`.
Commands act on the admin range; `--user NAME` acts on a user's range
(`vuldeploy --user alice status`). `vuldeploy status -A` shows every range.

```bash
vuldeploy list -t rce -s tomcat
vuldeploy up 305 --wait
vuldeploy shell -- curl -s http://tomcat-cve-2020-1938:8080
vuldeploy random -t rce -n 2 && vuldeploy reveal --all
vuldeploy user add alice && vuldeploy user set alice --max-labs 5 --memory 1g
vuldeploy update            # pull Vulhub, report new and changed environments
vuldeploy audit -n 20
```

Data goes to stdout, progress and errors to stderr; `-q` hides progress,
`-v` prints each docker command. Exit status: 0 success, 1 error,
2 usage error, 130 interrupted.

## How it works

For each environment, `docker compose config` normalises the original
`docker-compose.yml`, and a modified copy is written to
`<state_dir>/<project>/compose.json` (mode 600), next to `options.json` with
the options it was deployed with (used by `reset`):

- `ports:` and `container_name:` are removed.
- The environment keeps its own private network, so service names such as
  `db` never collide between environments. That network is `internal` (no
  internet) unless egress is enabled.
- Services that published ports also join the range network as `<alias>`
  (main service) and `<service>.<alias>`, e.g. `gotenberg-cve-2026-40281`.
- Containers carry `vuldeploy.*` labels (environment, range, ports, alias,
  hidden, owner).

Hidden labs get the alias `mystery-XXXX` and their other services
`svcN.mystery-XXXX`, so names do not give them away. `docker ps` still shows
the image name.

IDs are kept in `<state_dir>/ids.json`: an environment keeps its ID across
Vulhub updates, new ones get the next free number, numbers are never reused.
Users, sessions, progress, lab expiry and the audit log are in
`<state_dir>/vuldeploy.db` (SQLite).

## Settings

Precedence: option, then environment variable (`VULDEPLOY_<KEY>`), then
config file, then default. `vuldeploy config` shows each value and where it
came from; `vuldeploy config --init` writes a commented template to
`~/.config/vuldeploy/config.toml` (`--config` / `VULDEPLOY_CONFIG` for
another). In the container the file is `/data/config.toml` (in `DATA_DIR` on
the host): edit it and run `docker compose restart`. The `.env` file sets the
few values the container needs at start.

| Key | Default | Meaning |
|---|---|---|
| `vulhub_dir` | `~/.local/share/vuldeploy/vulhub` | Vulhub checkout (cloned on first `serve` if empty) |
| `vulhub_repo` | `https://github.com/vulhub/vulhub.git` | repository to clone, e.g. a mirror |
| `network` | `vuldeploy` | admin range network |
| `subnet` | `10.250.0.0/20` | admin range subnet |
| `state_dir` | `~/.local/state/vuldeploy` (container: `/data`) | state, database |
| `memory` | none | default memory limit per container (admin range) |
| `egress` | `false` | admin labs reach the internet |
| `jobs` | `4` | parallel deploys / background workers |
| `shell_image` | `nicolaka/netshoot` | image of `vuldeploy shell` |
| `listen` | `0.0.0.0:5600` | web address |
| `public_url` | none | URL printed at start |
| `user_memory` | `2g` | memory per container for users |
| `user_max_labs` | `3` | labs at a time per user (0 = unlimited) |
| `lab_ttl` | `8h` | lifetime of users' labs (0 = never) |
| `expiry_action` | `stop` | `stop` or `remove` expired labs |
| `user_risky_envs` | `false` | let users deploy privileged environments |
| `min_free_memory_mb` | `1024` | refuse user deploys below this free memory |

Range file for `vuldeploy apply`:

```toml
[range]
egress = false
memory = "2g"
environments = ["gotenberg/CVE-2026-40281", "35-36", 106]
```

## Connecting an attack box

Labs publish no ports. To attack them, work from inside a range:

- `vuldeploy shell` starts a throwaway container (default
  `nicolaka/netshoot`) on the admin range.
- `vuldeploy connect <container>` attaches any running container, such as
  your own Kali container, to a range. `disconnect` detaches it again.
- `vuldeploy hosts` prints `/etc/hosts` lines for the range's names. Copy them
  into the attack box if it does not use Docker's DNS.

If the attack box routes through a VPN container, allow the range subnet
(`10.250.0.0/16`) through its firewall.

## Known limitations

- Environments that need a file you create first (e.g.
  `phpmailer/CVE-2017-5223` needs `.env`) fail until you follow their README.
- Some upstream images exist for one CPU architecture only; deploys report
  the mismatch, and mystery labs replace such environments with others.
- Privileged environments can escape to the host whatever the network.
- `update` refuses to merge if the checkout has local commits or conflicting
  edits; resolve them with git.
- Jobs live in memory: restarting the container cancels running ones.

## Development

With Go 1.26 installed, use `go` directly. Without it, `scripts/go` runs the
toolchain in a container:

```bash
./scripts/go go test ./...
./scripts/go go vet ./...
./scripts/go go build -o build/vuldeploy ./cmd/vuldeploy
```

Layout: `cmd/vuldeploy` (main), `internal/cli` (commands), `internal/web`
(HTTP server, API, embedded `static/` front end: plain JS, no build step,
strict CSP), `internal/lab` (deploy engine), `internal/compose`
(compose rewriting), `internal/catalog`, `internal/store` (SQLite),
`internal/jobs`, `internal/docker`, `internal/vulhub`, `internal/config`.
