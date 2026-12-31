# edge: the Argus edge Worker

One Cloudflare Worker (TypeScript, wrangler 4) in front of everything. Where it sits in the whole service is in the [overview](../docs/pages/overview.html).

It serves the workbench UI from Workers static assets (after the login, `run_worker_first`) and passes everything else
on to the origin. On the way it checks the Cloudflare Access login of every request (`src/login.ts`), adds a request id,
trace headers (W3C and Datadog) and the edge signature `x-argus-edge-auth`, asks for a bearer token when a machine changes
something, and limits the rate per IP. It keeps no state.

## Run locally (no Cloudflare account)

```sh
pnpm install
pnpm dev                              # wrangler dev --env local --local on 127.0.0.1:8787 (syncs ./public first)
# optional: the app (`argus-platform serve`) on 127.0.0.1:8000 for the proxied routes (else they answer 502)
```

Copy `.dev.vars.example` to `.dev.vars` to turn auth on locally.

`pnpm run check` runs typecheck (with `wrangler types`), Biome, the Vitest suite (on `@cloudflare/vitest-plugin`,
env `local`) and `wrangler deploy --dry-run --env dev`.

## Routes

Outside env `local` every route but `/healthz` first needs a valid Cloudflare Access login, a person's or a service
token's. Access checks it in front of the Worker, and the Worker checks the signed token again
(`cf-access-jwt-assertion`, against `ACCESS_TEAM_DOMAIN` and `ACCESS_AUD`). While either setting is empty the Worker
answers 503. The column *Auth* says what is needed on top of that.

| Method | Path | What | Auth |
| --- | --- | --- | --- |
| GET | `/`, `/app/*` | workbench UI (static assets, argus-knowledge-base's, via `scripts/sync-assets.mjs`) | none |
| GET | `/healthz` | edge liveness, does not call the origin | none |
| any | `/mcp`, `/mcp/*` | pass-through to the origin, body and response streamed unchanged, never cached | a sign-in of the app, or the API token |
| GET, HEAD, OPTIONS | anything else | proxied, never cached | none at the edge |
| POST | a call that only reads, such as `/argus.search.v1.SearchService/Search` | proxied, never cached | none at the edge |
| other | anything else | proxied | a signed-in person on our own pages (`Origin` is the edge itself), a sign-in of the app, or the API token |

*A call that only reads* is one that core's table of calls says so of. They are in `src/reads.json`, because every call is a
POST and its method says nothing. After core's pin has moved, `UPDATE=1 go test ./tools/workbench` writes the file again,
and `make check` fails until then.

**Security headers.** The page and its files get the headers that the app gives them (`pageHeaders` in `src/http.ts`), with a
Content-Security-Policy that runs no script but our own. A deploy with Datadog's browser monitoring adds that script by its
address and its checksum (`PAGE_SCRIPTS`, which `scripts/deploy-config.mjs` reads from the page).

*Sign-in of the app* = an access token (`argus_…`) or an ID token as `Authorization: Bearer`, or the session cookie on our
own pages. The edge only sees that it is there. The app checks it, and [what the person may do](../docs/pages/access.html).

*API token* = `Authorization: Bearer <EDGE_API_TOKEN>`, off in env `local` while the secret is unset, 503 elsewhere
while it is unset. The login token and the caller's own
`Authorization` are forwarded to the origin unchanged. A request with the API token also gets
`x-argus-edge-caller: machine`, so that the app takes it for whoever runs Argus. The edge removes that header from every other request.

**No cache.** The edge keeps no answer, not even one about the past. What a caller may read depends on who they are, the
workspace and the namespace, and a source that is deleted takes its past with it.

## Numbers and settings

**Numbers in Datadog.** With the secret `DD_API_KEY` the Worker sends `argus.edge.rate_limited` (refused requests by
kind of route, `proxy` for what only reads, `write` or `mcp`, gathered for ten seconds) and, from the cron, whether the app behind the tunnel answers (`argus.edge.origin_up`,
`argus.edge.origin_seconds`). Without it nothing is sent.

Vars (wrangler.jsonc): `EDGE_ENV`, `ORIGIN_URL`, `ACCESS_TEAM_DOMAIN` and `ACCESS_AUD` (the login),
`PAGE_SCRIPTS`, `RATE_LIMIT_PER_MINUTE`.
Secrets: `EDGE_API_TOKEN`, `ORIGIN_SHARED_SECRET`, `DD_API_KEY`. Bindings: `ASSETS`, `RL` (rate limiting), and
optionally `ORIGIN` (a Workers VPC service to the Tunnel, then `ORIGIN_URL` only supplies the path base and Host). env `dev` is `argus-edge-dev` on workers.dev.

The workflow `deploy` publishes it ([a deploy](../docs/pages/hosting.html#a-deploy)). No account id is committed:
`scripts/deploy-config.mjs` writes the git-ignored `wrangler.deploy.json` with the ids from Terraform. Nothing else here
deploys, `pnpm build` is `wrangler deploy --dry-run`.
