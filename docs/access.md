# People and rights in the service

People, agents, teams, roles, workspaces and invites are part of argus-core. Its guide [People and access](https://github.com/gstamatakis95/argus-core/blob/main/docs/people-and-access.md) explains them, with the screens and the calls that agents use. This page is about what the service adds: signing in with Google, the gate in front of core, and a second engine that decides about rights.

## Signing in

<picture><source media="(max-width: 1199px)" srcset="diagrams/sign-in-phone.svg">
<img src="diagrams/sign-in.svg" alt="The browser goes from Argus to Cognito, which asks Google, and comes back to Argus with a session"></picture>

Cognito is a [provider](https://github.com/gstamatakis95/argus-core/blob/main/docs/identity-providers.md) in core's sense: it says who somebody is, and core does the rest. It is in `internal/app/cognito`. Only a verified address counts.

Whoever signs in with an address in `ARGUS_ACCESS_BOOTSTRAP_OWNERS` owns the workspace `default`, as long as it has no owner.

## Who a request is from

<picture><source media="(max-width: 1199px)" srcset="diagrams/who-asks-phone.svg">
<img src="diagrams/who-asks.svg" alt="What a request carries, who it is from, and what it may do"></picture>

- **The edge** lets a request with a sign-in through without its own API token. It only sees that the sign-in is there. The app checks it.
- **The gate** in the app (`internal/app/gate`) refuses what neither the edge, nor the API token, nor a sign-in vouches for.
- **An agent** uses an access token, which somebody makes for it under **People and access**. It then has the rights that were given to it.

### Everybody has to sign in, or not

| `ARGUS_REQUIRE_SIGN_IN` | A browser that comes through the edge without a sign-in |
| --- | --- |
| off, the default | runs Argus in the workspace `default`. **This is an open hole**: whoever gets past the edge can name any member and read and change their alerts. |
| on | is asked to sign in |

Turn it on as soon as sign-in works. It needs `ARGUS_ACCESS_ISSUER`.

## Two engines decide

<picture><source media="(max-width: 1199px)" srcset="diagrams/two-engines-phone.svg">
<img src="diagrams/two-engines.svg" alt="Cedar in the app and Verified Permissions answer the same question. Both have to say yes"></picture>

Core has a small engine of its own. The service replaces it with [Cedar](https://www.cedarpolicy.com): each role that is given becomes one Cedar policy. In the cloud Amazon Verified Permissions holds a copy of the policies and answers too.

- **A role was just taken away** and the copy does not know yet: only Cedar in the app is asked, so the change counts at once.
- **Verified Permissions does not answer**: Cedar in the app decides, and an alert is sent.
- **The two disagree**: the answer is no, and an alert is sent.

## Where it is

| Where | What |
| --- | --- |
| `cmd/argus-platform/access.go` | Which provider and which engine core gets |
| `internal/app/cognito` | Sign-in with Cognito, and the stand-in for a laptop |
| `internal/app/cedar` | Both engines, and the copy in Verified Permissions |
| `internal/app/gate` | The gate in front of core |

## Trying it

```sh
make up            # http://localhost:8787, sign in as owner@example.org
make access-e2e    # the sign-in, an invite and an access token, driven by a browser
```

On a laptop a stand-in replaces Google, and any address signs in. It is the issuer `stub`, and the service refuses to start with it unless `ARGUS_ENV` is `local` or `test`.

## Not there yet

- Sign-in with Google is written in Terraform but not set up, because it needs a client made in Google's console. Until then the app has no sign-in button on `dev`.
