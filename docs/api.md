# HTTP API reference

The web app is a single page that uses a JSON API under `/api/`. You can
call the same API from scripts. It is not versioned: endpoints can change
between releases, so pin the image version your scripts were written for.

All examples use `https://lab.example.com` as the vuldeploy address.

## Authentication

Every `/api/` endpoint needs a logged-in user. There are two ways:

- **Session cookie** (`vuldeploy_session`), set by the login form. The
  browser app uses this.
- **HTTP Basic authentication** with a username and password, for scripts:

  ```bash
  curl -u alice https://lab.example.com/api/me
  ```

  Each request checks the password, so failures count towards the same
  lockout as the login form (see [Lockout](#lockout)). A successful Basic
  login is recorded as an `auth.login` event at most once every 10 minutes
  per user and address.

Without valid credentials the API answers `401` with
`{"error": "log in first"}`.

There are no API tokens. Create a separate account for each script, with
the `user` role unless it needs admin endpoints.

## Cross-origin protection

vuldeploy refuses requests that a browser sends on behalf of another site:

- Requests whose `Sec-Fetch-Site` header is `same-site` or `cross-site`
  are refused with `403` (`cross-origin request`), whatever the method.
- For methods other than `GET` and `HEAD`, a `Sec-Fetch-Site` of
  `same-origin` or `none` is accepted. Without that header, an `Origin`
  header must match the request's `Host`; `Origin: null` is refused. A
  request with neither header (a script such as `curl`) is accepted.

The session cookie is `HttpOnly` and `SameSite=Strict`, and `Secure` when
the request came over TLS or `public_url` starts with `https://`.

Refused requests are recorded as `http.csrf_rejected` events.

## Lockout

Failed passwords (login form, Basic authentication and password changes)
are counted per client address and per username:

| Scope | Limit | Lock time |
|---|---|---|
| Client address | 10 failures within 5 minutes | 5 minutes |
| Username | 5 failures within 15 minutes | 15 minutes |

Every failed attempt also waits one second before answering. vuldeploy uses
the TCP peer address as the client address and does not read
`X-Forwarded-For`; behind a reverse proxy all clients share the proxy's
address (see [security.md](security.md#reverse-proxy-and-tls)).

## Requests

- Send bodies as JSON with `Content-Type: application/json`. Unknown fields
  are refused. Bodies are limited to 256 KiB.
- Endpoints that take a body with only optional fields accept an empty body,
  but still need the `Content-Type` header.
- IDs in paths: `{id}` is an environment ID (from `/api/envs`) or a user ID
  (from `/api/admin/users`); `{project}` is a lab's Compose project name
  (the `project` field of `/api/labs`).
- Times in responses are Unix seconds, except job times (RFC 3339).

## Responses and errors

Every response carries an `X-Request-ID` header. The same ID appears in the
security events and audit log entries the request causes.

Errors are JSON objects with one field:

```json
{"error": "you can run 3 lab(s) at a time and have 3 running; stop or remove one first"}
```

| Status | Meaning |
|---|---|
| `200` | Success. |
| `201` | User created. |
| `202` | Action accepted; the body is the queued job. |
| `401` | Not logged in, or wrong Basic credentials. |
| `403` | Cross-origin request, admin-only endpoint, or not allowed (such as a user removing a lab's expiry). |
| `404` | No such endpoint, environment, lab, user or job. A lab or job that belongs to someone else also answers `404`. Non-admins calling admin-only actions get `404` too. |
| `422` | Invalid input or a limit was reached. The message says why. |
| `429` | Too many queued jobs for this user, or too many wrong current passwords. |
| `500` | Internal error. Users get `internal error (request <id>)`; details go to the server's events. |
| `502` | Docker or git failed. Admins see the message; users get a request ID. |
| `503` | The job queue is full (1,000 queued jobs). |

## Jobs

Deploys and other long actions run as background jobs. `POST
/api/actions/{action}` answers `202` with the job:

```json
{"id": 42, "user_id": 3, "user": "alice", "title": "deploy 305", "status": "queued",
 "created": "2026-12-15T10:00:00Z", "lines": 0, "request_id": "9f2c4e1a7b3d5e60"}
```

`status` is `queued`, `running`, `done`, `failed` or `cancelled`. Poll
`GET /api/jobs/{id}?since=N` for new output lines. Jobs live in memory:
the last 200 are kept, each with up to 5,000 lines, and they are lost when
vuldeploy restarts.

A user may have 5 jobs queued or running at once; admins have no limit.
Each user's jobs run one at a time, and up to `jobs` (default 4) jobs run at
once across all users.

## Endpoints for every user

### Account and overview

| Method and path | Description |
|---|---|
| `GET /api/me` | The current user, their range and their effective quota (`max_labs`, `memory`, `ttl`, `risky`). |
| `GET /api/overview` | Dashboard data: version, range and network, lab counts, catalog size, solved count, Vulhub revision and last update, host memory, active jobs. |
| `GET /api/account/sessions` | The current user's sessions. `current` marks this one. |
| `POST /api/account/password` | Change the password. Body: `{"current": "...", "new": "..."}`. Ends every session, including this one. |
| `POST /api/account/logout-others` | End every session except this one. |
| `GET /api/history?before=ID` | The user's own audit events (by account ID), 100 per page, newest first. Pass the last `id` as `before` for the next page. |

### Catalog and progress

| Method and path | Description |
|---|---|
| `GET /api/envs` | Every environment, with the user's `deployed`, `new`, `solved`, `favorite`, `has_notes`, `deploys` and `project` (when deployed). |
| `GET /api/tags` | Tags with counts. |
| `GET /api/envs/{id}` | One environment: services and ports, isolation `warnings`, whether the user is `allowed` to deploy it, progress, and the user's lab if deployed. |
| `GET /api/envs/{id}/readme?raw=1` | The walkthrough as Markdown. Without `raw=1`, addresses are rewritten to the user's lab. |
| `GET /api/envs/{id}/files/{name}` | An image file from the environment's folder (png, jpg, gif, webp or svg). |
| `PUT /api/envs/{id}/progress` | Body: any of `{"solved": true, "favorite": true, "notes": "..."}`. Notes are limited to 20,000 bytes. |
| `GET /api/progress` | Solved environments, favorites, environments with notes, and per-tag counts. |

### Labs

| Method and path | Description |
|---|---|
| `GET /api/labs` | The user's labs. Admins can add `?all=1` for every range. Each lab has `project`, `alias`, `state` (`running`, `partial`, `stopped`), `endpoints` (service, IP, port, protocol, DNS name), `expires`, `expired` and more. Mystery labs leave out what would identify them. |
| `GET /api/labs/{project}/logs?tail=N&service=S` | The lab's logs. `tail` is 1 to 5,000 lines (default 200). `service` is ignored for mystery labs. |
| `GET /api/labs/{project}/reveal` | Which environment a lab is. Recorded as `lab.reveal`. |
| `POST /api/labs/{project}/extend` | Set the expiry to `hours` from now. Body: `{"hours": 4}`, more than 0 and at most 720. For users the value is capped at `lab_ttl`. Admins can send `{"never": true}` to remove the expiry. |
| `GET /api/hosts` | `/etc/hosts` lines for the user's running labs, in `text`. |
| `GET /api/resources` | CPU and memory use of the user's running containers, and host memory. Admins can add `?all=1`; they also get Docker disk use. |

### Actions

`POST /api/actions/{action}` queues a job. The body fields depend on the
action:

| Action | Body | Notes |
|---|---|---|
| `up` | `{"envs": ["305", "tomcat/CVE-2017-12615"], "egress": false, "memory": "1g"}` | Deploy up to 50 environments. `envs` accepts anything the command line accepts. Users cannot set `egress` to `true`, nor `memory` above their quota. |
| `random` | `{"count": 2, "tag": "rce"}` | Deploy 1 to 10 mystery labs, optionally from one tag. Takes `egress` and `memory` like `up`. |
| `stop`, `start` | `{"labs": ["vdu-alice-flask-ssti"]}` or `{"all": true}` | Act on named labs (Compose project names) or every lab on the user's range. |
| `reset` | same as `stop` | Delete and redeploy with the same options. |
| `down` | same as `stop`, plus `"keep_volumes": true` | Remove labs. |
| `destroy` | `{}` | Remove every lab on the user's range. |

Admin-only actions:

| Action | Body | Notes |
|---|---|---|
| `update` | `{"check": true}` | Update Vulhub, or only check with `check`. |
| `pull` | `{"envs": ["305"]}` | Download images ahead of time. |
| `prune` | `{"dry_run": true}` | Remove unused Vulhub images, or only list them. |

Quotas are checked when the request arrives and again when the job runs.

### Jobs

| Method and path | Description |
|---|---|
| `GET /api/jobs` | The user's jobs, newest first. Admins can add `?all=1`. |
| `GET /api/jobs/{id}?since=N` | One job and its output from line `N`: `{"job": {...}, "since": N, "output": ["..."]}`. |
| `POST /api/jobs/{id}/cancel` | Cancel a queued or running job. |

## Admin endpoints

These answer `403` (`admins only`) to other users.

| Method and path | Description |
|---|---|
| `GET /api/admin/users` | Every user with range, lab counts and effective quota. |
| `POST /api/admin/users` | Create a user. Body: `{"username": "alice", "password": "...", "role": "user"}`. `role` defaults to `user`. Answers `201`. |
| `PATCH /api/admin/users/{id}` | Change a user. Body: any of `role`, `disabled`, `max_labs`, `memory`, and `"default": ["max_labs", "memory"]` to return those to the defaults. Disabling ends the user's sessions and cancels their jobs. |
| `POST /api/admin/users/{id}/password` | Set a password. Body: `{"password": "..."}`. Ends the user's sessions. |
| `POST /api/admin/users/{id}/contain` | Disable the account, end its sessions, cancel its jobs and stop its labs. Answers with the counts and the ID of the job that stops the labs. |
| `GET /api/admin/users/{id}/sessions` | The user's sessions. |
| `DELETE /api/admin/users/{id}/sessions/{sid}` | End one session; `sid` is the 12-character `id` from the list. |
| `DELETE /api/admin/users/{id}` | Delete a user with their progress and notes. For a `user` account, a job then removes their labs and range. An admin's labs on the admin range are kept. |
| `GET /api/admin/audit` | Audit events, newest first. See the filters below. |
| `GET /api/admin/audit/export` | Matching audit events as JSON lines, oldest first, as a file download. `format` may only be `jsonl`. |
| `GET /api/admin/settings` | Every setting with its value and source, and the config file path. |

You cannot delete or contain your own account. The last enabled admin
cannot be demoted, disabled, contained or deleted.

Audit filters (query parameters):

| Parameter | Meaning |
|---|---|
| `user` | Actor username, exact. |
| `action` | Event name, exact, such as `auth.login`. |
| `ip` | Client address, exact. |
| `target` | Text contained in the target. |
| `result` | `success`, `failure` or `denied`. |
| `since`, `until` | Unix seconds or RFC 3339 times. |
| `before` | Event ID: only older events (for paging). Not used by the export. |
| `limit` | 1 to 500 (default 100). Not used by the export. |

If an export fails part way, its last line is
`{"error": "export interrupted", "request_id": "..."}`.

## Other endpoints

| Method and path | Description |
|---|---|
| `GET /healthz` | `{"status": "ok"}`. No login needed. Used by the image's health check. |
| `POST /login` | Form fields `username` and `password`. Redirects to `/` with a session cookie, or to `/?login=failed` or `/?login=locked`. |
| `POST /logout` | Ends the session and clears the cookie. |
| `POST /setup` | Creates the first admin (form fields `username`, `password`) while no account exists and the setup window is open. |

## Examples

Deploy an environment and follow the job:

```bash
BASE=https://lab.example.com
AUTH="alice:$(cat ~/.vuldeploy-password)"

job=$(curl -fsS -u "$AUTH" -H 'Content-Type: application/json' \
  -d '{"envs": ["tomcat/CVE-2017-12615"]}' "$BASE/api/actions/up" | jq .id)

curl -fsS -u "$AUTH" "$BASE/api/jobs/$job" | jq -r '.job.status, .output[]'
```

List your labs' addresses:

```bash
curl -fsS -u "$AUTH" "$BASE/api/labs" \
  | jq -r '.[] | .alias as $a | .endpoints[] | "\($a) \(.ip):\(.port)/\(.proto)"'
```

Export the failed logins of the last 24 hours (admin):

```bash
curl -fsS -u "admin:$ADMIN_PASSWORD" -o logins.jsonl \
  "$BASE/api/admin/audit/export?action=auth.login&result=failure&since=$(date -d yesterday +%s)"
```
