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

## Install and update

You need Linux with Docker, the Compose plugin and git. One command installs
vuldeploy, and running it again updates it:

```bash
curl -fsSL https://raw.githubusercontent.com/dover247/vuldeploy/main/install.sh | sh
```

It clones this repository into `~/vuldeploy` and starts it with
`docker compose up -d --build`. The first start clones Vulhub. At the end it
prints a **setup code**.

Open **http://localhost:5600**, enter the setup code and choose the admin
password.

To reach it from other machines, add `--bind 0.0.0.0`:
`curl -fsSL ... | sh -s -- --bind 0.0.0.0`.

Or do the same by hand:

```bash
git clone https://github.com/dover247/vuldeploy && cd vuldeploy
docker compose up -d --build                # install
git pull && docker compose up -d --build    # update
docker compose logs | grep 'setup code'     # the first admin's setup code
```

Your users, progress and settings in `data/` are kept across updates.

## Manage

Run these in the `vuldeploy` folder:

| Task | Command |
|---|---|
| Start | `docker compose up -d` |
| Stop | `docker compose stop` |
| Logs | `docker compose logs -f` |
| Update Vulhub | Admin → System → Update, or `docker compose exec vuldeploy vuldeploy update` |
| Add a user | Admin → Users, or `docker compose exec vuldeploy vuldeploy user add NAME` |
| Reset a password | `docker compose exec vuldeploy vuldeploy user passwd NAME` |
| Start labs after a reboot | Dashboard → Start, or `docker compose exec vuldeploy vuldeploy start --all` |
| Something is wrong | `docker compose exec vuldeploy vuldeploy doctor` |

vuldeploy restarts on its own after a reboot. Labs come back stopped.

The address, ports and Vulhub folder can be changed in `.env` (see
`.env.example`). Apply changes with `docker compose up -d`.

## Uninstall

```bash
cd ~/vuldeploy
docker compose down --rmi local
docker ps -aq --filter label=vuldeploy.env | xargs -r docker rm -f -v
docker network ls --format '{{.Name}}' | grep -E '^(vuldeploy$|vdu?-)' | xargs -r docker network rm
cd .. && sudo rm -rf vuldeploy /opt/vuldeploy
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
tab (through port 5601). For other tools, work from inside the range:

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
alias vuldeploy='docker compose exec vuldeploy vuldeploy'
vuldeploy list -s tomcat        # search the catalog
vuldeploy up 305 --wait         # deploy by ID, path, CVE or name; ranges like 1-10
vuldeploy status                # running labs, IPs and ports
vuldeploy down 305              # remove a lab
vuldeploy --help                # everything else
```

## Configuration

The defaults suit most setups. `vuldeploy config` shows every setting and
where its value comes from. To change one, add it to `data/config.toml`, for
example `lab_ttl = "4h"` or `user_max_labs = 5`, then run
`docker compose restart`.

## Known limitations

- A few environments need a file you create first. Their walkthrough says
  which.
- Some images exist for one CPU architecture only.
- A browser shows one opened lab at a time: opening another switches it.
- Privileged environments can escape to the host. Users can't deploy them
  unless an admin allows it.

## License

MIT. Vulhub's environments are under their own license.
