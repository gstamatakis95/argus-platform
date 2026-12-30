#!/usr/bin/env bash
# Real telemetry for the Datadog dashboards: runs the API on sample data and a worker, and uses them for
# a minute. The numbers go to the Agent at DD_AGENT_HOST under env:ci, so the dashboards show them with env = ci.
# No model is called. Needs an empty Postgres (ARGUS_DATABASE_URL, a role without superuser). Run from the repository.
set -euo pipefail

seconds="${1:-75}"
out="$(mktemp -d)"
export DD_ENV="${DD_ENV:-ci}"

go build -o "$out/" ./cmd/argus-platform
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

up argus-api "$out/argus-platform" demo --set env=test
ready http://localhost:8000/health
up argus-worker "$out/argus-platform" worker --set env=test

end=$((SECONDS + seconds))
while ((SECONDS < end))
do
  curl -s -o /dev/null http://localhost:8000/health
  curl -s -o /dev/null http://localhost:8000/nowhere
  while read -r service message
  do
    curl -s -o /dev/null -H "content-type: application/json" -d "$message" "http://localhost:8000/argus.$service"
  done <<'CALLS'
knowledge.v1.SourcesService/ListSources {}
knowledge.v1.KnowledgeService/ListEntities {}
registry.v1.OntologyService/GetDocument {}
review.v1.ReviewService/ListItems {}
search.v1.SearchService/Search {"query":"refund"}
search.v1.SearchService/Search {"query":"price"}
ask.v1.AskService/Ask {"question":"Who asked for a refund"}
access.v1.AccessService/Me {}
CALLS
  sleep 2
done
for pid in "${pids[@]}"
do
  kill -0 "$pid"
done
