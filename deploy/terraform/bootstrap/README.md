# bootstrap

The one stack a person applies by hand, once, from their own machine, in the AWS member account that will run Argus.
Everything else is applied by GitHub Actions with the roles this stack creates.

## What it creates

| Resource | Notes |
| --- | --- |
| S3 bucket `argus-tfstate-<account>-<region>` | state of every stack, versioned, SSE-KMS (aws/s3), public access blocked, TLS only, bucket-owner-enforced, old versions expire after a year, locking by native S3 lock files (`use_lockfile`, no DynamoDB) |
| IAM OIDC provider `token.actions.githubusercontent.com` | audience `sts.amazonaws.com` |
| Role `argus-plan` | `ReadOnlyAccess`, plus state reads. Secret and parameter values denied. Trusts `<prefix>:pull_request` and `<prefix>:ref:refs/heads/*` |
| Role `argus-deploy` | `AdministratorAccess` inside the boundary. Trusts only `<prefix>:environment:dev` |
| Role `argus-claude` | for the coding agent: `ReadOnlyAccess` (optionally `PowerUserAccess`) inside the boundary, secret values denied, no state writes. Assumed by principals of the account (or `claude_trusted_principals`), one hour at most. No IAM user, no access key |
| Policy `argus-boundary` | permissions boundary of every Argus role: no IAM users or keys, no role without the boundary, no change to the boundary, the bootstrap roles, the OIDC provider or the state bucket, no `cloudtrail:StopLogging`, regional actions only in `aws_region` and `allowed_regions` |
| Budget `argus-monthly` | `budget_amount_usd` (default 200 USD), e-mail at 80 % actual and 100 % forecast to `budget_email` |

## Cost

Cents a month: the state bucket's storage and requests. OIDC, IAM, the boundary and the first two budgets are free.

## How to apply

Credentials: the owner's IAM Identity Center session with administrator rights in the member account (for example
`aws sso login --profile argus-admin` and `AWS_PROFILE=argus-admin`). Nothing else.

```sh
cp deploy/terraform/bootstrap/terraform.tfvars.example deploy/terraform/bootstrap/terraform.tfvars
# edit it: github_owner, github_repository, their ids, budget_email
tools/tf.sh bootstrap plan
tools/tf.sh bootstrap apply
# then move the state into the bucket it created:
cp deploy/terraform/bootstrap/backend.hcl.example deploy/terraform/bootstrap/backend.hcl
# edit bucket and region from `tools/tf.sh bootstrap output`
tools/tf.sh bootstrap migrate
```

Before `migrate` the state is `bootstrap/terraform.tfstate` on the owner's disk (git-ignored), with history copies in
`bootstrap/terraform.tfstate.history/`. After it, `tf.sh` writes a git-ignored `backend_override.tf` on every run so
the stack uses the bucket.

The outputs become GitHub variables: `state_bucket` -> `TF_STATE_BUCKET`, `state_region` -> `TF_STATE_REGION`,
`plan_role_arn` -> `AWS_PLAN_ROLE_ARN` (repository), `deploy_role_arn` -> `AWS_DEPLOY_ROLE_ARN` (environment `dev`).

`<prefix>` is how GitHub names the repository to AWS. The page Settings > Actions > OIDC of the repository shows it. A
repository created or renamed after 15 July 2026 has numeric ids in it (`repo:<owner>@<id>/<repo>@<id>`), so set
`github_owner_id` and `github_repository_id`. An older one is `repo:<owner>/<repo>` and needs neither.

When the repository is renamed, change `github_repository`, set the ids and apply again: until then CI cannot assume the
roles (docs/pages/hosting.html).

## Not verified

Applied, and the `datadog` stack has been applied from GitHub Actions with its deploy role. The `aws` stack was applied by
the owner, not with that role, so two things are unproven: that the boundary's region condition leaves every global call of
that stack working (the `global_actions` list), and that Bedrock cross-region inference passes it.
