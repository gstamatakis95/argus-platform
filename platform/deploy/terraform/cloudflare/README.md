# cloudflare

The Cloudflare side of Argus for one environment (docs/24 section 6.0, docs/25 section 3 "Cloudflare"). No zone yet:
the edge Worker is served on `<worker>.<subdomain>.workers.dev`.

## What it creates

| Resource | Notes |
| --- | --- |
| R2 `argus-raw-<env>`, `argus-exports-<env>` | raw event archive, public exports; encrypted at rest by R2; `prevent_destroy` |
| Queue `argus-changes-<env>` | with dead-letter queue `argus-changes-dlq-<env>` and an **HTTP pull consumer** (the worker on the k3s node pulls) |
| Tunnel `argus-<env>-origin` | remotely managed; catch-all ingress to `origin_service` (`http://localhost:80`, k3s Traefik on the node) |
| Workers VPC service `argus-<env>-origin` | `cloudflare_connectivity_directory_service` (provider 5.30.0), type http, through the tunnel to `origin_ipv4:origin_http_port`; the Worker binds it with `vpc_services: [{ binding, service_id }]` in wrangler, `service_id` = output `vpc_service_id` |
| Access | path-scoped applications on the workers.dev host: admin (`/admin*`, `/curator*`, `/api/admin/*`) and reviewer (`/review*`, `/api/review/*`); policies: account members (+ `access_admin_emails`), reviewers (`access_reviewer_emails`), and the service token `argus-<env>-clients` for machines |
| Turnstile `argus-<env>-ask` | managed mode, for the public Ask box |
| Logpush to Datadog EU | `workers_trace_events` of the edge Worker (selected fields, no URL or headers); with `zone_id`, also `http_requests` and `firewall_events` (no client IP) |
| AI Gateway `argus-<env>` | optional, authenticated, request logging off |
| Origin shared secret | `random_password`, in state; written with the tunnel token to Secrets Manager when `write_secrets_to_aws = true` |

Not here: the Worker itself, its Durable Objects and secrets (wrangler); any API token, including the **Queues pull
consumer's token** (the owner makes it, Queues read and write only, and stores it as `argus/<env>/cloudflare-queue-token`
in Secrets Manager; Terraform would need a token-creating token, which Argus does not use); DNS and WAF (no zone yet).

## Checked against the provider and docs (2026-12-21)

- Workers VPC: provider 5.30.0 has `cloudflare_connectivity_directory_service` (VPC Services: host by IPv4 or hostname
  plus `network.tunnel_id`). The Workers VPC docs say the tunnel needs no ingress rules for it, cloudflared 2025.7.0 or
  newer, and QUIC (the node's user data runs `--protocol quic`). Whether a VPC service may target `127.0.0.1` on the
  cloudflared host is not stated; if not, set `origin_ipv4` to the node's private IP (aws output `node_private_ip`).
- Access on workers.dev: argus protected its workers.dev Gateway with the same hostname-based self-hosted applications
  in 2026, so it works; the provider also offers `worker` destination types, unused here.
- Tunnel token: data source `cloudflare_zero_trust_tunnel_cloudflared_token`.

## Cost

Workers Paid ($5 a month, the account's plan, not created here) covers Queues and Durable Objects at demo traffic. R2
about $1 for the first tens of GB, free egress. Tunnel, Workers VPC, Access (up to 50 users), Turnstile, Logpush and
AI Gateway: no charge at this size.

## How to plan and apply

Applies only from GitHub Actions in the environment `prod`. Credentials: `CLOUDFLARE_API_TOKEN` (read token for plans,
edit token for applies), `CLOUDFLARE_ACCOUNT_ID` (variable), `DD_API_KEY` (the Logpush destination), and AWS
credentials for the state bucket and, with `write_secrets_to_aws`, Secrets Manager.

```sh
export TF_STATE_BUCKET=<bucket> TF_LOCK=false CLOUDFLARE_API_TOKEN=<read token> CLOUDFLARE_ACCOUNT_ID=<id>
platform/tools/tf.sh cloudflare plan
```

State goes in the AWS state bucket by default; `backend.hcl.example` also shows the R2 bucket `argus-tfstate`.

Sensitive outputs (`tunnel_token`, `origin_shared_secret`, `turnstile_secret_key`, `access_client_id`,
`access_client_secret`) feed `wrangler secret` in the deploy job through a pipe: `terraform output -raw <name>`, never
`-json` in a log.

## Not verified

Never planned or applied. Unproven: the Logpush field lists of the zone datasets, the Datadog intake path
(`/v1/input`, as argus used), the Workers VPC service on loopback, and the Access path list against the app's final
routes.
