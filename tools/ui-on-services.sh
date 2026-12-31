#!/usr/bin/env bash
# Run argus-knowledge-base's workbench browser suites against argus-platform on Postgres + OpenSearch. Core's own runner
# gives each suite an empty database and an index prefix of its own, runs some side by side and tries a failed one again.
# The suites and the sample data are those of the argus-knowledge-base commit go.mod pins, read from the Go module cache.
#
#   tools/ui-on-services.sh [suite ...]
#
# Environment: ARGUS_UI_PG (default postgresql://argus_app:argus_app@localhost:5432/argus, a role without BYPASSRLS
# that may create databases), ARGUS_UI_OS (default opensearch+http://localhost:9200), ARGUS_BIN (a built
# argus-platform instead of building one), and what core's tools/ui-suites.sh reads (NODE_PATH, UI_SHOTS, SETTLE_MS,
# UI_RETRIES, UI_PORT, UI_JOBS). Needs Go, psql, Node 18+ and Playwright. Exit code: the number of failed suites.
set -u
cd "$(dirname "$0")/.." || exit 1
export UI_PG_URL=${ARGUS_UI_PG:-postgresql://argus_app:argus_app@localhost:5432/argus}
export UI_OS_URL=${ARGUS_UI_OS:-opensearch+http://localhost:9200}
go mod download github.com/gstamatakis95/argus-knowledge-base || exit 1
core=$(go list -m -f '{{.Dir}}' github.com/gstamatakis95/argus-knowledge-base) || exit 1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
platform=${ARGUS_BIN:-$work/argus-platform}
[ -n "${ARGUS_BIN:-}" ] || go build -o "$platform" ./cmd/argus-platform || exit 1
# What core's runner starts as "argus demo -static <folder> ...": the platform with settings for a test. The folder is
# core's copy of the workbench that counts the controls used, which only core needs.
printf 'env: test\ntelemetry: none\n' > "$work/argus.yaml"
printf '#!/bin/sh\nshift 3\nexec "%s" demo --config "%s/argus.yaml" "$@"\n' "$platform" "$work" > "$work/argus"
chmod +x "$work/argus"
# Every suite of the pinned core runs, so a new one is taken along with the pin, but for those that cannot run here:
#   password   it signs in with a username and a password. The platform has none, people sign in with a provider.
left_out=" password "
suites=("$@")
if [ ${#suites[@]} -eq 0 ]
then
  for file in "$core"/tests/ui/*.js
  do
    name=$(basename -s .js "$file")
    [[ $left_out == *" $name "* ]] || suites+=("$name")
  done
fi
ARGUS_BIN="$work/argus" bash "$core/tools/ui-suites.sh" "${suites[@]}"
