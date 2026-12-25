# Taskmaster Points — API contract (v1)

Single source of truth for backend + frontend. Do not change without updating both.

## Stack constraints

- Go 1.27, stdlib `net/http` (Go 1.22+ method patterns), **pure-Go SQLite** (`modernc.org/sqlite`, driver name `sqlite`). No cgo.
- Static assets embedded with `//go:embed all:web` and served from the `web/` directory. No build step, no CDN, no npm.
- JSON everywhere. Field names camelCase. IDs are integers.

## Domain rules

- A **person** is an individual competitor. A **team** is a named group of people.
- A **score** is `points` (integer, may be negative) awarded for an **episode**, optionally tied to a **task**, to exactly one subject: a person **or** a team (never both, never neither).
- **Team scoring rule (important):** a team score of N also awards N points to **each member** of that team in the individual leaderboard. This is how team tasks work in Taskmaster.
- Individual leaderboard = sum of direct person scores + sum of team scores for every team the person is on.
- Team leaderboard = sum of that team's team scores only (no person scores).
- Totals are computed on the server; the client never re-derives leaderboard order.

## Data model

```
person(id, name)                      -- name required, trimmed, 1..100 chars
team(id, name)                        -- name required, trimmed, 1..100 chars
team_member(team_id, person_id)       -- composite PK, cascade on delete
episode(id, number, name, played_on)  -- number unique-ish ordering key, name required
task(id, episode_id, title)           -- cascade on episode delete
score(id, episode_id, task_id NULL, person_id NULL, team_id NULL, points)
```

Score subject constraint enforced in SQL: `CHECK ((person_id IS NULL) <> (team_id IS NULL))`.
`task_id` must belong to `episode_id` (validated server-side).

## Auth

Admin routes require an admin session cookie.

- Password comes from env `TM_ADMIN_PASSWORD` (fallback `changeme` + startup warning).
- `POST /api/admin/login` `{"password":"..."}` → 204 and sets `tm_session` cookie
  (`HttpOnly`, `SameSite=Lax`, `Path=/`, 30 days, HMAC-SHA256 signed payload `admin|<expiryUnix>`,
  key = SHA256("tm-session:"+password)). Wrong password → 401 `{"error":"invalid password"}`.
- `POST /api/admin/logout` → 204, clears cookie.
- `GET /api/admin/session` → `{"authenticated":true|false}` (never errors).
- Any other `/api/admin/*` without a valid session → 401 `{"error":"unauthorized"}`.
- Login attempts are rate-limited in memory: max 10 failures per 5 minutes per client IP → 429.

## Public API

### `GET /api/state`

The whole app state in one payload. Shape:

```json
{
  "people":   [{"id":1,"name":"Alice"}],
  "teams":    [{"id":1,"name":"The Reds","memberIds":[1,2]}],
  "episodes": [{"id":1,"number":1,"name":"Prequel","playedOn":"2026-01-05",
                "tasks":[{"id":1,"episodeId":1,"title":"Eat the most watermelon"}]}],
  "scores":   [{"id":1,"episodeId":1,"taskId":1,"personId":1,"teamId":null,"points":5}],
  "leaderboard": {
    "individuals": [{"personId":1,"name":"Alice","points":17}],
    "teams":       [{"teamId":1,"name":"The Reds","points":4}]
  },
  "series": [{"episodeId":1,"number":1,"name":"Prequel",
              "points": {"1": 5, "2": 2}}]
}
```

- `leaderboard.individuals` sorted by points desc, then name asc.
- `leaderboard.teams` same ordering.
- `series[].points` maps personId (as string key) → cumulative points **up to and including** that episode. Include every person, even 0.
- `playedOn` is `YYYY-MM-DD` or `null`.
- Empty collections are `[]`, never `null`.

### `GET /healthz` → `{"ok":true}`

## Admin API

### People

- `POST /api/admin/people` `{"name":"Alice"}` → 201 `person`
- `PATCH /api/admin/people/{id}` `{"name":"Alicia"}` → 200 `person`
- `DELETE /api/admin/people/{id}` → 204 (cascades team_member + scores)

### Teams

- `POST /api/admin/teams` `{"name":"The Reds","memberIds":[1,2]}` → 201 `team`
- `PATCH /api/admin/teams/{id}` `{"name":"Blues","memberIds":[1]}` → 200 `team` (memberIds optional)
- `DELETE /api/admin/teams/{id}` → 204

### Episodes

- `POST /api/admin/episodes` `{"number":2,"name":"Episode 2","playedOn":"2026-01-12"}` → 201 `episode`
- `PATCH /api/admin/episodes/{id}` `{"name":"...","number":2,"playedOn":"2026-01-12"}` → 200 `episode`
- `DELETE /api/admin/episodes/{id}` → 204 (cascades tasks + scores)

### Tasks

- `POST /api/admin/tasks` `{"episodeId":1,"title":"Prize task"}` → 201 `task`
- `DELETE /api/admin/tasks/{id}` → 204

### Scores

- `POST /api/admin/scores` `{"entries":[{"episodeId":1,"taskId":null,"personId":1,"teamId":null,"points":5}]}` → 201 `{"created":1}`
  Appends. Validation error → 400 `{"error":"..."}` with no partial writes.
  Identical entries repeated in one batch are rejected (`duplicate score entry`); distinct adjustments for the same subject/task remain additive.
- `POST /api/admin/scores/replace-episode` `{"episodeId":1,"entries":[...]}` → 200 `{"created":N}`
  Atomically deletes all scores for that episode and inserts the given entries.
  This is the "upload the score" path for one episode.
  Each episode/task/subject scope may appear at most once per payload; duplicates → 400 `{"error":"duplicate score for the same task and subject"}`.
- `POST /api/admin/scores/import` `{"csv":"label,episode,points\nAlice,1,5"}` → 200 `{"created":N,"skipped":[{"line":3,"reason":"unknown person"}]}`
  CSV header row required, columns case-insensitive; recognised: `episode|episode number|episode name`,
  `task|task title` (optional), `person|person name|contestant` **or** `team|team name`,
  `points|score`. Invalid lines are skipped and reported; valid lines are inserted.
  A later row repeating the same episode/task/subject scope is skipped as a duplicate.
- `DELETE /api/admin/scores/{id}` → 204

## Errors

- `{"error":"human readable message"}`. 400 validation, 401 auth, 404 not found, 409 conflict/duplicate, 429 rate limit, 500 internal.
- All writes are transactional.

## MCP server

`POST /api/mcp` is a Model Context Protocol server over Streamable HTTP
(JSON-RPC 2.0) for operators and local agents. It exposes read tools and
guarded write tools that reuse the same store mutations as the admin API.

- Auth: `Authorization: Bearer <TASKMASTER_MCP_TOKEN>` only, compared in constant
  time. Session cookies are ignored and no cookie is ever set. If
  `TASKMASTER_MCP_TOKEN` is empty the endpoint is disabled. Missing or invalid
  credentials → 401 JSON-RPC error with `WWW-Authenticate: Bearer`.
- Methods: `POST` only; anything else → 405 with `Allow: POST`.
- Bodies over 4 MiB → 413. Malformed JSON → 400 `-32700`. Invalid JSON-RPC
  version/method or batch requests → 400 `-32600`. JSON-RPC notifications (no
  `id`) → 202 with empty body. Unknown method → `-32601`; unknown tool or
  missing tool name → `-32602`; tool execution/argument errors → `result` with
  `isError: true`.
- Header `MCP-Protocol-Version` echoes the negotiated revision (`2024-11-05`,
  `2025-03-26`, `2025-06-18`, `2025-11-25`; fallback `2025-11-25`) and responses
  set `Cache-Control: no-store`.
- Read tools (list tools accept `limit` 1..500, default 100, clamped):
  `get_state`, `get_rankings`, `list_episodes`, `list_tasks` (filters
  `episode_id`, `episode_number`, `search`), `list_people` (`search`),
  `list_teams` (`search`).
- Write tools (strict JSON arguments, unknown fields rejected; return normal
  `isError: true` tool errors on validation/conflict/not-found failures):
  - People: `create_person` (`name`, optional `email`), `update_person` (`id`,
    `name`, optional `email`; email replacement/clear matches REST),
    `delete_person` (`id`; cascades team memberships and scores).
  - Teams: `create_team` (`name`, optional `memberIds`), `update_team` (`id`,
    optional `name` and `memberIds`; `[]` clears members), `delete_team` (`id`;
    cascades memberships and scores).
  - Episodes: `create_episode` (optional `number`, `name`, optional nullable
    `playedOn` as `YYYY-MM-DD`), `update_episode` (`id`, optional `number`,
    `name`, and tri-state `playedOn`: omit to keep, `null`/`""` to clear,
    date string to set), `delete_episode` (`id`; cascades tasks and scores).
  - Tasks: `create_task` (`episodeId`, `title`), `delete_task` (`id`; cascades
    task scores).
  - Scores: `create_scores` (`entries` appended atomically; exact duplicate
    entries rejected), `replace_episode_scores` (`episodeId`, `entries`;
    replaces only scopes present, empty array clears the episode),
    `replace_task_scores` (`taskId`, `entries`; replaces all scores for the
    task, empty array clears it), `delete_score` (`id`). Each entry has
    `episodeId`, optional nullable `taskId`, nullable `personId`/`teamId` with
    exactly one subject, and `points`. Score mutations are journaled for undo.
  - Ranking: `set_ranking_tiebreak` (`tieBreak`: `wins` or `name`).
- Excluded: login/password, backups, the undo API, import/export, Umami
  settings, photo uploads. The admin password, password override, session
  cookie/key and admin settings are never returned.
- Results include both JSON text content and `structuredContent`.

## Pages

- `GET /` → `web/index.html` (public dashboard, works with empty data)
- `GET /admin` → `web/admin.html` (login screen when unauthenticated, console when authenticated)
- `GET /assets/*` → files from `web/` (e.g. `/assets/app.js`, `/assets/style.css`)
- Unknown non-API paths → 404 page (plain text is fine)

Embed requirement: `web/index.html`, `web/admin.html` must exist. Assets live at `web/assets/`.
