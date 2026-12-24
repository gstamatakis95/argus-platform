#!/usr/bin/env bash
# Signing in end to end: builds argus-platform, starts it in memory with the stand-in for Cognito on a port of its own,
# and runs tests/ui/signin.mjs against it in Chromium. NODE_PATH must reach playwright.
set -euo pipefail
cd "$(dirname "$0")/.."
port=8791
work=$(mktemp -d)
go build -o "$work/argus-platform" ./cmd/argus-platform
ARGUS_ENV=test ARGUS_TELEMETRY=none ARGUS_DATABASE_URL=memory:// ARGUS_REQUIRE_AUTH=0 ARGUS_REQUIRE_SIGN_IN=1 \
  ARGUS_ACCESS_ISSUER=stub ARGUS_ACCESS_BOOTSTRAP_OWNERS=owner@example.org \
  "$work/argus-platform" serve --addr "127.0.0.1:$port" > "$work/serve.log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT
for _ in $(seq 60)
do
  curl -fs -o /dev/null "http://127.0.0.1:$port/healthz" && break
  sleep 1
done
node tests/ui/signin.mjs "http://127.0.0.1:$port" || {
  tail -n 30 "$work/serve.log"
  exit 1
}
