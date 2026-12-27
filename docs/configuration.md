# Configuration

The platform reads one optional file, `argus.yaml`. Only secrets and the address of the database are in the environment.

| What | Where |
| --- | --- |
| Secrets, and the address of the database | the environment. On a cluster it comes from the Kubernetes Secret |
| Everything else | `argus.yaml`. On a cluster it is `config` in the Helm values |
| What changes from run to run, such as `--addr` | a flag, see `argus-platform <command> -h` |

Every process (`serve`, `relay`, `worker`, `migrate` and the other commands) reads the same file once, when it starts. A name that does not exist stops the start, so a typo cannot go unnoticed.

## The environment

| Variable | What it holds |
| --- | --- |
| `ARGUS_DATABASE_URL` | Postgres of every process, required. The role must not be a superuser or have `BYPASSRLS`. `memory://` keeps everything in the process and needs no server, for `env: local` and `test` only |
| `ARGUS_ORIGIN_SHARED_SECRET` | The secret the edge Worker sends with each request (the Worker's `ORIGIN_SHARED_SECRET`) |
| `ARGUS_API_TOKEN` | A bearer token for callers that do not come through the edge, such as scripts |
| `ARGUS_SECRETS_KEY` | 32 bytes in base64 that seal the keys of [connections](https://github.com/gstamatakis95/argus-core/blob/main/docs/automations.md). `serve` and `worker` need the same one |
| `ANTHROPIC_API_KEY`, `OPENAI_API_KEY` | Each turns on its model provider |
| `MODEL_GATEWAY_TOKEN` | The token for [Datadog AI Gateway](model-gateway.md), when model calls go through it |

In the cloud they come from Secrets Manager, and every one has a copy in the 1Password vault `argus` ([hosting](hosting.md)). `make up` makes its own.

Two kinds of standard variables stay as well, because the programs around Argus read them too: those of the AWS SDK (`AWS_REGION`, `AWS_ENDPOINT_URL_S3`), and those of Datadog:

| Variable | Default |
| --- | --- |
| `DD_AGENT_HOST`, `DD_TRACE_AGENT_URL`, `DD_DOGSTATSD_URL`, `DD_DOGSTATSD_PORT` | an Agent on this machine |
| `DD_API_KEY` | none. With it and no address of an Agent, the platform sends straight to Datadog |
| `DD_SITE` | `datadoghq.eu` |
| `DD_ENV`, `DD_SERVICE`, `DD_VERSION` | `env` of the file, the process (`argus-api`, `argus-relay` or `argus-worker`), the version of the build |
| `DD_TRACE_ENABLED`, `DD_RUNTIME_METRICS_ENABLED`, `DD_LLMOBS_ML_APP` | on, on, `argus` |

## The file

`argus.yaml` is read from the folder that the program starts in. `--config <file>` names another one, and `--set path=value` changes one value for one run. These are the platform's settings:

```yaml
env: local                  # local, test, or the name of a deployed environment (today only dev)
log_level: info             # debug, info, warn or error
search_url: opensearch+http://localhost:9200 # add ?prefix=... or &aws=<region>, which signs the requests (none: search runs in the process)
uploads_bucket: argus-uploads # the S3 bucket that browsers upload to (none: dropped files stay on the disk of serve)
open: false                 # true: requests need no secret and no token. Only for env local and test

cognito:                    # who signs people in. With an issuer everybody has to, see access.md (nobody signs in)
  issuer: https://cognito-idp.eu-central-1.amazonaws.com/<pool id> # stub is a stand-in for local and test
  client_id: my-app-client
policy_store: ""            # the Verified Permissions policy store. Without it Cedar decides inside the app

bedrock:                    # models on Amazon Bedrock, see below (none without a region)
  region: eu-central-1
  model_prefix: eu.anthropic. # put before a Claude model's name (global.anthropic.)
  models: {judge: eu.anthropic.claude-opus-5-5} # what to send instead of a name, "*" is any other
  embed_model: amazon.titan-embed-text-v2:0 # or a Cohere Embed model
  embed_dim: 1024           # the length of a vector (the model's own)

rum:                        # Datadog's browser monitoring, when serve hands out the page itself. Both ids are public
  application_id: ""
  client_token: ""
```

Core's settings stand beside them in the same file. [Core's guide](https://github.com/gstamatakis95/argus-core/blob/main/docs/configuration.md#the-file) shows them all: models, budgets, search, sign-in, limits, and what every namespace starts with. Some have another default here:

| Setting | Here | Why |
| --- | --- | --- |
| `addr` | `:8000` | The service runs in a container |
| `telemetry` | `datadog` | Every integration is on by default. `none` turns it off ([observability](observability.md)) |
| `sign_in.creators` | `["*"]` | Whoever signs in may make a workspace |
| `read_memory_mb` | `512` in the chart | The pods may use 1 GB |

### Amazon Bedrock

With a `region`, `bedrock` is one more model provider beside those of core. To use it, name it in the routes, which are core's setting:

```yaml
bedrock: {region: eu-central-1, model_prefix: eu.anthropic.}
models:
  routes:
    generate: [bedrock, anthropic] # the first that answers
    decide: [bedrock, anthropic]
```

- **Credentials** come from the AWS default chain. On the cluster that is the role of the node, which may call only the models in `bedrock_model_ids` of the [aws stack](../deploy/terraform/aws/README.md).
- **Prices** are the list prices of Claude, with `models.prices` on top. Give a price for every other model, or the budget cannot count it before a call. How budgets, limits and retries work is in core's guide [The LLM Gateway](https://github.com/gstamatakis95/argus-core/blob/main/docs/llm-gateway.md).
- **Before December 2026** this was `kind: bedrock` under `models.providers`. Move its fields here. `url` replaces the address of AWS, for a private endpoint.

### On a cluster

The chart writes `config` of its values into a ConfigMap, and the pods start again when it changes. It adds `env` and `uploads_bucket` itself. On the local stack it also adds the address of OpenSearch, and `telemetry: none` unless an Agent is installed (`DD_API_KEY=... make up`).

```bash
ARGUS_HELM_ARGS="--set config.log_level=debug" make deploy
```

For the cloud, `deploy/aws/deploy.sh` fills in what Terraform knows. The two ids of Datadog's browser monitoring go into the page that the edge serves, in the same step.

## Running without a model

No language model is needed. With no provider key and the standard settings, core reads, searches and answers with rules. `settings: {llm: {off: true}}` makes sure that no model is called although a key is there. Core's guide [Without a model](https://github.com/gstamatakis95/argus-core/blob/main/docs/without-a-model.md) shows what stands in for it at each step, and what you give up.

`settings.search.reranker` picks what puts search results in order. The standard one, `words`, calls no model, and `none` turns it off.

## Tests

| Variable | What it does |
| --- | --- |
| `ARGUS_TEST_DATABASE_URL` | A Postgres server for the Go tests (a plain role, so row-level security applies, that may create databases). Without it they run in memory |
| `ARGUS_TEST_OS_URL` | An OpenSearch server. Tests that need one are skipped without it |
| `ARGUS_TEST_S3_BUCKET` | A bucket, with the AWS SDK's own variables naming the endpoint and the credentials |
| `ARGUS_UI_PG`, `ARGUS_UI_OS` | The Postgres and the OpenSearch of the browser suites. `make ui` sets both |

## The edge Worker

Variables and secrets of the Worker are listed in [edge/README.md](../edge/README.md#configuration). These decide who gets in. The deploy sets them from Terraform's outputs, so there is nothing to fill in by hand.

| Name | Default | What it does |
| --- | --- | --- |
| `ACCESS_TEAM_DOMAIN` | empty (*Terraform*) | Address of the Cloudflare Access team that signs the logins. Empty outside `local`: every route but `/healthz` answers 503. |
| `ACCESS_AUD` | empty (*Terraform*) | The Access application a login must be for. Empty outside `local`: the same. |
| `EDGE_API_TOKEN` | none (secret, *Terraform*) | Bearer token a machine needs to write, and anyone needs for `/mcp`. A request with a sign-in of the app does not need it. |
| `ORIGIN_SHARED_SECRET` | none (secret, *Terraform*) | Sent to the app with each request. The app's `ARGUS_ORIGIN_SHARED_SECRET` is the same value. |

## The deploy

What `deploy/aws/deploy.sh` reads. GitHub holds these, and [the setup list](../deploy/terraform/README.md#first-time-setup) says where each comes from.

| Name | Where | What it does |
| --- | --- | --- |
| `AWS_REGION`, `TF_STATE_BUCKET`, `TF_STATE_REGION`, `CLOUDFLARE_ACCOUNT_ID` | repository variables | Where Terraform's results are, and which accounts to use. |
| `AWS_DEPLOY_ROLE_ARN` | variable of the environment `dev` | The role the deploy takes on, only after approval. |
| `CLOUDFLARE_API_TOKEN`, `DD_API_KEY` | secrets of the environment `dev` | To publish the Worker, and to send numbers to Datadog. |

They stay variables, because Terraform, Wrangler and the Datadog tools read them.

The Helm values that only matter in the cloud are `awsRegion`, `ingress` and `database.roles`, explained in [values.yaml](../deploy/charts/argus/values.yaml).
