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

Next to it, `argus-access` knows who is in which workspace and what they may do. It is a program of its own.

## What is core and what is platform

<picture><source media="(max-width: 1199px)" srcset="diagrams/two-repos-phone.svg">
<img src="diagrams/two-repos.svg" alt="What is in argus-core and what is in argus-platform"></picture>

Core works alone and knows nothing about this repository. It offers interfaces, for example for search, files and telemetry, and this repository plugs in OpenSearch, S3 and Datadog. `go.mod` names the exact version of core in use.

Nothing is tied to one product. Each outside service is behind an interface, with a stand-in that needs no server.

| What | In the cloud | Without a server | Interface |
| --- | --- | --- | --- |
| Facts, documents, jobs | Postgres | `ARGUS_DATABASE_URL=memory://` | in core |
| People, teams, roles, invites | Postgres | `ARGUS_ACCESS_DATABASE_URL=memory://` | `internal/access/store` |
| Uploaded files | S3 | `ARGUS_UPLOADS_BUCKET=memory` | `internal/app/objects` |
| Search | OpenSearch | leave `ARGUS_SEARCH_URL` empty | core's `ports/search` |
| Permission checks | Verified Permissions | `ARGUS_ACCESS_ENGINE=cedar-go` | `internal/access/authz` |
| Sign-in | Cognito | the stub issuer | `internal/access/identity` |

To keep people and roles in another database, write a second `store.Store` and run `storetest.Run` on it.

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
| The service, the worker, the relay, access, uploads, the local stack | Built, and tested on every change |
| AWS organisation and the accounts, state bucket and CI roles | Set up |
| What core offers: agent suggestions, cloned namespaces, samples to explore, answer tests, fast reads of the ontology | Built, and part of the service |
| Datadog dashboards and alerts | Applied for dev |
| The GitHub Pages address that forwards to the service | Built, not online yet. The deploy workflow publishes it |
| The dev environment: network, database, search, server, edge and login page | Live since 23 December 2026 |
| Putting a commit online | Done for dev from a person's machine. The [deploy workflow](hosting.md#a-deploy) on GitHub has not run yet |
| Checking the Google sign-in token at the edge | Not built yet |
| Customers' own model keys, with a spend limit each | Not built yet |
