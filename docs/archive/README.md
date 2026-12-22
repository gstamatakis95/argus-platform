# Archive

Design notes from the time each part was built. They keep the reasons behind a choice, the measurements and the sources. They are not kept up to date: names, paths and numbers may have changed since. For how things work now, start at the [docs](../README.md).

| Note | What it is about | Now in |
| --- | --- | --- |
| [00](00-design-overview.md) | The design as a whole, on 21 December 2026, with a decision log | [overview.md](../overview.md) |
| [23](23-wikipedia-live-demo-on-cloudflare.md) | The first plan for a live demo on Wikipedia | [the edge Worker](../../edge/README.md) |
| [24](24-core-and-platform.md) | Splitting core from platform, hosting options and their cost | [overview.md](../overview.md), [hosting.md](../hosting.md) |
| [25](25-integrations-setup.md) | Setting up GitHub, AWS, Cloudflare and Datadog | [hosting.md](../hosting.md) |
| [27](27-observability.md) | Every metric, and what each Datadog product is used for | [observability.md](../observability.md) |
| [28](28-jobs-queue.md) | Why the queue is a Postgres table, and how it works | [jobs.md](../jobs.md) |
| [29](29-access.md) | How roles become Cedar policies, and every rule about people | [access.md](../access.md) |

The missing numbers are in [argus-core's archive](https://github.com/gstamatakis95/argus-core/blob/main/docs/archive/README.md).
