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
│       └── api_test.go      # HTTP-level tests
├── web/                     # Embedded static dashboard (served read-only)
├── Taskfile.yml             # build / run / dev / test / lint / docker-build
├── Dockerfile               # Multi-stage static build → alpine runtime
├── docker-compose.yml       # Container with /data volume and healthcheck
└── docs/API.md              # Binding HTTP contract
```

## License

[MIT](LICENSE) © 2026 Martyn van Dijke
