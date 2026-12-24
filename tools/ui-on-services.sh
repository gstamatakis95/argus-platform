#!/usr/bin/env bash
# Run argus-core's workbench browser suites against argus-platform on Postgres + OpenSearch: each suite gets its own
# Postgres database and OpenSearch index prefix (ui<suite>), so every demo starts empty. The suites and the sample
# data are those of the argus-core commit go.mod pins, read from the Go module cache.
#
#   tools/ui-on-services.sh [suite ...]
#
# Environment: ARGUS_UI_PG (default postgresql://argus_app:argus_app@localhost:5432/argus, a role without BYPASSRLS
# that may create databases), ARGUS_UI_OS (default opensearch+http://localhost:9200), ARGUS_BIN (a built
# argus-platform instead of building one), and what core's tools/ui-suites.sh reads (NODE_PATH, UI_SHOTS, SETTLE_MS,
# UI_RETRIES, UI_PORT). Needs Go, psql, Node 18+ and Playwright. Exit code: the number of failed suites.
set -u
cd "$(dirname "$0")/.." || exit 1
os=${ARGUS_UI_OS:-opensearch+http://localhost:9200}
export UI_PG_URL=${ARGUS_UI_PG:-postgresql://argus_app:argus_app@localhost:5432/argus}
export NO_PROXY=${NO_PROXY:-localhost,127.0.0.1}
go mod download github.com/gstamatakis95/argus-core || exit 1
core=$(go list -m -f '{{.Dir}}' github.com/gstamatakis95/argus-core) || exit 1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
platform=${ARGUS_BIN:-$work/argus-platform}
[ -n "${ARGUS_BIN:-}" ] || go build -o "$platform" ./cmd/argus-platform || exit 1
# What core's suites start: the platform with the settings of one suite.
printf '#!/bin/sh\nexec "%s" "$@" --config "$0.yaml"\n' "$platform" > "$work/argus"
chmod +x "$work/argus"
suites=("$@")
[ ${#suites[@]} -eq 0 ] && suites=(alerts ask automations connect graph knowledge learning livedocs merge methods namespaces people reasoner samples smoke standards suggestions team temporal tests timeline uploads)
failed=0
port=${UI_PORT:-8790}
# Core's own retry would keep the first try's index prefix: turn it off and retry here once, on a prefix of its own.
run() {
  port=$((port + 1))
  printf 'env: test\ntelemetry: none\nsearch_url: "%s?prefix=ui%s"\n' "$os" "$2" > "$work/argus.yaml"
  UI_PORT=$port UI_RETRIES=0 ARGUS_BIN="$work/argus" bash "$core/tools/ui-suites.sh" "$1"
}
for s in "${suites[@]}"
do
  run "$s" "$s$$" && continue
  if [ "${UI_RETRIES:-1}" -gt 0 ] && run "$s" "${s}retry$$"
  then
    echo "$s passed on a second try with a fresh demo: flaky, see the first try above"
  else
    failed=$((failed + 1))
  fi
done
echo "browser suites on Postgres + OpenSearch: $(( ${#suites[@]} - failed )) of ${#suites[@]} passed"
exit "$failed"
