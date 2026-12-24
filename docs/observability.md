# What Datadog shows

The platform reports to Datadog by default. Set `ARGUS_TELEMETRY=none` to turn it off. Core alone reports nothing unless you ask it to.

<picture><source media="(max-width: 1199px)" srcset="diagrams/telemetry-phone.svg">
<img src="diagrams/telemetry.svg" alt="Where the numbers in Datadog come from"></picture>

## Where to look

Start with the overview. It is green when all is well, and it links to the others.

<picture><source media="(max-width: 1199px)" srcset="diagrams/dashboards-phone.svg">
<img src="diagrams/dashboards.svg" alt="Seven dashboards, from the overview to the details"></picture>

| Question | Dashboard | Numbers today |
| --- | --- | --- |
| Is anything wrong now? | **Argus · Overview** | from CI |
| How well does each step work? | **Argus · App** | from CI |
| What do the models cost, and do they answer? | **Argus · LLM Gateway** | none yet |
| Who gets in, and who is refused? | **Argus · Access** | from CI, in part |
| How is each cloud service doing? | **Argus · Platform** | the edge and jobs only |
| Is a process slow, leaking or restarting? | **Argus · Runtime** | from CI |
| Are changes getting to main? | **Argus · Delivery** | yes |

The deployed environment is `env:dev`. The workflow `datadog`, started by hand, runs the programs for a minute and reports under `env:ci`. Choose `ci` at the top of a dashboard to see it.

## What alerts

A number on a dashboard turns red at the same value that alerts, because both read it from one place.

<picture><source media="(max-width: 1199px)" srcset="diagrams/alarm-phone.svg">
<img src="diagrams/alarm.svg" alt="A number and its limit reach both the dashboard and the monitor, and both lead you to the same place"></picture>

| Watched | Alerts when |
| --- | --- |
| Requests, search, Ask | they fail or get slow |
| Jobs, agent runs, the relay | they fail, wait too long or fall behind |
| Models | calls fail, get slow, or cost more than the daily limit |
| Access | calls about people and rights fail, the two engines disagree, or a policy change is not copied |
| Postgres and OpenSearch | disk, memory, CPU or connections run out |
| Programs | they restart, leak or log many errors. 30 minutes of silence alert too, unless `live = false`, which is for an environment that is not deployed yet |
| Public address | it does not answer from two places in Europe, asked every 5 minutes |
| Tests | one fails on main |

The urgent ones (priority 1 and 2) and the broken promises below are also sent by e-mail to the owner. The rest show in Datadog only.

There are also five promises (SLOs), such as "99.5% of requests do not fail". Each alerts when it is being broken fast.

## Two ways to send

| | With an Agent | Without one |
| --- | --- | --- |
| Used | in the cloud and in CI | on a laptop |
| Needs | `DD_AGENT_HOST` | `DD_API_KEY` |
| Metrics, logs, model calls | yes | yes |
| Traces and profiles | yes | no |

Argus picks the right one itself (`ARGUS_DD_MODE=auto`). If Datadog cannot be reached, the service carries on without it.

## What stays private

- Our metrics carry a short, fixed list of tags. Questions, titles, names and addresses can never become one.
- Model calls are reported as numbers, without the prompt or the answer.
- Session Replay records the page as people see it, so text on the page is included. What they type is hidden.

## Adding a metric

1. Add it to the list in `internal/app/metrics` here, or in core's `ports/telemetry`. A name that is not listed stops the program, so a typo fails in a test.
2. Show it on a dashboard or watch it with a monitor, in `deploy/terraform/datadog`. A test checks that you did.

What it costs outside Datadog: about $1 to $3 a month, for the four AWS services whose numbers only AWS has.

Three numbers have a widget but no sender yet: Turnstile checks, feature flags and spend per tenant.
