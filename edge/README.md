# edge: the Argus edge Worker

One Cloudflare Worker (TypeScript, wrangler 4) with three jobs. Where it sits in the whole service is in the [overview](../docs/overview.md).

1. **Gateway.** Serves the workbench UI from Workers static assets (after the login, `run_worker_first`) and proxies everything else to the origin,
   checking the Cloudflare Access login of every request (`src/login.ts`),
   adding a request id, W3C and Datadog trace headers, bearer auth on machine writes, a per-IP rate limit, the edge
   signature `x-argus-edge-auth`, and an edge cache for immutable past reads (`tx_at`/`as_of` in the past).
2. **Wikipedia tap.** A Durable Object holds the EventStreams SSE connection, filters it to a tracked set of pages
   and Wikidata items, archives accepted events to R2 and hands them to a per-page debouncer.
3. **Per-page debounce.** One Durable Object per page coalesces a burst of edits into one `SourceEvent`, files it
   as a job on the origin (`POST /internal/jobs`, `src/jobs.ts`), and drops bursts that undo themselves. There is
   no queue service: the origin's Postgres jobs table is the queue ([docs/jobs.md](../docs/jobs.md)).

Code borrowed from argus (`apps/gateway/src/{auth,limits,log,trace,http,errors}.ts`) and the behaviour of
`crates/argus-wiki` (SSE parser, offset-array `Last-Event-ID`, canaries, backoff) were ported and cut down. Nothing
Lance or engine specific came along.

## Run locally (no Cloudflare account)

```sh
pnpm install
pnpm mock-stream                      # mock EventStreams on 127.0.0.1:8099 (replays test/fixtures/*.jsonl)
pnpm dev                              # wrangler dev --env local --local on 127.0.0.1:8787 (syncs ./public first)
# optional: the app (`argus-platform serve`) on 127.0.0.1:8000 for the proxied routes (else they answer 502)

curl -X PUT localhost:8787/internal/tap/pages -H 'content-type: application/json' \
  --data @test/fixtures/tracked.json   # track Apple Inc., Microsoft, Nvidia, Q312, Q2283, Q182477, ...
curl localhost:8787/internal/tap/status
# with the app running: argus-platform jobs stats
```

Jobs appear after `DEBOUNCE_SECONDS` (900), add `--var DEBOUNCE_SECONDS:5` to `pnpm dev` for a quick look. Copy
`.dev.vars.example` to `.dev.vars` to turn auth on locally. Point at the real stream with
`--var WIKI_STREAM_URL:https://stream.wikimedia.org/v2/stream/recentchange` (set `WIKI_CONTACT` then).

`pnpm run check` runs typecheck (with `wrangler types`), Biome, the Vitest suite (on `@cloudflare/vitest-plugin`,
env `local`, the mock stream started by `vitest.config.ts`) and `wrangler deploy --dry-run --env dev`.

## Routes

Outside env `local` every route but `/healthz` first needs a valid Cloudflare Access login, a person's or a service
token's. Access checks it in front of the Worker, and the Worker checks the signed token again
(`cf-access-jwt-assertion`, against `ACCESS_TEAM_DOMAIN` and `ACCESS_AUD`). While either setting is empty the Worker
answers 503. The column *Auth* says what is needed on top of that.

| Method | Path | What | Auth |
| --- | --- | --- | --- |
| GET | `/`, `/app/*` | workbench UI (static assets, argus-core's, via `scripts/sync-assets.mjs`) | none |
| GET | `/healthz` | edge liveness, does not call the origin | none |
| GET | `/internal/tap/status` | connected, last event id and time, lag, counts, tracked totals, next alarm | shared secret or API token |
| GET, PUT | `/internal/tap/pages` | read or replace the tracked set: JSON list of `{wiki, title, page_id?}` or `"Q123"` | shared secret or API token |
| POST | `/internal/tap/start`, `/internal/tap/stop` | start or stop the tap's alarm chain | shared secret or API token |
| any | `/mcp`, `/mcp/*` | pass-through to the origin, body and response streamed unchanged, never cached | API token |
| any | `/access/*`, `/argus.access.v1.AccessService/*` | pass-through to the access service (`ACCESS_URL`, docs/access.md): the access screens and their Connect/gRPC API, 404 while `ACCESS_URL` is unset | the person's sign-in token, checked by the access service |
| any | `/stub-idp/*` | pass-through to the access service's stub sign-in issuer, env `local` only (404 elsewhere) | none (local only) |
| GET, HEAD | anything else | proxied. Cached at the edge when `tx_at`/`as_of` is past (see below) | none at the edge |
| other | anything else | proxied | a signed-in person on our own pages (`Origin` is the edge itself), or the API token |

*API token* = `Authorization: Bearer <EDGE_API_TOKEN>`, off in env `local` while the secret is unset, 503 elsewhere
while it is unset. *Shared secret* = `x-argus-edge-auth: <ORIGIN_SHARED_SECRET>` or
`Authorization: Bearer <ORIGIN_SHARED_SECRET>`, open in env `local` while unset. The login token and the caller's own
`Authorization` are forwarded to the origin unchanged. A request with the API token also gets
`x-argus-edge-caller: machine`, so that the app lets it name whom it acts for when `ARGUS_REQUIRE_SIGN_IN` is on
([access](../docs/access.md#whose-name-a-request-carries)). The edge removes that header from every other request.

**Past-read cache.** A GET whose `tx_at` (or `as_of`) parses as an ISO date or instant at least
`PAST_READ_MARGIN_SECONDS` (60) in the past is stored with the Cache API for a year (`x-edge-cache: HIT|MISS`).
The key is the URL with sorted parameters plus a hash prefix of the caller's `Authorization`. Not cached: `valid_at`
alone, `Range`, `/ui/team/*`, `/health*`, `/mcp`, non-200 answers, `set-cookie`, `no-store`/`private`. The Cache API
does nothing on `*.workers.dev`. It needs a custom domain.

## Durable Objects

<picture><source media="(max-width: 1199px)" srcset="../docs/diagrams/wiki-tap-phone.svg">
<img src="../docs/diagrams/wiki-tap.svg" alt="A burst of edits to one page becomes one job"></picture>

- **WikiTap** (name `tap`). An alarm runs one session: one streaming fetch, read until the server ends it, it
  fails, or `TAP_SESSION_SECONDS` (840, an outbound connection keeps a DO alive at most 15 minutes) pass. Then the
  next alarm: 1 s after a session that received events, else exponential backoff with full jitter, 1 s to 60 s.
  A watchdog alarm is set before each session, and a cron (`*/5`) calls `ensureRunning()`. The SSE `id` (a JSON
  array of per-partition offsets) is stored as-is and sent as `Last-Event-ID`. It is saved only after an accepted
  event is in R2 and in its debouncer. A 4xx on a stored id clears it and resumes with `?since=<last event dt>`.
  Filter: canary events skipped, namespace 0 only (articles and Wikidata items), `edit`/`new`/`log delete|restore`,
  bots skipped unless `TAP_INCLUDE_BOTS`, tracked pages only. The User-Agent is `WIKI_USER_AGENT` plus the
  `WIKI_CONTACT` secret, outside env `local` the tap refuses to connect without a contact.
- **PageDebouncer** (name `<wiki>:<page_id>`, or `<wiki>:title:<title>` when the page id is unknown). The first
  event of a burst sets an alarm `DEBOUNCE_SECONDS` (900) later, later events replace the head without moving it.
  On the alarm, an edit whose sha1 equals the base sha1 (the parent of the burst's first revision when the stream
  carries it, else the last emitted sha1) is dropped. Otherwise one job is filed with `first_rev_id`,
  `revs_in_burst` and `parent_rev_id` = the revision before the burst. Events at or below the highest rev_id seen,
  and recently seen event ids, are ignored, so replays after a crash add nothing. A failed send throws, and the
  runtime retries the alarm.

**Numbers in Datadog.** With the secret `DD_API_KEY` the Worker sends `argus.edge.rate_limited` (refused requests by
route, gathered for ten seconds) and, from the cron, `argus.tap.last_event_age_seconds`. Without it nothing is sent.

**recentchange or page_change.** `recentchange` (the configured default, as briefed) carries neither the page id nor
the revision sha1. So with it `page_id` comes only from the tracked entry, `sha1` is null, and the sha1 no-op drop
never fires. `mediawiki.page_change.v1` carries both (and the parent's sha1). The tap parses either, chosen per
event by `$schema`, switching is one var: `WIKI_STREAM_URL=https://stream.wikimedia.org/v2/stream/mediawiki.page_change.v1`.

## SourceEvent

Contract: [`contracts/source-event.schema.json`](../contracts/source-event.schema.json) (JSON Schema 2020-12),
TypeScript in `src/source-event.ts`. Sent as the JSON body of `POST /internal/jobs` with the shared secret, the
origin stores it as the job's payload, deduplicated by `event_id`. A `raw` that would make the body larger than
120 kB is replaced by a stub. `user` is never an IP: logged-out editors become `"anonymous"`. `raw` is the head event as received.

## Configuration

Vars (wrangler.jsonc): `EDGE_ENV`, `ORIGIN_URL`, `ACCESS_URL` (the access service, local default `http://127.0.0.1:8790`, `make access`), `ACCESS_TEAM_DOMAIN` and `ACCESS_AUD` (the login), `WIKI_STREAM_URL`, `WIKI_USER_AGENT`, `DEBOUNCE_SECONDS`,
`TAP_INCLUDE_BOTS`, `TAP_AUTOSTART`, `TAP_SESSION_SECONDS`, `RATE_LIMIT_PER_MINUTE`, `PAST_READ_MARGIN_SECONDS`.
Secrets: `EDGE_API_TOKEN`, `ORIGIN_SHARED_SECRET`, `WIKI_CONTACT`, `DD_API_KEY`. Bindings: `ASSETS`,
`TAP`, `PAGE`, `RAW` (R2), `RL` (rate limiting), and optionally
`ORIGIN` and `ACCESS` (a Workers VPC service to the Tunnel, then `ORIGIN_URL` and `ACCESS_URL` only supply the path base
and Host). env `dev` is `argus-edge-dev` on workers.dev.

The workflow `deploy` publishes it ([a deploy](../docs/hosting.md#a-deploy)). No account id is committed:
`scripts/deploy-config.mjs` writes the git-ignored `wrangler.deploy.json` with the ids from Terraform. Nothing else here
deploys, `pnpm build` is `wrangler deploy --dry-run`.
