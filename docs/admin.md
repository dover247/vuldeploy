# Admin guide

This guide is for vuldeploy admins: managing users and limits, responding
to incidents, reading the audit log and keeping the platform up to date.
Admins also use everything in the [user guide](user-guide.md).

Admins have root on the host in effect: they can deploy privileged
environments and give labs internet access. Make only trusted people admins.

## Admins compared with users

| | User | Admin |
|---|---|---|
| Range | Own range `vdu-<username>` | Shared admin range `vuldeploy` |
| Sees | Own labs and jobs | Every lab (**All labs**), every user, the audit log |
| Running labs | `user_max_labs` (default 3), or a per-user quota | No limit |
| Memory per container | `user_memory` (default 2 GB), or a per-user quota | `memory` setting (default none), or chosen per deploy |
| CPU and processes | `user_cpus` and `user_pids` | No limit |
| Lab expiry | `lab_ttl` (default 8 hours) | None |
| Internet access for labs | Never | Optional per deploy |
| Environments with weakened isolation | Only if `user_risky_envs` is on | Allowed |
| Jobs queued or running | 5 | No limit |
| Free-memory check | Applies | Does not apply |

## Users

Open **Admin > Users**.

### Create a user

1. Under **New user**, enter a username: 1 to 20 lowercase letters, digits
   or `-`, starting with a letter or digit.
2. Enter a password of 12 to 72 characters, not a common password and not containing the username, or click **Generate**. With a
   generated password, the username and password are copied to your
   clipboard after creation.
3. Choose the role, **User** or **Admin**.
4. Click **Create user** and give the user their login.

The user's range network is created on their first deploy.

From the command line:
`docker exec -it vuldeploy vuldeploy user add alice` (add `--admin` for an
admin).

### Change a user

Each row of the user list has these actions:

| Action | What it does |
|---|---|
| **Quota** | Set this user's running-lab limit and memory per container. Leave a field empty to use the default; `0` labs means unlimited. Not shown for admins, who have no quota. |
| **Password** | Set a new password (a random one is suggested and copied). The user's sessions end. |
| **Make admin** / **Make user** | Change the role. |
| **Disable** / **Enable** | Disabling blocks logins, ends the user's sessions and cancels their jobs. Their labs keep running; use **Contain** to stop them too. |
| **Sessions** | List the user's logins (start, last use, address, browser) and **Revoke** one. |
| **Contain** | Incident response; see below. |
| Bin icon | Delete the user. |

The list offers no role change, **Disable**, **Contain** or delete for your
own account. The last enabled admin cannot be demoted, disabled, contained
or deleted.

### Delete a user

Deleting a user removes their account, sessions, progress and notes at
once, then removes their labs and range network in a background job. For an
admin, the labs they deployed on the shared admin range are kept.

The audit log keeps the user's events. The name can be given to a new
account once the old range has no labs left (creating it is refused until
then); the new account does not see the old account's history.

## Contain a suspect account

**Contain** is for an account you think is compromised or misused. In one
step it:

1. ends all the account's sessions;
2. disables the account;
3. cancels its queued and running jobs;
4. starts a job that stops its running labs (for an admin: the labs they
   deployed on the admin range). This job, and the one that removes a
   deleted user's range, runs ahead of other queued jobs and does not wait
   behind your own jobs.

The result shows how many sessions ended, jobs were cancelled and labs are
stopping. The labs are stopped, not removed, so you can inspect them under
**All labs**.

Afterwards:

1. On **Audit log**, filter by the user and click **Export** to keep a
   record.
2. Review their labs on **All labs**, and use **Logs** on each.
3. Set a new password and **Enable** the account, or delete it.

See [security.md](security.md#incident-response).

## Limits

Defaults for all users come from the settings (see
[configuration.md](configuration.md#limits-for-users)): `user_max_labs`,
`user_memory`, `user_cpus`, `user_pids`, `user_log_size`, `lab_ttl`, `expiry_action`,
`user_risky_envs` and `min_free_memory_mb`.

Per user, you can override the running-lab limit and memory with **Quota**,
or from the command line:

```bash
docker exec vuldeploy vuldeploy user set alice --max-labs 5 --memory 1g
docker exec vuldeploy vuldeploy user set alice --max-labs -1 --memory default   # back to the defaults
```

How limits apply:

- Only running labs count towards the lab limit. A lab with at least one
  running container counts.
- The limit is checked when a deploy is requested and again when the job
  runs, so queued jobs cannot pass it.
- Memory, CPU and process limits are applied to every container when a lab
  is deployed or reset. A quota change applies to labs deployed or reset
  after it.
- A changed `lab_ttl` applies to labs deployed, started, reset or extended
  after the restart.
- Starting or resetting an expiring lab gives it its owner's `lab_ttl` from
  then, whoever starts it; an admin starting a user's lab does not lengthen
  it. Resetting a user's lab applies the user's limits.
- Labs an admin deploys for a user with `vuldeploy --user NAME up` get the
  same limits and expiry as the user's own deploys.

## All labs

**Admin > All labs** shows every lab on every range, with its owner. Filter
by owner, and use the same actions as on the Dashboard: you can start, stop,
reset, extend, read logs, reveal or remove any user's lab. These actions are
recorded with `cross_user` set in the audit log.

Admins can extend any lab by up to 720 hours. The resource table shows CPU
and memory use per container.

## Deploy as an admin

Admin deploys go to the shared admin range. Before each deploy, vuldeploy
asks for:

- **Let these labs reach the internet**: needed by environments that
  download something when they start. Use it only when needed.
- **Memory per container**: such as `2g`; empty uses the `memory` setting.

In the catalog, tick environments and click **Pull images** to download
their images ahead of time, so later deploys by users are fast.

Environments with weakened isolation show a warning with the reasons. Admins
can deploy them; they can take over the host.

## Audit log

**Admin > Audit log** lists every security event: logins, denials, user
changes, lab actions, jobs and system events, from the web and the command
line (actor `cli:NAME`). Filter by user, event name (such as `lab.deploy` or
`auth.login`), IP, target (text it contains), result (`success`, `failure`,
`denied`) and time range, then click **Filter**. **Older events** loads the
next page.

**Export** downloads the events matching the filters as JSON lines, for
your records or a SIEM. Exports are recorded too.

Events older than `audit_retention` (default 365 days) are deleted daily.
The same events go to the container's output; see
[monitoring.md](monitoring.md) for event names and log shipping.

## System

**Admin > System** has:

- **Vulhub**: the checkout's revision, last commit, environment count and
  last update. **Check for updates** lists what an update would bring;
  **Update Vulhub** pulls it. New environments get the next free IDs and are
  marked **New** in the catalog. Running labs are not changed: reset a lab
  to deploy an updated environment.
- **Images and disk**: Docker's disk use. **List unused images** shows
  Vulhub images and images built for labs that no container uses; **Remove
  unused images** deletes them. They are pulled again on the next deploy.
- **Host**: version and free memory.
- **Settings**: every setting, its value and where it comes from. To change
  one, edit the config file or the container's environment and restart
  vuldeploy ([configuration.md](configuration.md#change-a-setting)).

## Command line

Everything above can also be done with the command line in the container:

```bash
docker exec -it vuldeploy vuldeploy --help
```

See [cli.md](cli.md). Command-line deploys do not apply web quotas or
expiry.
