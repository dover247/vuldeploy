# Installing and operating vuldeploy

This page is for the person who runs the vuldeploy host: install, reaching
labs, upgrades, backups, restores and removal. For settings see
[configuration.md](configuration.md); for hardening see
[security.md](security.md).

## Prerequisites

- A Linux machine or VM, x86-64 (`amd64`) or ARM64, used only for
  vuldeploy. It runs vulnerable software and vuldeploy has root on it
  through Docker.
- Docker Engine with the Compose plugin for `docker compose` on the host.
  The vuldeploy image brings its own Docker CLI and Compose plugin, which
  it uses through the mounted socket.
- Outbound access to GitHub (to clone Vulhub) and Docker Hub (for the
  vuldeploy image and lab images).
- Enough resources for the labs you plan to run. vuldeploy itself is small;
  labs are not. By default each container of a user's lab may use 2 GB of
  memory and one CPU, and each user may run 3 labs. Vulhub images are often
  several hundred MB to a few GB each. As a starting point, plan 4 GB of
  memory and 50 GB of free disk, and more for several users.
- Some environments only have images for one architecture. On ARM64 hosts
  more environments fail to start.

## Install

1. Create a folder and save this as `compose.yaml` in it (it is the
   repository's [compose.yaml](../compose.yaml)):

   ```yaml
   services:
     vuldeploy:
       image: thescriptkid22/vuldeploy:latest
       container_name: vuldeploy
       restart: unless-stopped
       ports:
         - "5600:5600"
       volumes:
         - /var/run/docker.sock:/var/run/docker.sock
         - vuldeploy:/data

   volumes:
     vuldeploy:
       name: vuldeploy
   ```

   For production, replace `latest` with a version tag (see
   [Versions](#versions)), and consider `"127.0.0.1:5600:5600"` so only the
   host can reach it (see [security.md](security.md#reverse-proxy-and-tls)).

2. Start it:

   ```bash
   docker compose up -d
   ```

3. Within 15 minutes, open `http://your-server:5600` and create the admin
   account. The form closes after 15 minutes; `docker compose restart`
   opens it again. You can also create the admin from the command line:
   `docker exec -it vuldeploy vuldeploy user add admin --admin`.

4. Wait for the catalog. On the first start vuldeploy clones Vulhub into the
   volume, which takes a minute or two; the catalog says "Vulhub is still
   downloading" until then.

5. Check the install:

   ```bash
   docker exec vuldeploy vuldeploy doctor
   ```

   Every line should read `ok`. A `FAIL` line comes with the fix.

6. Create user accounts on **Admin > Users**, and decide how users reach
   their labs (next section).

### What the compose file does

| Part | Why |
|---|---|
| `/var/run/docker.sock` | vuldeploy creates networks and labs through the host's Docker. |
| `vuldeploy:/data` | Users, progress, settings, generated lab files and the Vulhub checkout. Labs mount files from it, so it must be a volume or bind mount, not the container's own filesystem. |
| `restart: unless-stopped` | vuldeploy starts again after a reboot. |
| Port `5600` | The web app. Labs publish no ports. |

Without Compose, the same container is:

```bash
docker run -d --name vuldeploy --restart unless-stopped -p 5600:5600 \
  -v /var/run/docker.sock:/var/run/docker.sock -v vuldeploy:/data \
  thescriptkid22/vuldeploy:latest
```

## How users reach their labs

Labs publish no ports on the host. Each lab gets an IP address and DNS
names on its range network: `vuldeploy` for admins, `vdu-<username>` for
each user. A lab's main service answers to the lab's alias (such as
`tomcat-cve-2017-12615`), and every service with ports to
`<service>.<alias>`. The Dashboard lists them on each lab's card.

To reach labs, attach a machine to the range, usually a container with the
user's tools (an "attack box"):

```bash
# The range network exists after the user's first deploy.
docker run -d --name attack-alice --hostname attack-alice \
  kalilinux/kali-rolling sleep infinity
docker network connect vdu-alice attack-alice
docker exec -it attack-alice bash
```

The box can then use the IPs and names from the Dashboard. In this example
the box keeps Docker's default network too, so it can install tools from
the internet. Range networks are internal: a box attached only to a range
has no internet access. How users get into their box (SSH, a web desktop,
`docker exec` by an admin) is up to you. Give each user their own box on
their own range: anything attached to a range can reach every lab on it.

For tools that do not use Docker's DNS, **Copy hosts** on the Dashboard
(or `vuldeploy --user alice hosts`) gives `/etc/hosts` lines.

## Day-to-day commands

Run these in the folder with `compose.yaml`:

| Task | Command |
|---|---|
| Start, stop | `docker compose up -d`, `docker compose stop` |
| Restart (applies config changes) | `docker compose restart` |
| Status and health | `docker compose ps` |
| Follow events and messages | `docker compose logs -f` |
| Check the install | `docker exec vuldeploy vuldeploy doctor` |
| Show settings | `docker exec vuldeploy vuldeploy config` |
| Update Vulhub | **Admin > System > Update Vulhub**, or `docker exec vuldeploy vuldeploy update` |
| Free disk space | **Admin > System > Remove unused images**, or `docker exec -it vuldeploy vuldeploy prune` |
| Start admin labs after a reboot | `docker exec vuldeploy vuldeploy start --all` |

Stopping vuldeploy does not stop labs; they are independent containers.
While vuldeploy is stopped, labs do not expire, and queued jobs are lost.

After a host reboot, vuldeploy starts again. Labs come back stopped, unless
their Vulhub environment sets a restart policy. Users start theirs from the
Dashboard.

## Versions

Images are published to Docker Hub as `thescriptkid22/vuldeploy` for
`linux/amd64` and `linux/arm64`, with these tags for each release `vX.Y.Z`:

| Tag | Follows |
|---|---|
| `X.Y.Z`, such as `1.6.3` | Exactly that release. |
| `X.Y`, such as `1.6` | The latest patch release of 1.6. |
| `latest` | The latest release. |

Pin `X.Y` or `X.Y.Z` in `compose.yaml` so that `docker compose pull` does not
bring a new minor version unannounced. The running version is shown on
**Admin > System**, in the sidebar, and by `docker exec vuldeploy vuldeploy
--version`.

The HTTP API and the command line are not versioned separately; check the
release notes before upgrading scripts that use them.

## Upgrade

1. Read the release notes for the versions between yours and the new one.
2. Back up the volume ([Back up](#back-up)). The database is upgraded
   automatically on start, and older versions may not read it afterwards.
3. Pick a time when nobody is deploying. Jobs are kept in memory: on
   shutdown, queued jobs are cancelled and running ones are cancelled and
   given 8 seconds to record what they started, so a lab a cancelled deploy
   started still appears on the dashboard and expires. Admins can list everyone's
   jobs with `GET /api/jobs?all=1` ([api.md](api.md#jobs-1)).
4. Change the tag in `compose.yaml` if you pin one, then:

   ```bash
   docker compose pull
   docker compose up -d
   docker exec vuldeploy vuldeploy doctor
   ```

Labs keep running during the upgrade. Users are not logged out.

To roll back, restore the backup you made in step 2 and start the previous
tag.

### Notes for older installs

- Settings `lab_listen` and `shell_image` from older versions are accepted
  and ignored. Remove them from `config.toml`, and remove any published port
  other than 5600 from older compose files: labs are only reached on their
  range network.
- Before 1.6.1, vuldeploy attached its own container to range networks.
  Later versions detach it when they remove a range.

## Back up

Everything vuldeploy needs is in the `vuldeploy` volume:

| Path in `/data` | Contents |
|---|---|
| `vuldeploy.db` (and `-wal`, `-shm`) | Users, sessions, lab owners and expiry, progress, notes, audit log. |
| `config.toml` | Settings, if you created it. |
| `ids.json` | The environment ID map, so IDs stay the same. |
| `last-update.json` | What the last Vulhub update added and changed. |
| `vd-*`, `vdu-*` | Each lab's generated Compose file and its copy of the environment. |
| `vulhub/` | The Vulhub checkout. It can be cloned again. |

Lab data in Docker volumes is not part of the backup: labs are meant to be
reset.

The database uses SQLite's write-ahead log, so stop vuldeploy for a
consistent copy. Labs keep running meanwhile.

```bash
cd /path/to/compose-folder
docker compose stop
docker run --rm -v vuldeploy:/data:ro -v "$PWD":/backup alpine \
  tar czf /backup/vuldeploy-$(date +%F).tar.gz -C /data .
docker compose start
```

To keep the archive small, add `--exclude=./vulhub`; vuldeploy clones Vulhub
again on the next start if the folder is missing.

The archive holds password hashes, session hashes and the audit log. Store
it like any other credential store.

## Restore

1. Stop vuldeploy and empty the volume:

   ```bash
   cd /path/to/compose-folder
   docker compose stop
   docker run --rm -v vuldeploy:/data alpine find /data -mindepth 1 -delete
   ```

2. Unpack the archive into it:

   ```bash
   docker run --rm -v vuldeploy:/data -v "$PWD":/backup alpine \
     tar xzf /backup/vuldeploy-2026-12-15.tar.gz -C /data
   ```

3. Start vuldeploy and check it:

   ```bash
   docker compose start
   docker exec vuldeploy vuldeploy doctor
   ```

Labs that were running stay as they are. Reset any lab whose files changed
since the backup. On a new host, no labs exist yet; users deploy them again
and their progress, notes and accounts are kept.

To move vuldeploy to another host, back up on the old host, install on the
new one with the same `compose.yaml`, then restore before creating any
account.

## Uninstall

Run these in the folder with `compose.yaml`. They delete every lab, the
`vuldeploy` volume with all accounts and progress, the image and the range
networks:

```bash
docker ps -aq --filter label=vuldeploy.env | xargs -r docker rm -f -v
docker compose down --volumes --rmi all
docker network ls --format '{{.Name}}' | grep -E '^(vuldeploy$|vdu?-)' | xargs -r docker network rm
```

Lab images stay. Remove them with `docker image prune -a` if nothing else on
the host needs its unused images.

## Health check

The image has a Docker health check that runs `vuldeploy healthcheck`
every 30 seconds. It calls `GET /healthz` on the address in the `listen`
setting (a wildcard address such as `0.0.0.0` is reached on `127.0.0.1`). `docker compose ps` shows `healthy` once the web server answers.
The check does not cover Docker access or the catalog; use `vuldeploy
doctor` for those.
