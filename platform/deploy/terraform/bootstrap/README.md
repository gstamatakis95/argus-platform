# bootstrap

The one stack a person applies by hand, once, from their own machine, in the AWS member account that will run Argus.
Everything else is applied by GitHub Actions with the roles this stack creates.

## What it creates

| Resource | Notes |
| --- | --- |
| S3 bucket `argus-tfstate-<account>-<region>` | state of every stack; versioned, SSE-KMS (aws/s3), public access blocked, TLS only, bucket-owner-enforced, old versions expire after a year; locking by native S3 lock files (`use_lockfile`, no DynamoDB) |
| IAM OIDC provider `token.actions.githubusercontent.com` | audience `sts.amazonaws.com` |
| Role `argus-plan` | `ReadOnlyAccess`, plus state reads; secret and parameter values denied. Trusts `repo:<owner>/<repo>:pull_request` and `repo:<owner>/<repo>:ref:refs/heads/*` |
| Role `argus-deploy` | `AdministratorAccess` inside the boundary. Trusts only `repo:<owner>/<repo>:environment:prod` |
| Role `argus-claude` | for the coding agent: `ReadOnlyAccess` (optionally `PowerUserAccess`) inside the boundary, secret values denied, no state writes; assumed by principals of the account (or `claude_trusted_principals`), one hour at most. No IAM user, no access key |
| Policy `argus-boundary` | permissions boundary of every Argus role: no IAM users or keys, no role without the boundary, no change to the boundary, the bootstrap roles, the OIDC provider or the state bucket, no `cloudtrail:StopLogging`, regional actions only in `aws_region` and `allowed_regions` |
| Budget `argus-monthly` | `budget_amount_usd` (default 150 USD); e-mail at 80 % actual and 100 % forecast to `budget_email` |

## Cost

Cents a month: the state bucket's storage and requests. OIDC, IAM, the boundary and the first two budgets are free.

## How to apply

Credentials: the owner's IAM Identity Center session with administrator rights in the member account (for example
`aws sso login --profile argus-admin` and `AWS_PROFILE=argus-admin`). Nothing else.

```sh
cp platform/deploy/terraform/bootstrap/terraform.tfvars.example platform/deploy/terraform/bootstrap/terraform.tfvars
# edit it: github_owner, github_repository, budget_email
platform/tools/tf.sh bootstrap plan
platform/tools/tf.sh bootstrap apply
# then move the state into the bucket it created:
cp platform/deploy/terraform/bootstrap/backend.hcl.example platform/deploy/terraform/bootstrap/backend.hcl
# edit bucket and region from `platform/tools/tf.sh bootstrap output`
platform/tools/tf.sh bootstrap migrate
```

Before `migrate` the state is `bootstrap/terraform.tfstate` on the owner's disk (git-ignored), with history copies in
`bootstrap/terraform.tfstate.history/`. After it, `tf.sh` writes a git-ignored `backend_override.tf` on every run so
the stack uses the bucket.

The outputs become GitHub variables: `state_bucket` -> `TF_STATE_BUCKET`, `state_region` -> `TF_STATE_REGION`,
`plan_role_arn` -> `AWS_PLAN_ROLE_ARN` (repository), `deploy_role_arn` -> `AWS_DEPLOY_ROLE_ARN` (environment `prod`).

When the repository is renamed, change `github_repository` and apply again: the OIDC subjects contain the name, so CI
cannot assume the roles until then (docs/25 section 8 step 6).

## Not verified

Never applied. Unproven until then: that the boundary's region condition leaves every global call the other stacks
make working (the `global_actions` list), and that Bedrock cross-region inference passes it.
