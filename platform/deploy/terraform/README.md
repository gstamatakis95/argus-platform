# Infrastructure as code

Everything Argus runs on is Terraform in this directory, one stack per provider, so each can be planned on its own
(design: [docs/24](../../../docs/24-core-and-platform.md) sections 6.0, 6a, 6b, 6c, and
[docs/25](../../../docs/25-integrations-setup.md)). OpenTofu reads the same files, but the checks pin Terraform.

| Stack | Providers | Creates | Applied by |
| --- | --- | --- | --- |
| [`bootstrap`](bootstrap/README.md) | `hashicorp/aws` 6.75.0 | state bucket, GitHub OIDC provider, roles `argus-plan`, `argus-deploy`, `argus-claude`, the permissions boundary, the Budget | the owner, once, from their machine |
| [`aws`](aws/README.md) | `hashicorp/aws` 6.75.0 | VPC, RDS PostgreSQL 17, OpenSearch, the k3s node, snapshot bucket, empty Secrets Manager entries, CloudTrail, Access Analyzer | GitHub Actions, environment `prod` |
| [`cloudflare`](cloudflare/README.md) | `cloudflare/cloudflare` 5.30.0, `hashicorp/random` 3.9.1, `hashicorp/aws` 6.75.0 | R2 buckets, Queue and pull consumer, Tunnel and Workers VPC service, Access, Turnstile, Logpush, AI Gateway | GitHub Actions, environment `prod` |
| [`datadog`](datadog/README.md) | `DataDog/datadog` 4.34.0, `hashicorp/aws` 6.75.0 | AWS and Cloudflare integrations, monitors, SLO, dashboard, log pipeline, Synthetics | GitHub Actions, environment `prod` |

Provider versions were checked against registry.terraform.io on 2026-12-21; each stack's `.terraform.lock.hcl` pins
their hashes. Terraform itself is pinned to 1.17.3 (`platform/tools/check-terraform.sh` and
`.github/workflows/terraform.yml`); every stack needs at least 1.11 for native S3 lock files (`use_lockfile`).

The edge Worker, its Durable Objects and its Worker secrets are not Terraform: `wrangler deploy` ships them from the
same CI job ([docs/24](../../../docs/24-core-and-platform.md) section 6b).

## Stacks and credentials

[![Diagram: the Terraform stacks and the credential flow](../../../docs/diagrams/platform-terraform/01-stacks.svg)](../../../docs/diagrams/platform-terraform/01-stacks.d2)

No AWS access key exists anywhere: Actions uses OIDC, the k3s node its instance role, the agent a role the owner
lets it assume. Cloudflare and Datadog have no OIDC for Terraform, so their tokens are GitHub secrets: read-only ones
at repository level for plans, edit ones only in the environment `prod`. Fork pull requests get neither an OIDC token
nor secrets, and the plan jobs skip them.

## First-time setup

Owner steps are done once by hand; CI steps are the Terraform workflow (`.github/workflows/terraform.yml`).

| # | Who | Step |
| --- | --- | --- |
| 1 | Owner | AWS Organizations and IAM Identity Center, then a member account for Argus ([docs/25](../../../docs/25-integrations-setup.md) section 7). Bedrock model access for the Claude models in the region. |
| 2 | Owner | Cloudflare: Workers Paid plan, R2 on, Zero Trust team name and identity provider, the workers.dev subdomain. API tokens: read (plans), edit (applies; Workers, Queues, R2, Access, Tunnel, Turnstile, AI Gateway, Logs, Workers VPC), read-only analytics for the Datadog integration, and the Queues pull consumer's token (Queues read and write only). |
| 3 | Owner | Datadog (EU): API key and app keys (one read-only for plans, one for applies) under the service account. |
| 4 | Owner | `cp bootstrap/terraform.tfvars.example bootstrap/terraform.tfvars`, fill in, then with Identity Center admin credentials: `platform/tools/tf.sh bootstrap plan` and `platform/tools/tf.sh bootstrap apply`. |
| 5 | Owner | Move the bootstrap state into the bucket: `cp bootstrap/backend.hcl.example bootstrap/backend.hcl`, fill in from `terraform output`, `platform/tools/tf.sh bootstrap migrate`. |
| 6 | Owner | GitHub: environment `prod` (required reviewer: the owner; deployment branches: `main`), its variable `AWS_DEPLOY_ROLE_ARN` and secrets `CLOUDFLARE_API_TOKEN`, `DD_API_KEY`, `DD_APP_KEY`, `CLOUDFLARE_DATADOG_TOKEN`; repository variables `AWS_REGION`, `AWS_PLAN_ROLE_ARN`, `TF_STATE_BUCKET`, `TF_STATE_REGION`, `CLOUDFLARE_ACCOUNT_ID`; repository secrets `CLOUDFLARE_READ_TOKEN`, `DD_API_KEY`, `DD_APP_KEY_READ`. Non-personal tfvars as variables `TFVARS_AWS`, `TFVARS_CLOUDFLARE`, `TFVARS_DATADOG`; personal ones (e-mail addresses) as secrets of the same names. Then `ARGUS_CLOUD_READY=true`. |
| 7 | CI | Run the workflow: `aws` apply. |
| 8 | CI | `cloudflare` apply with `write_secrets_to_aws = true`: the tunnel token and the origin secret land in Secrets Manager. |
| 9 | Owner | Put the remaining runtime secrets: `aws secretsmanager put-secret-value --secret-id argus/prod/<name> --secret-string file://<file>` for `cloudflare-queue-token`, `datadog-api-key`, `wikimedia-oauth-token`, `wikimedia-contact`. Values never go through a shell history or a file in the repository. |
| 10 | CI | `datadog` apply (needs the RDS and OpenSearch names of step 7 for its monitors). |
| 11 | CI | `wrangler deploy` of the edge Worker with the outputs of step 8 (separate workflow, not in this directory). |

After that, every change is a pull request (plans in CI), merged to `main`, then applied by dispatching the workflow
with `apply`, which waits for the owner's approval of the `prod` environment.

## Day to day

```sh
platform/tools/check-terraform.sh          # fmt, validate, tflint of every stack; no credentials
platform/tools/tf.sh aws plan              # with read credentials and TF_STATE_BUCKET set; TF_LOCK=false to skip the lock
platform/tools/check-action-pins.sh        # every workflow action pinned to a commit SHA
```

`tf.sh <stack> apply` refuses to run outside a GitHub Actions job of the environment `prod`, except for `bootstrap`.
After every apply it writes a copy of the state to `history/<stack>.tfstate/<utc>-<commit>.tfstate` in the state
bucket (also versioned). A plan that deletes or replaces anything stops the apply unless the dispatch sets
`allow_destroy`.

## Repository hygiene

Nothing account specific is committed: account ids, the repository owner, the zone, e-mail addresses and amounts come
from `terraform.tfvars` (git-ignored; each stack has a `terraform.tfvars.example`) or from `TF_VAR_*` in CI. Secrets
never pass through a variable file: provider credentials come from the environment, generated values stay in the
encrypted state bucket, and runtime secrets are set in Secrets Manager outside Terraform.
`.gitignore` here keeps `*.tfvars`, `backend.hcl`, `.terraform/`, `*.tfstate*` and saved plans out of git.

## Not verified

No stack has been planned or applied against a real account: `terraform init -backend=false`, `validate`, `fmt` and
`tflint` (with the AWS ruleset 0.50.0) pass for all four. Things that only an apply can prove are listed in each
stack's README.
