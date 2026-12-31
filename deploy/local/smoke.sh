#!/usr/bin/env bash
# Smoke test of the local stack through the edge Worker on http://localhost:8787 (run by `make up`, `make smoke`).
#
#  1. GET /healthz              the edge itself (does not call the origin)
#  2. GET /health               through the edge to the app (core's health: store and search engine)
#  3. GET /                     the workbench HTML, served by the edge's static assets
#                               and the guides of both repositories at /docs/, which the app holds
#  4. the migrate Job completed (argus-platform migrate)
#  5. signing in                the first owner signs in through the edge with the stand-in for Cognito, and an agent's
#                               token that is none is refused (docs/pages/access.html)
#  6. IngestService/PutDocument  a small document through the edge with the local EDGE_API_TOKEN
#  7. OpenSearch has it         queried directly in the OpenSearch pod, without the API (so the relay put it there:
#                               Postgres -> outbox -> relay -> OpenSearch), then the relay's log shows the apply
#  8. SearchService/Search      through the edge: the API finds it, engine opensearch
#  9. argus-platform check      in the app pod: an object goes into and out of the uploads bucket (SeaweedFS), the jobs
#                               table answers (docs/pages/jobs.html), and the Postgres role is bound by row-level security
# 10. a file                    dropped on the workbench through the edge. The worker takes its job and reads it
# 11. a large file              sent straight into the bucket with the form that the app gives, as an agent does
#
# Checks 6 to 11 work in a workspace of their own, which is deleted at the end, also after a failure. The first owner
# signs in before that, because whoever runs Argus would own the workspace default otherwise. So the first look at the
# local stack is the one that every new workspace gives, with the sample in it.
# Exits non-zero at the first failed check.
# shellcheck source=deploy/local/lib.sh source-path=SCRIPTDIR
. "$(dirname "$0")/lib.sh"

pass() {
  printf '  \033[1;32mok\033[0m  %s\n' "$*"
}
fail() {
  printf '  \033[1;31mFAIL\033[0m %s\n' "$*"
  exit 1
}
http() {
  curl -sS --noproxy '*' --max-time 30 "$@"
}
# call <file> <service/method> <message> makes a call through the edge as a machine and prints the status.
call() {
  http --compressed -o "$1" -w '%{http_code}' "${as_machine[@]}" -H "argus-tenant: $workspace" \
    -H 'content-type: application/json' --data "$3" "$EDGE_URL/argus.$2"
}
# clean deletes what this run made.
clean() {
  if [ -n "$workspace" ]
  then
    call /dev/null access.v1.AccessService/DeleteWorkspace "{\"tenant\":\"$workspace\",\"confirm\":\"$workspace\"}" >/dev/null \
      || log "the workspace $workspace of this run is still there"
  fi
  rm -f /tmp/argus-smoke-*
}
# field reads one value of a JSON file, such as: field job.id file
field() {
  python3 -c 'import json, sys
v = json.load(open(sys.argv[2]))
for k in sys.argv[1].split("."):
    v = v[k]
print(v)' "$1" "$2"
}

log "smoke test against $EDGE_URL (namespace $NAMESPACE)"
token="$(secret_value EDGE_API_TOKEN)"
[ -n "$token" ] || fail "no EDGE_API_TOKEN in secret $SECRET_NAME"
as_machine=(-H "authorization: Bearer $token")
workspace=""
trap clean EXIT

# 1. the edge
body="$(http "$EDGE_URL/healthz")" || fail "GET /healthz: edge not reachable"
case "$body" in *ok*) pass "GET /healthz (edge): $body" ;; *) fail "GET /healthz: $body" ;; esac

# 2. through the edge to the app
code="$(http -o /tmp/argus-smoke-health.json -w '%{http_code}' "$EDGE_URL/health")" || fail "GET /health failed"
[ "$code" = 200 ] || fail "GET /health through the edge: HTTP $code $(cat /tmp/argus-smoke-health.json)"
pass "GET /health (edge -> app): $(head -c 300 /tmp/argus-smoke-health.json)"

# 3. the workbench UI
html="$(http "$EDGE_URL/")" || fail "GET / failed"
if grep -qi '<html' <<<"$html" && ! grep -q 'Workbench UI not synced' <<<"$html"
then
  pass "GET / (workbench HTML, $(printf '%s' "$html" | wc -c | tr -d ' ') bytes: $(printf '%s' "$html" | grep -o '<title>[^<]*</title>' | head -1))"
else
  fail "GET / did not return the workbench HTML"
fi

http -o /dev/null -D - "$EDGE_URL/" | grep -qi "^content-security-policy:.*frame-ancestors 'self'" \
  || fail "GET / comes without its Content-Security-Policy"

for guide in how-it-works.html platform/hosting.html
do
  code="$(http -o /tmp/argus-smoke-guide.json -w '%{http_code}' "$EDGE_URL/docs/$guide")" || fail "GET /docs/$guide failed"
  if [ "$code" != 200 ] || ! grep -q '<h1' /tmp/argus-smoke-guide.json
  then
    fail "GET /docs/$guide: HTTP $code"
  fi
done
pass "GET /docs/ (the guides of argus-knowledge-base and of the platform, edge -> app)"

# 4. the migration
succeeded="$(kc get job "$RELEASE-migrate" -o jsonpath='{.status.succeeded}' 2>/dev/null || true)"
[ "${succeeded:-0}" -ge 1 ] || fail "job/$RELEASE-migrate has not completed"
pass "job/$RELEASE-migrate completed: $(kc logs job/"$RELEASE-migrate" -c migrate 2>/dev/null | tr -d '\n ' | head -c 200)"

# 5. signing in through the edge (docs/pages/access.html): the way there, the stand-in's page, the way back, and the session
jar="$(mktemp)"
as_browser() {
  http -b "$jar" -c "$jar" -o /dev/null -w '%{redirect_url}' "$@"
}
page="$(as_browser "$EDGE_URL/sign-in/stub?to=/")" || fail "GET /sign-in/stub failed"
param() {
  printf '%s' "$page" | sed -E "s/.*[?&]$1=([^&]*).*/\1/"
}
back="$(as_browser --data-urlencode email=owner@example.org -d "client_id=$(param client_id)&state=$(param state)" \
  -d "redirect_uri=$(param redirect_uri)&code_challenge=$(param code_challenge)" "${page%%\?*}")" || fail "$page failed"
as_browser "$back" >/dev/null || fail "coming back from the sign-in failed"
me="$(http --compressed -b "$jar" -H "origin: $EDGE_URL" -H 'sec-fetch-site: same-origin' \
  -H 'content-type: application/json' -d '{}' "$EDGE_URL/argus.access.v1.AccessService/Me")" || fail "POST AccessService/Me failed"
rm -f "$jar"
case "$me" in *owner@example.org*) pass "signing in through the edge" ;; *) fail "AccessService/Me says $me" ;; esac
code="$(http -o /dev/null -w '%{http_code}' -H 'authorization: Bearer argus_no_token' "$EDGE_URL/ontology/export")" || true
[ "$code" = 401 ] || fail "a made-up token: HTTP $code (want 401)"
pass "a made-up token is refused"

# 6. a document through the edge, into a workspace of this run
word="smokeword$(LC_ALL=C tr -dc '[:lower:]' < /dev/urandom | head -c 10 || true)"
code="$(call /tmp/argus-smoke-workspace.json access.v1.AccessService/CreateWorkspace \
  "{\"id\":\"$word\",\"name\":\"Smoke test $word\"}")" || fail "CreateWorkspace failed"
[ "$code" = 200 ] || fail "CreateWorkspace: HTTP $code $(cat /tmp/argus-smoke-workspace.json)"
workspace="$word"
ref="smoke-$word"
doc="$(printf '{"format":"transcript_text","ref":"%s","title":"Smoke %s","content":"Alice: The %s project ships on Friday.\\nBob: Then the %s review is on Thursday."}' "$ref" "$word" "$word" "$word")"
t0="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
put=ingest.v1.IngestService/PutDocument
code="$(call /tmp/argus-smoke-post.json "$put" "$doc")" || fail "PutDocument failed"
[ "$code" = 200 ] || fail "PutDocument through the edge: HTTP $code $(cat /tmp/argus-smoke-post.json)"
pass "PutDocument (edge -> app -> Postgres): $(cat /tmp/argus-smoke-post.json)"
code="$(http -o /dev/null -w '%{http_code}' "$EDGE_URL/argus.$put" -H 'content-type: application/json' --data "$doc")"
[ "$code" = 401 ] || fail "PutDocument without the token answered $code, not 401"
pass "PutDocument without the token is refused (401)"

# 7. the relay carried it into OpenSearch (asked directly, so no search-time refresh by the API is involved)
found=""
for _ in $(seq 1 30)
do
  n="$(kc exec statefulset/"$RELEASE"-opensearch -- curl -s "http://127.0.0.1:9200/argus-*/_search?q=$word&size=0" \
       | python3 -c 'import json, sys
print(json.load(sys.stdin)["hits"]["total"]["value"])' 2>/dev/null || true)"
  if [ "${n:-0}" -gt 0 ]
  then
    found="$n"
    break
  fi
  sleep 1
done
[ -n "$found" ] || fail "OpenSearch has no document with '$word' after 30 s (relay not following the outbox?)"
pass "OpenSearch holds $found search documents with '$word' (written by the relay)"
relay_line=""
for _ in $(seq 1 10)
do
  relay_line="$(kc logs deployment/"$RELEASE"-relay -c relay --since-time "$t0" 2>/dev/null | grep -E '"(msg|message)":"relay applied"' | tail -1 || true)"
  [ -n "$relay_line" ] && break
  sleep 1
done
[ -n "$relay_line" ] || fail "the relay logged no apply since the POST (kubectl -n $NAMESPACE logs deploy/$RELEASE-relay)"
restarts="$(kc get pods -l app.kubernetes.io/component=relay -o jsonpath='{.items[0].status.containerStatuses[0].restartCount}')"
pass "relay applied it (restarts: ${restarts:-?}): $relay_line"

# 8. search through the edge
code="$(call /tmp/argus-smoke-search.json search.v1.SearchService/Search "{\"query\":\"$word\",\"limit\":5}")"
[ "$code" = 200 ] || fail "Search: HTTP $code $(head -c 300 /tmp/argus-smoke-search.json)"
grep -q "$word" /tmp/argus-smoke-search.json || fail "Search did not find '$word': $(head -c 500 /tmp/argus-smoke-search.json)"
engine="$(call /dev/stdout search.v1.SearchService/Status '{}' | sed 's/200$//' \
          | python3 -c 'import json, sys
print(json.load(sys.stdin).get("engine", ""))' 2>/dev/null || true)"
[ "$engine" = opensearch ] || fail "search engine is '$engine', not opensearch"
pass "Search for $word (edge -> app -> OpenSearch) found it, engine: $engine"

# 9. what the app depends on, tried from its own pod
checked="$(kc exec deployment/"$RELEASE"-app -c app -- argus-platform check 2>/dev/null)" || fail "argus-platform check failed: \
$(kc exec deployment/"$RELEASE"-app -c app -- argus-platform check 2>&1 | tail -3)"
grep -q '"bucket": "ok"' <<<"$checked" || fail "the uploads bucket was not checked: $checked"
grep -q '"role": "argus_app"' <<<"$checked" || fail "the app is not the role argus_app: $checked"
pass "argus-platform check: S3 put/get/delete, the jobs table, a role row-level security applies to"

# 10. a file dropped on the workbench: the app puts it in the bucket and queues a job, the worker reads it
code="$(printf '# %s\n\nAcme Corp uses the Summit plan.\n' "$word" | http -o /tmp/argus-smoke-upload.json -w '%{http_code}' \
  -X POST "$EDGE_URL/ui/uploads?name=$word.md" "${as_machine[@]}" -H "argus-tenant: $workspace" \
  -H 'content-type: application/octet-stream' --data-binary @-)" || fail "POST /ui/uploads failed"
[ "$code" = 202 ] || fail "POST /ui/uploads: HTTP $code $(cat /tmp/argus-smoke-upload.json)"
upload="$(field id /tmp/argus-smoke-upload.json)"
state=""
for _ in $(seq 1 60)
do
  state="$(call /dev/stdout knowledge.v1.SourcesService/ListUploads "{\"ids\":[\"$upload\"]}" | sed 's/200$//' \
           | python3 -c 'import json, sys
print(json.load(sys.stdin)["items"][0]["status"])' 2>/dev/null || true)"
  case "$state" in done | failed) break ;; esac
  sleep 1
done
[ "$state" = "done" ] || fail "the worker did not read upload $upload in 60 s (status: ${state:-none}): \
$(kc logs deployment/"$RELEASE"-worker -c worker --tail 5 2>&1)"
pass "a dropped file was read by the worker (edge -> app -> S3 and queue -> worker)"

# 11. a large file: the app gives a form, the file goes from this machine into the bucket, and the worker reads it
printf '# Plans %s\n\nGlobex uses the Meridian plan.\n' "$word" > /tmp/argus-smoke-large.md
platform() {
  http -o /tmp/argus-smoke-job.json -w '%{http_code}' "${as_machine[@]}" -H "argus-tenant: $workspace" "$EDGE_URL/platform/$1" "${@:2}"
}
code="$(platform uploads -H 'content-type: application/json' --data "{\"filename\":\"large-$word.md\",\
\"content_type\":\"text/markdown\",\"size\":$(wc -c < /tmp/argus-smoke-large.md)}")" || fail "POST /platform/uploads failed"
[ "$code" = 201 ] || fail "POST /platform/uploads: HTTP $code $(cat /tmp/argus-smoke-job.json)"
job="$(field job.id /tmp/argus-smoke-job.json)"
bucket="$(field upload.url /tmp/argus-smoke-job.json)"
form=()
while IFS= read -r pair
do
  form+=(--form-string "$pair")
done < <(python3 -c 'import json
for k, v in json.load(open("/tmp/argus-smoke-job.json"))["upload"]["fields"].items():
    print(k + "=" + v)')
code="$(http -o /tmp/argus-smoke-form.txt -w '%{http_code}' "${form[@]}" -F "file=@/tmp/argus-smoke-large.md" "$bucket")" \
  || fail "the bucket is not at $bucket (a cluster of before has no port for it: make down, then make up)"
case "$code" in 2*) ;; *) fail "sending the file to $bucket: HTTP $code $(cat /tmp/argus-smoke-form.txt)" ;; esac
code="$(platform "uploads/$job/complete" -X POST)" || fail "completing the upload failed"
[ "$code" = 202 ] || fail "completing the upload: HTTP $code $(cat /tmp/argus-smoke-job.json)"
state=""
for _ in $(seq 1 60)
do
  platform "jobs/$job" >/dev/null || true
  state="$(field job.state /tmp/argus-smoke-job.json 2>/dev/null || true)"
  case "$state" in done | dead) break ;; esac
  sleep 1
done
[ "$state" = "done" ] || fail "the worker did not read the large file in 60 s: $(cat /tmp/argus-smoke-job.json)"
pass "a large file went straight into the bucket at $bucket and was read by the worker"

log "smoke: all checks passed"
