# Security

## Threat model

vuldeploy deploys software that is vulnerable on purpose. Treat the host it
runs on as a lab machine.

- **The Docker socket is root.** The container mounts
  `/var/run/docker.sock`. Web admins, anyone who can `docker exec`
  into the container, and anyone who can run the CLI have root on the host.
- **Users are confined, not sandboxed.** Plain users only see and act on
  their own range, under quotas. Their labs have no internet access, memory,
  CPU and process caps, and an expiry time. Each lab runs from its own copy of
  its environment, so a compromised lab cannot change what others deploy. By
  default, users cannot deploy environments that weaken isolation (privileged
  mode, extra capabilities, host namespaces, devices, host paths or external
  networks); the check runs on the rendered Compose file and fails closed.
- **Accounts.** Logins lock after repeated failures, per IP and per account.
  Sessions end after 12 hours idle and 7 days at most. Admins can contain a
  user in one step: disable the account, end its sessions, cancel its jobs and
  stop its labs.
- **Privileged labs can escape.** An environment that runs privileged
  (admins, or users when `user_risky_envs` is on) can take over the host
  whatever its network.
- **Labs publish no ports.** They are only reachable from inside a range
  network. Do not change that on an internet-facing host.
- **First admin.** Until an account exists, whoever opens the page first
  can create the admin, for 15 minutes after vuldeploy starts. Create it
  right after installing, or publish the port on `127.0.0.1` until then.

## Recommendations

- Run vuldeploy on a dedicated VM or machine, not on a host with other
  services or data.
- Publish port 5600 on `127.0.0.1` and use an SSH tunnel, or put it
  behind a reverse proxy with HTTPS, unless the host is on a
  trusted lab network. Sessions use cookies, and passwords travel in the
  clear over plain HTTP.
- Make only people you would give root to admins.
- Ship the container's output to your log system: each security event is one
  JSON line (`event`, `result`, `reason`, `actor`, `ip`, `request_id` and
  more). Alert on `auth.lockout`, `authz.denied`, `user.role_change` and
  `setup.attempt`.

## Reporting a vulnerability

Please report vulnerabilities in vuldeploy itself privately, through
GitHub's "Report a vulnerability" button on the repository's Security tab,
not as a public issue.

Vulnerabilities in the Vulhub environments are the point of the project:
report them upstream only if an environment does not reproduce what its
README describes.
