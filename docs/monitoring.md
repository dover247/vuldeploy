# Monitoring and security events

vuldeploy records every login, denial and action of the web platform as a
security event. Each event goes to two places:

- **Standard output**, as one JSON line, for `docker logs` and log
  collectors such as Grafana Alloy, Promtail, Fluent Bit or Vector.
- **The audit log** in the database, for the **Audit log** page, the
  `vuldeploy audit` command and the JSONL export.

Startup notices and warnings that are not events go to standard error as
plain text.

Actions taken with the command line (`docker exec vuldeploy vuldeploy ...`)
are written to the audit log with the same event names, results and fields
as the web's, and the actor `cli:<unix user>`. Their JSON line goes to the
command's standard error (when that is not a terminal, or with `-v`), not to
the container's output: export the audit log, or monitor `docker exec` on
the host, to ship them.

## Event format

One JSON object per line:

```json
{"ts":"2026-12-15T10:00:00.123Z","level":"WARN","event":"auth.login","app":"vuldeploy",
 "result":"failure","actor":"amy","reason":"bad_password","ip":"192.0.2.10",
 "ua":"Mozilla/5.0 ...","method":"POST","path":"/login","request_id":"9f2c4e1a7b3d5e60",
 "detail":{"method":"form"}}
```

Fields that would be empty are left out.

| Field | Meaning |
|---|---|
| `ts` | Time in UTC, RFC 3339 with fractional seconds. |
| `level` | `INFO` for successes, `WARN` for failures and denials, `ERROR` for internal errors. |
| `event` | Event name (see below). |
| `app` | Always `vuldeploy`. |
| `result` | `success`, `failure` or `denied`. |
| `actor` | Username, `anonymous` for requests without a login, `system` for vuldeploy's own actions, or `<invalid>` when someone typed a name that is not a valid username. |
| `actor_raw` | With `<invalid>`: what was typed, quoted and cut to 64 bytes. |
| `role` | The actor's role. |
| `reason` | Why it failed or was denied, such as `bad_password` or `not_owner`. |
| `ip` | Client address: the TCP peer, or behind a proxy listed in `trusted_proxies`, the address it forwards in `X-Forwarded-For` or `X-Real-IP`. |
| `peer_ip` | The TCP peer (the proxy), when it differs from `ip`. Also in the audit log's extra fields. |
| `ua` | User agent. |
| `method`, `path` | HTTP method and path. |
| `status` | HTTP status, when known. |
| `request_id` | Also sent to the client as `X-Request-ID`. Use it to match a user's error message to the details. |
| `session` | First 12 characters of the session's hash; the same ID admins see under **Sessions**. |
| `target` | What was acted on, as people read it, such as `[305] tomcat/CVE-2017-12615`. |
| `owner` | Whose lab or account the target is. |
| `cross_user` | `true` when the actor acted on someone else's lab, job or account. |
| `network`, `env`, `lab` | Range network, environment path and Compose project. |
| `hidden` | `true` for events about a mystery lab. |
| `job_id` | Background job ID. |
| `detail` | Extra fields of the event, as an object. |

## Event names

### Authentication and sessions

| Event | When | Reasons |
|---|---|---|
| `auth.login` | A login, by form or HTTP Basic. Failures are `failure`. Refused (`locked_out`) attempts carry `detail.scope`; each one is on standard output, but the audit log gets at most one a minute per address and name, with `detail.suppressed` counting those left out since the previous row. | `unknown_user`, `bad_password`, `disabled`, `locked_out` |
| `auth.lockout` | Failures locked a key. `detail.scope` is `ip` (an address), `user_ip` (a username from one address) or `password` (password changes); `detail.failures` is the count. | `too_many_failures` |
| `auth.throttle` | A username reached 20 failures within 15 minutes from any addresses: further attempts are delayed, not refused. `detail.scope` is `user`. | `too_many_failures` |
| `ratelimit.hit` | A login was refused because of a lockout (reason `locked_out`, logged at most once a minute per scope, address and name), or a logged-in user went over the API rate limit (reason `rate_limit`, status `429`, `detail.scope` `api` or `docker`, `detail.retry_after` in seconds; at most once a minute per user and scope). | `locked_out`, `rate_limit` |
| `auth.logout` | A logout. | |
| `auth.session_ip_change` | A session was used from a new address. `detail.from` and `detail.to` give both. | |
| `account.password_change` | A user changed their own password. Other sessions end; `detail.session_rotated` says whether this one got a new ID. | as `auth.login`, and `invalid` |
| `account.logout_others` | A user ended their other sessions. | |
| `session.revoke` | An admin ended one of a user's sessions. | |
| `setup.window_open` | vuldeploy started with no accounts; the first-admin form is open. | |
| `setup.first_admin` | The first admin was created. | |
| `setup.attempt` | A refused attempt to create the first admin. | `window_closed`, `already_configured`, `invalid` |

### Authorization and requests

| Event | When | Reasons |
|---|---|---|
| `authz.denied` | Access was refused. | `not_admin`, `not_owner`, `no_such_lab`, `no_such_job`, `extend_never`, `admin_only_action`, `no_such_action` |
| `http.csrf_rejected` | A cross-origin request was refused. Logged at most once every 10 seconds per address and reason. | `sec_fetch_site`, `origin` |
| `http.error` | An internal error answered `500` or `502`. `detail.error` has the message. | `internal_error` |

`not_owner` means the user named a lab or job that exists but belongs to
someone else. Repeated `not_owner` or `no_such_lab` events from one account
suggest probing.

### Users (admin actions)

These come from the web and from `vuldeploy user ...` alike.

| Event | When | Reasons |
|---|---|---|
| `user.create` | An admin created an account. | `invalid` |
| `user.update` | A user change failed. | `invalid` |
| `user.role_change` | A role changed (`detail.from`, `detail.to`), or a change was refused. | `last_admin` |
| `user.quota_change` | A user's lab limit or memory changed (`detail.field`, `from`, `to`). | `invalid` |
| `user.disable`, `user.enable` | An account was disabled (`detail.sessions_revoked`; on the web also `jobs_cancelled`) or enabled, or disabling was refused. | `last_admin` |
| `user.password_reset` | An admin set a user's password. | `invalid` |
| `user.contain` | An admin contained an account. | `last_admin`, `labs_not_stopped` |
| `user.delete` | An account was deleted. | `last_admin` |

### Labs and jobs

| Event | When |
|---|---|
| `lab.deploy` | An environment was deployed. A refusal because of the lab limit is `denied` with reason `quota`. `detail.risky` lists isolation warnings if the lab weakens isolation. |
| `lab.deploy_hidden` | A mystery lab was deployed. |
| `lab.start`, `lab.stop`, `lab.reset`, `lab.remove` | Lab actions. Contain's stops have `detail.by` = `contain`. |
| `lab.extend` | A lab's expiry changed (`detail.expires`). |
| `lab.expire` | vuldeploy stopped or removed an expired lab (`detail.action`). |
| `lab.reveal` | Someone revealed which environment a lab is. |
| `lab.logs` | Reading a mystery lab's logs failed. |
| `range.destroy` | Every lab on a range was removed. When a user is deleted and their range removal cannot be queued, `failure` with reason `not_queued`. |
| `progress.solve`, `progress.unsolve` | A user marked an environment solved or unsolved. |
| `job.submit` | A job was queued. |
| `job.finish` | A job ended (`detail.status`, `detail.duration_ms`). |
| `job.cancel` | A job was cancelled. |
| `job.rejected` | A job was refused: reason `user_limit` (5 queued or running) or `queue_full`. |
| `job.error` | A user's job hit an internal error; the user saw only a request ID. |
| `resource.low_memory` | A user's deploy was refused because the host is low on memory. Logged at most once every 5 minutes. |

### System

| Event | When |
|---|---|
| `server.start` | vuldeploy started. `detail` has the version, listen address and main settings. |
| `server.stop` | vuldeploy stopped. `detail.jobs_cancelled` counts the jobs cancelled by the shutdown; `failure` with reason `jobs_unfinished` if some had not ended within 8 seconds. |
| `vulhub.update` | Vulhub was updated from the web app (`old_rev`, `new_rev`, `commits`, `added`). |
| `images.pull`, `images.prune` | Images were pulled or pruned from the web app. |
| `audit.export` | An admin exported the audit log, with the filters used. |
| `audit.prune` | Old audit events were deleted (`detail.deleted`). |
| `audit_write_error` | An event could not be written to the database (`lost_event`). It is still on standard output. |

## What to alert on

| Signal | Query idea |
|---|---|
| Brute force | Any `auth.lockout` or `auth.throttle`; many `auth.login` failures from one `ip`. |
| API abuse | `ratelimit.hit` with reason `rate_limit`, repeatedly from one actor. |
| Probing other users | `authz.denied` with reason `not_owner`, or several `no_such_lab`, from one actor. |
| Privilege changes | `user.role_change` with `detail.to` = `admin`; `user.create` with `detail.role` = `admin`. |
| Setup page use | Any `setup.attempt`, or `setup.first_admin` you did not expect. |
| Session theft | `auth.session_ip_change`, especially to an address outside your network. |
| Cross-site attacks | `http.csrf_rejected`. |
| Risky labs | `lab.deploy` with `detail.risky`. |
| Health | `http.error`, `job.error`, `lab.expire` with `result` = `failure`, `audit_write_error`. |
| Incident response | `user.contain`, `user.disable`, `session.revoke`. |

## Ship events to Loki with Grafana Alloy

This Alloy configuration reads the `vuldeploy` container's output from the
Docker socket, parses the JSON lines and sends them to Loki with a few
low-cardinality labels:

```alloy
discovery.docker "vuldeploy" {
  host = "unix:///var/run/docker.sock"
  filter {
    name   = "name"
    values = ["vuldeploy"]
  }
}

discovery.relabel "vuldeploy" {
  targets = []
  rule {
    source_labels = ["__meta_docker_container_name"]
    regex         = "/(.*)"
    target_label  = "container"
  }
}

loki.source.docker "vuldeploy" {
  host          = "unix:///var/run/docker.sock"
  targets       = discovery.docker.vuldeploy.targets
  relabel_rules = discovery.relabel.vuldeploy.rules
  forward_to    = [loki.process.vuldeploy.receiver]
}

loki.process "vuldeploy" {
  stage.json {
    expressions = { event = "event", result = "result", level = "level", ts = "ts" }
  }
  stage.timestamp {
    source = "ts"
    format = "RFC3339Nano"
  }
  stage.labels {
    values = { event = "", result = "", level = "" }
  }
  forward_to = [loki.write.default.receiver]
}

loki.write "default" {
  endpoint {
    url = "http://loki.example.com:3100/loki/api/v1/push"
  }
}
```

The Docker name filter matches names that contain `vuldeploy`. If you
renamed the container, change it. Keep high-cardinality fields such as
`actor`, `ip` and `request_id` in the log line, not in labels, and query
them with `| json`.

Example LogQL queries:

```logql
# Lockouts per scope over 5 minutes
sum by (scope) (count_over_time({container="vuldeploy", event="auth.lockout"} | json scope="detail.scope" [5m]))

# Failed logins by address
sum by (ip) (count_over_time({container="vuldeploy", event="auth.login", result="failure"} | json [15m]))

# Someone touching another user's labs
{container="vuldeploy", event="authz.denied"} | json | reason="not_owner"

# Trace one request a user reported
{container="vuldeploy"} | json | request_id="9f2c4e1a7b3d5e60"
```

With Promtail or another collector, the same applies: read the container's
standard output, parse JSON, use `event`, `result` and `level` as labels.

## Docker log rotation

With Docker's default `json-file` driver and no options, container logs
grow without limit. Cap them in `compose.yaml`:

```yaml
services:
  vuldeploy:
    logging:
      driver: json-file
      options:
        max-size: "20m"
        max-file: "5"
```

Make sure your collector keeps up, or events rotated away before collection
are only in the audit log.

## The audit log

The audit log keeps every event for `audit_retention` (default `365d`).
Read it on **Admin > Audit log**, with filters by user, event, address,
target, result and time, or with the same filters on the command line:

```bash
docker exec vuldeploy vuldeploy audit -n 100
docker exec vuldeploy vuldeploy audit --action auth.lockout --json
docker exec vuldeploy vuldeploy audit --result denied --since 7d --jsonl > denied.jsonl
```

**Export** on the Audit log page, or `GET /api/admin/audit/export`,
downloads the matching events as JSON lines, oldest first. Each line has
`id`, `time` (Unix seconds), `user`, `ip`, `action` (the event name),
`target`, `detail` (a short text summary), `result`, `reason`, `ua`,
`owner`, `request_id`, `extra` (the remaining fields as an object) and
`user_id` (the actor's account ID, when known).
Exports are themselves recorded as `audit.export`.

Users see their own events, with details of mystery labs hidden, under
**Progress > History**. History is matched by account ID, so a new account
with a deleted account's name does not see the old account's events. Events
logged before the upgrade that added `user_id` are attributed only when
certain (the account existed under that name when they were written);
the rest stay on the Audit log page only.
