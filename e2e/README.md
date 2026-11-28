# Playwright end-to-end suite

Browser-level tests for the public dashboard and the admin console. The suite
drives a real Go binary against a throwaway SQLite database, so it needs the
**Go toolchain** (1.27+) and **Node.js** (18+) in addition to the Playwright
browser.

## Layout

```
e2e/
  start-server.sh          # builds the binary and starts it on a fresh DB
  support.ts               # fixtures, API helpers and the per-test state reset
  fixtures/avatar.png      # tiny valid PNG used by the photo tests
  *.spec.ts                # one spec file per area
```

`playwright.config.ts` at the repo root points `testDir` at `e2e/` and runs a
single Chromium project. Because every test shares one SQLite database the
suite runs with `workers: 1` and `fullyParallel: false`; each test starts from a
clean slate through the `admin` fixture, which resets people, teams, episodes,
the admin password override and the Umami settings before (and after) it runs.

## First-time setup

```bash
npm install
npx playwright install --with-deps chromium   # or: npx playwright install chromium
```

## Run

```bash
npm run test:e2e        # headless, list reporter
npm run test:e2e:ui     # interactive UI mode
```

Playwright starts the server itself via `e2e/start-server.sh`. It:

1. builds the current working tree with `go build`,
2. deletes and recreates `/tmp/taskmaster-e2e/taskmaster.db`,
3. starts the binary on port `6271` with `TM_ADMIN_PASSWORD=e2e-secret`.

The run ends when Playwright stops the server. Override the configuration with
environment variables:

| Variable            | Default                  | Purpose                         |
| ------------------- | ------------------------ | ------------------------------- |
| `E2E_PORT`          | `6271`                   | Port for the test server        |
| `E2E_BASE_URL`      | `http://127.0.0.1:$PORT` | Full base URL (external server) |
| `E2E_ADMIN_PASSWORD`| `e2e-secret`             | Password seeded into the server |
| `TM_E2E_DB_DIR`     | `/tmp/taskmaster-e2e`    | Where the DB and binary go      |

To run against an already-running instance instead, set `E2E_BASE_URL` and make
sure `E2E_ADMIN_PASSWORD` matches its `TM_ADMIN_PASSWORD`; the suite will still
reset state through the API.

## CI

The suite is wired into `.github/workflows/ci.yaml` as a separate `e2e` job:
it installs Go and Node, runs `npm ci`, installs Chromium with its system
dependencies and runs `npm run test:e2e`. Artifacts on failure include the
Playwright trace, a screenshot and the HTML report.

## Notes / known gaps

- The console's inline *edit* forms for people and teams still issue `PUT` while
  the server only registers `PATCH`, so editing is covered through the API
  contract and the console's rendering of the result. This is tracked as an app
  bug, not a test gap.
- Tests block non-localhost requests, which keeps the seeded Umami tracker and
  the Google Fonts request from affecting load timing.
