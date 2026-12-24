#!/usr/bin/env bash
# Real telemetry for the Datadog dashboards: runs the API on sample data, a worker and the access service, and uses them
# for a minute. The numbers go to the Agent at DD_AGENT_HOST under env:ci, so the dashboards show them with env = ci.
# No model is called. Needs an empty Postgres (ARGUS_DATABASE_URL, a role without superuser). Run from the repository.
set -euo pipefail

seconds="${1:-75}"
out="$(mktemp -d)"
export ARGUS_ENV=test ARGUS_TELEMETRY=datadog ARGUS_DD_GAUGE_INTERVAL_S=10 ARGUS_REQUIRE_AUTH=0
export DD_ENV="${DD_ENV:-ci}"

go build -o "$out/" ./cmd/argus-platform ./cmd/argus-access
core="$(go list -m -f '{{.Dir}}' github.com/gstamatakis95/argus-core)"
pids=()
trap 'kill "${pids[@]}" 2>/dev/null || true
  wait || true
  tail -n 5 "$out"/*.log' EXIT

# up starts a program in the background: up <service> <command...>
up() {
  local service="$1"
  shift
  DD_SERVICE="$service" "$@" > "$out/$service.log" 2>&1 &
  pids+=("$!")
}

# ready waits until an address answers.
ready() {
  for _ in $(seq 60)
  do
    curl -fs -o /dev/null "$1" && return
    sleep 1
  done
  echo "$1 did not answer" >&2
  return 1
}

up argus-api "$out/argus-platform" demo --gold "$core/benchmarks/gold"
ready http://localhost:8000/health
up argus-worker "$out/argus-platform" worker
up argus-access env ARGUS_ACCESS_DATABASE_URL="$ARGUS_DATABASE_URL" "$out/argus-access" serve
ready http://localhost:8790/healthz

end=$((SECONDS + seconds))
while ((SECONDS < end))
do
  for path in health documents entities ontology review/items "search?q=refund" "search?q=price&mode=lexical" \
    "ask?q=Who+asked+for+a+refund" ui/queue nowhere
  do
    curl -s -o /dev/null "http://localhost:8000/$path"
  done
  curl -s -o /dev/null -X POST -H "content-type: application/json" -d "{}" \
    http://localhost:8790/argus.access.v1.AccessService/Me
  sleep 2
done
for pid in "${pids[@]}"
do
  kill -0 "$pid"
done
