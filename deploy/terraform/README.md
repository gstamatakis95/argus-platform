# Infrastructure as code

Everything Argus runs on is Terraform in this directory, one stack per provider, so each can be planned on its own. [Hosting](../../docs/hosting.md) explains the design and the cost. OpenTofu reads the same files, but the checks pin Terraform.

![The Terraform stacks, in the order they are applied](../../docs/diagrams/stacks.svg)

| Stack | Providers | Creates | Applied by |
| --- | --- | --- | --- |
| [`org`](org/README.md) | `hashicorp/aws` | the AWS organisation, its accounts, the limits on them, sign-in for people, the audit trail | the owner, once, from their machine |
| [`bootstrap`](bootstrap/README.md) | `hashicorp/aws` 6.75.0 | state bucket, GitHub OIDC provider, roles `argus-plan`, `argus-deploy`, `argus-claude`, the permissions boundary, the Budget | the owner, once, from their machine |
| [`aws`](aws/README.md) | `hashicorp/aws` 6.75.0 | VPC, RDS PostgreSQL 17, OpenSearch, the k3s node, image registry, snapshot bucket, empty Secrets Manager entries, CloudTrail, Access Analyzer | GitHub Actions, environment `dev` |
| [`cloudflare`](cloudflare/README.md) | `cloudflare/cloudflare` 5.30.0, `hashicorp/random` 3.9.1, `hashicorp/aws` 6.75.0 | R2 buckets, Tunnel and Workers VPC service, Access, Turnstile, Logpush, AI Gateway | GitHub Actions, environment `dev` |
| [`datadog`](datadog/README.md) | `DataDog/datadog` 4.34.0, `hashicorp/aws` 6.75.0 | AWS and Cloudflare integrations, seven dashboards, 43 monitors, five SLOs, log pipeline, a health check from outside | GitHub Actions, environment `dev` |

Provider versions were checked against registry.terraform.io on 2026-12-21, each stack's `.terraform.lock.hcl` pins
their hashes. Terraform itself is pinned to 1.17.3 (`tools/check-terraform.sh` and
`.github/workflows/terraform.yml`). Every stack needs at least 1.11 for native S3 lock files (`use_lockfile`).

The programs themselves are not Terraform: the [deploy workflow](../../docs/hosting.md#a-deploy) installs them on the
node and publishes the edge Worker with its Durable Objects and secrets.

## Credentials

![Who can change what, and how they prove who they are](../../docs/diagrams/credentials.svg)

No AWS access key exists anywhere: Actions uses OIDC, the k3s node its instance role, the agent a role the owner
lets it assume. Cloudflare and Datadog have no OIDC for Terraform, so their tokens are GitHub secrets: read-only ones
at repository level for plans, edit ones only in the environment `dev`. Fork pull requests get neither an OIDC token
nor secrets, and the plan jobs skip them.

## First-time setup

Owner steps are done once by hand. CI steps are the Terraform workflow (`.github/workflows/terraform.yml`).

| # | Who | Step |
| --- | --- | --- |
| 1 | Owner | AWS Organizations and IAM Identity Center, then a member account for Argus ([org](org/README.md)). Bedrock model access for the Claude models in the region. |
| 2 | Owner | Cloudflare: Workers Paid plan, R2 on, Zero Trust team name (no sign-in method, the stack makes it), the workers.dev subdomain. API tokens: read (plans, with Workers Scripts read), edit (applies, Workers, R2, Access, Tunnel, Turnstile, AI Gateway, Logs, Workers VPC), and read-only analytics for the Datadog integration. |
| 3 | Owner | Datadog (EU): API key and app keys (one read-only for plans, one for applies). The one for applies needs write scopes for dashboards, monitors, SLOs, the software catalog, AWS configuration, integrations, log pipelines, metric tags and RUM apps. |
| 4 | Owner | `cp bootstrap/terraform.tfvars.example bootstrap/terraform.tfvars`, fill in, then with Identity Center admin credentials: `tools/tf.sh bootstrap plan` and `tools/tf.sh bootstrap apply`. |
| 5 | Owner | Move the bootstrap state into the bucket: `cp bootstrap/backend.hcl.example bootstrap/backend.hcl`, fill in from `terraform output`, `tools/tf.sh bootstrap migrate`. |
| 6 | Owner | GitHub: environment `dev` (required reviewer: the owner, deployment branches: `main`), its variable `AWS_DEPLOY_ROLE_ARN` and secrets `CLOUDFLARE_API_TOKEN`, `DD_API_KEY`, `DD_APP_KEY`, `CLOUDFLARE_DATADOG_TOKEN`, repository variables `AWS_REGION`, `AWS_PLAN_ROLE_ARN`, `TF_STATE_BUCKET`, `TF_STATE_REGION`, `CLOUDFLARE_ACCOUNT_ID`, repository secrets `CLOUDFLARE_READ_TOKEN`, `DD_API_KEY`, `DD_APP_KEY_READ`. Non-personal tfvars as variables `TFVARS_AWS`, `TFVARS_CLOUDFLARE`, `TFVARS_DATADOG`, personal ones (e-mail addresses) as secrets of the same names. Store `AWS_PLAN_ROLE_ARN`, `AWS_DEPLOY_ROLE_ARN`, `TF_STATE_BUCKET` and `CLOUDFLARE_ACCOUNT_ID` as secrets of the same names too: they hold account ids, a workflow log shows variables in the clear and hides secrets, and the workflows prefer the secret. Then `ARGUS_CLOUD_READY=true`. |
| 7 | CI | Run the workflow: `aws` apply. |
<<<<<<< HEAD
| 8 | CI | `cloudflare` apply with `write_secrets_to_aws = true`: the tunnel token and the origin secret land in Secrets Manager. |
| 9 | Owner | Put the remaining runtime secrets: `aws secretsmanager put-secret-value --secret-id argus/dev/<name> --secret-string file://<file>` for `datadog-api-key`, `wikimedia-oauth-token`, `wikimedia-contact`, `secrets-key` (`openssl rand -base64 32`, it seals the keys of connections and cannot be made again, so keep the copy in 1Password). Values never go through a shell history or a file in the repository. |
| 10 | CI | `datadog` apply (needs the RDS and OpenSearch names of step 7 for its monitors). |
| 11 | CI | `wrangler deploy` of the edge Worker with the outputs of step 8 (separate workflow, not in this directory). |
| 12 | Owner | GitHub: Settings, Pages, Source "GitHub Actions". Can be done any time before step 13. |
| 13 | CI | Run the workflow `pages` with the address of step 11. The deploy workflow should call it as its last job. |
=======
| 8 | CI | `cloudflare` apply. It looks up the node of step 7. |
| 9 | CI | `datadog` apply (needs the RDS and OpenSearch names of step 7 for its monitors). |
| 10 | Owner | GitHub: Settings, Pages, Source "GitHub Actions". Can be done any time before step 11. |
| 11 | CI | Run the workflow `deploy`. It fills the secrets the service needs, installs it, publishes the edge and points GitHub Pages at it. |
| 12 | Owner | Only for the live Wikipedia stream: `aws secretsmanager put-secret-value --secret-id argus/dev/<name> --secret-string file://<file>` for `wikimedia-oauth-token` and `wikimedia-contact`. Values never go through a shell history or a file in the repository. |
>>>>>>> origin/main

After that, every change is a pull request (plans in CI), merged to `main`, then applied by dispatching the workflow
with `apply`, which waits for the owner's approval of the `dev` environment.

## Day to day

```sh
tools/check-terraform.sh          # fmt, validate, tflint of every stack; no credentials
tools/tf.sh aws plan              # with read credentials and TF_STATE_BUCKET set; TF_LOCK=false to skip the lock
tools/check-action-pins.sh        # every workflow action pinned to a commit SHA
```

`tf.sh <stack> apply` refuses to run outside a GitHub Actions job of the environment `dev`, except for the owner stacks
and through `deploy/aws/from-machine.sh`, the owner's way when Actions is not available ([hosting](../../docs/hosting.md)).
After every apply it writes a copy of the state to `history/<stack>.tfstate/<utc>-<commit>.tfstate` in the state
bucket (also versioned). A plan that deletes or replaces anything stops the apply unless the dispatch sets
`allow_destroy`.

## Repository hygiene

Nothing account specific is committed: account ids, the repository owner, the zone, e-mail addresses and amounts come
from `terraform.tfvars` (git-ignored, each stack has a `terraform.tfvars.example`) or from `TF_VAR_*` in CI. Secrets
never pass through a variable file: provider credentials come from the environment, generated values stay in the
encrypted state bucket, and runtime secrets are put into Secrets Manager outside Terraform, most of them by the deploy.
`.gitignore` here keeps `*.tfvars`, `backend.hcl`, `.terraform/`, `*.tfstate*` and saved plans out of git.

## Not verified

`org`, `bootstrap` and `datadog` are applied. `aws` and `cloudflare` have never been planned or applied against a real account: `terraform init -backend=false`, `validate`, `fmt` and `tflint` (with the AWS ruleset 0.50.0) pass. Things that only an apply can prove are listed in each
stack's README.
