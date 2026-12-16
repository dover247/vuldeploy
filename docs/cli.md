# Command-line reference

The `vuldeploy` binary is both the web server and a command-line tool. In
the Docker image, run it with `docker exec` from the host:

```bash
docker exec -it vuldeploy vuldeploy --help
alias vuldeploy='docker exec -it vuldeploy vuldeploy'   # optional
```

The examples below assume the alias. Inside the container (`docker exec -it
vuldeploy bash`) tab completion works.

Anyone who can run these commands controls Docker on the host. See
[security.md](security.md).

## How the command line differs from the web app

- Commands act on the **admin range** (`vuldeploy` by default). Add
  `--user NAME` to act on a web user's range (`vdu-NAME`).
- Deploys on the admin range have no quota or expiry. With `--user`, a
  deploy (`up`, `apply`, `random`) must name an existing account that is not
  an admin, and gets the same limits as when that user deploys on the web:
  memory, CPU and process caps on every container, no internet access
  (`--egress` is refused), no environments that weaken isolation unless
  `user_risky_envs` is on, and expiry after `lab_ttl`. `start` and `reset`
  give an expiring lab its owner's `lab_ttl` again. The running-lab limit
  and the free-memory check apply on the web only.
- Command-line actions are recorded in the audit log with the same event
  names and results as the web (`lab.deploy`, `lab.remove`, `range.destroy`,
  `user.create`, `user.role_change`, ...), with the actor `cli:<unix user>`
  (or `cli`). The JSON event line is also written to standard error when
  that is not a terminal, or with `-v`; never with `-q`.

## Naming environments and labs

Wherever a command takes `ENV`, you can give:

- an ID from `vuldeploy list`, such as `106` or `#106`;
- a path, such as `gotenberg/CVE-2026-40281`;
- a CVE ID;
- an alias, such as `gotenberg-cve-2026-40281`;
- a directory name, if it is unique.

Give several separated by spaces or commas, or ID ranges such as `1-10` or
`1-3,7`. IDs are stable: they are stored in the state directory, and new
environments get the next free IDs.

Commands that act on deployed labs also accept a lab's alias or Compose
project name. Name a mystery lab by its alias (`mystery-1a2b`).

## Global options

| Option | Meaning |
|---|---|
| `--config FILE` | Config file (env `VULDEPLOY_CONFIG`). |
| `--vulhub-dir DIR` | Vulhub checkout (env `VULDEPLOY_VULHUB_DIR`). |
| `--network NAME` | Admin range network (env `VULDEPLOY_NETWORK`). |
| `--state-dir DIR` | State directory (env `VULDEPLOY_STATE_DIR`). |
| `--user NAME` | Act on this web user's range instead of the admin range. |
| `-q`, `--quiet` | Only print results, errors and warnings. |
| `-v`, `--verbose` | Print the `docker` commands being run. |
| `--version` | Print the version. |
| `-h`, `--help` | Help for any command. |

## Exit status

| Status | Meaning |
|---|---|
| `0` | Success. |
| `1` | An error, or some of several items failed. |
| `2` | Wrong usage (unknown command or option, missing argument). |
| `130` | Interrupted. |

Commands that would act on more than 10 environments, or remove every lab,
ask for confirmation. Without a terminal they refuse unless you add `-y`.

## Catalog

### list

List environments.

```bash
vuldeploy list -s tomcat
vuldeploy list -t rce --json
```

| Option | Meaning |
|---|---|
| `-s`, `--search TEXT` | Match text in name, path, app or CVE ID. |
| `-t`, `--tag TAG` | Only environments with this tag, such as `rce`. |
| `-a`, `--app APP` | Only environments whose app name contains APP. |
| `--deployed` | Only environments deployed on the range. |
| `--new` | Only environments added by the last update. |
| `--json` | Print JSON. |

### tags

List tags with environment counts. `--json` prints JSON.

### info ENV

Show an environment's services, ports, isolation warnings and whether it is
deployed. `--json` prints JSON.

### readme ENV

Print an environment's walkthrough. Addresses such as `your-ip:8080` are
rewritten to the deployed lab's IP and port, or to its name on the range if
it is not deployed. `--raw` prints the original.

### update

Pull the latest Vulhub changes (a fast-forward of the checkout) and report
new, changed and removed environments. Clones Vulhub first if the folder is
missing. Running labs are not touched; redeploy changed ones with `reset`.

| Option | Meaning |
|---|---|
| `--check` | Only show what an update would bring. |
| `--url URL` | Repository to clone if the checkout is missing (default: `vulhub_repo`). |
| `--json` | Print JSON. |

## Range

### init

Create the range network. Ranges are created automatically on the first
deploy, so you rarely need this.

| Option | Meaning |
|---|---|
| `--subnet CIDR` | Subnet to use (default: from config, else the next free one). |
| `--egress` | Create the range network with internet access. Range networks are internal by default. |

### up ENV...

Deploy environments. Creates the range network first if needed.

```bash
vuldeploy up 305 --wait
vuldeploy up 1-10 -j 2 -y
vuldeploy --user alice up tomcat/CVE-2017-12615
```

| Option | Meaning |
|---|---|
| `--egress` / `--no-egress` | Let the labs' own networks reach the internet, or not (default: the `egress` setting). `--egress` is refused with `--user`: user ranges stay offline. |
| `--memory SIZE` | Memory limit per container, such as `2g`. With `--user`, at most the user's memory quota. |
| `--wait` | Wait until containers are running or healthy. |
| `-j`, `--jobs N` | Deploy N environments in parallel (default: the `jobs` setting). |
| `-y`, `--yes` | Do not ask for confirmation. |

### down [ENV...]

Remove labs with their volumes.

| Option | Meaning |
|---|---|
| `--all` | Remove every lab on the range. |
| `--keep-volumes` | Keep named volumes. |
| `-y`, `--yes` | Do not ask for confirmation. |

### stop / start [ENV...]

Stop labs without removing them, or start stopped labs. `--all` acts on
every lab on the range.

### reset [ENV...]

Remove labs with their volumes and deploy them again with the same alias and
options. Takes `--all`, `--egress`/`--no-egress`, `--memory`, `--wait` and
`-y`.

### status

Show labs, their services, state, IP, alias and ports.

| Option | Meaning |
|---|---|
| `-A`, `--all-ranges` | Show the labs of every range. |
| `--json` | Print JSON. |

### hosts

Print `/etc/hosts` lines for the range's labs, for machines that do not use
Docker's DNS.

### apply FILE

Make the range match a range file (see
[configuration.md](configuration.md#range-files-command-line)). Labs already
deployed are updated in place. Mystery labs are never removed.

```toml
[range]
egress = false
memory = "2g"
environments = ["gotenberg/CVE-2026-40281", "35-36", 106]
```

| Option | Meaning |
|---|---|
| `--dry-run` | Show what would change and exit. |
| `--prune` | Also remove labs not listed in the file. |
| `--egress` / `--no-egress`, `--memory`, `--wait`, `-j`, `-y` | As for `up`. |

### destroy

Remove every lab on the range and the range network. `-y` skips the
confirmation.

## Practice

### random

Deploy random environments as mystery labs named `mystery-XXXX`. `status`
shows only their alias and ports. Environments that fail to start are
replaced by others.

```bash
vuldeploy random -t rce -n 3
```

| Option | Meaning |
|---|---|
| `-n`, `--count N` | Number of labs (default 1). |
| `-t`, `-a`, `-s` | Filter the candidates by tag, app or text, as for `list`. |
| `--egress` / `--no-egress`, `--memory`, `--wait`, `-y` | As for `up`. |

### reveal [ALIAS...]

Show which environment a mystery lab is. `--all` reveals every mystery lab
on the range; `--json` prints JSON.

## Access

### exec ENV [-- COMMAND...]

Open a shell in a lab's main container (bash if present, else sh), or run a
command there.

```bash
vuldeploy exec 106
vuldeploy exec 106 -- ls -l /tmp
vuldeploy exec 305 --service tomcat -u root
```

| Option | Meaning |
|---|---|
| `--service NAME` | Service to enter (default: the main one). |
| `-u`, `--user-name USER` | User to run as inside the container. |

### logs ENV

Show a lab's logs.

| Option | Meaning |
|---|---|
| `-f`, `--follow` | Keep following new output. |
| `-n`, `--tail N` | Lines from the end of each log (default 100). |
| `--timestamps` | Show timestamps. |
| `--service NAME` | Only this service. |

## Web platform

### serve

Run the web platform. Clones Vulhub in the background if the checkout is
missing or empty. This is the image's default command. `--listen ADDR`
overrides the `listen` setting.

### user

Manage web accounts. Usernames are 1 to 20 lowercase letters, digits or
`-`, starting with a letter or digit. Passwords are 12 to 72 characters, not a common password and not containing the username.

| Command | Meaning |
|---|---|
| `user add NAME [--admin] [--password-stdin]` | Create a user, or an admin with `--admin`. Asks for the password twice unless `--password-stdin` is given. |
| `user list [--json]` | List users with role, state, range, quota and last login. |
| `user passwd NAME [--password-stdin]` | Set a password. The user's sessions end. |
| `user set NAME [options]` | Change role, state or quota (below). |
| `user rm NAME [-y] [--keep-labs]` | Delete a user, their progress and notes, and remove their labs and range network. `--keep-labs` leaves the labs. Labs an admin deployed on the shared admin range are always kept. |

`user set` options:

| Option | Meaning |
|---|---|
| `--role admin\|user` | Change the role. |
| `--max-labs N` | Running labs at a time. `0` means unlimited, `-1` returns to the default. |
| `--memory SIZE` | Memory per container, such as `1g`. `default` returns to the default. |
| `--enable` / `--disable` | Allow logging in again, or block it and end the user's sessions. |

The last enabled admin cannot be demoted, disabled or deleted. An update
is checked first and applied whole or not at all. `user add` refuses a name
whose range (`vdu-NAME`) still has labs of a deleted account; remove them
with `vuldeploy --user NAME destroy` first.

```bash
vuldeploy user add alice
echo 'a-long-password' | vuldeploy user add bob --password-stdin
vuldeploy user set bob --max-labs 5 --memory 1g
vuldeploy user set eve --disable
```

`--password-stdin` with `docker exec` needs `-i` (not `-t`):
`echo 'a-long-password' | docker exec -i vuldeploy vuldeploy user add bob --password-stdin`.

### audit

Show the newest audit events (web and command line), printed oldest first,
with the filters of the web Audit log page.

| Option | Meaning |
|---|---|
| `--for USER` | Only events by this actor, as logged: a username, `cli:NAME`, `system`. |
| `--action NAME` | Only this event name, exact, such as `auth.login` (see [monitoring.md](monitoring.md#event-names)). |
| `--ip ADDR` | Only events from this client address. |
| `--result R` | Only `success`, `failure` or `denied`. |
| `--target TEXT` | Only events whose target contains TEXT. |
| `--since T`, `--until T` | Only events at or after, or at or before, T: Unix seconds, RFC 3339 (`2026-12-01T00:00:00Z`) or an age such as `24h` or `7d`. |
| `-n`, `--limit N` | Number of events (default 50, at most 500). |
| `--json` | Print the events as a JSON array. |
| `--jsonl` | Export every matching event as JSON lines, oldest first (like **Export** on the web). |

```bash
vuldeploy audit --action auth.login --result failure --since 24h
vuldeploy audit --for alice --since 2026-12-01T00:00:00Z --jsonl > alice.jsonl
```

## Maintenance

### doctor

Check Docker, the Compose plugin, the Vulhub checkout, the data volume, the
state directory, free memory and accounts. Each failed check prints a fix.
Exits with status 1 if a check fails.

### healthcheck

Call `/healthz` on the address in the `listen` setting and exit 0 if the
web platform answers. The image's Docker health check runs it.

### pull ENV...

Download environments' images ahead of time. `-j N` pulls N in parallel.

### prune

Remove `vulhub/*` images, and images built for labs, that no container uses.
Other images are not touched. `--dry-run` only lists them; `-y` skips the
confirmation.

### config

Show every setting, its value and where it comes from.

| Option | Meaning |
|---|---|
| `--init` | Write a commented config file template. |
| `--force` | With `--init`, overwrite an existing file. |
| `--path` | Print the config file path. |
| `--json` | Print JSON. |

### completion

Print a shell completion script (`bash`, `zsh`, `fish`, `powershell`). The
image already installs bash completion.
