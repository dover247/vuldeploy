# Security

## Threat model

vuldeploy deploys software that is vulnerable on purpose. Treat the host it
runs on as a lab machine.

- **The Docker socket is root.** The container mounts
  `/var/run/docker.sock`. Web admins, anyone who can `docker exec`
  into the container, and anyone who can run the CLI have root on the host.
- **Users are confined, not sandboxed.** Plain users only see and act on
  their own range, under quotas. Their labs have no internet access, a memory
  cap and an expiry time. By default, users cannot deploy environments that
  need privileged mode, extra capabilities or the Docker socket.
- **Privileged labs can escape.** An environment that runs privileged
  (admins, or users when `user_risky_envs` is on) can take over the host
  whatever its network.
- **Labs publish no ports.** They are only reachable from inside a range
  network, or through the lab port below. Do not change that on an
  internet-facing host.
- **Opening labs in the browser.** The lab port (5601) forwards to a lab
  only for its owner, with a valid session. vuldeploy's own cookies are
  removed before a request reaches the lab, and the API refuses requests
  coming from lab pages. To use it, vuldeploy's container joins the range
  network of a lab that is opened.
- **First admin.** Until an account exists, whoever opens the page first
  can create the admin, for 15 minutes after vuldeploy starts. Create it
  right after installing, or publish the ports on `127.0.0.1` until then.

## Recommendations

- Run vuldeploy on a dedicated VM or machine, not on a host with other
  services or data.
- Publish both ports (5600 and 5601) on `127.0.0.1` and use an SSH tunnel,
  or put them behind a reverse proxy with HTTPS, unless the host is on a
  trusted lab network. Sessions use cookies, and passwords travel in the
  clear over plain HTTP.
- Make only people you would give root to admins.

## Reporting a vulnerability

Please report vulnerabilities in vuldeploy itself privately, through
GitHub's "Report a vulnerability" button on the repository's Security tab,
not as a public issue.

Vulnerabilities in the Vulhub environments are the point of the project:
report them upstream only if an environment does not reproduce what its
README describes.
