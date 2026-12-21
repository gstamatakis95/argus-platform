# AGENTS.md

How to change argus-platform without breaking it. [README.md](README.md) says what is here.

## Rules

- **Core is a dependency, not a directory.** argus-core is pinned in `pyproject.toml` to a release archive. Change core in its own repository, tag a release there, then move the pin here in one change; CI runs that release's test suite against Postgres and OpenSearch (`conformance` step of the `platform` job).
- **Only core's public modules.** CI runs argus-core's `tools/check_boundary.py` on `src/ontoplatform` (`make lint` does too).
- **Tenancy is enforced below the app.** Postgres tables have row-level security (`argus_scope`, FORCE), bound per transaction with `set_config('argus.tenant'|'argus.namespace')`; the app's role is never a superuser and has no `BYPASSRLS`. On the local stack the migrate Job's `db-roles` step creates that role (`local.postgres.appUser`, `argus_app`) as the admin role; every service and `migrate` itself then connect as it, and smoke check 10 fails if it bypasses RLS. OpenSearch documents carry `f_tenant`/`f_namespace`, are routed by tenant, and every query filters on both.
- **No queue service.** The queue is the Postgres jobs table (`contracts/jobs.sql`, shared with argus-core's Go `internal/kit/jobs`; change it only by appending a numbered block) and S3 holds the bytes ([docs/28](docs/28-jobs-queue.md)). Platform-only metrics go in `PLATFORM_METRICS` (`src/ontoplatform/telemetry.py`).
- **Integrations are on by default** (Datadog, Cloudflare, AWS). `ARGUS_TELEMETRY=none` turns telemetry off.
- **Every managed service is Terraform** under `deploy/terraform`. Where a provider lacks a resource, a Terraform-driven API call, documented next to it.
- **Every setting is documented** in [docs/configuration.md](docs/configuration.md) (`tests/test_configuration.py`).
- **No secrets, account ids or personal e-mail addresses in the repository.** Inputs are rendered from the 1Password vault `argus` (`op inject`, `tools/tf.sh`); GitHub secrets hold only the copies CI needs.
- **Production is applied and deployed only from GitHub Actions**, and only on a person's instruction.
- **Diagrams are D2, never Mermaid.** `python tools/diagrams.py --write` renders with d2 0.9.0, `python tools/diagrams.py` checks.
- Actions are pinned to commit SHAs (`tools/check-action-pins.sh`). The repository uses SHA-1 objects (recreated from the SHA-256 gstamatakis95/argus on 21 December 2026) so that Datadog Code Security can read it.
