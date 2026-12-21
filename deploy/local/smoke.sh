#!/usr/bin/env bash
# Smoke test of the local stack through the edge Worker on http://localhost:8787 (run by `make up`; `make smoke`).
#
#  1. GET /healthz              the edge itself (does not call the origin)
#  2. GET /health               through the edge to the app (core's health: store and search engine)
#  3. GET /                     the workbench HTML, served by the edge's static assets
#  4. the migrate Job completed (ontoplatform migrate)
#  5. POST /documents           a small document through the edge with the local EDGE_API_TOKEN
#  6. OpenSearch has it         queried directly in the OpenSearch pod, without the API (so the relay put it there:
#                               Postgres -> outbox -> relay -> OpenSearch); then the relay's log shows the apply
#  7. GET /search?q=...         through the edge: the API finds it, engine opensearch
#  8. SeaweedFS                 an S3 put/get with the local keys, from the app pod (boto3)
#  9. the jobs table            `ontoplatform jobs stats` from the app pod (the queue is Postgres, docs/28)
# 10. the access service        GET /access/config.json through the edge (the stub issuer is on), the access screens
#                               at /access/, and an unauthenticated Me call answering 401 (docs/29)
# Exits non-zero at the first failed check.
# shellcheck source=deploy/local/lib.sh source-path=SCRIPTDIR
. "$(dirname "$0")/lib.sh"

pass() { printf '  \033[1;32mok\033[0m  %s\n' "$*"; }
fail() { printf '  \033[1;31mFAIL\033[0m %s\n' "$*"; exit 1; }
http() { curl -sS --noproxy '*' --max-time 30 "$@"; }

log "smoke test against $EDGE_URL (namespace $NAMESPACE)"
token="$(secret_value EDGE_API_TOKEN)"
[ -n "$token" ] || fail "no EDGE_API_TOKEN in secret $SECRET_NAME"

# 1. the edge
body="$(http "$EDGE_URL/healthz")" || fail "GET /healthz: edge not reachable"
case "$body" in *ok*) pass "GET /healthz (edge): $body" ;; *) fail "GET /healthz: $body" ;; esac

# 2. through the edge to the app
code="$(http -o /tmp/argus-smoke-health.json -w '%{http_code}' "$EDGE_URL/health")" || fail "GET /health failed"
[ "$code" = 200 ] || fail "GET /health through the edge: HTTP $code $(cat /tmp/argus-smoke-health.json)"
pass "GET /health (edge -> app): $(head -c 300 /tmp/argus-smoke-health.json)"

# 3. the workbench UI
html="$(http "$EDGE_URL/")" || fail "GET / failed"
if grep -qi '<html' <<<"$html" && ! grep -q 'Workbench UI not synced' <<<"$html"; then
  pass "GET / (workbench HTML, $(printf '%s' "$html" | wc -c | tr -d ' ') bytes: $(printf '%s' "$html" | grep -o '<title>[^<]*</title>' | head -1))"
else
  fail "GET / did not return the workbench HTML"
fi

# 4. the migration
succeeded="$(kc get job "$RELEASE-migrate" -o jsonpath='{.status.succeeded}' 2>/dev/null || true)"
[ "${succeeded:-0}" -ge 1 ] || fail "job/$RELEASE-migrate has not completed"
pass "job/$RELEASE-migrate completed: $(kc logs job/"$RELEASE-migrate" -c migrate 2>/dev/null | tr -d '\n ' | head -c 200)"

# 5. a document through the edge
word="smokeword$(LC_ALL=C tr -dc '[:lower:]' < /dev/urandom | head -c 10 || true)"
ref="smoke-$word"
doc="$(printf '{"format":"transcript_text","ref":"%s","title":"Smoke %s","content":"Alice: The %s project ships on Friday.\\nBob: Then the %s review is on Thursday."}' "$ref" "$word" "$word" "$word")"
t0="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
code="$(http -o /tmp/argus-smoke-post.json -w '%{http_code}' -X POST "$EDGE_URL/documents" \
  -H "authorization: Bearer $token" -H 'content-type: application/json' --data "$doc")" || fail "POST /documents failed"
[ "$code" = 201 ] || fail "POST /documents through the edge: HTTP $code $(cat /tmp/argus-smoke-post.json)"
pass "POST /documents (edge -> app -> Postgres): $(cat /tmp/argus-smoke-post.json)"
code="$(http -o /dev/null -w '%{http_code}' -X POST "$EDGE_URL/documents" -H 'content-type: application/json' --data "$doc")"
[ "$code" = 401 ] || fail "POST /documents without the token answered $code, not 401"
pass "POST /documents without the token is refused (401)"

# 6. the relay carried it into OpenSearch (asked directly, so no search-time refresh by the API is involved)
found=""
for _ in $(seq 1 30); do
  n="$(kc exec statefulset/"$RELEASE"-opensearch -- curl -s "http://127.0.0.1:9200/argus-*/_search?q=$word&size=0" \
       | python3 -c 'import json, sys; print(json.load(sys.stdin)["hits"]["total"]["value"])' 2>/dev/null || true)"
  if [ "${n:-0}" -gt 0 ]; then found="$n"; break; fi
  sleep 1
done
[ -n "$found" ] || fail "OpenSearch has no document with '$word' after 30 s (relay not following the outbox?)"
pass "OpenSearch holds $found search documents with '$word' (written by the relay)"
relay_line=""
for _ in $(seq 1 10); do
  relay_line="$(kc logs deployment/"$RELEASE"-relay -c relay --since-time "$t0" 2>/dev/null | grep -E '^\{"msg": ?"(applied|first build)"' | tail -1 || true)"
  [ -n "$relay_line" ] && break
  sleep 1
done
[ -n "$relay_line" ] || fail "the relay logged no apply since the POST (kubectl -n $NAMESPACE logs deploy/$RELEASE-relay)"
restarts="$(kc get pods -l app.kubernetes.io/component=relay -o jsonpath='{.items[0].status.containerStatuses[0].restartCount}')"
pass "relay applied it (restarts: ${restarts:-?}): $relay_line"

# 7. search through the edge
code="$(http -o /tmp/argus-smoke-search.json -w '%{http_code}' -H "authorization: Bearer $token" "$EDGE_URL/search?q=$word&limit=5")"
[ "$code" = 200 ] || fail "GET /search: HTTP $code $(head -c 300 /tmp/argus-smoke-search.json)"
grep -q "$word" /tmp/argus-smoke-search.json || fail "GET /search did not find '$word': $(head -c 500 /tmp/argus-smoke-search.json)"
engine="$(http -H "authorization: Bearer $token" "$EDGE_URL/search/status" \
          | python3 -c 'import json, sys; print(json.load(sys.stdin).get("engine", ""))' 2>/dev/null || true)"
[ "$engine" = opensearch ] || fail "search engine is '$engine', not opensearch"
pass "GET /search?q=$word (edge -> app -> OpenSearch) found it; engine: $engine"

# 8. SeaweedFS (S3 for R2)
s3="$(kc exec deployment/"$RELEASE"-app -c app -- python -c "
import boto3
s3 = boto3.client('s3')
s3.put_object(Bucket='argus-raw-local', Key='smoke/$word.txt', Body=b'$word')
print(s3.get_object(Bucket='argus-raw-local', Key='smoke/$word.txt')['Body'].read().decode())
s3.delete_object(Bucket='argus-raw-local', Key='smoke/$word.txt')" 2>&1)" || fail "SeaweedFS S3 put/get failed: $s3"
[ "$s3" = "$word" ] || fail "SeaweedFS returned '$s3'"
pass "SeaweedFS S3 put/get/delete in bucket argus-raw-local"

# 9. the jobs table the worker claims from (the queue is Postgres; docs/28)
jobs="$(kc exec deployment/"$RELEASE"-app -c app -- ontoplatform jobs stats 2>&1)" || fail "jobs stats failed: $jobs"
case "$jobs" in *'"ready"'*) pass "jobs table answers (ontoplatform jobs stats)" ;; *) fail "jobs stats: $jobs" ;; esac

# 10. the access service through the edge (sign-in, workspaces, teams, invites; docs/29)
cfg="$(http "$EDGE_URL/access/config.json")" || fail "GET /access/config.json failed"
case "$cfg" in *'"stub":true'*) pass "GET /access/config.json (edge -> access, stub issuer on)" ;;
  *) fail "GET /access/config.json: $cfg" ;; esac
code="$(http -o /dev/null -w '%{http_code}' "$EDGE_URL/access/")" || fail "GET /access/ failed"
[ "$code" = 200 ] || fail "GET /access/ through the edge: HTTP $code"
pass "GET /access/ (the access screens)"
code="$(http -o /dev/null -w '%{http_code}' -X POST -H 'content-type: application/json' -d '{}' \
  "$EDGE_URL/argus.access.v1.AccessService/Me")" || fail "POST AccessService/Me failed"
[ "$code" = 401 ] || fail "AccessService/Me without a token: HTTP $code (want 401)"
pass "AccessService/Me without a sign-in answers 401"

# 11. the app's Postgres role is subject to row-level security (no SUPERUSER, no BYPASSRLS)
rls="$(kc exec deployment/"$RELEASE"-app -c app -- python -c "
import os, sqlalchemy as sa
e = sa.create_engine(os.environ['ONTOSVC_DATABASE_URL'].replace('postgresql://', 'postgresql+psycopg://', 1))
with e.connect() as c:
    print(c.execute(sa.text('SELECT current_user, rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user')).one())
" 2>&1)" || fail "role check failed: $rls"
case "$rls" in *", False)") pass "app connects as a role row-level security applies to: $rls" ;; *) fail "app role bypasses RLS: $rls" ;; esac

# The worker is reported, not checked.
worker="$(kc get pods -l app.kubernetes.io/component=worker --no-headers 2>/dev/null | awk '{print $2, $3, "restarts=" $4}' | head -1)"
printf '  --  worker pod: %s\n' "${worker:-none}"
rm -f /tmp/argus-smoke-*.json
log "smoke: all checks passed"
