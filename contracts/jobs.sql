-- The platform's work queue: one Postgres table (docs/28-jobs-queue.md). S3 holds the bytes, this table holds the work.
--
-- Contract shared by every process that enqueues or runs jobs (the Python API and worker today, the Go services of
-- the rewrite later). Statements are idempotent; run them with search_path set to the jobs schema (ARGUS_JOBS_SCHEMA,
-- default argus_ops). A change here is a new numbered block at the end, never an edit of an old one.
--
-- States:
--   waiting   created with a presigned upload URL; the bytes are not confirmed yet (only kind 'upload')
--   ready     can be claimed once run_after has passed
--   running   claimed: leased_by holds it until lease_until; the holder extends the lease (heartbeat)
--   done      finished; deleted after ARGUS_JOBS_KEEP_DONE_DAYS
--   dead      parked for a person: out of attempts, no handler for its kind, or an upload never completed.
--             `ontoplatform jobs requeue` moves it back to ready.
--
-- Rules every client follows:
--   * claim under pg_advisory_xact_lock(hashtext('argus_jobs_claim')), oldest first, at most one job per tenant per
--     claim and at most ARGUS_JOBS_TENANT_CAP running per tenant (exact, because claims are serialised);
--   * finish (done/ready/dead) only WHERE id = $1 AND leased_by = $me AND state = 'running': a worker whose lease
--     expired and was taken over must not overwrite the new holder;
--   * NOTIFY argus_jobs, '<kind>' after a job becomes ready, so idle workers wake at once (they also poll) and a
--     worker for other kinds can ignore it;
--   * no tenant data in payload beyond what the handler needs (object keys, source event ids), never secrets.

-- 1: the table
CREATE TABLE IF NOT EXISTS jobs (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant       text        NOT NULL,
    namespace    text        NOT NULL,
    kind         text        NOT NULL,                 -- the handler: 'upload', 'wikipedia', ...
    state        text        NOT NULL CHECK (state IN ('waiting', 'ready', 'running', 'done', 'dead')),
    payload      jsonb       NOT NULL DEFAULT '{}'::jsonb,
    blob_key     text,                                 -- the S3 object key of the bytes, when the job has any
    dedupe_key   text,                                 -- at most one job per (tenant, namespace, kind, dedupe_key)
    priority     smallint    NOT NULL DEFAULT 0,       -- higher first, within a tenant
    attempts     integer     NOT NULL DEFAULT 0,       -- claims so far
    max_attempts integer     NOT NULL DEFAULT 5,
    run_after    timestamptz NOT NULL DEFAULT now(),   -- backoff: not claimable before this
    leased_by    text,
    lease_until  timestamptz,
    last_error   text,
    result       jsonb,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS jobs_dedupe ON jobs (tenant, namespace, kind, dedupe_key) WHERE dedupe_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS jobs_ready ON jobs (tenant, priority DESC, id) WHERE state = 'ready';
CREATE INDEX IF NOT EXISTS jobs_running ON jobs (lease_until) WHERE state = 'running';
CREATE INDEX IF NOT EXISTS jobs_waiting ON jobs (created_at) WHERE state = 'waiting';
CREATE INDEX IF NOT EXISTS jobs_finished ON jobs (finished_at) WHERE state = 'done';
CREATE INDEX IF NOT EXISTS jobs_tenant_state ON jobs (tenant, state);

-- 2: the scope wall core puts on every table. ENABLE, not FORCE: the owner role (migrations, and workers that serve
-- every tenant) is not bound; any other role sees and writes only the scope set in argus.tenant / argus.namespace.
ALTER TABLE jobs ENABLE ROW LEVEL SECURITY;
DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'jobs' AND policyname = 'scope_wall'
                   AND schemaname = current_schema()) THEN
        CREATE POLICY scope_wall ON jobs
            USING (tenant = current_setting('argus.tenant', true) AND namespace = current_setting('argus.namespace', true))
            WITH CHECK (tenant = current_setting('argus.tenant', true) AND namespace = current_setting('argus.namespace', true));
    END IF;
END $$;
