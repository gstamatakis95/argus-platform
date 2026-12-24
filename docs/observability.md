# What Datadog shows

The platform reports to Datadog by default. `telemetry: none` in [`argus.yaml`](configuration.md#the-file) turns it off. Everything about Datadog is in this repository. Core alone reports nothing unless you ask it to, and then to any service that takes [OpenTelemetry](https://github.com/gstamatakis95/argus-core/blob/main/docs/telemetry.md).

<picture><source media="(max-width: 1199px)" srcset="diagrams/telemetry-phone.svg">
<img src="diagrams/telemetry.svg" alt="Where the numbers in Datadog come from"></picture>

## Where to look

Start with the overview. It is green when all is well, and it links to the others.

<picture><source media="(max-width: 1199px)" srcset="diagrams/dashboards-phone.svg">
<img src="diagrams/dashboards.svg" alt="Seven dashboards, from the overview to the details"></picture>

| Question | Dashboard | What is on it |
| --- | --- | --- |
| Is anything wrong now? | **Argus · Overview** | the monitors, the promises and eight numbers |
| How well does each step work? | **Argus · App** | the page in the browser, requests, reading, runs, reviews, automations, answer tests, search and Ask |
| What do the models cost, and do they answer? | **Argus · LLM Gateway** | spend by step, model and workspace, failures, speed, tokens |
| Who gets in, and who is refused? | **Argus · Access** | sign-ins, permission decisions, policy changes |
| How is each cloud service doing? | **Argus · Platform** | the edge and what it reaches, tools for agents, uploads, jobs, Postgres, OpenSearch |
| Is a process slow, leaking or restarting? | **Argus · Runtime** | requests, SQL and jobs as traced, memory, containers, the server they run on, logs |
| Are changes getting to main? | **Argus · Delivery** | pull requests and tests |

A widget stays empty until somebody uses that part. The deployed environment is `env:dev`. The workflow `datadog`, started by hand, runs the programs for a minute and reports under `env:ci`. Choose `ci` at the top of a dashboard to see it.

## What alerts

A number on a dashboard turns red at the same value that alerts, because both read it from one place.

<picture><source media="(max-width: 1199px)" srcset="diagrams/alarm-phone.svg">
<img src="diagrams/alarm.svg" alt="A number and its limit reach both the dashboard and the monitor, and both lead you to the same place"></picture>

| Watched | Alerts when |
| --- | --- |
| Requests, search, Ask, the reranker | they fail or get slow |
| Jobs, agent runs, the relay | they fail, wait too long or fall behind |
| Models | calls fail, get slow, cost more than the daily limit, or their cost could not be written down |
| Automations | a run fails, or stops to ask a person |
| The browser | the page runs into many errors |
| Access | calls about people and rights fail, the two engines disagree, or a policy change is not copied |
| Postgres and OpenSearch | disk, memory, CPU or connections run out |
| Programs | they restart, leak or log many errors. 30 minutes of silence alert too, unless `live = false`, which is for an environment that is not deployed yet |
| The server | less than a tenth of its memory is free, or the kernel stopped a program for lack of memory |
| Public address | it does not answer from two places in Europe, asked every 5 minutes |
| Behind the address | the app, or a database behind it, does not answer the edge for 15 minutes |
| Tests | one fails on main |

Two checks run every 5 minutes. A stranger may only see that the edge is up, so the edge asks the rest itself.

<picture><source media="(max-width: 1199px)" srcset="diagrams/checks-phone.svg">
<img src="diagrams/checks.svg" alt="Datadog asks the edge, and the edge asks the app and its databases through the tunnel"></picture>

The urgent ones (priority 1 and 2) and the broken promises below are also sent by e-mail to the owner. The rest show in Datadog only.

There are also five promises (SLOs), such as "99.5% of requests do not fail". Each alerts when it is being broken fast.

## Two ways to send

| | With an Agent | Without one |
| --- | --- | --- |
| Used | in the cloud and in CI | on a laptop |
| Needs | `DD_AGENT_HOST` | `DD_API_KEY` |
| Metrics, logs, model calls | yes | yes |
| Traces and profiles | yes | no |

Argus picks the right one itself, from the address of an Agent or the key in the environment. If Datadog cannot be reached, the service carries on without it.

## What stays private

- Our metrics carry a short, fixed list of tags. Questions, titles, names and addresses can never become one.
- Model calls are reported as numbers, without the prompt or the answer. With the [model gateway](model-gateway.md) on, their text passes through Datadog but is not kept.
- Health checks that pass leave no trace and no log line. They would bury everything else.
- The Agent sees how Postgres runs our statements, but it cannot read a table.
- Session Replay records the page as people see it, so text on the page is included. What they type is hidden.

## Looking into Postgres

**Database Monitoring** in Datadog shows, for the database of `dev`:

| Question | Where |
| --- | --- |
| Which statements cost the most, and who sends them? | Query Metrics. `application_name` is the program: `argus-api`, `argus-worker` or `argus-relay` |
| How does Postgres run one of them? | the plan next to the statement |
| What waits or blocks right now? | Query Samples, Active Connections |
| Which tables are large, read from start to end, or need a vacuum? | **Argus · Platform**, and the tables' schemas |
| What should change? | Recommendations, such as an index that is missing or that nothing uses |

OpenSearch reports each index by itself: its size and its documents. The profiler shows for each program where time, memory and waiting for locks go.

Left out on purpose, because AWS bills them: the logs of Postgres in CloudWatch, and RDS Enhanced Monitoring.

## Looking into Kubernetes

The Agent on the server of `dev` reports the cluster by itself. None of this needs a line in our programs.

<picture><source media="(max-width: 1199px)" srcset="diagrams/kubernetes-phone.svg">
<img src="diagrams/kubernetes.svg" alt="The Agent asks Kubernetes, the image store and the kernel, and each answers other questions"></picture>

| Question | Where in Datadog |
| --- | --- |
| Which pods run, and what changed? | Kubernetes, Containers, and the events |
| Does a container ask for too much or too little? | Kubernetes, Resource Utilization |
| What else runs on the server? | Processes. Their arguments are hidden, because a password could stand in one |
| Who talks to whom, and how much? | Cloud Network Monitoring |
| Which programs answer HTTP, with or without a tracer? | Universal Service Monitoring |
| Does an image contain a known vulnerability? | Container Images, and Cloud Security |
| Does a container do something strange? | Workload Protection |
| Is Kubernetes set up safely? | Cloud Security, Misconfigurations |

Datadog only watches. It cannot restart, delete or stop anything here.

Left out on purpose: Kubernetes Actions, because it may delete pods, and the Helm check, because it must read every Secret. The settings are in `deploy/aws/datadog-values.yaml`. A local cluster reports pods, containers and processes, and nothing that is read from the kernel.

## Looking into the browser

| Question | Where in Datadog |
| --- | --- |
| Which screens do people use, and how fast are they? | RUM. A view is named by its screen, such as `/entities/?` |
| What did someone do before an error? | Session Replay, from the session |
| Which code makes a screen slow? | the browser profile of the view, in Chrome and Edge |
| What did the server do for this click? | the trace linked to the request |

## Adding a metric

1. Add it to the list in `internal/app/metrics` here, or in core's `ports/telemetry`. A name that is not listed stops the program, so a typo fails in a test.
2. Show it on a dashboard or watch it with a monitor, in `deploy/terraform/datadog`. A test checks that you did.

What it costs outside Datadog: about $1 to $3 a month, for the four AWS services whose numbers only AWS has.
