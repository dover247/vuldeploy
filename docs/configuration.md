# Configuration reference

The defaults suit most installs. This page lists every setting, where
vuldeploy reads it from, and how to change it.

## Where settings come from

vuldeploy reads each setting from the first of these sources that has a
value:

1. A command-line option (only `--config`, `--vulhub-dir`, `--network`,
   `--state-dir` and `serve --listen` exist).
2. An environment variable named `VULDEPLOY_<KEY>` in upper case, for
   example `VULDEPLOY_LAB_TTL`. An empty variable counts as not set.
3. The config file.
4. The built-in default.

In the Docker image the config file is `/data/config.toml`. Outside a
container it is `$XDG_CONFIG_HOME/vuldeploy/config.toml`
(`~/.config/vuldeploy/config.toml`), or the path in `VULDEPLOY_CONFIG`.

The image sets three variables, so these settings show `environment` as
their source:

| Variable | Value |
|---|---|
| `VULDEPLOY_STATE_DIR` | `/data` |
| `VULDEPLOY_CONFIG` | `/data/config.toml` |
| `VULDEPLOY_VULHUB_DIR` | `/data/vulhub` |

To see the effective value of every setting and its source:

```bash
docker exec vuldeploy vuldeploy config
```

Admins see the same table on **Admin > System > Settings** in the web app.

## Change a setting

Settings are read when vuldeploy starts. To change one:

1. Write a commented template if the file does not exist yet:

   ```bash
   docker exec vuldeploy vuldeploy config --init
   ```

2. Edit the file:

   ```bash
   docker exec -it vuldeploy vi /data/config.toml
   ```

   Uncomment a line and change its value, for example `lab_ttl = "4h"`.

3. Restart the container from the folder with `compose.yaml`:

   ```bash
   docker compose restart
   ```

4. Check the new value with `docker exec vuldeploy vuldeploy config`.

vuldeploy refuses to start if the file has an unknown key or a value of the
wrong type, and names the key in its error (`docker compose logs`). Keys of
older versions (`lab_listen`, `shell_image`) are accepted and ignored.

You can also set values in `compose.yaml`, which keeps them with the rest
of your deployment:

```yaml
services:
  vuldeploy:
    environment:
      VULDEPLOY_LAB_TTL: "4h"
      VULDEPLOY_USER_MAX_LABS: "5"
      VULDEPLOY_PUBLIC_URL: "https://lab.example.com"
```

Apply it with `docker compose up -d`. Environment variables take precedence
over the config file.

## Settings

Value formats:

- **Memory size**: a number with an optional `b`, `k`, `m` or `g` suffix,
  at least `6m`, for example `512m` or `2g`.
- **Duration**: a Go duration such as `30m`, `8h` or `1h30m`, or a number
  of days such as `1d` or `30d` (`lab_ttl`, `session_idle` and
  `audit_retention` alike). `0` turns the limit off.
- **Boolean**: `true` or `false` in the file. Environment variables also
  accept `1`, `0`, `yes`, `no`, `on` and `off`.
- **Address list**: a TOML array of addresses and networks, such as
  `["172.16.0.0/12", "10.0.0.5"]`. In an environment variable, separate
  them with commas.

### Web platform

| Setting | Default | Meaning |
|---|---|---|
| `listen` | `0.0.0.0:5600` | Address and port the web server listens on. `vuldeploy serve --listen` overrides it. The image's health check (`vuldeploy healthcheck`) reads this setting, so set it in the config file or `VULDEPLOY_LISTEN` rather than with `--listen`, and publish the same port in `compose.yaml`. |
| `public_url` | (empty) | The address people use to open vuldeploy, such as `https://lab.example.com`. It is printed at startup. When it starts with `https://`, session cookies get the `Secure` flag and responses carry `Strict-Transport-Security`. Set it whenever vuldeploy is behind an HTTPS reverse proxy. Without it, `Secure` and HSTS are still used for requests over TLS or from a trusted proxy that sends `X-Forwarded-Proto: https`. |
| `trusted_proxies` | (empty) | Reverse proxies whose forwarding headers are believed, as an address list. When a request's TCP peer is in this list, vuldeploy takes the client's address from `X-Forwarded-For` (the right-most address that is not itself a trusted proxy) or else `X-Real-IP`, and treats the request as HTTPS when `X-Forwarded-Proto` is `https`. The client address is used for the login lockout, events, the audit log and session checks. From any other peer these headers are ignored. Empty means no proxy: the TCP peer is the client. List only your proxies, and make sure clients cannot reach vuldeploy around them. |
| `session_idle` | `12h` | A login that is not used for this long ends. `0` means never. Every login also ends 7 days after it started, whatever this setting says. |
| `audit_retention` | `365d` | Audit log events older than this are deleted, once at startup and then once a day. `0` keeps them forever. |

### Limits for users

These apply to accounts with the `user` role. Admins have no lab limit and
no expiry, their memory limit is `memory`, and they have no process, CPU
or log size limit.

| Setting | Default | Meaning |
|---|---|---|
| `user_max_labs` | `3` | Running labs a user may have at once. Stopped labs do not count. `0` means unlimited. Admins can override it per user. |
| `user_memory` | `2g` | Memory limit forced on every container of a user's lab. It replaces any limit the environment sets, and swap is turned off. Admins can override it per user. With an empty value vuldeploy forces no memory limit. |
| `user_cpus` | `1.0` | CPUs per container of a user's lab. `0` means no limit. Can be a number or a string in the file. |
| `user_pids` | `512` | Processes per container of a user's lab. `0` means no limit. |
| `user_log_size` | `10m` | Log rotation for every container of a user's lab: Docker's `json-file` driver keeps 3 files of at most this size (a number with a `k`, `m` or `g` suffix). It replaces the environment's own logging settings, and applies to labs deployed or reset after the change. `0` turns rotation off. |
| `lab_ttl` | `8h` | Lifetime of a user's lab. When it ends, the lab is stopped or removed (see `expiry_action`). `0` means labs never expire. It is also the longest a user can extend a lab by. |
| `expiry_action` | `stop` | What happens to an expired lab: `stop` keeps it with its data, so the user can start it again; `remove` deletes it with its data. |
| `user_risky_envs` | `false` | Let users deploy environments that weaken isolation (privileged mode, added capabilities, host namespaces, devices, host paths, external networks and the like). Such labs can take over the host. Leave this off unless every user is trusted with root on the host. |
| `min_free_memory_mb` | `1024` | Users cannot deploy, or start mystery labs, while the host has less free memory than this (in MiB). `0` turns the check off. Admins are not limited. |

### Deployments

| Setting | Default | Meaning |
|---|---|---|
| `memory` | (empty) | Memory limit per container for admin and command-line deploys, used when the environment sets none. Empty means no limit. Admins can choose another value per deploy. |
| `egress` | `false` | Default for admin and command-line deploys: whether a lab's own networks can reach the internet. Users' labs never have internet access. |
| `jobs` | `4` | How many background jobs run at once in the web platform (each user's jobs still run one at a time), and how many environments `vuldeploy up` and `apply` deploy in parallel. At least `1`. |

### Ranges and storage

| Setting | Default | Meaning |
|---|---|---|
| `network` | `vuldeploy` | Name of the admin range network, shared by all admins and the command line. Letters, digits, `.`, `-` and `_`. |
| `subnet` | `10.250.0.0/20` | Subnet of the admin range when vuldeploy creates it. With the default, vuldeploy picks the next free `/20` in `10.250.0.0/16` if this one is taken; a value you set is used as is. User ranges always get a free `/24` from `10.250.0.0/16`. |
| `vulhub_dir` | `~/.local/share/vuldeploy/vulhub` (image: `/data/vulhub`) | The Vulhub checkout used as the catalog. vuldeploy clones it on first start if the folder is missing or empty. |
| `vulhub_repo` | `https://github.com/vulhub/vulhub.git` | Repository cloned into `vulhub_dir` when it is missing or empty. |
| `state_dir` | `~/.local/state/vuldeploy` (image: `/data`) | Database, generated Compose files, each lab's copy of its environment, and the ID map. In a container it must be on a volume or bind mount, because the host's Docker daemon mounts lab files from it. |

Network addresses: all range networks come from `10.250.0.0/16`. If your
LAN or VPN uses addresses in that block, set `subnet` to a free range
before the first deploy, and be aware that user ranges still use
`10.250.0.0/16`. vuldeploy only checks for overlaps with other Docker
networks, not with host routes.

## Example config file

```toml
# /data/config.toml
public_url = "https://lab.example.com"
session_idle = "4h"

user_max_labs = 5
user_memory = "1g"
user_cpus = 0.5
lab_ttl = "4h"
expiry_action = "remove"

audit_retention = "180d"

# Behind Traefik or nginx on a Docker network
trusted_proxies = ["172.16.0.0/12"]
```

## Range files (command line)

`vuldeploy apply FILE` makes a range match a TOML file. The file has one
`[range]` table:

| Key | Meaning |
|---|---|
| `environments` | List of IDs, paths, CVE IDs, aliases or ID ranges, such as `["gotenberg/CVE-2026-40281", "35-36", 106]`. |
| `egress` | `true` or `false`. Overrides the `egress` setting unless `--egress` or `--no-egress` is given. |
| `memory` | Memory limit per container. Overrides `memory` unless `--memory` is given. |
| `network` | Admin range network to use, unless `--network` or `VULDEPLOY_NETWORK` is set. Ignored with `--user`. |

See [cli.md](cli.md#apply-file) for the command.
