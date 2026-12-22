# Hosting

Cloudflare is the front door, AWS holds the data and runs the program, and Datadog watches both. All of it is Terraform in [deploy/terraform](../deploy/terraform/README.md), so a fork can build the same in its own accounts.

There is one environment, `dev`.

## The stacks

![The Terraform stacks, in the order they are applied](diagrams/stacks.svg)

`org`, `bootstrap` and `datadog` are applied. The other two have been checked offline only. The [step by step list](../deploy/terraform/README.md) says what to do once by hand.

## Who can change what

![Who can change what, and how they prove who they are](diagrams/credentials.svg)

| Kind of secret | Where it lives |
| --- | --- |
| Everything, as the original | 1Password, vault `argus` |
| What CI needs | GitHub secrets, as copies |
| What the running service needs | AWS Secrets Manager and Worker secrets |
| Access to AWS | Nowhere. Short-lived tokens are made when needed |

Nothing secret, no account number and no personal address is ever committed. Files that hold them are ignored by git and have an example next to them.

## The AWS accounts

![The AWS organisation: one account to manage, one to run in](diagrams/organization.svg)

The management account runs nothing, so a mistake in the running system cannot reach billing or sign-in.

## The network

- The database and the search service have no public address. Only our machine can reach them.
- Our machine accepts no connections from outside. It opens a tunnel to Cloudflare, and requests arrive through that.
- The edge signs each request it passes on, and the program refuses any other.

## The GitHub Pages address

`https://<owner>.github.io/<repository>/` is one static page that forwards to the edge, and links to a page of the app keep their path. The workflow [`pages`](../.github/workflows/pages.yml) publishes it as the last step of a deploy, and only after the edge has answered. The page itself is in [deploy/pages](../deploy/pages/redirect.html).

## What it costs

| Part | A month |
| --- | ---: |
| OpenSearch | $56 |
| The machine that runs the program, with its address | $31 |
| Private links to AWS services (can be turned off) | $29 |
| Postgres | $26 |
| Logs, files and secrets | about $10 |
| Cloudflare | $6 |
| **Total** | **about $160** |

These are list prices from 21 December 2026, without the models and Datadog. The budget alert for AWS is set at $150 and first warns at 80% of it, so raise it or turn the private links off (`enable_interface_endpoints = false`).
