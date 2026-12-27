# Taskmaster

A small Go server that tracks Taskmaster episode scores for people and teams,
with individual and team leaderboards, a cumulative per-episode series, and a
no-build web dashboard. SQLite storage is pure Go (`modernc.org/sqlite`), so
there is no cgo and no external service.

## Features

- **People and teams** — individual competitors plus named teams with members.
- **Episode and task scoring** — integer points per episode, optionally tied to a task; negative points allowed.
- **Team score duplication** — a team score of N also awards N to every team member on the individual leaderboard.
- **Leaderboards** — individual and team rankings, sorted server-side (points desc, then name asc).
- **Cumulative series** — per-episode running totals for every person, including players on 0.
- **Atomic score entry** — append scores, or replace a whole episode's scores as one all-or-nothing transaction.
- **CSV import** — header-driven import with per-line skip reporting for unknown or invalid rows.
- **Single-password admin** — HMAC-signed session cookie, per-IP login throttling.
- **Embedded frontend** — vanilla HTML/CSS/JS served read-only from the binary, no build step.

## Quick Start

### Local

Requires Go 1.27+ (no CGO or system SQLite needed).

```sh
# install dependencies and run the checks
go mod download
go build ./...
go vet ./...
go test ./...

# build and run
CGO_ENABLED=0 go build -o taskmaster .
TM_ADMIN_PASSWORD='a-real-password' ./taskmaster
```

Open <http://localhost:8080/> for the public dashboard and
<http://localhost:8080/admin> for the admin console. The server listens on
`:8080` by default and uses `./taskmaster.db`. `SIGINT`/`SIGTERM` trigger a
graceful shutdown. With [`go-task`](https://taskfile.dev/) installed, the same
flows are available as `task build`, `task run`, `task dev`, `task test` and
`task lint`.

### Docker

```sh
TM_ADMIN_PASSWORD='a-real-password' docker compose up -d --build
```

The compose file deliberately does **not** publish port 6270 on the host. Put a
reverse proxy on the same Docker network, or add a local mapping (for example
`ports: ["127.0.0.1:6270:6270"]` in an override file) when testing. Data lives
in the `taskmaster-data` volume mounted at `/data`. The image is built with a
multi-stage `Dockerfile` (`golang:1.27-alpine` → `alpine:3.24`), and the
container healthcheck probes `http://localhost:6270/healthz`; use
`docker compose ps` for status.

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `PORT` | `8080` | Listen port; the server binds `:PORT`. Ignored when `-addr` is passed explicitly. |
| `TM_DB` | `./taskmaster.db` | SQLite database path. In Docker the compose file sets `/data/taskmaster.db`. Wins over `DATABASE_PATH` when both are set. |
| `DATABASE_PATH` | – | Alias for `TM_DB` (homelab env-file shape); used only when `TM_DB` is unset. |
| `TM_ADMIN_PASSWORD` | `changeme` | Admin password. The default is insecure; the server logs a loud warning at startup when it is used. |
| `TASKMASTER_MCP_TOKEN` | – | Bearer secret for the read/write MCP server at `POST /api/mcp`. Empty (default) disables the endpoint (every request gets 401). |
| `TM_TRUSTED_PROXIES` | – | Comma-separated proxy IPs/CIDRs allowed to supply `X-Forwarded-For`/`X-Real-IP`. Empty means forwarding headers are ignored and the peer address is used. |

`-addr` and `-db` flags remain available as explicit overrides and win over the
environment.

## API

The HTTP contract is documented in [docs/API.md](docs/API.md) — routes, JSON
shapes, status codes, auth and domain rules. `GET /api/state` returns the whole
application state in one public payload.

Log in first; the session cookie is written to a cookie jar:

```sh
curl -sS -c /tmp/tm-cookies -X POST http://localhost:8080/api/admin/login \
  -H 'Content-Type: application/json' \
  -d '{"password":"a-real-password"}'
```

Append scores (episode 1, task 1, person 1, 5 points; and a team score):

```sh
curl -sS -b /tmp/tm-cookies -X POST http://localhost:8080/api/admin/scores \
  -H 'Content-Type: application/json' \
  -d '{"entries":[
        {"episodeId":1,"taskId":1,"personId":1,"teamId":null,"points":5},
        {"episodeId":1,"taskId":1,"personId":null,"teamId":1,"points":3}
      ]}'
# -> {"created":2}
```

Replace every score for one episode atomically (the usual "upload the episode
scores" path):

```sh
curl -sS -b /tmp/tm-cookies -X POST http://localhost:8080/api/admin/scores/replace-episode \
  -H 'Content-Type: application/json' \
  -d '{"episodeId":1,"entries":[
        {"episodeId":1,"taskId":null,"personId":1,"teamId":null,"points":5}
      ]}'
# -> {"created":1}
```

Import a CSV (header row required):

```sh
curl -sS -b /tmp/tm-cookies -X POST http://localhost:8080/api/admin/scores/import \
  -H 'Content-Type: application/json' \
  -d '{"csv":"person,episode,points\nAlice,1,5\nGhost,1,3"}'
# -> {"created":1,"skipped":[{"line":3,"reason":"unknown person"}]}
```

Read the whole state (public):

```sh
curl -sS http://localhost:8080/api/state | jq .
```

## Audit Log

Every account event (login success/failure, logout, password change/reset,
session check) and mutating operation records an append-only row in the
`audit_log` table: UTC time, actor snapshot, auth method, client IP, user agent,
dotted action, entity type/id, human summary, safe JSON metadata, outcome and
HTTP status. Request bodies, passwords, session cookies and tokens are never
stored. Admin mutations not covered by a semantic handler record fall back to a
generic `http.<method>.<route>` entry; MCP write tools are recorded as the
`mcp-token` api_token actor.

Read the trail newest first (admin session required; filters are all optional):

```sh
curl -sS -b /tmp/tm-cookies \
  'http://localhost:8080/api/admin/audit?actor=admin&action=person.create&from=2026-01-01&limit=50&offset=0'
# -> {"entries":[...],"total":1,"limit":50,"offset":0}
```

Supported filters: `actor`, `action` (exact, or a prefix with `*`), `entity_type`,
`entity_id`, `ip`, `status` (`success`, `failure`, `denied`), `from`, `to`
(YYYY-MM-DD or RFC3339), `limit` (max 500, default 50) and `offset`. The admin
console has a matching **Audit log** panel.

## MCP Server

Taskmaster exposes a [Model Context Protocol](https://modelcontextprotocol.io/)
server over Streamable HTTP at `POST /api/mcp`. It is meant for operators and
local agents: access is granted by a single bearer secret, `TASKMASTER_MCP_TOKEN`,
compared in constant time. The route is deliberately outside cookie auth and
CSRF handling — a browser session cookie is never accepted, no cookie is ever
set, and the admin password, password override, session signing key and
`admin_settings` table are never exposed. When `TASKMASTER_MCP_TOKEN` is empty
the endpoint is disabled and answers every request with `401`.

Requests are JSON-RPC 2.0 over `POST` only (other methods get `405` with
`Allow: POST`); batch requests and bodies over 4 MiB are rejected. List tools
clamp `limit` to 500 (default 100), write tools decode arguments strictly
(unknown fields rejected), and every response sets `Cache-Control: no-store`
plus the negotiated `MCP-Protocol-Version` (`2024-11-05`, `2025-03-26`,
`2025-06-18`, or `2025-11-25`, falling back to `2025-11-25`). Supported
lifecycle methods are `initialize`, `ping`, `tools/list`, `tools/call` and
`notifications/*`.

Write tools reuse the same store mutations as the admin REST API, so they keep
its validation, cascading deletes, score replacement rules and undo journaling.
They deliberately exclude login/password operations, backups, the undo API,
import/export, Umami settings and photo uploads.

Available tools:

| Tool | Description |
|---|---|
| `get_state` | Complete public state (same payload as `GET /api/state`) |
| `get_rankings` | Individual and team leaderboards plus cumulative per-episode series |
| `list_episodes` | Episodes with tasks; optional `number` filter and `limit` |
| `list_tasks` | Tasks with episode context; filters `episode_id`, `episode_number`, `search`, `limit` |
| `list_people` | People with optional `search` and `limit` |
| `list_teams` | Teams with member ids, optional `search` and `limit` |
| `create_person`, `update_person`, `delete_person` | Manage people; delete cascades team memberships and scores |
| `create_team`, `update_team`, `delete_team` | Manage teams and member ids; delete cascades memberships and team scores |
| `create_episode`, `update_episode`, `delete_episode` | Manage episodes; `playedOn` is nullable/tri-state on update; delete cascades tasks and scores |
| `create_task`, `delete_task` | Create tasks in an episode and delete tasks (cascading task scores) |
| `create_scores`, `replace_episode_scores`, `replace_task_scores`, `delete_score` | Append, scope-replace or delete scores atomically with undo journaling |
| `set_ranking_tiebreak` | Set leaderboard tie-break to `wins` or `name` |

Example request:

```sh
curl -sS -X POST https://taskmaster.vandijke.xyz/api/mcp \
  -H "Authorization: Bearer $TASKMASTER_MCP_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call",
       "params":{"name":"get_rankings","arguments":{}}}'
```

Example OpenCode remote MCP configuration:

```json
{
  "mcp": {
    "servers": {
      "taskmaster": {
        "type": "remote",
        "url": "https://taskmaster.vandijke.xyz/api/mcp",
        "headers": {
          "Authorization": "Bearer {env:TASKMASTER_MCP_TOKEN}"
        },
        "oauth": false,
        "disabled": false,
        "codemode": false
      }
    }
  }
}
```

Export `TASKMASTER_MCP_TOKEN` in the environment that launches OpenCode (and
set the same value on the server). The token is a shared operator secret, not
an admin credential; rotate it by restarting the server with a new value.

## Deviations

Auth is deliberately simpler than the house bcrypt + database-session setup:
this service has a single admin identity (a person, not a user table) and uses
one env-provided password plus an HMAC-SHA256-signed cookie (`tm_session`,
30-day expiry, HttpOnly, SameSite=Lax). There are no accounts, password resets
or stored sessions; rotate `TM_ADMIN_PASSWORD` to invalidate every cookie.

## Project Structure

```
.
├── main.go                  # Flags/env, embed of web/, wiring, graceful shutdown
├── main_test.go             # Env precedence tests
├── internal/
│   ├── store/store.go       # SQLite open/migrate/queries and ranking math
│   └── api/
│       ├── server.go        # Router, JSON helpers, page/asset serving
│       ├── handlers.go      # State, admin CRUD and score handlers, CSV import
│       ├── auth.go          # HMAC session cookie, middleware, login limiter
│       ├── mcp.go           # MCP server (Streamable HTTP, bearer token, read + write tools)
│       ├── mcp_test.go      # MCP protocol, auth and tool tests
│       └── api_test.go      # HTTP-level tests
├── web/                     # Embedded static dashboard (served read-only)
├── Taskfile.yml             # build / run / dev / test / lint / docker-build
├── Dockerfile               # Multi-stage static build → alpine runtime
├── docker-compose.yml       # Container with /data volume and healthcheck
└── docs/API.md              # Binding HTTP contract
```

## License

[MIT](LICENSE) © 2026 Martyn van Dijke
