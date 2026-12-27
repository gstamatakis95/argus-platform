# cloudflare

The Cloudflare side of Argus for one environment (docs/pages/hosting.html). No zone yet:
the edge Worker is served on `<worker>.<subdomain>.workers.dev`.

## What it creates

| Resource | Notes |
| --- | --- |
| R2 `argus-raw-<env>`, `argus-exports-<env>` | raw event archive, public exports, encrypted at rest by R2, `prevent_destroy` |
| Tunnel `argus-<env>-origin` | remotely managed, catch-all ingress to `origin_service` (`http://localhost:80`, k3s Traefik on the node) |
| Workers VPC service `argus-<env>-origin` | `cloudflare_connectivity_directory_service` (provider 5.30.0), type http, through the tunnel to `origin_ipv4:origin_http_port`, the Worker binds it with `vpc_services: [{ binding, service_id }]` in wrangler, `service_id` = output `vpc_service_id` |
| Access | one application in front of the whole workers.dev host. In: members of the Cloudflare account, `access_emails` with a one-time code, and the service token `argus-<env>-clients` for machines. A second application leaves `/healthz` open |
| Turnstile `argus-<env>-ask` | managed mode, for the public Ask box |
| Logpush to Datadog EU | `workers_trace_events` of the edge Worker (selected fields, no URL or headers), with `zone_id`, also `http_requests` and `firewall_events` (no client IP) |
| AI Gateway `argus-<env>` | optional, authenticated, request logging off |
| Origin shared secret, edge API token | `random_password`, in state, read from there by the deploy workflow |

Not here: the Worker itself, its Durable Objects and secrets (wrangler), any API token, DNS and WAF (no zone yet).

## Checked against the provider and docs (2026-12-21)

- Workers VPC: provider 5.30.0 has `cloudflare_connectivity_directory_service` (VPC Services: host by IPv4 or hostname
  plus `network.tunnel_id`). The Workers VPC docs say the tunnel needs no ingress rules for it, cloudflared 2025.7.0 or
  newer, and QUIC (the node's user data runs `--protocol quic`). k3s publishes
  Traefik on the node's own address, so the service targets the node's private IP, looked up by its Name tag. That is why
  the `aws` stack comes first. `origin_ipv4` overrides it.
- Access on workers.dev: argus protected its workers.dev Gateway with the same hostname-based self-hosted applications
  in 2026, so it works. The provider also offers `worker` destination types, unused here.
- Tunnel token: data source `cloudflare_zero_trust_tunnel_cloudflared_token`.

## Cost

Workers Paid ($5 a month, the account's plan, not created here) covers Durable Objects at demo traffic. R2
about $1 for the first tens of GB, free egress. Tunnel, Workers VPC, Access (up to 50 users), Turnstile, Logpush and
AI Gateway: no charge at this size.

## How to plan and apply

Applies from GitHub Actions in the environment `dev`, or from the owner's machine (`deploy/aws/from-machine.sh`). Credentials: `CLOUDFLARE_API_TOKEN` (read token for plans,
edit token for applies), `CLOUDFLARE_ACCOUNT_ID` (variable), `DD_API_KEY` (the Logpush destination), and AWS
credentials for the state bucket and the node's address. `tools/tf.sh` asks Cloudflare for the account's workers.dev name.

```sh
export TF_STATE_BUCKET=<bucket> TF_LOCK=false CLOUDFLARE_API_TOKEN=<read token> CLOUDFLARE_ACCOUNT_ID=<id>
tools/tf.sh cloudflare plan
```

State goes in the AWS state bucket by default. `backend.hcl.example` also shows the R2 bucket `argus-tfstate`.

Sensitive outputs (`tunnel_token`, `origin_shared_secret`, `edge_api_token`, `turnstile_secret_key`, `access_client_id`,
`access_client_secret`) are read by `deploy/aws/deploy.sh` into a file only its user can read. Never print them in a log.

## Not verified

This stack has been applied. Requests without a login are sent to Cloudflare's sign-in, and the service token reaches the
app. Still unproven: the sign-in of a person with a Cloudflare account, and the Logpush field lists of the zone
datasets, which need a domain of our own.
