# 29. Access: workspaces, teams, roles and in-platform invites

Who may do what in a workspace, managed by people in the product itself. An admin invites a Google account address; nothing is e-mailed and there is no invite link. When that person signs in with Google they find the invite under **Invites** and accept or reject it. Admins see what they sent and can revoke it while it is pending. Everything is in the platform's own screens at `/access/`: Members, Teams, Sent invites, Roles and the audit log.

Built in Go as one service, `argus-access` (`cmd/argus-access`, `internal/access/`), with the contract `argus.access.v1.AccessService` (`proto/argus/access/v1/access.proto`) served over Connect, so the browser calls it with JSON and services call it with gRPC. It follows argus-core's Go rules: cyclomatic complexity at most 15, a doc comment on every function, a comment at the top of every file, none inside bodies, 120 columns (`.golangci.yml`, `tools/gostyle`).

| Decision (George, 21 December 2026) | How it is built |
| --- | --- |
| Sign-in through Cognito with Google only, managed services over our own | Cognito user pool, Google as its only identity provider, no passwords (`deploy/terraform/aws/cognito.tf`); the service checks the ID token itself |
| Authorization in Amazon Verified Permissions (Cedar); people never see Cedar | Choices in the screens are compiled to one static Cedar policy per grant; Verified Permissions holds a copy and answers once it is current; cedar-go answers locally and in the meantime |
| Membership data in Postgres keyed by tenant | Schema `argus_access`, every workspace table carries `tenant` and has the forced row-level security policy `argus_scope` |
| No e-mails, no invite links | Invites are rows matched to the invitee's verified address at sign-in |
| Must run fully locally | A stub issuer stands in for Cognito and Google; cedar-go stands in for Verified Permissions; `make access` |
| Everything in the cloud in Terraform | Cognito, the Google provider, the policy store and its schema, IAM (`deploy/terraform/aws`) |

[![Components](diagrams/29-access/01-overview.svg)](diagrams/29-access/01-overview.d2)

## 1. People, workspaces, teams and namespaces

A **workspace** is a tenant: its key is the `tenant` every row of core and the platform carries. A **member** is a person in a workspace with one **workspace role**. A **team** is a named group of members of one workspace. A **namespace** is one knowledge graph of a workspace and the unit of a finer grant. Every workspace starts with the namespace `default` and its creator as owner.

A person is who their sign-in token says: the token's subject is their id, and the address counts only when the issuer marks it verified (Cognito passes Google's `email_verified` through; it arrives as a string and is read as one).

[![Data model](diagrams/29-access/02-data-model.svg)](diagrams/29-access/02-data-model.d2)

Row-level security is the wall, as everywhere in the platform: each transaction sets `argus.tenant` (and `argus.user`, `argus.email`) with `set_config(..., true)`, and the policies let a transaction see its tenant's rows only. Two narrow exceptions make the Invites tab possible before someone belongs to the workspace: a person sees their own `members` rows in every workspace (to list their workspaces), and the `invites` addressed to their verified address. Invites keep the role and team names they were made with, so the invitee never reads the workspace's roles or teams. The policy outbox is shared operational state, like the jobs table: row-level security enabled, not forced.

## 2. Roles and actions

A role is a set of actions from a fixed catalogue (`internal/access/policy/catalog.go`). Five roles are built in, each adding to the one below; a workspace can add custom roles from the same catalogue.

| Action | Viewer | Reviewer | Editor | Admin | Owner | On a namespace |
| --- | :-: | :-: | :-: | :-: | :-: | :-: |
| `workspace.read` Open the workspace | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `ontology.read` Read the graph | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `ask.query` Ask the graph | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `export.run` Export | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `review.decide` Review |  | ✓ | ✓ | ✓ | ✓ | ✓ |
| `ontology.edit` Edit the ontology |  |  | ✓ | ✓ | ✓ | ✓ |
| `sources.upload` Add sources |  |  | ✓ | ✓ | ✓ | ✓ |
| `sources.delete` Delete sources |  |  | ✓ | ✓ | ✓ | ✓ |
| `settings.manage` Manage settings |  |  |  | ✓ | ✓ | ✓ |
| `members.manage` Manage people |  |  |  | ✓ | ✓ | workspace only |
| `roles.manage` Manage roles |  |  |  | ✓ | ✓ | workspace only |
| `audit.read` Read the audit log |  |  |  | ✓ | ✓ | workspace only |
| `workspace.delete` Delete the workspace |  |  |  |  | ✓ | workspace only |

A **grant** is a role held by a member or a team on the whole workspace or on one namespace. A member's workspace role is a grant on the workspace; the Members screen changes it, and the member drawer and Teams screen add namespace grants. What someone may do is the union of their grants and their teams' grants. The member drawer shows it as a matrix (`Effective`), with the grants behind each yes.

Rules the service enforces whatever the screens send:

- **No escalation.** You can give a role on a scope only if you hold every one of its actions there yourself, and only owners make or unmake owners. The same holds for the actions you put in a custom role.
- **A workspace keeps an owner.** The last owner can be neither demoted nor removed, and cannot leave.
- **Removing a person** removes their grants and team memberships in the same transaction. Deleting a team removes its grants. Changing a custom role recompiles every grant that uses it; a role still used by a grant or a pending invite cannot be deleted.
- Anyone can leave a workspace; viewers see the people screens read-only.

## 3. From a choice in the screens to Cedar

People choose roles; the service writes Cedar. Each grant compiles to one static policy (`policy.Compile`), stored with the grant and copied to Verified Permissions:

[![Roles to Cedar](diagrams/29-access/05-roles-to-cedar.svg)](diagrams/29-access/05-roles-to-cedar.d2)

Entities are `Argus::User::"<subject>"` (a member of its `Argus::Team::"<tenant>/<team>"` entities), `Argus::Namespace::"<tenant>/<name>"` (in its `Argus::Workspace::"<tenant>"`), and one `Argus::Action` per catalogue entry. The schema (`deploy/terraform/aws/access/schema.cedarschema.json`) is generated from the catalogue; a Go test fails when the committed file is stale (`UPDATE=1 go test ./internal/access/policy` rewrites it) and Terraform uploads it. On a namespace a grant drops the workspace-only actions; a role made only of those gives nothing on a namespace.

Why one static policy per grant rather than Cedar templates: cedar-go has no templates yet, and the same text in both engines is what lets them be compared. The policies are tenant data, written at runtime, so Terraform makes only the store and the schema.

## 4. Decisions

[![Decision](diagrams/29-access/06-decision.svg)](diagrams/29-access/06-decision.d2)

Postgres is the truth. The service reads the tenant's grants, the person's teams and the namespaces, and decides with cedar-go. With `ARGUS_ACCESS_ENGINE=verified-permissions` it also asks Verified Permissions (`IsAuthorized`, with the person in their teams and the namespaces in their workspace as entities) whenever the tenant's outbox is empty, that is when the policy store holds exactly what Postgres holds. While a tenant has unsent changes, or when Verified Permissions does not answer, cedar-go's answer stands, so a grant or a revoke takes effect at once. When both answer and disagree the request is denied and the drift is logged.

The **relay** (`internal/access/relay`) runs inside the service and follows the outbox continuously, with no batch job: it applies only the newest change of each grant (`CreatePolicy` or `UpdatePolicy`, `DeletePolicy`), keeps the grant-to-policy-id map in `avp_policies`, and retries a failure after 5 s, doubling up to 10 minutes.

**Who calls Check.** The platform's Python app checks every request that carries a person's ID token (`x-argus-user-token`, forwarded by the edge after sign-in) with `AccessService.Check`, using that token, before core's routes run (`src/ontoplatform/api/access.py`, on when `ARGUS_ACCESS_URL` is set). The action comes from the method and path (reads `ontology.read`, writes `ontology.edit`, `/ask` `ask.query`, review routes `review.decide`, uploads `sources.upload`, source deletes `sources.delete`, exports `export.run`, settings `settings.manage`). Machine calls (the edge's secret, the API token) are unchanged. argus-core's Go gateway is getting a matching port, `ports/access` (landing with its settings PR: an `Authorizer` its RPC interceptor calls before each handler, with each domain registering the action of its procedures); the platform will plug `Check` into it when the gateway serves traffic. Services may also call `Check` for someone else with `ARGUS_ACCESS_SERVICE_TOKEN`.

## 5. Invites

[![Invite states](diagrams/29-access/03-invite-states.svg)](diagrams/29-access/03-invite-states.d2)

An invite names a Google account address, a workspace role, optional teams, optional namespace roles, a message and a lifetime of 1 to 30 days (14 by default). The address is lower-cased; a member's address and a second pending invite to the same address are refused. Expiry needs no job: a pending invite past `expires_at` reads as expired and can no longer be accepted, and inviting the address again marks it expired for good. Accepting checks that the invitee's verified address is the invite's, then in one transaction makes them a member with the role, adds them to the teams that still exist, writes the namespace grants (skipping a role or namespace deleted since) with their policies and outbox rows, and records the audit event.

[![Invite flow](diagrams/29-access/04-invite-flow.svg)](diagrams/29-access/04-invite-flow.d2)

## 6. The audit log

Every change is written with its audit event in the same transaction: `workspace.created`, `workspace.renamed`, `member.role_changed`, `member.removed`, `member.left`, `team.created`, `team.updated`, `team.deleted`, `team.members_changed`, `namespace.created`, `role.created`, `role.updated`, `role.deleted`, `grant.created`, `grant.revoked`, `invite.created`, `invite.accepted`, `invite.rejected`, `invite.revoked`. Each has the actor, the target, a summary sentence and JSON details. The Audit screen pages through it newest first and filters by area; reading it needs `audit.read`.

## 7. The screens

At `/access/`, plain ES modules with Preact and htm and no build step, in the workbench's look (`internal/access/web/static/`, embedded in the binary). Screenshots of the mock run are in the project files under `access/`.

| Screen | What it does |
| --- | --- |
| Sign-in | "Continue with Google": the authorization code flow with PKCE straight to Google through Cognito (`identity_provider=Google`); locally the stub issuer's page asks for any address |
| Invites (yours) | Cards with the workspace, who invited you, the role, teams, message and expiry; Accept opens the workspace; Reject asks to confirm inline. A first-run screen offers to create a workspace when you have neither |
| Members | Search, role dropdown, team chips, joined and last seen, remove or leave; "Invite people" takes several addresses at once with role, teams, namespace roles, message and lifetime; the member drawer has namespace grants and the effective-permissions matrix |
| Teams | Cards with members; create, rename, delete; members and the team's namespace access |
| Sent invites | Tabs per state with counts; revoke pending ones; who decided and when |
| Roles | Actions grouped by area against every role; custom roles from the catalogue, started from a built-in if you like; usage counts; "Show Cedar" in the grant views for the curious |
| Audit log | A timeline by day, filters, details, "Load older events" |

## 8. Running it

Locally, against any Postgres (the role must not be a superuser, or row-level security is skipped):

```bash
ARGUS_ACCESS_DATABASE_URL=postgres://argus_app:argus_app@localhost:5432/argus make access   # http://localhost:8790/access/
make access-e2e                                                                            # tests/ui/access.mjs
```

With no issuer configured in `local`, `dev` or `test`, the service mounts the stub issuer at `/stub-idp` (the same `/oauth2/authorize`, `/oauth2/token` and `/logout` paths as Cognito's managed login, a key made at start, redirects only to the service's own `/access/`). It refuses to start the stub anywhere else. In the kind stack the access service runs as its own Deployment behind the edge (`/access/*`, `/argus.access.v1.AccessService/*`, and `/stub-idp/*` in env local), and the app's gate points at it. `make up` then `ACCESS_URL=http://localhost:8787 make access-e2e` runs the whole browser flow through the edge (checked on kind on 21 December 2026).

In the cloud: the aws stack's `access_env` output gives `ARGUS_ACCESS_ENGINE=verified-permissions`, the policy store id, the issuer, the client id and the three Cognito URLs. The one manual step is the Google OAuth client (Google Cloud console; redirect URI `https://<prefix>-<env>.auth.eu-central-1.amazoncognito.com/oauth2/idpresponse`), stored in 1Password as `google/oauth-argus` ([deploy/terraform/aws/README.md](../deploy/terraform/aws/README.md)). Every setting is in [configuration.md](configuration.md).

## 9. Checks

| Check | Where |
| --- | --- |
| The Cedar compiler decides as the role table says; the committed schema is current | `internal/access/policy` |
| Tokens: expired, foreign audience, foreign issuer and garbage are refused; Cognito's string booleans read right | `internal/access/identity` |
| Invites through every state; escalation refused; the last owner stays; the tenancy wall holds in Postgres itself; team grants, custom roles and their recompile, `Effective`; `Check` needs the service token to ask for someone else | `internal/access/service`, on Postgres as a plain role |
| The Verified Permissions request shape; the hybrid's fallbacks and drift denial | `internal/access/authz` |
| The relay applies only the newest change of a grant, deletes follow, failures back off | `internal/access/relay`, on Postgres |
| The app's gate maps requests to actions, asks with the person's token, caches, and leaves machine calls alone | `tests/test_access_gate.py` |
| The browser flow: owner creates a workspace and a team and invites three people; one accepts, one rejects, one is revoked; Members and the audit log show it | `tests/ui/access.mjs` on the real binary with Chromium, CI job `go` |

## 10. Not done yet

- **Never applied in the cloud.** Cognito, the Google provider and the policy store validate offline (`tools/check-terraform.sh`) but have not been planned or applied, so Google federation and the schema upload are unproven. Needs the Google OAuth client first.
- **The edge does not validate the Cognito token yet**, or forward it as `x-argus-user-token`; until it does, the app's gate only sees tokens from direct callers. The access service validates tokens itself regardless.
- **The Go gateway** (argus-core) gets the `ports/access` hook; the platform's adapter that calls `Check` from it comes when the gateway serves traffic.
- Transferring ownership, deleting a workspace and renaming a namespace have actions in the catalogue but no screens yet.
- Telemetry: the service logs JSON lines; `argus.access.*` metrics and a Datadog widget are not added yet.
- Local Postgres in kind runs the services as a superuser, which skips row-level security there (the Go tests and CI use a plain role).
