# Argus platform

**One knowledge graph for each team, behind one front door.**

[argus-knowledge-base](https://github.com/gstamatakis95/argus-knowledge-base) reads documents and builds a graph of facts that people can check. This repository turns it into a service that a whole company can share, or that you can offer to customers.

- **Teams that never see each other's data.** Each has [a workspace of its own](https://argus-docs.argus-wiki.workers.dev/docs/platform/overview/#what-happens-to-a-request), and the database itself keeps the wall.
- **Rights that are checked twice.** [Two engines](https://argus-docs.argus-wiki.workers.dev/docs/platform/access/#two-engines-decide) have to say yes. A role you take away stops counting at once.
- **Fair turns.** A thousand files of one team [never hold up](https://argus-docs.argus-wiki.workers.dev/docs/platform/jobs/#whose-turn-it-is) a single file of another.
- **No surprise on the bill.** Each run has a budget that it cannot pass, and [a gateway](docs/pages/model-gateway.html) can watch the month.
- **You see it before your users do.** [Seven dashboards](https://argus-docs.argus-wiki.workers.dev/docs/platform/observability/#where-to-look) and their alerts are part of the package.
- **From laptop to cloud with the same code.** One command runs all of it on your machine, and [Terraform](https://argus-docs.argus-wiki.workers.dev/docs/platform/hosting/) puts it on AWS and Cloudflare.

[What the service adds](docs/pages/features.html) has the whole list, with what is not there yet. GitHub shows it as source. The [running service](#run-it) shows it as a page.

![A screen of the service: every step from a file to an answer, with who does it](https://raw.githubusercontent.com/gstamatakis95/argus-knowledge-base/main/docs/img/pipeline/01-stages.png)

Each team works with the same screens as in argus-knowledge-base. What runs behind them, and where, is drawn in [the overview](https://argus-docs.argus-wiki.workers.dev/docs/platform/overview/).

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
go run ./cmd/argus-platform demo --set telemetry=none     # http://127.0.0.1:8000
```

## Where things are

| Path | What |
| --- | --- |
| `cmd/argus-platform` | The program: `serve`, `worker`, `relay`, `migrate` and a few helpers |
| `internal/gate` | The check in front of every request, sign-in with Google, and who may do what ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/access/)) |
| `internal/storage` | Files in S3, the health of the database, and signed requests to search on AWS |
| `internal/bedrock` | Models on Amazon Bedrock ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/configuration/#amazon-bedrock)) |
| `internal/work` | The upload API and the worker ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/jobs/)) |
| `internal/datadog` | Telemetry ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/observability/)) |
| `edge` | The Cloudflare Worker ([guide](edge/README.md)) |
| `deploy/local`, `deploy/charts` | The local cluster and the Helm chart |
| `deploy/aws` | Installs it in the cloud, run by the `deploy` workflow ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/hosting/#a-deploy)) |
| `deploy/terraform` | Everything in the cloud ([guide](deploy/terraform/README.md)) |
| `deploy/site` | Settings of the public site with the guides ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/hosting/#the-public-site)) |
| `deploy/pages` | The page on GitHub Pages that forwards to the service ([guide](https://argus-docs.argus-wiki.workers.dev/docs/platform/hosting/#the-github-pages-address)) |
| `tests/telemetry`, `tests/ui` | Traffic for the dashboards, and a browser test of the sign-in |

## Test it

| Command | Checks |
| --- | --- |
| `make check` | the code rules, the docs, the edge Worker, and the Go code without a server. GitHub runs this on a pull request |
| `make full` | all of that, then real services, the browser suites and the whole stack. Run it before you merge |
| `make race` | the Go code on Postgres and S3, which Docker starts for you (`make services-stop` stops them) |
| `make ui` | the workbench in a browser, on this program |
| `make site` | builds the public site, `make site-serve` shows it |
| `make diagrams` | redraws the diagrams, then checks the docs |

The role `argus_app` is a plain one on purpose. An administrator would see through the wall between workspaces, and the tests would prove nothing.

## License

Apache 2.0.
