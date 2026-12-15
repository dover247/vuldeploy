# vuldeploy

**Spin up hundreds of real-world CVE labs in isolated Docker ranges, one click each.**

vuldeploy is a web platform and command-line tool for
[Vulhub](https://github.com/vulhub/vulhub). It deploys any of Vulhub's 330+
vulnerable environments into isolated Docker networks ("ranges"). Every user
gets their own range, walkthroughs, progress tracking and practice labs.
Admins manage users and quotas.

> **Warning:** vuldeploy runs vulnerable software and controls Docker on its
> host. Admins effectively have root on that machine. Use a dedicated VM that
> is not exposed to the internet. See [SECURITY.md](SECURITY.md).
>
> vuldeploy is an independent project, not affiliated with Vulhub.

## Install

On a Linux x86-64 machine with Docker, save this as `compose.yaml` in a new
folder (or download [the same file](compose.yaml)):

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

Then start it:

```bash
docker compose up -d
```

Open **http://your-server:5600** and create the admin account. The setup page
is open for 15 minutes after the start; if it closes, run
`docker compose restart`.

To keep vuldeploy local, change the port to `"127.0.0.1:5600:5600"` and
connect with `ssh -L 5600:localhost:5600 you@server`.

## Manage

Run the `docker compose` commands in the folder with `compose.yaml`:

| Task | Command |
|---|---|
| Start / stop | `docker compose up -d` / `docker compose stop` |
| Logs | `docker compose logs -f` |
| Update vuldeploy | `docker compose pull && docker compose up -d` |
| Update Vulhub | Admin → System → Update, or `docker exec vuldeploy vuldeploy update` |
| Add a user | Admin → Users, or `docker exec -it vuldeploy vuldeploy user add NAME` |
| Reset a password | `docker exec -it vuldeploy vuldeploy user passwd NAME` |
| Start labs after a reboot | Dashboard → Start, or `docker exec vuldeploy vuldeploy start --all` |
| Something is wrong | `docker exec vuldeploy vuldeploy doctor` |

Everything (users, progress, settings, the Vulhub copy) is in the `vuldeploy`
volume, which updates keep. vuldeploy restarts on its own after a reboot;
labs come back stopped.

## Uninstall

```bash
docker ps -aq --filter label=vuldeploy.env | xargs -r docker rm -f -v
docker compose down --volumes --rmi all
docker network ls --format '{{.Name}}' | grep -E '^(vuldeploy$|vdu?-)' | xargs -r docker network rm
```

## Using it

The **Docs** page in the app covers everything. In short:

- **Dashboard:** your labs, with each service's address and a countdown until
  the lab expires: start, stop, reset, extend, view logs or remove.
- **Catalog:** search by name, CVE or app, then deploy. Each environment has a
  walkthrough with your lab's addresses filled in.
- **Practice:** random labs under a codename, to identify without hints.
- **Progress:** what you have solved, your favorites and your notes.
- **Admin:** users and quotas, every user's labs, the audit log, Vulhub
  updates and disk cleanup.

**Reaching labs:** labs run on isolated range networks with no published
ports. Their cards list each service's IP and range name; reach them from a
machine attached to the range (for example an attack container you run on
the `vuldeploy` network, or `vdu-<user>` for a user).

**User limits** (changeable per user): 3 running labs at a time (stopped labs
don't count), 2 GB of memory, 1 CPU and 512 processes per container, no
internet access, and labs stop after 8 hours. Environments that weaken
isolation (privileged mode, host namespaces, host paths, devices) are for
admins only.

**Security events:** every login, denial and action is written to the audit
log (Audit log page, with filters and JSONL export) and to the container's
output as one JSON line each, ready for Loki or any log collector.

## Command line

The same tool runs in the container:

```bash
alias vuldeploy='docker exec -it vuldeploy vuldeploy'
vuldeploy list -s tomcat        # search the catalog
vuldeploy up 305 --wait         # deploy by ID, path, CVE or name; ranges like 1-10
vuldeploy status                # running labs, IPs and ports
vuldeploy down 305              # remove a lab
vuldeploy --help                # everything else
```

## Configuration

The defaults suit most setups. `vuldeploy config` shows every setting and
where its value comes from. To change one, add it to `/data/config.toml`
(`docker exec -it vuldeploy vi /data/config.toml`), for example
`lab_ttl = "4h"`, `user_max_labs = 5`, `user_cpus = "2"` or
`session_idle = "4h"`, then run `docker compose restart`.

## Known limitations

- A few environments need a file you create first. Their walkthrough says
  which.
- Some images exist for one CPU architecture only.
- Privileged environments can escape to the host. Users can't deploy them
  unless an admin allows it.

## License

MIT. Vulhub's environments are under their own license. The bundled Inter font is under the SIL Open Font License (`internal/web/static/inter-license.txt`).
