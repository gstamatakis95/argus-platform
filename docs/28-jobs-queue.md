# 28. The work queue is a Postgres table

Decided by George on 21 December 2026: the platform runs no queue service. S3 holds the bytes and a Postgres table holds the work. There is no Cloudflare Queues, no SQS and no S3 event notification. This replaces the Cloudflare Queue, its HTTP pull consumer and the edge Worker's local stand-in for it (the `QueueBuffer` Durable Object) that docs 23 and 24 describe.

Why: the platform already runs Postgres for core's tables, so a table adds no service to operate, pay for, secure or mirror locally. Postgres also supplies everything a queue needs: `FOR UPDATE SKIP LOCKED` for claims, leases in a column, `LISTEN/NOTIFY` to wake workers, and transactions, so a job and the rows that describe it commit together. At about 1,000 tenants and document-sized jobs, the load is tens of claims a second at the very most, well within one RDS instance.

[![Diagram: uploads go straight to S3, the jobs table is the queue, the worker claims from it](diagrams/28-jobs-queue/01-flow.svg)](diagrams/28-jobs-queue/01-flow.d2)

## The table

Core defines the table, because core's own background work (reading a dropped file) runs on it too: the goose migrations in argus-core [`internal/kit/jobs/migrations`](https://github.com/gstamatakis95/argus-core/tree/main/internal/kit/jobs/migrations). A change is a new numbered migration there, never an edit of an old one. The table lives in schema `argus_ops`, and `argus-platform migrate` creates it. Claiming, finishing, extending a lease and reaping are SQL functions of the same migration, so every client follows the same rules; Go code uses them through core's public package `ports/jobs`.

| Column | Meaning |
| --- | --- |
| `tenant`, `namespace` | the scope the job works in (core's `Scope`) |
| `kind` | the handler: `upload` (a presigned upload), `ingest.parse` (a file dropped on the workbench), a tap's source (`internal/app/work`) |
| `state` | `waiting`, `ready`, `running`, `done`, `dead` |
| `payload` | what the handler needs (file name, type and size; the SourceEvent), never secrets |
| `blob_key` | the S3 key of the bytes, when the job has any |
| `dedupe_key` | unique per `(tenant, namespace, kind)`: the tap's `event_id`, so a resend adds nothing |
| `priority`, `run_after` | order within a tenant; backoff |
| `attempts`, `max_attempts` | claims so far; the limit before the job is parked as `dead` |
| `leased_by`, `lease_until` | who holds a running job, and until when |
| `last_error`, `result` | how the last run ended |

Row-level security is enabled (block 2, policy `scope_wall`, the same wall core puts on every table) but not forced. The API and the worker connect as the table's owner, because the worker serves every tenant. Every function that acts for one tenant therefore takes the tenant explicitly, and the API takes it from the verified caller (below), never from the request body.

## States

[![Diagram: the states of a job](diagrams/28-jobs-queue/02-states.svg)](diagrams/28-jobs-queue/02-states.d2)

- A failure with attempts left goes back to `ready` after `15 s x 2^(attempts-1)`, capped at an hour, with up to 20% jitter.
- `Permanent` (an unreadable file, a broken payload), running out of attempts, or a kind with no handler parks the job as `dead`, where a person can see it. `argus-platform jobs requeue [--id N,N] [--kind K]` moves it back to `ready` with fresh attempts.
- The reaper runs in every worker about once a minute and is idempotent. It moves running jobs whose lease expired back to `ready` (or to `dead` when they are out of attempts). It moves `waiting` jobs older than the presign lifetime plus an hour to `dead`, and it deletes `done` jobs after `ARGUS_JOBS_KEEP_DONE_DAYS`.
- Delivery is at least once, so handlers are idempotent. Core keys its writes by source ref and revision, and a worker that lost its lease cannot overwrite the new holder: every finishing statement has `WHERE leased_by = me AND state = 'running'`.

## Claims, fairness and caps

[![Diagram: one claim, as two workers see it](diagrams/28-jobs-queue/03-claim.svg)](diagrams/28-jobs-queue/03-claim.d2)

A claim runs inside one transaction under `pg_advisory_xact_lock(hashtext('argus_jobs_claim'))`. In that transaction it:

1. counts running jobs per tenant;
2. takes the oldest highest-priority ready job of each tenant below `ARGUS_JOBS_TENANT_CAP` (`DISTINCT ON (tenant)`);
3. locks up to `ARGUS_JOBS_BATCH` of them `FOR UPDATE SKIP LOCKED`;
4. marks them `running` with `attempts + 1` and a lease.

Claims are serialised and take milliseconds, so the per-tenant cap is exact with any number of workers. One tenant's backlog of a thousand files cannot hold up another tenant's single file, because each claim takes at most one job per tenant.

While a handler runs, a heartbeat extends its lease every third of `ARGUS_JOBS_LEASE_S`. Between claims the worker waits on `LISTEN argus_jobs`, whose payload is the job's kind (an empty payload means several kinds), and falls back to polling every 5 seconds.

## Uploads straight to S3

| Step | Who | What |
| --- | --- | --- |
| 1 | browser | `POST /platform/uploads {filename, content_type, size, namespace?}`. The API refuses unread kinds (415) and files over `ARGUS_UPLOAD_MAX_BYTES` (413). |
| 2 | API | inserts a `waiting` job, names the object `tenants/<tenant>/<namespace>/uploads/<job id>/<file>` (`blob_key`), and signs a presigned POST that pins the key, the content type and the size range, valid for `ARGUS_UPLOAD_URL_TTL_S` |
| 3 | browser | POSTs the file to S3. S3 refuses a different key, type or size. |
| 4 | browser | `POST /platform/uploads/<id>/complete` |
| 5 | API | HEADs the object. Not there yet: 409, and the job stays `waiting`. A different size or type: the object is deleted, the job is parked as `dead`, and the API answers 422. Otherwise `waiting -> ready` and NOTIFY. |
| 6 | worker | reads the bytes, then runs core's own upload path (`server.ReadUpload`) in the job's scope, so the workbench's uploads list shows the file's progress |

The tenant is the edge Worker's `x-argus-tenant`, trusted only on requests that carry the edge's shared secret (the Worker sets it from the verified sign-in). Any other caller gets `ARGUS_DEFAULT_TENANT`. `GET /platform/jobs/<id>` answers only for the caller's tenant.

The bucket is `deploy/terraform/aws/uploads.tf`. It is private, encrypted, TLS only and accepts writes only under `tenants/`. CORS allows POST from the workbench's origins, and incomplete multipart uploads are aborted after a day. There is no versioning and no replication, because George chose no backups for now. The app's role may Put, Get and Delete under `tenants/*` only. Locally the bucket is `argus-uploads-local` in SeaweedFS (`make up`).

## The live tap

The edge's PageDebouncer files each debounced burst with `POST /internal/jobs`, using the shared secret (`edge/src/jobs.ts`). The API inserts a ready job of kind `source` with `dedupe_key = event_id` in `ARGUS_TAP_TENANT` / `ARGUS_TAP_NAMESPACE`. If the origin does not answer 200 or 202, the Durable Object's alarm retries, and the dedupe key keeps the resend harmless.

## Telemetry

The worker samples the table after every claim. Every metric below is in the platform's catalogue (`internal/app/metrics`, added to core's):

| Metric | Tags | Shown in |
| --- | --- | --- |
| `argus.jobs.depth` | `state` | Platform dashboard "Jobs"; monitor "Jobs parked as dead" |
| `argus.jobs.oldest_age_seconds` | `state` | "Jobs"; monitor "Jobs waiting too long" (ready, 15 minutes) |
| `argus.jobs.finished` | `kind`, `outcome` (done, retry, dead, skipped, lost) | "Jobs" |
| `argus.jobs.duration` | `kind` (histogram, p95 configured) | "Jobs" |
| `argus.uploads.completions` | `outcome` (ok, missing, wrong_size, wrong_type) | "Uploads (S3)" |
| `argus.worker.batch_size` | none | "Jobs" |

No metric carries a tenant tag: with a thousand tenants that would mean a thousand series per metric. Per-tenant questions go to the table (`argus-platform jobs stats`, SQL).

## What was removed

- `deploy/terraform/cloudflare/queue.tf`, which held the queue, its dead-letter queue and the HTTP pull consumer, together with its variables and outputs.
- The Secrets Manager entry `cloudflare-queue-token`.
- The edge Worker's `CHANGES` producer and `QueueBuffer`. The Durable Object class is deleted by the wrangler migration `v2`.
- The `/internal/queue/messages/{pull,ack}` routes, the `PullQueue` client and the `ARGUS_QUEUE_*` settings.

## Not done yet

- The workbench still uploads through core's `/ui/uploads`: the API stores the file in the same bucket and queues an `ingest.parse` job, which the worker runs. The browser side of the presigned flow (steps 1 to 5) is wired into the UI with the platform's sign-in screens.
- Locally the presigned URL names SeaweedFS's in-cluster address. A browser outside the cluster needs `AWS_ENDPOINT_URL_S3` pointing at a forwarded port.
- No handler for `wikipedia` / `wikidata` tap events ships yet, so their jobs are parked as `dead` (kind without a handler) until `internal/app/work` has one.
