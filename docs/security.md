# Security model and hardening

vuldeploy runs software that is vulnerable on purpose and controls Docker
on its host. This page explains what it protects, what it does not, and how
to run it safely. To report a vulnerability in vuldeploy itself, see
[SECURITY.md](../SECURITY.md).

## Trust levels

| Who | Can do | Effectively has |
|---|---|---|
| Anyone who can use the Docker socket, `docker exec` into the container, or run the CLI | Everything Docker can do | Root on the host |
| Web admin | Manage users, see every range, deploy any environment, including privileged ones, give labs internet access, update Vulhub | Root on the host (a privileged lab is enough) |
| Web user | Deploy, reset, stop and remove labs on their own range, within quotas | Access to their own labs |
| Anyone who can reach port 5600 | The login page; the first-admin form while it is open | Nothing without an account |

Give the admin role only to people you would give root on the host.

## How users are confined

- **Separate ranges.** Each user's labs run on their own Docker network,
  `vdu-<username>`, with its own `/24` subnet. Admins share the `vuldeploy`
  range. The web app only lets users see and act on labs on their own
  range; naming another user's lab or job answers "not found" and records
  an `authz.denied` event.
- **No internet.** Range networks are created as Docker `internal`
  networks, and every network of a user's lab is made internal, so users'
  labs have no route out. Admins can give their own labs internet access.
- **No published ports.** vuldeploy removes `ports:` and
  `container_name:` from every environment. Labs are only reachable from a
  container attached to the same range network.
- **Resource limits.** Every container of a user's lab gets a memory limit
  with no swap (`user_memory`), a CPU limit (`user_cpus`) and a process
  limit (`user_pids`). These replace limits the environment sets. Their
  logs are rotated (`user_log_size`, 3 files of 10 MB by default). Users
  can run `user_max_labs` labs at once, have at most 5 jobs queued or running, and
  cannot deploy while the host is below `min_free_memory_mb` of free memory.
- **Expiry.** Users' labs stop, or are removed, after `lab_ttl`.
- **Isolation check.** Before a user's deploy, vuldeploy renders the
  environment's Compose file and lists every setting that weakens
  isolation: privileged mode, added capabilities, security options, devices,
  sysctls, host namespaces or networking, host paths outside the
  environment's folder, the Docker socket, external or fixed-name volumes
  and networks, custom drivers and more. The check fails closed: a Compose
  key it does not know counts as a warning. Users cannot deploy an
  environment with warnings unless `user_risky_envs` is on. The check runs
  again on the exact configuration being deployed.
- **Private copies.** Each lab runs from its own copy of its environment
  folder, so a compromised lab cannot change the files other labs are
  deployed from. Symbolic links that leave the folder are refused.
- **No label spoofing.** The environment's own Docker labels are dropped
  from users' labs, so they cannot steer a reverse proxy that reads labels.
- **Hidden details.** Users do not see host paths in errors and logs, and
  internal errors only show a request ID.

What this does not protect against:

- **Container escapes.** Labs run on the host kernel. A kernel or runtime
  vulnerability lets a lab escape whatever the network setup.
- **Privileged labs.** An environment that runs privileged, mounts host
  paths or the Docker socket can take over the host. Only admins can deploy
  them, unless `user_risky_envs` is on.
- **Other users on the same range.** All admins share one range, and
  anything on a range network can reach every lab on it.
- **Attack boxes you add.** A container you attach to a range can reach its
  labs. If it also has internet access or is reachable from your LAN, it is
  a path into and out of that range.

## Accounts and sessions

- Passwords are stored as bcrypt hashes (cost 12). New and changed
  passwords must be 12 to 72 bytes, not a common password from a built-in
  list, and must not contain the username; this applies to the setup form,
  the web app, the API and the CLI. Passwords set under older rules keep
  working until they are changed. There is no second factor: give admins
  long, unique passwords.
- Failed logins are limited per address (10 in 5 minutes locks it for 5
  minutes) and per username and address (5 in 15 minutes locks that
  username from that address for 15 minutes), and each failure waits one
  second. A stranger guessing an account's password only locks themselves
  out of it. A username that reaches 20 failures in 15 minutes from any
  addresses is throttled: each attempt waits 1 second, doubling up to 15,
  but the right password still logs in (`auth.throttle`). Password changes
  from a logged-in session lock after 5 wrong current passwords in 15
  minutes, so a stolen session cannot be used to guess the password.
  Repeated refused attempts are all on standard output, but the audit log
  keeps one row a minute per address and name. `vuldeploy user passwd` is
  the break-glass way back in, and a restart clears every lockout.
- Logged-in API requests are rate limited per user (see
  [api.md](api.md#rate-limit)); endpoints that run Docker have a tighter
  limit.
- Sessions end after `session_idle` without use (default 12 hours) and 7
  days after login at most. Resetting a password or disabling the account
  ends all of the user's sessions. Changing your own password ends your
  other sessions and gives this one a new ID.
- Session cookies are `HttpOnly` and `SameSite=Strict`, and `Secure` over
  HTTPS (TLS, a trusted proxy's `X-Forwarded-Proto: https`, or an
  `https://` `public_url`). Only a SHA-256 hash of the session token is
  stored.
- Cross-site requests are refused using `Sec-Fetch-Site` and `Origin`.
- Pages are served with a strict Content Security Policy (no inline
  scripts or styles), `X-Frame-Options: DENY`, `nosniff`, a same-origin
  referrer policy and `Cache-Control: no-store`.

## The first admin

While no account exists, the login page shows a form that creates the first
admin. It is open for 15 minutes after vuldeploy starts, and closes for good
once an admin exists. Anyone who reaches the page in that window can become
admin, and so root on the host.

Do one of these:

- Create the admin right after `docker compose up -d`.
- Or publish the port on `127.0.0.1` until the admin exists, and connect
  through an SSH tunnel.
- Or create the admin from the command line before anyone can reach the
  page:

  ```bash
  docker exec -it vuldeploy vuldeploy user add admin --admin
  ```

If the window closed before you used it, `docker compose restart` opens it
again for 15 minutes.

## Reverse proxy and TLS

vuldeploy serves plain HTTP. Passwords and session cookies travel in clear
text unless you put HTTPS in front of it or only reach it through an SSH
tunnel.

To put it behind a reverse proxy:

1. Publish the port on loopback only, so the proxy is the only way in. In
   `compose.yaml`:

   ```yaml
   ports:
     - "127.0.0.1:5600:5600"
   ```

   If the proxy runs in Docker, drop `ports:` and put both containers on a
   shared network instead.

2. Set `public_url` to the HTTPS address, so cookies get the `Secure` flag
   and responses carry HSTS, and list the proxy in `trusted_proxies` so
   vuldeploy sees each client's address:

   ```yaml
   environment:
     VULDEPLOY_PUBLIC_URL: "https://lab.example.com"
     VULDEPLOY_TRUSTED_PROXIES: "127.0.0.1"   # or the proxy's Docker network, such as 172.16.0.0/12
   ```

3. Pass the original `Host` header to vuldeploy. Browsers that do not send
   `Sec-Fetch-Site` are checked by comparing `Origin` with `Host`.

4. Allow long responses: the audit export streams for as long as it needs.

Caddy:

```caddy
lab.example.com {
    reverse_proxy 127.0.0.1:5600
}
```

nginx:

```nginx
server {
    listen 443 ssl;
    server_name lab.example.com;
    # ssl_certificate and ssl_certificate_key here

    location / {
        proxy_pass http://127.0.0.1:5600;
        proxy_set_header Host $host;
        proxy_read_timeout 300s;
    }
}
```

**Client addresses behind a proxy.** By default vuldeploy uses the TCP
peer address and ignores `X-Forwarded-For`, `X-Real-IP` and
`X-Forwarded-Proto`, so a client cannot choose its own address. Behind a
proxy that is not in `trusted_proxies`:

- every event and session shows the proxy's address;
- the per-address login limit (10 failures in 5 minutes) applies to all
  users together, so one person mistyping, or an attacker, can lock
  everyone out for 5 minutes;
- `auth.session_ip_change` events do not fire.

With the proxy in `trusted_proxies`, vuldeploy takes the client's address
from the right-most `X-Forwarded-For` entry that is not a trusted proxy
(addresses further left were sent by the client and may be forged), or
from `X-Real-IP`. Events then carry both `ip` (the client) and `peer_ip`
(the proxy). The proxy must append to `X-Forwarded-For` or set
`X-Real-IP` itself; Caddy, Traefik and nginx with
`proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;` do. Make
sure clients cannot reach vuldeploy except through the proxy.

## The Docker socket

The container mounts `/var/run/docker.sock`. That is how it deploys labs,
and it means:

- a vulnerability in vuldeploy that lets an attacker run commands in its
  container gives them root on the host;
- anyone in the host's `docker` group, or with `sudo`, controls vuldeploy
  and every lab;
- a socket proxy that only allows some Docker API calls is not a supported
  setup: vuldeploy needs to create networks, containers and volumes with
  arbitrary settings, which is equivalent to root anyway.

Treat the host as a lab machine.

## Network isolation on the host

- Labs publish no ports, but the vuldeploy port does. Restrict who can
  reach port 5600 (or your proxy) with a firewall or by publishing on
  `127.0.0.1`.
- Docker's published ports bypass rules in the host's `INPUT` chain with
  many firewalls (such as `ufw`). Use the `DOCKER-USER` chain, or publish
  on `127.0.0.1`, rather than relying on `ufw deny`.
- Range networks use `10.250.0.0/16`. Make sure that block is not routed
  elsewhere on your network.
- Do not attach containers with internet access or LAN access to user
  ranges unless you mean to give those labs a way out.
- Admin labs deployed with internet access can download anything and call
  out from your network. Give it only to labs that need it, and prefer to
  do so on a host whose outbound traffic you can monitor.

## Hardening checklist

Before users log in:

- [ ] vuldeploy runs on a dedicated VM or machine, with no other services
      or data, that you can rebuild.
- [ ] The host is not reachable from the internet, or only through an
      HTTPS reverse proxy you control.
- [ ] Port 5600 is published on `127.0.0.1` (behind a proxy or SSH tunnel)
      or firewalled to your lab network, using `DOCKER-USER` rules.
- [ ] The first admin was created right after installing.
- [ ] `public_url` is set to the HTTPS address if you use a proxy, and
      `trusted_proxies` lists the proxy and nothing else.
- [ ] The image is pinned to a version tag, not `latest`.
- [ ] Only people you trust with root on the host are admins, or are in
      the host's `docker` group.
- [ ] `user_risky_envs` is `false`.
- [ ] Quotas fit the host: `user_max_labs` × number of users × `user_memory`
      × containers per lab does not exceed the host's memory by much, and
      `min_free_memory_mb` leaves room for the host.
- [ ] `lab_ttl` is set, so forgotten labs do not run for ever.
- [ ] `session_idle` suits your users (shorter on shared machines).

Monitoring:

- [ ] The container's output goes to your log system
      ([monitoring.md](monitoring.md)), with Docker log rotation set.
- [ ] Alerts exist for `auth.lockout`, `auth.throttle`, `authz.denied`,
      `user.role_change`, `setup.attempt` and `http.csrf_rejected`.
- [ ] `audit_retention` matches your retention policy.
- [ ] Backups of the `vuldeploy` volume run and have been restored once
      ([operations.md](operations.md#back-up)).

Ongoing:

- [ ] Update vuldeploy and Vulhub regularly
      ([operations.md](operations.md#upgrade)).
- [ ] Review the user list and admin roles.
- [ ] Prune unused images (**Admin > System**) so the disk does not fill.
- [ ] Watch free disk space on Docker's data root (see
      [Disk use](#disk-use)).
- [ ] Keep the host kernel and Docker Engine patched: labs share the
      kernel.

## Disk use

vuldeploy limits a user's memory, CPUs, processes and log size, but not
the disk space their labs use. Users run code in their labs by design, so
a lab can write to its own filesystem and volumes until the disk is full,
which stops every lab and vuldeploy itself.

Docker can limit a container's writable layer (`storage_opt: size`) only
with the `overlay2` driver on XFS mounted with `pquota`, or with a few
other drivers, and it cannot limit named volumes. vuldeploy therefore does
not set it. To contain the risk:

- Keep Docker's data root (`/var/lib/docker`) on its own file system, so
  a full disk there does not stop the host, and leave the vuldeploy volume
  room to write its database.
- Alert on free space there, for example with node_exporter.
- If you run Docker on XFS with project quotas, you can set a default size
  for every container in `/etc/docker/daemon.json`
  (`"storage-opts": ["overlay2.size=10G"]`).
- Remove or reset labs that grow large (`docker ps --size`).

## Incident response

If an account may be compromised:

1. On **Admin > Users**, click **Contain** next to the user. This disables
   the account, ends all its sessions, cancels its queued and running jobs
   and stops its labs.
2. Export the audit log for that user (**Admin > Audit log**, filter by
   user, **Export**) and keep the file.
3. Check the labs it ran with **All labs**, and remove what you do not need.
4. When you are ready, set a new password (**Password**) and **Enable** the
   account, or delete it.

If you think a lab escaped to the host, take the host offline and rebuild
it. Contain does not undo changes made on the host.
