# aws

The AWS side of Argus, option A of docs/24 section 6a: managed data, one k3s node for the Python app.

## What it creates

| Area | Resources |
| --- | --- |
| Network | VPC `10.40.0.0/16`; two public subnets (the node, with a public IPv4 for outbound traffic; no NAT gateway) and two private subnets with no internet route (RDS, OpenSearch); S3 gateway endpoint; interface endpoints for Secrets Manager, SSM, SSM messages and EC2 messages in the node's subnet; the VPC's default security group emptied |
| Security groups | node: **no inbound rule**, all outbound (HTTPS, QUIC UDP 7844 to Cloudflare); RDS: 5432 from the node's group only; OpenSearch and endpoints: 443 from the node's group only |
| RDS | PostgreSQL 17, `db.t4g.small`, 20 GB gp3 (autoscaling to 50), encrypted, private, single AZ, 7-day backups with point-in-time restore, deletion protection, final snapshot, Performance Insights (7 days, free tier), RDS-managed master password in Secrets Manager; parameter group `postgres17` with `pg_stat_statements` preloaded, `pg_stat_statements.track = all`, `track_io_timing`, `track_activity_query_size = 4096` (Datadog DBM), `rds.force_ssl` |
| OpenSearch | `OpenSearch_3.9`, one `t3.medium.search`, 20 GB gp3, VPC only, encrypted at rest, node-to-node TLS, HTTPS only (TLS 1.2+), fine-grained access control with the node's IAM role as master user, Auto-Tune off (T3 does not support it) |
| Snapshots | S3 bucket `argus-<env>-os-snapshots-<account>` (private, encrypted, TLS only) and the role OpenSearch assumes to write to it; the node may pass that role to register the repository |
| k3s node | EC2 `t4g.medium` (arm64, Amazon Linux 2023), 30 GB encrypted gp3, IMDSv2 only, no SSH key; user data installs k3s `v1.37.4+k3s1` and cloudflared `2026.12.2`, which reads its tunnel token from Secrets Manager at each start |
| Node role | SSM core; read the named Secrets Manager entries and the RDS master secret; Bedrock `InvokeModel` on `bedrock_model_ids` only; OpenSearch HTTP on this domain; pass the snapshot role |
| Secrets Manager | `argus/<env>/{cloudflare-tunnel-token, cloudflare-queue-token, origin-shared-secret, datadog-api-key, wikimedia-oauth-token, wikimedia-contact}`, created **empty** |
| Guard rails | CloudTrail (all regions, log file validation) into its own bucket, IAM Access Analyzer (account), EBS encryption by default |

Every role here carries the bootstrap boundary `argus-boundary` (`permissions_boundary_name`), without which
`argus-deploy` may not create a role.

## Cost

About $125 a month at on-demand eu-central-1 prices: OpenSearch about $56, the node about $27 plus $4 for its IPv4,
RDS about $26, CloudTrail, S3 and Secrets Manager (six secrets at $0.40) a few dollars. The four interface endpoints add
about $29 (four times $0.01 an hour in one AZ, plus data); docs/24 6a did not count them. `enable_interface_endpoints =
false` drops them: the node then reaches Secrets Manager and SSM over its public IPv4, which works the same.

## How to plan and apply

Applies only from GitHub Actions in the environment `prod` (`.github/workflows/terraform.yml`, dispatch with
`stack = aws`, `action = apply`). Plans anywhere with read credentials:

```sh
export TF_STATE_BUCKET=<bucket> TF_STATE_REGION=eu-central-1 TF_LOCK=false   # AWS credentials of argus-plan
platform/tools/tf.sh aws plan
```

Credentials: AWS only (OIDC role in CI). Non-secret inputs: `terraform.tfvars` locally, `TFVARS_AWS` in CI.

After the first apply: put the runtime secret values (top-level README, step 9); the node's cloudflared retries every
30 s until the tunnel token is there. Register the OpenSearch snapshot repository from the node with a signed request
that passes `snapshot_role_arn`.

## Not verified

Never planned against an account or applied. In particular unproven: the user data on a real boot (k3s install,
cloudflared under `setpriv`), that `OpenSearch_3.9` with `t3.medium.search` is offered in the chosen region, that the
RDS parameters apply cleanly on the first boot, and the Bedrock resource ARNs for inference profiles.
