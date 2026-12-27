# aws

The AWS side of Argus ([hosting](../../../docs/pages/hosting.html)): managed data, one k3s node for the app.

## What it creates

| Area | Resources |
| --- | --- |
| Network | VPC `10.40.0.0/16`, two public subnets (the node, with a public IPv4 for outbound traffic, no NAT gateway) and two private subnets with no internet route (RDS, OpenSearch), S3 gateway endpoint, interface endpoints for Secrets Manager, SSM, SSM messages and EC2 messages in the node's subnet. The VPC's default security group emptied |
| Security groups | node: **no inbound rule**, all outbound (HTTPS, QUIC UDP 7844 to Cloudflare), RDS: 5432 from the node's group only, OpenSearch and endpoints: 443 from the node's group only |
| RDS | PostgreSQL 17, `db.t4g.small`, 20 GB gp3 (autoscaling to 50), encrypted, private, single AZ, 7-day backups with point-in-time restore, deletion protection, final snapshot, Performance Insights (7 days, free tier), RDS-managed master password in Secrets Manager. Parameter group `postgres17` with `pg_stat_statements` preloaded, `pg_stat_statements.track = all`, `track_io_timing`, `track_activity_query_size = 4096` (Datadog DBM), `rds.force_ssl` |
| OpenSearch | `OpenSearch_3.9`, one `t3.medium.search`, 20 GB gp3, VPC only, encrypted at rest, node-to-node TLS, HTTPS only (TLS 1.2+), fine-grained access control with the node's IAM role as master user, Auto-Tune off (T3 does not support it) |
| Snapshots | S3 bucket `argus-<env>-os-snapshots-<account>` (private, encrypted, TLS only) and the role OpenSearch assumes to write to it. The node may pass that role to register the repository |
| k3s node | EC2 `t4g.medium` (arm64, Amazon Linux 2023), 30 GB encrypted gp3, IMDSv2 only, no SSH key. User data installs k3s `v1.37.4+k3s1` and the kubelet's ECR sign-in helper and cloudflared `2026.12.2`, which reads its tunnel token from Secrets Manager at each start |
| Image registry | ECR `argus-<env>/app`, `argus-<env>/access` (no longer used) and `argus-<env>/argus` (the Helm chart), scanned on push, the newest `registry_keep_images` (15) kept |
| Node role | SSM core, pull from those three repositories, read the named Secrets Manager entries and the RDS master secret, Bedrock `InvokeModel` on `bedrock_model_ids` only, OpenSearch HTTP on this domain, pass the snapshot role |
| Secrets Manager | `argus/<env>/{cloudflare-tunnel-token, origin-shared-secret, database-app-password, database-datadog-password, datadog-api-key, secrets-key, wikimedia-oauth-token, wikimedia-contact}`, created **empty**. The deploy fills the first six |
| Sign-in | Cognito user pool `argus-<env>` (tier Lite: 10,000 monthly active users free), Google as the only identity provider, no passwords and no self-service sign-up, public web client (authorization code with PKCE, `openid email profile`, ID token 1 h, refresh 30 days), hosted domain `<cognito_domain_prefix>-<env>.auth.<region>.amazoncognito.com`, deletion protection |
| Authorization | Verified Permissions policy store (STRICT validation, deletion protection) with the Cedar schema `access/schema.cedarschema.json`, generated from core's list of rights. **No policies in Terraform**: the service writes one static policy per grant at runtime (docs/pages/access.html). The node role may decide and manage policies on that store only |
| Guard rails | CloudTrail (all regions, log file validation) into its own bucket, IAM Access Analyzer (account). Defaults of the account: encrypted volumes, no public buckets, snapshots or images, no serial console, instance metadata only with a token. The unused default VPC is closed |

Every role here carries the bootstrap boundary `argus-boundary` (`permissions_boundary_name`), without which
`argus-deploy` may not create a role.

## Cost

About $170 a month at on-demand eu-central-1 prices of December 2026, before tax: OpenSearch about $64, the four private
links about $35, the node about $35 with its disk and IPv4, RDS about $30, and a few dollars for CloudTrail, S3, ECR and
Secrets Manager (nine secrets at $0.40). Two settings make it smaller: `opensearch_instance_type = "t3.small.search"`
saves about $31, and `enable_interface_endpoints = false` saves about $35. The node then reaches Secrets Manager and SSM
over its public IPv4, which works the same.

## Google sign-in (one manual step)

Google has no API for OAuth clients, so the owner makes one by hand, once, in the Google Cloud console (APIs & Services,
Credentials, Create OAuth client ID, type Web application):

- Authorized JavaScript origins: none needed. Authorized redirect URI: `https://<cognito_domain_prefix>-<env>.auth.eu-central-1.amazoncognito.com/oauth2/idpresponse`.
- OAuth consent screen: external, scopes `openid`, `email`, `profile`.
- Store the client id and secret in the 1Password item **`google/oauth-argus`** (fields `client_id`, `client_secret`),
  then copy them for CI: `google_client_id = "..."` into the repository variable `TFVARS_AWS`, and
  `google_client_secret = "..."` into the GitHub secret `TFVARS_AWS` (the private tfvars `terraform.yml` writes).

Until both are set the pool has no identity provider and nobody can sign in. Set `access_callback_urls` to
`["https://<edge host>/sign-in/cognito/callback"]` and `access_logout_urls` to `["https://<edge host>/"]`. After the
apply, `terraform output config` gives the chart's values for it, none secret.

## How to plan and apply

Applies only from GitHub Actions in the environment `dev` (`.github/workflows/terraform.yml`, dispatch with
`stack = aws`, `action = apply`). Plans anywhere with read credentials:

```sh
export TF_STATE_BUCKET=<bucket> TF_STATE_REGION=eu-central-1 TF_LOCK=false   # AWS credentials of argus-plan
tools/tf.sh aws plan
```

Credentials: AWS only (OIDC role in CI). Non-secret inputs: `terraform.tfvars` locally, `TFVARS_AWS` in CI.

After the first apply, the `cloudflare` stack and then the workflow `deploy` follow (top-level README, steps 8 to 11).
The node's cloudflared retries every 30 s until the tunnel token is there. Register the OpenSearch snapshot repository from the node with a signed request
that passes `snapshot_role_arn`.

## Not verified

This stack has been applied. Still unproven: the Google federation, and the Bedrock resource
ARNs for inference profiles.
