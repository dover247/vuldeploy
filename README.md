# vuldeploy

**Deploy real-world CVE labs from Vulhub into isolated Docker ranges, for
one person or a whole team.**

vuldeploy is a web platform and command-line tool for
[Vulhub](https://github.com/vulhub/vulhub). It deploys Vulhub's vulnerable
environments into isolated Docker networks called ranges. Each user gets
their own range, walkthroughs with their lab's addresses filled in,
practice labs and progress tracking. Admins manage users, limits and the
audit log.

> **Warning:** vuldeploy runs vulnerable software and controls Docker on its
> host. Admins effectively have root on that machine. Run it on a dedicated
> VM that is not exposed to the internet. See
> [docs/security.md](docs/security.md).
>
> vuldeploy is an independent project, not affiliated with Vulhub.

## Features

- **Catalog** of every Vulhub environment, searchable by name, app, CVE,
  tag or ID, with the walkthrough and your private notes.
- **One-click labs** on your own range network, with no published ports and
  no internet access for users' labs.
- **Mystery labs** under a codename, to practice without hints, then reveal.
- **Limits** per user: running labs, memory, CPU, processes and lab
  lifetime.
- **Admin console**: users, quotas, every range's labs, one-click
  containment of an account, Vulhub updates and image cleanup.
- **Security events** as JSON lines on standard output and in a searchable,
  exportable audit log.
- **Command line** for scripted ranges, range files and shell access to
  labs.

## Quick start

You need a Linux machine (x86-64 or ARM64) with Docker Engine and the
Compose plugin, and outbound access to GitHub and Docker Hub.

1. Create a folder and save this as `compose.yaml` in it (or download
   [the same file](compose.yaml)):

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

2. Start it:

   ```bash
   docker compose up -d
   ```

3. Within 15 minutes, open `http://your-server:5600` and create the admin
   account. If the form has closed, run `docker compose restart` and try
   again.

4. Wait a minute while vuldeploy downloads Vulhub, then deploy a lab from
   the **Catalog**.

5. Check the install:

   ```bash
   docker exec vuldeploy vuldeploy doctor
   ```

To keep vuldeploy private to the host, publish the port as
`"127.0.0.1:5600:5600"` and connect with
`ssh -L 5600:localhost:5600 you@your-server`. For HTTPS, put it behind a
reverse proxy, set `public_url` and `trusted_proxies`
([docs/security.md](docs/security.md#reverse-proxy-and-tls)). For
production, pin a version tag instead of `latest`
([docs/operations.md](docs/operations.md#versions)).

## Reaching labs

Labs publish no ports. Each lab gets an IP address and DNS names on its
range network: `vdu-<username>` for a user, `vuldeploy` for admins. Its
Dashboard card lists them. Reach labs from a container attached to the same
range, such as an attack box:

```bash
docker run -d --name attack-alice kalilinux/kali-rolling sleep infinity
docker network connect vdu-alice attack-alice
```

See [docs/operations.md](docs/operations.md#how-users-reach-their-labs).

## Default limits for users

| Limit | Default | Setting |
|---|---|---|
| Running labs at once (stopped labs do not count) | 3 | `user_max_labs` |
| Memory per container | 2 GB, no swap | `user_memory` |
| CPUs per container | 1 | `user_cpus` |
| Processes per container | 512 | `user_pids` |
| Log size per container | 3 files of 10 MB | `user_log_size` |
| Lab lifetime, then stopped | 8 hours | `lab_ttl`, `expiry_action` |
| Internet access for labs | none | (fixed) |
| Environments that weaken isolation | admins only | `user_risky_envs` |

Admins can change lab limits and memory per user. All settings are in
[docs/configuration.md](docs/configuration.md).

## Documentation

| Guide | For |
|---|---|
| [User guide](docs/user-guide.md) | Deploying labs, reaching them, mystery labs, reset, expiry and limits. |
| [Admin guide](docs/admin.md) | Users, quotas, Contain, sessions, the audit log and the System page. |
| [Installing and operating](docs/operations.md) | Install, reaching labs, versions, upgrade, backup, restore and uninstall. |
| [Configuration reference](docs/configuration.md) | Every setting with its default and meaning. |
| [Security model and hardening](docs/security.md) | What is isolated, what is not, reverse proxy and TLS, a hardening checklist and incident response. |
| [Monitoring](docs/monitoring.md) | JSON security events, event names, shipping to Loki with Alloy, alerts. |
| [Command-line reference](docs/cli.md) | Every command and option. |
| [HTTP API reference](docs/api.md) | Endpoints, authentication, cross-origin rules and errors. |
| [Troubleshooting and FAQ](docs/troubleshooting.md) | Common problems and their fixes. |

The **Docs** page in the app covers what users and admins need day to day.

## Manage

Run the `docker compose` commands in the folder with `compose.yaml`:

| Task | Command |
|---|---|
| Start, stop | `docker compose up -d`, `docker compose stop` |
| Logs and events | `docker compose logs -f` |
| Upgrade vuldeploy | Back up, then `docker compose pull && docker compose up -d` ([details](docs/operations.md#upgrade)) |
| Update Vulhub | **Admin > System > Update Vulhub**, or `docker exec vuldeploy vuldeploy update` |
| Add a user | **Admin > Users**, or `docker exec -it vuldeploy vuldeploy user add NAME` |
| Reset a password | `docker exec -it vuldeploy vuldeploy user passwd NAME` |
| Back up | [docs/operations.md](docs/operations.md#back-up) |
| Something is wrong | `docker exec vuldeploy vuldeploy doctor` |

Everything (users, progress, settings, the Vulhub copy) is in the
`vuldeploy` volume, which upgrades keep. vuldeploy starts again after a
reboot; labs come back stopped unless their environment sets a restart
policy.

## Command line

The same binary runs in the container:

```bash
alias vuldeploy='docker exec -it vuldeploy vuldeploy'
vuldeploy list -s tomcat        # search the catalog
vuldeploy up 305 --wait         # deploy by ID, path, CVE or name; ranges like 1-10
vuldeploy status                # running labs, IPs and ports
vuldeploy down 305              # remove a lab
vuldeploy --help                # everything else
```

Commands act on the admin range unless you add `--user NAME`. See
[docs/cli.md](docs/cli.md).

## Uninstall

This deletes every lab, all accounts and progress, the image and the range
networks:

```bash
docker ps -aq --filter label=vuldeploy.env | xargs -r docker rm -f -v
docker compose down --volumes --rmi all
docker network ls --format '{{.Name}}' | grep -E '^(vuldeploy$|vdu?-)' | xargs -r docker network rm
```

## Known limitations

- A few environments need a file you create first. Their walkthrough says
  which.
- Some images exist for one CPU architecture only.
- Environments that download something while starting need an admin to
  deploy them with internet access.
- Privileged environments can escape to the host. Users cannot deploy them
  unless an admin allows it.
- Behind a reverse proxy, vuldeploy sees every client as the proxy's
  address ([details](docs/security.md#reverse-proxy-and-tls)).

## Security

Report vulnerabilities in vuldeploy privately; see [SECURITY.md](SECURITY.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT. Vulhub's environments are under their own license. The bundled Inter
font is under the SIL Open Font License
(`internal/web/static/inter-license.txt`).
