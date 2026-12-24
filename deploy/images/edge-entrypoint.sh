#!/bin/sh
# Starts the edge Worker under workerd: wrangler dev --env local --local --ip 0.0.0.0 --port 8787.
#
# Secrets come from the environment (the Kubernetes Secret) and are written to a private env file that wrangler reads
# as Worker secrets (--env-file), they never reach the command line. Vars may be overridden from the environment:
#   ORIGIN_URL, ACCESS_URL, WIKI_STREAM_URL, WIKI_USER_AGENT, DEBOUNCE_SECONDS, TAP_AUTOSTART, TAP_INCLUDE_BOTS, RATE_LIMIT_PER_MINUTE
# With "mock-stream" as the first argument it runs the mock EventStreams server instead (a sidecar in the same pod).
set -eu
cd /srv/edge

if [ "${1:-}" = "mock-stream" ]
then
  shift
  exec node scripts/mock-stream.mjs "$@"
fi

umask 077
envfile="${EDGE_ENV_FILE:-/tmp/edge-secrets.env}"
: > "$envfile"
for k in EDGE_API_TOKEN ORIGIN_SHARED_SECRET WIKI_CONTACT
do
  eval "v=\${$k:-}"
  if [ -n "$v" ]
  then
    printf '%s=%s\n' "$k" "$v" >> "$envfile"
  fi
done

set -- --env local --local --ip 0.0.0.0 --port "${EDGE_PORT:-8787}" \
  --persist-to "${EDGE_PERSIST_DIR:-/data/wrangler}" --env-file "$envfile" --show-interactive-dev-session=false "$@"
for k in ORIGIN_URL ACCESS_URL WIKI_STREAM_URL WIKI_USER_AGENT DEBOUNCE_SECONDS TAP_AUTOSTART TAP_INCLUDE_BOTS RATE_LIMIT_PER_MINUTE
do
  eval "v=\${$k:-}"
  if [ -n "$v" ]
  then
    set -- "$@" --var "$k:$v"
  fi
done
exec ./node_modules/.bin/wrangler dev "$@"
