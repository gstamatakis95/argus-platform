# Hosting

Cloudflare is the front door, AWS holds the data and runs the program, and Datadog watches both. All of it is Terraform in [deploy/terraform](../deploy/terraform/README.md), so a fork can build the same in its own accounts.

There is one environment, `dev`.

## The stacks

<picture><source media="(max-width: 1199px)" srcset="diagrams/stacks-phone.svg">
<img src="diagrams/stacks.svg" alt="The Terraform stacks, in the order they are applied"></picture>

The [step by step list](../deploy/terraform/README.md) says what to do once by hand.

## A deploy

<picture><source media="(max-width: 1199px)" srcset="diagrams/deployment-phone.svg">
<img src="diagrams/deployment.svg" alt="One deploy: what happens after a person starts it"></picture>

The workflow [`deploy`](../.github/workflows/deploy.yml) puts one commit of `main` online. Start it from the Actions page and approve it once. The steps are in [deploy/aws](../deploy/aws/deploy.sh), and running it again is safe.

Our machine is not reachable from outside, so the workflow hands it the install script through AWS Systems Manager. The machine then fetches the programs from our private registry and the secrets from AWS Secrets Manager. The secrets never pass through the workflow's log.

When GitHub Actions is not available, the owner can run the same steps from their own machine with [from-machine.sh](../deploy/aws/from-machine.sh). It deploys only a clean copy of the latest `main`, uses the same Terraform state, and reads its credentials from 1Password. Do not run it while a workflow is running. It needs Node.js 22.19 or later (22.23.4 for the docs site), and someone at the machine: 1Password asks for approval and waits one minute.

```sh
aws sso login --profile argus-dev
export AWS_PROFILE=argus-dev
deploy/aws/from-machine.sh plan aws          # read the list, then apply exactly that
deploy/aws/from-machine.sh apply aws
deploy/aws/from-machine.sh plan cloudflare
deploy/aws/from-machine.sh apply cloudflare
deploy/aws/from-machine.sh deploy
```

## Who can open it

<picture><source media="(max-width: 1199px)" srcset="diagrams/front-door-phone.svg">
<img src="diagrams/front-door.svg" alt="Who gets in, and how often that is checked"></picture>

- Members of our Cloudflare account sign in with that account. Other people can be invited with `access_emails`, and get a one-time code by mail.
- A machine sends the service token that Terraform makes. It may read. To write facts it also needs the edge's API token, and the access screens want their own sign-in.
- A person who is signed in may also change things, but only from our own pages, so another website cannot do it for them.
- Without the login set up, the edge refuses everything. It never falls back to open.

The health check at `/healthz` stays open. It says that the edge is up and nothing else.

## Who can change what

<picture><source media="(max-width: 1199px)" srcset="diagrams/credentials-phone.svg">
<img src="diagrams/credentials.svg" alt="Who can change what, and how they prove who they are"></picture>

<picture><source media="(max-width: 1199px)" srcset="diagrams/secrets-phone.svg">
<img src="diagrams/secrets.svg" alt="The original of every secret is in 1Password. Copies are in GitHub secrets, AWS Secrets Manager, Worker secrets and a local file, each read by one kind of program"></picture>

| Kind of secret | Where it lives |
| --- | --- |
| Everything, as the original | 1Password, vault `argus` |
| What CI needs | GitHub secrets, as copies |
| What the running service needs | AWS Secrets Manager and Worker secrets |
| Access to AWS | Nowhere. Short-lived tokens are made when needed |

Nothing secret, no account number and no personal address is ever committed. Files that hold them are ignored by git and have an example next to them.

## The AWS accounts

<picture><source media="(max-width: 1199px)" srcset="diagrams/organization-phone.svg">
<img src="diagrams/organization.svg" alt="The AWS organisation: one account to manage, one to run in"></picture>

The management account runs nothing, so a mistake in the running system cannot reach billing or sign-in.

## The network

<picture><source media="(max-width: 1199px)" srcset="diagrams/network-phone.svg">
<img src="diagrams/network.svg" alt="Everyone reaches Cloudflare, Cloudflare reaches our machine through a tunnel, and only our machine reaches the data"></picture>

- The database and the search service have no public address. Only our machine can reach them.
- Our machine accepts no connections from outside. It opens a tunnel to Cloudflare, and requests arrive through that.
- The edge signs each request it passes on, and the program refuses any other.

## The public site

The guides of this repository and of argus-core are also a [website](https://github.com/gstamatakis95/argus-core/blob/main/site/README.md) with search, interactive examples and a demo that runs in the reader's browser. It is files only and never touches the service or its data.

| Command | What it does |
| --- | --- |
| `make site` | Builds the whole site from this checkout and the argus-core pinned in `go.mod` |
| `make site-serve` | Shows it on `http://localhost:4321` |
| `deploy/aws/from-machine.sh deploy site` | Publishes it as the Worker `argus-docs`, at an address of its own that **anyone can open** |

A full deploy leaves the site alone. In the workflow `deploy`, tick "Publish the public site" to include it. The menu of our guides is [site.json](site.json), so a new guide needs a line there.

## The GitHub Pages address

`https://<owner>.github.io/<repository>/` is one static page that forwards to the edge, and links to a page of the app keep their path. The workflow [`pages`](../.github/workflows/pages.yml) publishes it as the last step of a deploy, and only after the edge has answered. The page itself is in [deploy/pages](../deploy/pages/redirect.html).

## What it costs

| Part | A month |
| --- | ---: |
| OpenSearch | $64 |
| Private links to AWS services | $35 |
| The machine that runs the program, with its address | $35 |
| Postgres | $30 |
| Logs, files, images and secrets | about $5 |
| Cloudflare | $6 |
| **Total** | **about $175** |

These are list prices from 22 December 2026, before tax, without the models and Datadog. Set `budget_amount_usd` in the `bootstrap` stack to the amount you want to be warned at. It is $200 unless you change it.

About $65 of this can be saved. `opensearch_instance_type = "t3.small.search"` has half the memory and costs half. `enable_interface_endpoints = false` drops the private links, and our machine then reaches the same services over its own connection.
