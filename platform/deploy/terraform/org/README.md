# org

The AWS Organization: applied by the owner, from a machine, in the **management account** (docs/25 section 7). Nothing
of Argus runs there. Everything inside the member account `argus-dev` is the bootstrap stack's and CI's.

[![Diagram: the AWS Organization, its OUs and SCPs](../../../../docs/diagrams/platform-terraform/02-aws-organization.svg)](../../../../docs/diagrams/platform-terraform/02-aws-organization.d2)

```
Root (management: Organization, IAM Identity Center, billing, org trail, this stack's state)
|-- Security     reserved (log archive / audit account later)
|-- Workloads    SCPs: argus-guardrails, argus-no-iam-users, argus-regions
|   |-- Dev      argus-dev   <- bootstrap stack, then CI through GitHub OIDC
|   `-- Prod     argus-prod  (later: one entry in `accounts`)
`-- Suspended    SCP argus-suspended (deny all)
```

## What it creates

| File | Resources |
| --- | --- |
| `organization.tf` | the Organization (imported), trusted access for Account, CloudTrail, IAM and Identity Center; centralised root access (member accounts have no root credentials) |
| `accounts.tf` | the OUs above and every account in `var.accounts` |
| `scps.tf` | on Workloads: no leaving or closing, CloudTrail/GuardDuty/Config/Access Analyzer protected; no IAM users, access keys or passwords; regional actions only in `aws_region` + `allowed_regions` (eu-central-1, us-east-1), Bedrock inference also in the EU inference-profile regions. On Suspended: deny all |
| `identity-center.tf` | groups `argus-admins`, `argus-agents`; permission sets `AdministratorAccess` (8 h), `ReadOnlyAccess`, `ArgusAgent` (1 h, read-only, no secret values, no state objects); assignments to the management and member accounts |
| `trail.tf` | organisation trail (all regions, log file validation) into a private, versioned bucket, expired after a year |
| `budget.tf` | `argus-org-monthly` over the whole bill: e-mail at 50 % and 80 % actual, 100 % forecast |
| `state.tf` | this stack's own state bucket in the management account (kept apart from argus-dev's, which CI can read) |

Cost: Organizations, Identity Center and SCPs are free; the trail's first copy of management events is free, the
buckets cost cents a month.

## Who uses what

| Who | How they sign in | Gets |
| --- | --- | --- |
| Owner | Identity Center user with a passkey as MFA (password manager) | `AdministratorAccess` / `ReadOnlyAccess` everywhere |
| Coding agent | the owner approves a device-code sign-in (`aws sso login --use-device-code`) started in the agent's session, choosing `ArgusAgent` | read-only in member accounts, an hour at most |
| GitHub Actions | OIDC, roles `argus-plan` / `argus-deploy` in argus-dev (bootstrap stack) | plan everywhere, apply only from environment `prod` |
| Root | never, except account recovery; MFA, no access keys | |

[![Diagram: who signs in how, and what each gets](../../../../docs/diagrams/platform-terraform/03-aws-access.svg)](../../../../docs/diagrams/platform-terraform/03-aws-access.d2)

## Inputs from 1Password

Nothing personal is committed. `terraform.tfvars.tpl` (here and in bootstrap) holds `op://` references, and
`platform/tools/tf.sh` renders the git-ignored `terraform.tfvars` with `op inject` when it is missing and the 1Password
CLI is signed in (`ARGUS_OP_VAULT` renames the vault, default `argus`). Items and fields it reads:

| Item | Fields |
| --- | --- |
| `aws-org` | `admin_user_name`, `admin_email`, `admin_given_name`, `admin_family_name`, `budget_email`, `argus_dev_root_email` |
| `aws-argus-dev` | `account_id` |
| `github` | `owner`, `repository` |

A fork that wants its own organisation fills the same items in its own vault and runs the steps below.

## First-time setup (once, in order)

Root user, in the console or through the AWS MCP connector signed in as root:

1. Create the Organization (all features): `organizations:CreateOrganization`.
2. Enable IAM Identity Center in **eu-central-1** as a single-Region organisation instance (console only; the
   multi-Region option adds a customer managed KMS key, which costs money).
3. Create the owner's user (`identitystore:CreateUser`, user name = `admin_user_name`). A user made through the API
   gets no invitation: the owner opens the access portal, enters the user name, chooses *Forgot password*, sets the
   password and registers a passkey as MFA in their own browser, where their password manager saves both.
4. Apply this stack with the same root CLI session (`aws login --remote`, short-lived credentials; root may not
   assume roles, so the bootstrap stack in argus-dev needs the owner's Identity Center session instead).

Then from a machine, with the owner's Identity Center session in the management account:

```sh
cp platform/deploy/terraform/org/terraform.tfvars.example platform/deploy/terraform/org/terraform.tfvars   # fill in
cd platform/deploy/terraform/org && terraform init && terraform import aws_organizations_organization.this <o-...>
cd - && platform/tools/tf.sh org plan && platform/tools/tf.sh org apply
cp platform/deploy/terraform/org/backend.hcl.example platform/deploy/terraform/org/backend.hcl   # from `output`
platform/tools/tf.sh org migrate
```

## Done outside Terraform (2026-12-21, management account)

Console or one-off API steps that Terraform cannot express, so a new account repeats them by hand:

- Organization created (`CreateOrganization`, then imported) and Identity Center enabled (single-Region, console).
- Identity Center MFA: the instance defaults were kept (context-aware prompts; authenticator apps, security keys and
  built-in authenticators; users without a device must register one at sign-in). No API sets these.
- The owner's first password: an administrator reset from the console (*Users > Reset password > Send an email*).
  Self-service *Forgot password* fails for a user with no MFA device yet.
- Clean-up of the pre-existing personal account: root's unused 2019 access key deleted; the 2020 IAM user
  `Administrator` kept with its access key deactivated (the SCPs do not cover the management account).

## Not verified

Applied on 2026-12-21 (47 resources, state migrated). MFA enforcement is the Identity Center default and was not
changed. The region SCP's global-action list follows AWS's example SCP; a global call it
misses shows up as an explicit-deny error in a member account and is fixed by adding the action here.
