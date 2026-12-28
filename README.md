# Argus platform

[argus-core](https://github.com/gstamatakis95/argus-core) reads documents and builds a graph of facts that people can check. This repository runs it as a service for many teams: sign-in, workspaces, roles, storage in the cloud, and one command to run all of it on a laptop.

<picture><source media="(max-width: 1199px)" srcset="docs/diagrams/overview-phone.svg">
<img src="docs/diagrams/overview.svg" alt="The whole service: Cloudflare in front, one Go program, and data in AWS"></picture>

Read the guides on the [public site](https://argus-docs.argus-wiki.workers.dev/docs/platform/overview/), or in the running service (below). Their source is in [docs/pages](docs/pages).

## Run it

You need Docker. You do not need a cloud account.

```sh
make up      # everything on a local cluster, at http://localhost:8787
make smoke   # checks it end to end, open http://localhost:8787/docs/ for the guides
make down    # removes it, with its data
```

`make help` lists the rest.

To run only the program, with sample data and a Postgres of your own:

```sh
export ARGUS_DATABASE_URL=postgres://argus_app:argus_app@localhost:5432/argus
go run ./cmd/argus-platform demo --set telemetry=none --gold ../argus-core/benchmarks/gold     # http://127.0.0.1:8000
```

## Where things are

| Path | What |
| --- | --- |
| `cmd/argus-platform` | The program: `serve`, `worker`, `relay`, `migrate` and a few helpers |
| `internal/app/cognito`, `internal/app/cedar` | Sign-in with Google, and who may do what ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/access/)) |
| `internal/app/gate` | The check in front of every request |
| `internal/app/opensearch` | Search on AWS: signs the requests of core's index |
| `internal/app/bedrock` | Models on Amazon Bedrock ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/configuration/#amazon-bedrock)) |
| `internal/app/objects`, `uploads`, `work` | Files, the upload API and the worker ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/jobs/)) |
| `internal/app/datadog`, `metrics` | Telemetry ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/observability/)) |
| `edge` | The Cloudflare Worker ([guide](edge/README.md)) |
| `deploy/local`, `deploy/charts` | The local cluster and the Helm chart |
| `deploy/aws` | Installs it in the cloud, run by the `deploy` workflow ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/hosting/#a-deploy)) |
| `deploy/terraform` | Everything in the cloud ([guide](deploy/terraform/README.md)) |
| `deploy/site` | Settings of the public site with the guides ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/hosting/#the-public-site)) |
| `deploy/pages` | The page on GitHub Pages that forwards to the service ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/hosting/#the-github-pages-address)) |
| `examples/temper` | A demo of an app that acts on what argus knows, with approvals kept in memory or on Temper ([guide](examples/temper/README.md)) |
| `tests/telemetry`, `tests/ui` | Traffic for the dashboards, and a browser test of the sign-in |

## Test it

| Command | Checks |
| --- | --- |
| `make check` | the code rules, the docs, the edge Worker, and the Go code without a server. GitHub runs this on a pull request |
| `make full` | all of that, then real services, the browser suites and the whole stack. Run it before you merge |
| `make race` | the Go code on Postgres, OpenSearch and S3, which Docker starts for you (`make services-stop` stops them) |
| `make ui` | the workbench in a browser, on this program |
| `make site` | builds the public site, `make site-serve` shows it |
| `make diagrams` | redraws the diagrams, then checks the docs |

The role `argus_app` is a plain one on purpose. An administrator would see through the wall between workspaces, and the tests would prove nothing.

## License

Apache 2.0.
