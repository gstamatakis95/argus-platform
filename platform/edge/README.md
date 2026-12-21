# platform/edge: the Argus edge Worker

One Cloudflare Worker (TypeScript, wrangler 4) with three jobs (docs/24 sections 5 and 6.0, docs/23 sections 2 and 3):

1. **Gateway.** Serves the workbench UI as Workers static assets and proxies everything else to the Python origin,
   adding a request id, W3C and Datadog trace headers, bearer auth on writes, a per-IP rate limit, the edge
   signature `x-argus-edge-auth`, and an edge cache for immutable past reads (`tx_at`/`as_of` in the past).
2. **Wikipedia tap.** A Durable Object holds the EventStreams SSE connection, filters it to a tracked set of pages
   and Wikidata items, archives accepted events to R2 and hands them to a per-page debouncer.
3. **Per-page debounce.** One Durable Object per page coalesces a burst of edits into one `SourceEvent` on the
   `CHANGES` queue, and drops bursts that undo themselves. The Python worker pulls the queue over HTTP.

Code borrowed from argus (`apps/gateway/src/{auth,limits,log,trace,http,errors}.ts`) and the behaviour of
`crates/argus-wiki` (SSE parser, offset-array `Last-Event-ID`, canaries, backoff) were ported and cut down; nothing
Lance or engine specific came along.

## Run locally (no Cloudflare account)

```sh
pnpm install
pnpm mock-stream                      # mock EventStreams on 127.0.0.1:8099 (replays test/fixtures/*.jsonl)
pnpm dev                              # wrangler dev --env local --local on 127.0.0.1:8787 (syncs ./public first)
# optional: the Python app on 127.0.0.1:8000 for the proxied routes (else they answer 502)

curl -X PUT localhost:8787/internal/tap/pages -H 'content-type: application/json' \
  --data @test/fixtures/tracked.json   # track Apple Inc., Microsoft, Nvidia, Q312, Q2283, Q182477, ...
curl localhost:8787/internal/tap/status
curl -X POST localhost:8787/internal/queue/messages/pull -H 'content-type: application/json' \
  -d '{"batch_size":10,"visibility_timeout_ms":30000}'
```

Messages appear after `DEBOUNCE_SECONDS` (900); add `--var DEBOUNCE_SECONDS:5` to `pnpm dev` for a quick look. Copy
`.dev.vars.example` to `.dev.vars` to turn auth on locally. Point at the real stream with
`--var WIKI_STREAM_URL:https://stream.wikimedia.org/v2/stream/recentchange` (set `WIKI_CONTACT` then).

`pnpm run check` runs typecheck (with `wrangler types`), Biome, the Vitest suite (on `@cloudflare/vitest-plugin`,
env `local`, the mock stream started by `vitest.config.ts`) and `wrangler deploy --dry-run --env dev`.

## Routes

| Method | Path | What | Auth |
| --- | --- | --- | --- |
| GET | `/`, `/app/*` | workbench UI (static assets, from `core/src/ontosvc/static/app` via `scripts/sync-assets.mjs`) | none |
| GET | `/healthz` | edge liveness; does not call the origin | none |
| GET | `/internal/tap/status` | connected, last event id and time, lag, counts, tracked totals, next alarm | shared secret or API token |
| GET, PUT | `/internal/tap/pages` | read or replace the tracked set: JSON list of `{wiki, title, page_id?}` or `"Q123"` | shared secret or API token |
| POST | `/internal/tap/start`, `/internal/tap/stop` | start or stop the tap's alarm chain | shared secret or API token |
| POST | `/internal/queue/messages/pull` | local queue: same JSON as the Cloudflare pull API (env `local` only) | shared secret |
| POST | `/internal/queue/messages/ack` | local queue: same JSON as the Cloudflare ack API (env `local` only) | shared secret |
| any | `/mcp`, `/mcp/*` | pass-through to the origin, body and response streamed unchanged, never cached | API token |
| GET, HEAD | anything else | proxied; cached at the edge when `tx_at`/`as_of` is past (see below) | none at the edge |
| other | anything else | proxied | API token |

*API token* = `Authorization: Bearer <EDGE_API_TOKEN>`; off in env `local` while the secret is unset, 503 elsewhere
while it is unset. *Shared secret* = `x-argus-edge-auth: <ORIGIN_SHARED_SECRET>` or
`Authorization: Bearer <ORIGIN_SHARED_SECRET>`; open in env `local` while unset. A Cloudflare Access JWT
(`cf-access-jwt-assertion`) and the caller's own `Authorization` are forwarded to the origin unchanged; the edge
does not verify the Access JWT.

**Past-read cache.** A GET whose `tx_at` (or `as_of`) parses as an ISO date or instant at least
`PAST_READ_MARGIN_SECONDS` (60) in the past is stored with the Cache API for a year (`x-edge-cache: HIT|MISS`).
The key is the URL with sorted parameters plus a hash prefix of the caller's `Authorization`. Not cached: `valid_at`
alone, `Range`, `/ui/team/*`, `/health*`, `/mcp`, non-200 answers, `set-cookie`, `no-store`/`private`. The Cache API
does nothing on `*.workers.dev`; it needs a custom domain.

## Durable Objects

[![Diagram: the edge Worker, the tap and the queue](../../docs/diagrams/platform-edge/01-edge.svg)](../../docs/diagrams/platform-edge/01-edge.d2)

- **WikiTap** (name `tap`). An alarm runs one session: one streaming fetch, read until the server ends it, it
  fails, or `TAP_SESSION_SECONDS` (840; an outbound connection keeps a DO alive at most 15 minutes) pass. Then the
  next alarm: 1 s after a session that received events, else exponential backoff with full jitter, 1 s to 60 s.
  A watchdog alarm is set before each session, and a cron (`*/5`) calls `ensureRunning()`. The SSE `id` (a JSON
  array of per-partition offsets) is stored as-is and sent as `Last-Event-ID`; it is saved only after an accepted
  event is in R2 and in its debouncer. A 4xx on a stored id clears it and resumes with `?since=<last event dt>`.
  Filter: canary events skipped, namespace 0 only (articles and Wikidata items), `edit`/`new`/`log delete|restore`,
  bots skipped unless `TAP_INCLUDE_BOTS`, tracked pages only. The User-Agent is `WIKI_USER_AGENT` plus the
  `WIKI_CONTACT` secret; outside env `local` the tap refuses to connect without a contact.
- **PageDebouncer** (name `<wiki>:<page_id>`, or `<wiki>:title:<title>` when the page id is unknown). The first
  event of a burst sets an alarm `DEBOUNCE_SECONDS` (900) later; later events replace the head without moving it.
  On the alarm, an edit whose sha1 equals the base sha1 (the parent of the burst's first revision when the stream
  carries it, else the last emitted sha1) is dropped; otherwise one message is sent with `first_rev_id`,
  `revs_in_burst` and `parent_rev_id` = the revision before the burst. Events at or below the highest rev_id seen,
  and recently seen event ids, are ignored, so replays after a crash add nothing. A failed send throws, and the
  runtime retries the alarm.
- **QueueBuffer** (name `changes`, env `local` only). The Worker is the push consumer of `CHANGES` locally and
  stores messages here, serving Cloudflare's pull/ack semantics: leases with a visibility timeout, attempts
  counted, `retries[].delay_seconds`, dropped after `QUEUE_MAX_RETRIES` (3) deliveries.

**recentchange or page_change.** `recentchange` (the configured default, as briefed) carries neither the page id nor
the revision sha1. So with it `page_id` comes only from the tracked entry, `sha1` is null, and the sha1 no-op drop
never fires. `mediawiki.page_change.v1` carries both (and the parent's sha1). The tap parses either, chosen per
event by `$schema`; switching is one var: `WIKI_STREAM_URL=https://stream.wikimedia.org/v2/stream/mediawiki.page_change.v1`.

## SourceEvent

Contract: [`contracts/source-event.schema.json`](../../contracts/source-event.schema.json) (JSON Schema 2020-12),
TypeScript in `src/source-event.ts`. Sent as `contentType: "text"` (the JSON text), so a pull consumer reads `body`
verbatim: `json.loads(message["body"])`. (Cloudflare documents `json` bodies as base64 for pull consumers; `text`
avoids that.) `user` is never an IP: logged-out editors become `"anonymous"`. `raw` is the head event as received.

## The Python queue client: one client, two base URLs

| | Base URL | Token |
| --- | --- | --- |
| Cloudflare | `https://api.cloudflare.com/client/v4/accounts/{account_id}/queues/{queue_id}` | API token with Queues read+write |
| local | `http://127.0.0.1:8787/internal/queue` | `ORIGIN_SHARED_SECRET` (or none while unset) |

Both: `POST {base}/messages/pull` and `POST {base}/messages/ack` with `Authorization: Bearer <token>`.

```jsonc
// pull request (both fields optional; batch_size 1..100, default 5; visibility_timeout_ms default 30000, max 12 h)
{ "batch_size": 10, "visibility_timeout_ms": 30000 }
// pull response
{ "success": true, "errors": [], "messages": [],
  "result": { "message_backlog_count": 7, "messages": [
    { "body": "{\"schema_version\":1,…}", "id": "93d8fc34…", "timestamp_ms": 1797859646000, "attempts": 1,
      "metadata": { "CF-sourceMessageSource": "worker", "CF-Content-Type": "text" }, "lease_id": "ZdfdRKNY…" } ] } }
// ack request (either list may be empty; delay_seconds optional)
{ "acks": [{ "lease_id": "…" }], "retries": [{ "lease_id": "…", "delay_seconds": 60 }] }
// ack response
{ "success": true, "errors": [], "messages": [], "result": { "ackCount": 1, "retryCount": 1, "warnings": {} } }
```

The queue in the cloud needs an HTTP pull consumer, which Wrangler config can no longer declare:
`wrangler queues consumer http add argus-changes-dev` (or Terraform).

## Configuration

Vars (wrangler.jsonc): `EDGE_ENV`, `ORIGIN_URL`, `WIKI_STREAM_URL`, `WIKI_USER_AGENT`, `DEBOUNCE_SECONDS`,
`TAP_INCLUDE_BOTS`, `TAP_AUTOSTART`, `TAP_SESSION_SECONDS`, `RATE_LIMIT_PER_MINUTE`, `PAST_READ_MARGIN_SECONDS`,
`QUEUE_MAX_RETRIES` (local). Secrets: `EDGE_API_TOKEN`, `ORIGIN_SHARED_SECRET`, `WIKI_CONTACT`. Bindings: `ASSETS`,
`TAP`, `PAGE`, `BUFFER` (local), `RAW` (R2), `CHANGES` (Queue producer), `RL` (rate limiting), and optionally
`ORIGIN` (a Workers VPC service to the Tunnel; then `ORIGIN_URL` only supplies the path base and Host). env `dev` is
`argus-edge-dev` on workers.dev; no account id is committed (`CLOUDFLARE_ACCOUNT_ID`). Nothing here deploys:
`pnpm build` is `wrangler deploy --dry-run`.
