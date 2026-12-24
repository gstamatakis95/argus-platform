# Who may do what

People manage this themselves, on the screens at `/access/`. Nothing is sent by e-mail and there are no invite links.

## Inviting someone

<picture><source media="(max-width: 1199px)" srcset="diagrams/invite-phone.svg">
<img src="diagrams/invite.svg" alt="An invite waits in the product until the person signs in"></picture>

An invite is for one Google address. It lasts 14 days unless you choose otherwise, from 1 to 30. Only the person who signs in with that address sees it.

## Roles

<picture><source media="(max-width: 1199px)" srcset="diagrams/permissions-phone.svg">
<img src="diagrams/permissions.svg" alt="One person's rights: their own role plus the roles of their teams"></picture>

A role is given to a **person** or to a **team**, on the **whole workspace** or on **one namespace**. What someone may do is everything these roles allow together. There is no rule that takes something away.

| | Viewer | Reviewer | Editor | Admin | Owner |
| --- | :-: | :-: | :-: | :-: | :-: |
| Read, ask, export | ✓ | ✓ | ✓ | ✓ | ✓ |
| Suggest facts for others to accept | | | ✓ | ✓ | ✓ |
| Accept and reject facts | | ✓ | ✓ | ✓ | ✓ |
| Edit, add and delete sources | | | ✓ | ✓ | ✓ |
| Write and publish [automations](https://github.com/gstamatakis95/argus-core/blob/main/docs/automations.md) | | | ✓ | ✓ | ✓ |
| Change settings, and connect the places automations may reach | | | | ✓ | ✓ |
| Manage people and roles, read the audit log | | | | ✓ | ✓ |
| Delete the workspace | | | | | ✓ |

You can also make your own role from the same list of actions.

**Cloning a namespace.** Someone who may edit the ontology can [clone the namespace](https://github.com/gstamatakis95/argus-core/blob/main/docs/cloning.md). Rights given on one namespace do not carry over to its clones, so an admin has to give them there too. Rights on the whole workspace cover the clones as well.

**Exploring a sample.** The same right loads a [sample](https://github.com/gstamatakis95/argus-core/blob/main/docs/samples.md) into a namespace of its own and deletes it again. Everyone with rights on the whole workspace can look at it.

These rules always hold:

- You can only give what you have yourself, and only an owner can make another owner. Putting someone in a team gives them the team's rights, so that counts too.
- An invite works only while whoever sent it could still send it.
- A workspace always keeps at least one owner.
- Someone who is removed loses their roles and teams at once.
- Every change is in the audit log, with who did it.

## Agents

An agent that works for someone who signed in can do [whatever that person can](https://github.com/gstamatakis95/argus-core/blob/main/docs/agents.md), and nothing else. That holds for the graph and for everything on this page.

<picture><source media="(max-width: 1199px)" srcset="diagrams/agent-rights-phone.svg">
<img src="diagrams/agent-rights.svg" alt="An agent brings a person's token. Work on the graph is checked by the gate and done by core. Work on people and rights is done by the access service. Both ask what the person may do."></picture>

| Over MCP an agent can | With the operations |
| --- | --- |
| Invite people, and accept or reject an invite | `create_invite`, `list_sent_invites`, `revoke_invite`, `list_my_invites`, `accept_invite`, `reject_invite` |
| Change or remove members | `list_workspace_members`, `set_member_role`, `remove_member` |
| Manage teams | `list_teams`, `create_team`, `update_team`, `delete_team`, `set_team_members` |
| Give a person or a team a role on a namespace | `list_grants`, `grant_role`, `revoke_grant` |
| Make roles | `list_roles`, `create_role`, `update_role`, `delete_role` |
| See what someone can do, and who changed what | `get_effective_rights`, `list_audit` |
| Manage workspaces and the namespaces that roles name | `get_my_account`, `create_workspace`, `rename_workspace`, `list_workspace_namespaces`, `register_namespace` |
| Upload a large file | `start_file_upload`, `finish_file_upload`, `get_job` |

**An agent that only suggests.** Make a role with **Read the graph**, **Ask the graph** and **Suggest facts**. An agent with it can suggest a fact or report a wrong answer. A person accepts or rejects it, and the agent cannot change anything itself.

**An agent with an API token** is a machine and works for nobody. It can do everything in the graph of the default workspace, and is told that people and rights need somebody who signed in. Every agent that comes through the edge is one for now, because the edge [does not pass a person's token on yet](#requests-through-the-edge-without-a-sign-in-token).

## Whose name a request carries

<picture><source media="(max-width: 1199px)" srcset="diagrams/who-asks-phone.svg">
<img src="diagrams/who-asks.svg" alt="What a request proves, and whose alerts it reaches"></picture>

[Alerts](https://github.com/gstamatakis95/argus-core/blob/main/docs/review.md#alerts), watches and the bell belong to one person. The app asks the access service who the person of a sign-in token is, and gives core that name. A name that the browser sends is replaced, so choosing somebody else under **Choose who you are** changes nothing.

The name is the person's **verified address in lower case**, as the list of members shows it. Two people can have the same display name, but not the same address. To give someone work, a role in the workbench or a mention, add them to the team of the workbench under that address.

- **Nobody can say who it is** (the access service is down, the token is refused, the address is not verified): the request is refused.
- **A script** proves that it is a machine with `ARGUS_API_TOKEN`, or with `EDGE_API_TOKEN` when it comes through the edge. It says whom it acts for in `x-argus-actor`.
- **Without an access service** (`ARGUS_ACCESS_URL` is not set) everybody says who they are, as on one machine.

### Requests through the edge without a sign-in token

The edge does not pass a person's token on yet, so this is every browser that opens the workbench through it.

| `ARGUS_REQUIRE_SIGN_IN` | What happens |
| --- | --- |
| off, the default | The request counts as a machine. Alerts and the bell work, and are those of the name chosen in the workbench. **This is an open hole**: whoever gets past the edge can name any member and read and change their alerts. |
| on | The request is made for a visitor without a name. Alerts, the inbox, the bell and who else is here are refused (403), and the rest of the workbench works as before. |

The hole stays open until the edge passes the person's token **and** the setting is on. Turning the setting on before that switches alerts off for everyone in a browser. On that day, deploy in this order:

1. The edge, which passes the token and removes a forged `x-argus-edge-caller`, and the access service, which knows `WhoAmI`.
2. The app, with `ARGUS_REQUIRE_SIGN_IN=1`.

## Under the hood

The choices on the screens are saved in Postgres and turned into [Cedar](https://www.cedarpolicy.com) policies, one for each role given. The service decides with the library `cedar-go`. In the cloud it also asks Amazon Verified Permissions, which holds a copy of the policies. If the two ever disagree, the answer is no.

A change counts right away in the access service. The app remembers an answer, and the name of a person, for 5 seconds (`ARGUS_ACCESS_CACHE_S`). A request that stays open, such as a stream of alerts, is asked about again every 30 seconds and ends when the right is gone.

What a REST route needs is a table in `internal/app/gate/actions.go`. It asks the same as core's RPC for the same thing, and a test fails when core gets a route that changes something and is not in the table.

| Where | What |
| --- | --- |
| `internal/access/policy/catalog.go` | The list of actions and the built-in roles |
| `internal/access/service` | The rules above, with their tests |
| `internal/access/store` | Where it is kept, as an interface: Postgres in `pg`, in memory in `mem`, and the tests both must pass in `storetest` |
| `internal/app/gate` | The check in front of every request, and the name it is made for |
| `proto/argus/access/v1` | The API, over gRPC and JSON |

## Trying it

```sh
make access       # http://localhost:8790/access/, everything in memory
make access-e2e   # the same screens, driven by a browser
```

On a laptop a stand-in replaces Google, and any address signs in. It only starts when `ARGUS_ENV` is `local` or `test`. Set `ARGUS_ACCESS_DATABASE_URL` to a Postgres to keep what you enter.

## Not there yet

- The edge does not check the Google token or pass it on yet, so the app's check only sees callers that send the token themselves. Until then a browser can [name any member](#requests-through-the-edge-without-a-sign-in-token) and reach their alerts.
- A change is recorded under the name the workbench puts in it, when the person is not on the team of the workbench under their address. Core has to take the person's name there too.
- The workbench still shows **Choose who you are** to someone who signed in.
- Sign-in with Google through Cognito is written in Terraform but has never been applied.
- There are no screens yet to delete a workspace or to rename a namespace.
