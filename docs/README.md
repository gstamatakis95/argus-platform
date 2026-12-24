# Docs

How the hosted service around [argus-core](https://github.com/gstamatakis95/argus-core) works, how to run it, and who may do what in it. What Argus is and how it finds facts is in [core's docs](https://github.com/gstamatakis95/argus-core/blob/main/docs/README.md).

<picture><source media="(max-width: 1199px)" srcset="diagrams/overview-phone.svg">
<img src="diagrams/overview.svg" alt="The whole service: Cloudflare in front, one Go program, and data in AWS"></picture>

The running service shows these guides and core's at `/docs/`, on the local stack at [http://localhost:8787/docs/](http://localhost:8787/docs/), with no network needed. `make site site-serve` builds the public site, which adds interactive examples and a live demo.

| Read this | To learn |
| --- | --- |
| [overview.md](overview.md) | **Start here.** What runs, what happens to a request and to a write, and how the laptop version differs |
| [access.md](access.md) | Signing in with Google, who a request is from, and what decides about rights |
| [jobs.md](jobs.md) | How an upload becomes facts, and how the work is shared out |
| [hosting.md](hosting.md) | AWS, Cloudflare, Terraform, credentials and cost |
| [observability.md](observability.md) | What Datadog shows, and how to turn it off |
| [model-gateway.md](model-gateway.md) | One place for the model keys, a monthly budget and a rate limit |
| [configuration.md](configuration.md) | Every setting |
| [datadog-on-pull-requests.md](datadog-on-pull-requests.md) | The comments Datadog leaves on a pull request |

Closer to the code: [the edge Worker](../edge/README.md), [the Terraform stacks](../deploy/terraform/README.md) and [a demo of an app that acts on what Argus knows](../examples/temper/README.md). Older design notes, with the reasons behind the choices, are in the [archive](archive/README.md).

## Reading the diagrams

The colours mean the same in every diagram, here and in argus-core.

| Colour | Means |
| --- | --- |
| Yellow | something from outside: a document, a stream, a comment |
| Blue | work done by our programs and agents |
| Green | something that is kept |
| Pink | people, and what they decide |
| White | a part or a step |
| Dashed | turned down, not there yet, or left out |

Every diagram has two shapes: a wide one, and a tall one for phones and narrow windows. GitHub shows the one that fits.

They are drawn by Go code in [tools/diagrams](../tools/diagrams). Change a drawing there, then run `make diagrams`.
