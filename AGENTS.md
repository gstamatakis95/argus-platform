# AGENTS.md

How to change argus-platform without breaking it. [README.md](README.md) says what is here.

## Rules

- **Core is a dependency, not a directory.** argus-core is a Go module pinned in `go.mod` to a commit or a release. Change core in its own repository, merge it there, then move the pin here in one change (`go get github.com/gstamatakis95/argus-core@<commit>`). CI runs core's browser suites from that commit against this binary.
- **Only core's public packages** (`server`, `ports/*`, `workbench`). Go enforces it: everything else in core is under `internal/`.
- **Go code rules**, checked in CI (`golangci-lint`, `go run ./tools/gostyle .`): cyclomatic complexity at most 15, a comment at the top of every file and on every function, none inside function bodies, lines of at most 120 characters.
- **Tenancy is enforced below the app.** Postgres tables have row-level security (`scope_wall`, FORCE), bound per transaction with `set_config('argus.tenant'|'argus.namespace')`. The app's role is never a superuser and has no `BYPASSRLS`. On the local stack the migrate Job's `db-roles` step creates that role (`local.postgres.appUser`, `argus_app`) as the admin role. Every service and `migrate` itself then connect as it, and smoke check 8 (`argus-platform check`) fails if it bypasses RLS. OpenSearch documents carry `f_tenant`/`f_namespace`, are routed by tenant, and every query filters on both.
- **Every outside service is behind an interface** with a version in memory ([docs/overview.md](docs/overview.md)). SQL stays in `internal/access/store/pg` and `internal/app/database`, the S3 client in `internal/app/objects`, and `golangci-lint` refuses them elsewhere. An adapter of the access store passes `storetest.Run`.
- **No LISTEN/NOTIFY and no Postgres triggers**, ever (`tools/gostyle` refuses both).
- **No queue service.** The queue is the Postgres jobs table (`argus_ops.jobs`, defined by argus-core's `internal/kit/jobs` migrations, change it only with a new numbered migration there) and S3 holds the bytes ([docs/jobs.md](docs/jobs.md)). Platform-only metrics go in `internal/app/metrics`, whose tests want a widget or a monitor for each.
- **Integrations are on by default** (Datadog, Cloudflare, AWS). `ARGUS_TELEMETRY=none` turns telemetry off.
- **Every managed service is Terraform** under `deploy/terraform`. Where a provider lacks a resource, a Terraform-driven API call, documented next to it.
- **Every setting is documented** in [docs/configuration.md](docs/configuration.md) (`internal/app/config` tests).
- **No secrets, account ids or personal e-mail addresses in the repository.** Inputs are rendered from the 1Password vault `argus` (`op inject`, `tools/tf.sh`). GitHub secrets hold only the copies CI needs.
- **The cloud is changed only from GitHub Actions**, and only on a person's instruction. While Actions is not available, the owner may allow a deploy from their own machine with `deploy/aws/from-machine.sh`, which runs the same steps on the same state. There is one deployed environment, `dev`.
- **Diagrams are Go code** in `tools/diagrams`, drawn with argus-core's `tools/draw`. `make diagrams` redraws them, and CI fails when a picture is out of date, a text does not fit or a link is dead. Look at a new diagram before you commit it.
- **Docs are short guides in plain words**, one per subject, in `docs/`. No em dashes and no semicolons in prose or comments (`make diagrams` checks). Long design notes go to `docs/archive/`.
- Actions are pinned to commit SHAs (`tools/check-action-pins.sh`). The repository uses SHA-1 objects (recreated from the SHA-256 gstamatakis95/argus on 21 December 2026) so that Datadog Code Security can read it.
