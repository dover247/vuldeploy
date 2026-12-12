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
      - "5600:5600"   # web platform
      - "5601:5601"   # labs opened in the browser (keep the same number)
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

To keep vuldeploy local, change the ports to `"127.0.0.1:5600:5600"` and
`"127.0.0.1:5601:5601"` and connect with
`ssh -L 5600:localhost:5600 -L 5601:localhost:5601 you@server`.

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

The **Help** page in the app walks through everything. In short:

- **Dashboard:** your labs, with each service's address and a countdown until
  the lab expires: start, stop, reset, extend, view logs or remove.
- **Catalog:** search by name, CVE or app, then deploy. Each environment has a
  walkthrough with your lab's addresses filled in.
- **Practice:** random labs under a codename, to identify without hints.
- **Progress:** what you have solved, your favorites and your notes.
- **Admin:** users and quotas, every user's labs, the audit log, Vulhub
  updates and disk cleanup.

**Reaching labs:** labs run on isolated networks with no published ports.
Click **Open** on a lab's card to use a web service in a new browser tab
(through port 5601). Only a lab's owner can open it.

**User limits** (changeable per user): 3 labs at a time, 2 GB of memory per
container, no internet access, and labs stop after 8 hours.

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
`lab_ttl = "4h"` or `user_max_labs = 5`, then run `docker compose restart`.

## Known limitations

- A few environments need a file you create first. Their walkthrough says
  which.
- Some images exist for one CPU architecture only.
- A browser shows one opened lab at a time: opening another switches it.
- Privileged environments can escape to the host. Users can't deploy them
  unless an admin allows it.

## License

MIT. Vulhub's environments are under their own license. The bundled Inter font is under the SIL Open Font License (`internal/web/static/inter-license.txt`).
