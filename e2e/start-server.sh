#!/usr/bin/env bash
# Builds the app and starts it against a brand-new SQLite database for one
# Playwright run. Playwright calls this as its `webServer` and stops it when the
# run ends.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PORT="${E2E_PORT:-6271}"
DB_DIR="${TM_E2E_DB_DIR:-/tmp/taskmaster-e2e}"
DB="${DB_DIR}/taskmaster.db"
BIN="${DB_DIR}/taskmaster-e2e"

mkdir -p "${DB_DIR}"
rm -f "${DB}" "${DB}-shm" "${DB}-wal"

echo "[e2e] building taskmaster..."
(
  cd "${ROOT}"
  CGO_ENABLED=0 go build -o "${BIN}" .
)

echo "[e2e] starting taskmaster on :${PORT} with db ${DB}"
export PORT="${PORT}"
export TM_DB="${DB}"
export TM_ADMIN_PASSWORD="${E2E_ADMIN_PASSWORD:-e2e-secret}"
export APP_NAME="Taskmaster Points"
export ENV="test"
export BASE_URL="http://127.0.0.1:${PORT}"

exec "${BIN}"
