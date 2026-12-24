#!/usr/bin/env bash
# The access screens end to end: builds argus-access, starts it with the stub issuer on a port of its own, and runs
# tests/ui/access.mjs against it in Chromium. NODE_PATH must reach playwright.
#
#   ARGUS_ACCESS_DATABASE_URL=postgres://... tools/access-e2e.sh    # default: in memory
set -euo pipefail
cd "$(dirname "$0")/.."
port=${ACCESS_PORT:-8791}
work=$(mktemp -d)
go build -o "$work/argus-access" ./cmd/argus-access
ARGUS_TELEMETRY=none ARGUS_ACCESS_ADDR=":$port" ARGUS_ACCESS_DATABASE_URL="${ARGUS_ACCESS_DATABASE_URL:-memory://}" \
  "$work/argus-access" > "$work/access.log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT
for _ in $(seq 60)
do
  curl -fs -o /dev/null "http://localhost:$port/healthz" && break
  sleep 1
done
ACCESS_URL="http://localhost:$port" node tests/ui/access.mjs || {
  tail -n 30 "$work/access.log"
  exit 1
}
