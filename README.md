# Argus platform

[argus-core](https://github.com/gstamatakis95/argus-core) reads documents and builds a graph of facts that people can check. This repository runs it as a service for many teams: sign-in, workspaces, roles, storage in the cloud, and one command to run all of it on a laptop.

![The whole service: Cloudflare in front, one Go program, and data in AWS](docs/diagrams/overview.svg)

**[Read how it works](docs/overview.md)**, or see [all the docs](docs/README.md).

## Run it

You need Docker. You do not need a cloud account.

```sh
make up      # everything on a local cluster, at http://localhost:8787
make smoke   # checks it end to end
make down    # removes it, with its data
```

`make help` lists the rest.

To run only the program, with sample data and a Postgres of your own:

```sh
export ARGUS_DATABASE_URL=postgres://argus_app:argus_app@localhost:5432/argus ARGUS_TELEMETRY=none
go run ./cmd/argus-platform demo --gold ../argus-core/benchmarks/gold     # http://127.0.0.1:8000
```

## Where things are

| Path | What |
| --- | --- |
| `cmd/argus-platform` | The program: `serve`, `worker`, `relay`, `migrate` and a few helpers |
| `cmd/argus-access`, `internal/access` | People, teams, roles and invites ([guide](docs/access.md)) |
| `internal/app/gate` | The check in front of every request |
| `internal/app/opensearch` | Search |
| `internal/app/objects`, `uploads`, `work` | Files, the upload API and the worker ([guide](docs/jobs.md)) |
| `internal/app/datadog`, `metrics` | Telemetry ([guide](docs/observability.md)) |
| `edge` | The Cloudflare Worker ([guide](edge/README.md)) |
| `deploy/local`, `deploy/charts` | The local cluster and the Helm chart |
| `deploy/aws` | Installs it in the cloud, run by the `deploy` workflow ([guide](docs/hosting.md#a-deploy)) |
| `deploy/terraform` | Everything in the cloud ([guide](deploy/terraform/README.md)) |
| `deploy/pages` | The page on GitHub Pages that forwards to the service ([guide](docs/hosting.md#the-github-pages-address)) |
| `tests/telemetry`, `tests/ui` | Traffic for the dashboards, and browser tests of the access screens |

## Test it

Start the two services the tests use. Tests that need one are skipped without it.

```sh
docker run -d --name pg -p 5432:5432 -e POSTGRES_USER=argus -e POSTGRES_PASSWORD=argus mirror.gcr.io/library/postgres:17.12
docker run -d --name os -p 9200:9200 -e discovery.type=single-node -e DISABLE_SECURITY_PLUGIN=true \
  mirror.gcr.io/opensearchproject/opensearch:3.10.1
psql postgresql://argus:argus@localhost:5432/argus -c "CREATE ROLE argus_app LOGIN PASSWORD 'argus_app' CREATEDB" \
  -c "GRANT CREATE, CONNECT ON DATABASE argus TO argus_app"
export ARGUS_TEST_DATABASE_URL=postgres://argus_app:argus_app@localhost:5432/argus?sslmode=disable
export ARGUS_TEST_OS_URL=opensearch+http://localhost:9200
```

| Command | Checks |
| --- | --- |
| `make test` | the Go code |
| `make ui` | the workbench in a browser, on this program |
| `make lint` | the code rules, the chart and the scripts |
| `make diagrams` | redraws the diagrams, then checks the docs |

The role `argus_app` is a plain one on purpose. An administrator would see through the wall between workspaces, and the tests would prove nothing.

## License

Apache 2.0.
