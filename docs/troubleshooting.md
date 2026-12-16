# Troubleshooting and FAQ

Start with the checks, then find your symptom below.

```bash
docker exec vuldeploy vuldeploy doctor     # Docker, Vulhub, volume, state, memory, accounts
docker compose logs --tail 100             # events and startup messages
```

When a user reports an error with a request ID, such as
`internal error (request 9f2c4e1a7b3d5e60)`, search the container's output
for that ID. The matching `http.error` or `job.error` event has the details.

## For users

| Problem | What to do |
|---|---|
| "Vulhub is still downloading" | vuldeploy was just installed and is fetching the catalog. Wait a minute. |
| A deploy failed | Open the job on **Jobs**. It shows the last lines the failing service printed. A lab that partly started stays on the Dashboard: read its **Logs**, then **Reset** or remove it. |
| "image is amd64 but this host is arm64" (or the reverse) | That environment has no image for the server's CPU type. Choose another. |
| A lab fails and the message mentions internet access | It downloads something while starting. Ask an admin to deploy it with internet access. |
| A lab runs but does not answer | It may still be starting: wait, then check **Logs**. Make sure you attack it from a machine on your range. |
| A lab misbehaves | Check **Logs**, then **Reset** it. |
| "you can run N lab(s) at a time" | Stop or remove a lab, or ask an admin to raise your limit. Stopped labs do not count. |
| "you have too many jobs queued" | You have 5 jobs queued or running. Wait for them on **Jobs**, or cancel some. |
| "the host is low on memory" | The server is busy. Remove a lab you do not need, or try later. |
| **Deploy** is greyed out | The environment needs weakened isolation. Ask an admin. |
| "is already deployed as one of the hidden labs" | One of your mystery labs is that environment. Reveal or remove your mystery labs first. |
| A lab disappeared or stopped | It expired. A stopped lab can be started again; a removed one must be deployed again. |
| "Too many failed attempts" at login | Wait 15 minutes (5 if your address was locked), log in from another address, or ask an admin to reset your password. |
| Logged out unexpectedly | Sessions end after a period without use, 7 days after login, when an admin resets your password, and when you change it in another browser. |

## For operators

### Setup closed before the admin was created

The first-admin form is open for 15 minutes after a start with no accounts.
Restart to open it again, or create the admin from the command line:

```bash
docker compose restart
# or
docker exec -it vuldeploy vuldeploy user add admin --admin
```

### Every admin is locked out or forgot their password

```bash
docker exec -it vuldeploy vuldeploy user passwd admin
docker exec vuldeploy vuldeploy user set admin --enable
```

A lockout ends on its own after 15 minutes (per username and address) or 5
minutes (per address), and only applies to the address that failed. Logins
slow down, but are never refused, when a username gets many failures from
many addresses. Restarting vuldeploy also clears all lockouts.

### Everyone is locked out at once behind a reverse proxy

vuldeploy sees every client as the proxy's address, so 10 failed logins in
5 minutes from anyone lock everyone for 5 minutes. List the proxy in
`trusted_proxies` so each client is counted on its own address, then
restart. See [security.md](security.md#reverse-proxy-and-tls).

### "too many requests" (429)

A user went over the API rate limit, usually a script calling Docker-backed
endpoints in a loop. Wait for the `Retry-After` seconds and slow the script
down; see [api.md](api.md#rate-limit).

### "cross-origin request" (403) behind a proxy

The browser's `Origin` does not match the `Host` vuldeploy received, and the
browser sent no `Sec-Fetch-Site` header. Make the proxy pass the original
`Host` header (nginx: `proxy_set_header Host $host;`).

### Logins work but the session is lost at once

Over plain HTTP with `public_url` set to an `https://` address, the cookie
gets the `Secure` flag and the browser does not send it back. Use the HTTPS
address, or correct `public_url`.

### Doctor: "Docker: cannot reach the daemon"

The Docker socket is not mounted. Check the `volumes:` of `compose.yaml`
and recreate the container with `docker compose up -d`.

### Doctor: "... is not on a volume, so labs that mount files from Vulhub fail"

The Vulhub checkout (`vulhub_dir`) is in the container's own filesystem,
which the host's Docker daemon cannot mount into labs. Keep `vulhub_dir`
under `/data`, and mount the named volume there (`vuldeploy:/data` in
`compose.yaml`), then recreate the container with `docker compose up -d`.

### "cannot mount ... it is not on a volume of vuldeploy's container"

`state_dir` was moved off the volume. Keep it under `/data`, or on another
volume or bind mount of the container.

### Vulhub cannot be cloned or updated

- No outbound access to GitHub: check the host's DNS, proxy and firewall,
  then restart vuldeploy (first clone) or run the update again.
- "is not a git checkout": the folder was replaced. Move it away and run
  `docker exec vuldeploy vuldeploy update` to clone it again.
- `git` refuses to fast-forward: someone changed files in the checkout.
  Inspect with `docker exec -it vuldeploy git -C /data/vulhub status`, then
  reset them with `git -C /data/vulhub checkout -- .`.

### "no free subnet left in 10.250.0.0/16" or "overlaps an existing network"

Every `/24` in the pool is taken by Docker networks. Remove unused networks
(`docker network prune`), ranges of deleted users, or other networks in
`10.250.0.0/16`. For the admin range, set a free `subnet`.

### The disk is full

Remove unused lab images on **Admin > System**, or:

```bash
docker exec -it vuldeploy vuldeploy prune --dry-run
docker exec -it vuldeploy vuldeploy prune
```

Also check Docker's own build cache and other images with
`docker system df`. Users' lab logs are rotated (`user_log_size`), but what
a lab writes to its filesystem or volumes is not limited: find large lab
containers with `docker ps --size --filter label=vuldeploy.network` and
remove or reset those labs.

### vuldeploy does not start after a config change

The container's log names the bad key or value, for example
`user_cpus (config /data/config.toml): must be a number of CPUs ...`. Fix it
with:

```bash
docker run --rm -it -v vuldeploy:/data alpine vi /data/config.toml
docker compose up -d
```

### The container is unhealthy

The health check runs `vuldeploy healthcheck` inside the container, which
calls `/healthz` on the `listen` setting. Run it by hand to see why it
fails:

```bash
docker exec vuldeploy vuldeploy healthcheck
```

If you started the server with `vuldeploy serve --listen`, the check does
not know that address: set `listen` in the config file or
`VULDEPLOY_LISTEN` instead.

### Labs keep running after vuldeploy stopped

That is expected: labs are separate containers. Expiry resumes when
vuldeploy starts. To stop everything, see the uninstall steps in
[operations.md](operations.md#uninstall), or stop labs with
`docker ps -q --filter label=vuldeploy.env | xargs -r docker stop`.

## FAQ

**Can users reach the internet from their labs?**
No. User labs run on internal networks. Only admins can deploy labs with
internet access.

**Can labs be reached from my LAN?**
No, labs publish no ports. Attach a machine (container) to the range
network to reach them.

**Can two users deploy the same environment?**
Yes. Each gets their own copy on their own range.

**Do stopped labs count towards the limit?**
No. Only labs with a running container count.

**Where is the data?**
In the `vuldeploy` Docker volume, mounted at `/data`. See
[operations.md](operations.md#back-up).

**Can I use my own Vulhub fork?**
Yes. Set `vulhub_repo` before the first start, or move `/data/vulhub` away
and run `vuldeploy update --url <your repository>`.

**Can I run it without Docker, as a plain binary?**
The command line and server are one Go binary (`go build ./cmd/vuldeploy`),
and they work on a host with Docker and the Compose plugin. Only the Docker
image is published.

**Does vuldeploy send data anywhere?**
No. It contacts GitHub (or `vulhub_repo`) to clone and update Vulhub, and
Docker pulls images from their registries.
