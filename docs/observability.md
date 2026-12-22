# What Datadog shows

The platform reports to Datadog by default. Set `ARGUS_TELEMETRY=none` to turn it off. Core alone reports nothing unless you ask it to.

![Where the numbers in Datadog come from](diagrams/telemetry.svg)

## Where to look

| Question | Dashboard |
| --- | --- |
| Is everything up? | **Argus · Overview** |
| How well does the app work, step by step? | **Argus · App** |
| How is each cloud service doing? | **Argus · Platform** |

Monitors watch for slow or failing requests, search falling behind, parked jobs, failing model calls, spend, and the health of the database and search. Each call to a model appears in LLM Observability with its cost, time and tokens.

## Two ways to send

| | With an Agent | Without one |
| --- | --- | --- |
| Used | in the cloud | on a laptop or in CI |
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

Nothing has been sent from a deployed environment yet. The code is tested against a local stand-in for Datadog.
