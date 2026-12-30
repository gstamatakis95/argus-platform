# AGENTS.md

How to change argus-platform without breaking it. [README.md](README.md) says what is here.

## Where things are

| Path | What it holds |
| --- | --- |
| `cmd/argus-platform/` | The binary: core with OpenSearch, S3, the access gate and Datadog around it |
| `internal/app/cognito/`, `cedar/` | Who signs people in, and who decides about their rights. People, teams and roles themselves are core's ([docs/pages/access.html](docs/pages/access.html)) |
| `internal/app/gate/` | Which requests reach core, and as whom |
| `internal/app/opensearch/`, `objects/`, `database/` | What signs requests to OpenSearch on AWS (the index itself is core's), the adapter of the file store, and the health and row security of the database |
| `internal/app/bedrock/` | Amazon Bedrock as a model provider of core's gateway, on with `bedrock.region` ([docs/pages/configuration.html](docs/pages/configuration.html#amazon-bedrock)) |
| `internal/app/uploads/`, `work/` | Files on their way into S3 and the queue, and the workers that run its jobs ([docs/pages/jobs.html](docs/pages/jobs.html)) |
| `internal/app/datadog/`, `rum/`, `metrics/` | The Datadog sink of core's telemetry port, Datadog's script in the workbench page, and the metrics only the platform has ([docs/pages/observability.html](docs/pages/observability.html)) |
| `internal/app/agents/` | What agents can do over MCP with the platform's own services |
| `internal/app/config/` | The settings of every process: `argus.yaml` and the secrets ([docs/pages/configuration.html](docs/pages/configuration.html)) |
| `contracts/` | The JSON schema of one change event from an outside source |
| `edge/` | The Cloudflare Worker in front of everything: sign-in, limits, routing ([edge/README.md](edge/README.md)) |
| `deploy/charts/argus/`, `deploy/images/` | The Helm chart and the container images |
| `deploy/local/` | The whole stack on your machine, on kind |
| `deploy/aws/` | The steps that bring a release to the cluster on AWS |
| `deploy/terraform/` | Every managed service: AWS, Cloudflare, Datadog, the organization ([deploy/terraform/README.md](deploy/terraform/README.md)) |
| `deploy/site/`, `deploy/pages/` | The public site's Worker, and the page that forwards from GitHub Pages |
| `docs/` | The guides, one HTML file each in `docs/pages/`, with their diagrams. `docs/site.json` is their menu |
| `tests/` | The browser suite of signing in, and traffic for the telemetry check |
| `tools/` | The checks, the test services, the browser suites on real services, and the diagrams (`diagrams`) |
| `examples/temper/` | An app that acts on what Argus knows |

## Rules

- **Core is a dependency, not a directory.** argus-knowledge-base is a Go module pinned in `go.mod` to a commit or a release. Change core in its own repository, merge it there, then move the pin here in one change (`go get github.com/gstamatakis95/argus-knowledge-base@<commit>`). `make full` runs core's browser suites from that commit against this binary. Read the part Upgrading of core's `CHANGELOG.md` for what the new pin brings, and say in the pull request whether the tables change and whether there is a way back. [How a new core gets here](docs/pages/hosting.html#how-a-new-core-gets-here) has the whole way.
- **Only core's public packages** (`server`, `ports/*`, `workbench`, `docs`). Go enforces it: everything else in core is under `internal/`.
- **Go code rules**, checked by `make check` (`golangci-lint`, argus-knowledge-base's `tools/gostyle`): cyclomatic complexity at most 14, a comment at the top of every file and on every function, none inside function bodies, lines of at most 120 characters.
- **Tenancy is enforced below the app.** Postgres tables have row-level security (`scope_wall`, FORCE), bound per transaction with `set_config('argus.tenant'|'argus.namespace')`. The app's role is never a superuser and has no `BYPASSRLS`. On the local stack the migrate Job's `db-roles` step creates that role (`local.postgres.appUser`, `argus_app`) as the admin role. Every service and `migrate` itself then connect as it, and smoke check 8 (`argus-platform check`) fails if it bypasses RLS. OpenSearch documents carry `f_tenant`/`f_namespace`, are routed by tenant, and every query filters on both.
- **Every outside service is behind an interface** with a version in memory ([docs/pages/overview.html](docs/pages/overview.html)). SQL stays in `internal/app/database`, the S3 client in `internal/app/objects`, and `golangci-lint` refuses them elsewhere. The sign-in passes core's `identitytest.Run`.
- **No LISTEN/NOTIFY and no Postgres triggers**, ever (argus-knowledge-base's `tools/gostyle` refuses both).
- **No queue service.** The queue is the Postgres jobs table (`argus_ops.jobs`, defined by argus-knowledge-base's `internal/kit/jobs` migrations, change it only with a new numbered file there) and S3 holds the bytes ([docs/pages/jobs.html](docs/pages/jobs.html)). Platform-only metrics go in `internal/app/metrics`, whose tests want a widget or a monitor for each.
- **Datadog lives here.** Core names no vendor. It has a telemetry port with an OpenTelemetry adapter, and `server.Options.Head` for a script in the page.
- **Integrations are on by default** (Datadog, Cloudflare, AWS). `telemetry: none` turns telemetry off.
- **Every managed service is Terraform** under `deploy/terraform`. Where a provider lacks a resource, a Terraform-driven API call, documented next to it.
- **Agents reach everything.** A new route of the platform gets its entry in a catalogue in `internal/app/agents`, else a test there fails. Core's own are in core.
- **Few environment variables, one config file.** Whatever an operator decides is a field of `config.Config` (`internal/app/config`), read once from `argus.yaml` and handed down. The environment holds only secrets, the address of the database, and the standard variables of AWS and Datadog. Before you add a setting, ask whether a constant does. What changes per run is a flag. Tests refuse any other package that reads the environment, and a field that [docs/pages/configuration.html](docs/pages/configuration.html) does not show.
- **No secrets, account ids or personal e-mail addresses in the repository.** Inputs are rendered from the 1Password vault `argus` (`op inject`, `tools/tf.sh`). GitHub secrets hold only the copies CI needs.
- **The cloud is changed only from GitHub Actions**, and only on a person's instruction. While Actions is not available, the owner may allow a deploy from their own machine with `deploy/aws/from-machine.sh`, which runs the same steps on the same state. There is one deployed environment, `dev`.
- **Diagrams are Go code** in `tools/diagrams`, drawn with argus-knowledge-base's `tools/draw`. Each is drawn twice, wide and for a phone, and a page shows both with a `<picture>`. `make diagrams` redraws them, and `make check` fails when a picture is out of date, a text does not fit or a link is dead. Look at a new diagram before you commit it.
- **Docs are short guides in plain words**, one per subject, each an HTML file in `docs/pages/` ([how to write one](https://github.com/gstamatakis95/argus-knowledge-base/blob/main/site/README.md#change-a-guide)). Each has a line in `docs/site.json`, the menu of the public site (`make site`). No em dashes and no semicolons in prose or comments (`make diagrams` checks). Long design notes go to `docs/archive/`.
- Actions are pinned to commit SHAs (`tools/check-action-pins.sh`). The repository uses SHA-1 objects (recreated from the SHA-256 gstamatakis95/argus on 21 December 2026) so that Datadog Code Security can read it.

## Checks

GitHub Actions is for one short check per pull request. Everything heavy runs on your machine, before the merge.

| Command | When | What it runs | Needs |
| --- | --- | --- | --- |
| `make check` | before every push | generated code, lint, docs, the Go tests in memory, the edge Worker | Go, Node, pnpm |
| `make full` | once, on the latest `main`, before you merge | `make check`, then the tests on Postgres, OpenSearch and S3 with the race detector, the browser suites, the whole stack on kind | also Docker, psql, Playwright (`NODE_PATH`), bash 4 or later |

- **Push once, when `make check` passes.** Every push to a pull request starts a run on GitHub, so collect your changes first. Do not use a push to find out whether something works.
- **Say in the pull request which command passed**, and on which commit of `main`.
- **Nothing runs after a merge.** If `main` moved in a way that touches your change, merge it into your branch and run `make full` again.
- **No new workflow, trigger or job that starts by itself.** Add the check to `make check` when it takes seconds, else to `make full`.
- A person can start `full.yml` on GitHub (`gh workflow run full.yml --ref <branch>`) when no machine is at hand. The workflows for Terraform, Pages and deployment stay on GitHub.
