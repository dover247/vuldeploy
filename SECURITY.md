# Security policy

## Reporting a vulnerability

Please report vulnerabilities in vuldeploy itself privately, through
GitHub's **Report a vulnerability** button on the repository's **Security**
tab. Do not open a public issue.

Include:

- the vuldeploy version (**Admin > System**, or `vuldeploy --version`);
- what an attacker needs (no account, a user account, an admin account,
  access to the host);
- steps to reproduce, and what they let the attacker do.

Fixes are published as a new release (a new image tag). Please give us
time to release a fix before you disclose the issue.

### Versions

Fixes go into a new release, not into older ones. If you can, check that
the problem still exists in the latest release before reporting it.

### In scope

- Ways for a user, or someone without an account, to see or act on another
  user's labs, jobs, progress or account.
- Ways for a user to gain admin rights, reach the host, give their labs
  internet access, or deploy an environment that weakens isolation while
  `user_risky_envs` is off.
- Ways around the login lockout, session expiry or cross-site request
  checks.
- Cross-site scripting, request forgery or injection in the web app.
- Leaks of host paths, other users' data or mystery lab identities.

### Out of scope

- The vulnerabilities in Vulhub's environments: they are the point of the
  project. Report a problem upstream only if an environment does not
  reproduce what its README describes.
- Things an admin, or anyone with access to the Docker socket, can do on
  the host. Admins have root on the host by design.
- Escapes from privileged environments, which can take over the host by
  design.
- Container escapes through kernel or Docker vulnerabilities; report those
  to their projects.
- Attacks that need the operator to ignore the documented setup, such as
  exposing port 5600 to the internet over plain HTTP.

## Security model in brief

The full model, a hardening checklist and incident response steps are in
[docs/security.md](docs/security.md).

- **vuldeploy controls Docker on its host.** The container mounts
  `/var/run/docker.sock`. Web admins, anyone who can `docker exec` into the
  container, and anyone who can run the command line have root on the host.
  Run vuldeploy on a dedicated machine.
- **Users are confined, not sandboxed.** Each user has their own range
  network and only sees and acts on their own labs. Their labs have no
  published ports and no internet access, run with memory, CPU and process
  limits, and expire. Each lab runs from its own copy of its environment.
- **Risky environments are for admins.** Before a user's deploy, vuldeploy
  checks the rendered Compose file for anything that weakens isolation
  (privileged mode, capabilities, host namespaces, devices, host paths,
  external networks and more). The check fails closed. Users cannot deploy
  such environments unless `user_risky_envs` is on.
- **Privileged labs can escape.** An environment that runs privileged can
  take over the host, whatever its network.
- **Accounts.** Passwords are bcrypt hashes; new ones must be at least 12
  characters and not a common password. Logins lock after repeated
  failures, per address and per username and address; a username attacked
  from many addresses is slowed down rather than locked. API requests are
  rate limited per user. Sessions end after
  `session_idle` without use (12 hours by default) and after 7 days at most.
  Admins can contain an account in one step: disable it, end its sessions,
  cancel its jobs and stop its labs.
- **Browser protections.** `SameSite=Strict` cookies, cross-site request
  checks on `Sec-Fetch-Site` and `Origin`, and a strict Content Security
  Policy.
- **First admin.** Until an account exists, whoever opens the page first
  can create the admin, for 15 minutes after vuldeploy starts. Create it
  right after installing, or publish the port on `127.0.0.1` until then.
- **Plain HTTP.** vuldeploy does not terminate TLS. Use an SSH tunnel or an
  HTTPS reverse proxy, set `public_url` to the HTTPS address, and list the
  proxy in `trusted_proxies`.
- **Audit trail.** Every login, denial and action in the web app is a JSON
  line on the container's output and a row in the audit log. See
  [docs/monitoring.md](docs/monitoring.md).
