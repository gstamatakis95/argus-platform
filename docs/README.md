# Docs

The docs of **argus-platform**: how the hosted service is designed, set up and observed. The extraction algorithm, its evaluation and every workbench feature are documented in [argus-core](https://github.com/gstamatakis95/argus-core/blob/main/docs/README.md).

[![Diagram: Docs](diagrams/docs-index/01-docs.svg)](diagrams/docs-index/01-docs.d2)

| Doc | What it covers |
| --- | --- |
| [00-design-overview.md](00-design-overview.md) | **Start here.** The system at a glance, decided / built / pending, data model, storage (Postgres and OpenSearch), outbox relay, read paths, scaling, local and cloud, decision log |
| [24-core-and-platform.md](24-core-and-platform.md) | The boundary between argus-core and this repository, the interfaces across it and their checks, what runs on Cloudflare and on AWS, cost, Terraform |
| [25-integrations-setup.md](25-integrations-setup.md) | GitHub, AWS, Cloudflare and Datadog: what is done by hand once and what Terraform does, every secret and where it lives (1Password vault `argus`) |
| [27-observability.md](27-observability.md) | The telemetry port in core and the Datadog sink here: APM, LLM Observability, metrics, logs, RUM, dashboards, monitors |
| [28-jobs-queue.md](28-jobs-queue.md) | No queue service: S3 holds the bytes, a Postgres table holds the work (claims, leases, fairness, presigned uploads) |
| [29-access.md](29-access.md) | Workspaces, members, teams, roles and namespace grants, in-platform invites and the audit log: the Go service `argus-access`, Cognito with Google, Cedar in Verified Permissions and cedar-go |
| [datadog-on-pull-requests.md](datadog-on-pull-requests.md) | Datadog on every pull request: Code Security review comments, Test Optimization and coverage summary; opt-in through the `DD_API_KEY` secret |
| [23-wikipedia-live-demo-on-cloudflare.md](23-wikipedia-live-demo-on-cloudflare.md) | (History) The first live-demo plan; its pipeline still informs the worker, its hosting is replaced by doc 24 |
| [configuration.md](configuration.md) | Every `ARGUS_*` setting |

Every diagram is a D2 or chart source under [diagrams/](diagrams/) with its SVG next to it; click a diagram to open its source. `python tools/diagrams.py --write` redraws them and `python tools/diagrams.py` (CI job `docs`) checks them.
