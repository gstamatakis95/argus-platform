#!/usr/bin/env bash
# Run argus-core's workbench browser suites on Postgres + OpenSearch through the platform's adapters: each suite gets
# its own Postgres schema (ui_<suite>) and OpenSearch index prefix (ui<suite>), so every demo starts empty.
#
#   cd <argus-core checkout at the pinned release> && <this repo>/tools/ui-on-services.sh [suite ...]
#
# Environment: ARGUS_UI_PG (default postgresql://argus_app:argus_app@localhost:5432/argus, a role without BYPASSRLS),
# ARGUS_UI_OS (default opensearch+http://localhost:9200), and what core's tools/ui-suites.sh reads (NODE_PATH,
# UI_SHOTS, SETTLE_MS). Exit code: the number of failed suites.
set -u
pg=${ARGUS_UI_PG:-postgresql://argus_app:argus_app@localhost:5432/argus}
os=${ARGUS_UI_OS:-opensearch+http://localhost:9200}
export NO_PROXY=${NO_PROXY:-localhost,127.0.0.1}
[ -x tools/ui-suites.sh ] || { echo "run this from an argus-core checkout (tools/ui-suites.sh not found)" >&2; exit 2; }
suites=("$@")
[ ${#suites[@]} -eq 0 ] && suites=(alerts ask graph knowledge learning smoke standards team temporal timeline uploads)
failed=0
for s in "${suites[@]}"; do
  UI_DB_URL="$pg?schema=ui_$s" ONTOSVC_SEARCH_URL="$os?prefix=ui$s" tools/ui-suites.sh "$s" || failed=$((failed + 1))
done
echo "browser suites on Postgres + OpenSearch: $(( ${#suites[@]} - failed )) of ${#suites[@]} passed"
exit "$failed"
