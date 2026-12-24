#!/usr/bin/env bash
# Signing in end to end: builds argus-platform, starts it in memory with the stand-in for Cognito on a port of its own,
# and runs tests/ui/signin.mjs against it in Chromium. NODE_PATH must reach playwright.
set -euo pipefail
cd "$(dirname "$0")/.."
port=8791
work=$(mktemp -d)
go build -o "$work/argus-platform" ./cmd/argus-platform
cat > "$work/argus.yaml" <<'YAML'
env: test
telemetry: none
open: true
cognito: {issuer: stub}
sign_in: {owners: [owner@example.org]}
YAML
ARGUS_DATABASE_URL=memory:// "$work/argus-platform" serve --config "$work/argus.yaml" --addr "127.0.0.1:$port" > "$work/serve.log" 2>&1 &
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
