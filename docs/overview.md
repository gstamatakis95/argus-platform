# How the service is built

Argus reads documents and turns them into a graph of facts that people can check. [argus-core](https://github.com/gstamatakis95/argus-core) does that work. This repository runs it as a service for many teams at once.

<picture><source media="(max-width: 1199px)" srcset="diagrams/overview-phone.svg">
<img src="diagrams/overview.svg" alt="The whole service: Cloudflare in front, one Go program, and data in AWS"></picture>

There is one Go program, `argus-platform`, started in different roles.

| Role | What it does |
| --- | --- |
| `serve` | Answers the web UI, REST, gRPC and MCP |
| `worker` | Takes jobs, reads files, extracts facts |
| `relay` | Copies what is new in Postgres to OpenSearch |
| `migrate` | Brings the tables up to date, then stops |

Who is in which workspace, and what they may do, is part of core. The service adds [the sign-in and a second engine for rights](access.md).

## What is core and what is platform

<picture><source media="(max-width: 1199px)" srcset="diagrams/two-repos-phone.svg">
<img src="diagrams/two-repos.svg" alt="What is in argus-core and what is in argus-platform"></picture>

Core works alone and knows nothing about this repository. It offers interfaces, for example for search, files and telemetry, and this repository plugs in S3, Amazon Bedrock and Datadog, and signs what core sends to OpenSearch on AWS. `go.mod` names the exact version of core in use.

Nothing is tied to one product. Each outside service is behind an interface, with a stand-in that needs no server.

| What | In the cloud | Without a server | Interface |
| --- | --- | --- | --- |
| Facts, documents, jobs, people, teams, roles | Postgres | `ARGUS_DATABASE_URL=memory://` | in core |
| Uploaded files | S3 | `uploads_bucket: memory` | `internal/app/objects` |
| Search | OpenSearch | leave out `search_url` | core's `ports/search` |
| Models | Anthropic, OpenRouter or [Bedrock](configuration.md#amazon-bedrock) | [none is needed](configuration.md#running-without-a-model) | core's `ports/llmgateway` |
| Permission checks | Verified Permissions | leave out `policy_store` | core's `ports/access` |
| Sign-in | Cognito | `cognito: {issuer: stub}` | core's `ports/identity` |

## What happens to a request

<picture><source media="(max-width: 1199px)" srcset="diagrams/one-request-phone.svg">
<img src="diagrams/one-request.svg" alt="The checks a request passes before it reaches any data"></picture>

A **workspace** is one customer's space, and the code calls it a tenant. Inside it, a **namespace** is one graph.

The workspace always comes from the checked caller, never from what the request says. The last check is in the database: Postgres hides every row of another workspace, so a mistake in our code cannot leak one. OpenSearch gets the same filter on every query.

## What happens to a write

<picture><source media="(max-width: 1199px)" srcset="diagrams/write-to-search-phone.svg">
<img src="diagrams/write-to-search.svg" alt="A write goes to Postgres, and the relay brings it to OpenSearch"></picture>

Postgres holds the truth. OpenSearch is a copy that is good at finding things. The write and the note that something changed are saved together, so the copy can be late but it cannot miss anything.

## On your laptop

<picture><source media="(max-width: 1199px)" srcset="diagrams/local-and-cloud-phone.svg">
<img src="diagrams/local-and-cloud.svg" alt="The same code on a laptop and in the cloud"></picture>

```sh
make up      # everything, on http://localhost:8787
make smoke   # checks it end to end
make down    # removes it, with its data
```

The programs, the tables and the edge Worker are the same as in the cloud. Only what surrounds them is swapped.

## What works today

| Part | State |
| --- | --- |
| The service, the worker, the relay, uploads, the local stack | Built, and tested on every change |
| What core offers: agent suggestions, cloned namespaces, samples to explore, answer tests, fast reads of the ontology | Built, and part of the service |
| Hosting on AWS and Cloudflare, with Datadog dashboards and alerts | Built, as Terraform and a [deploy script](hosting.md#a-deploy) |
| The GitHub Pages address that forwards to the service | Built. The deploy workflow publishes it |
| People, teams, roles, invites, access tokens for agents | Built, in core |
| Sign-in with Google | Built, not [set up](access.md#not-there-yet) yet |
| Customers' own model keys, with a spend limit each | Not built yet |
