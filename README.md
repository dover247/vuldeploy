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

On a Linux x86-64 machine with Docker:

```bash
docker run -d --name vuldeploy --restart unless-stopped \
  -p 5600:5600 -p 5601:5601 \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v vuldeploy:/data \
  thescriptkid22/vuldeploy
```

Open **http://your-server:5600** and create the admin account. The setup page
is open for 15 minutes after the start; if it closes, run
`docker restart vuldeploy`.

Port 5600 is the web platform and 5601 opens labs in the browser. To keep
them local, use `-p 127.0.0.1:5600:5600 -p 127.0.0.1:5601:5601` and connect
with `ssh -L 5600:localhost:5600 -L 5601:localhost:5601 you@server`.
Prefer Compose? [compose.yaml](compose.yaml) does the same.

## Manage

| Task | Command |
|---|---|
| Start / stop | `docker start vuldeploy` / `docker stop vuldeploy` |
| Logs | `docker logs -f vuldeploy` |
| Update vuldeploy | `docker pull thescriptkid22/vuldeploy && docker rm -f vuldeploy`, then the install command again |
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
docker rm -f vuldeploy && docker volume rm vuldeploy
docker network ls --format '{{.Name}}' | grep -E '^(vuldeploy$|vdu?-)' | xargs -r docker network rm
docker image rm thescriptkid22/vuldeploy
```

## Using it

- **Dashboard:** your running labs, with each service's IP and port (click to
  copy) and a countdown until the lab expires. From here you can start, stop,
  reset, extend, view logs or remove a lab.
- **Catalog:** search by name, CVE or app, then deploy. Each environment opens
  a walkthrough with your lab's real addresses filled in.
- **Practice:** random labs under a codename, to identify without hints.
- **Progress:** what you have solved, your favorites and your notes.
- **Admin:** users and quotas, every user's labs, the audit log, Vulhub
  updates and disk cleanup.

Press **Ctrl K** anywhere to jump to a page, lab or environment.

**Reaching labs:** click **Open** on a lab's card to use it in a new browser
tab (through port 5601). For other tools, work from inside the range, with
the alias from [Command line](#command-line):

- `vuldeploy shell` opens a toolbox container on the range.
- `vuldeploy connect <container>` attaches your own container, such as Kali,
  to the range.

**User limits** (changeable per user):

- 3 labs at a time.
- 2 GB of memory per container.
- No internet access.
- Labs stop after 8 hours.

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
`lab_ttl = "4h"` or `user_max_labs = 5`, then run `docker restart vuldeploy`.

## Known limitations

- A few environments need a file you create first. Their walkthrough says
  which.
- Some images exist for one CPU architecture only.
- A browser shows one opened lab at a time: opening another switches it.
- Publish the lab port as the same number on the host (5601:5601).
- Privileged environments can escape to the host. Users can't deploy them
  unless an admin allows it.

## License

MIT. Vulhub's environments are under their own license.
