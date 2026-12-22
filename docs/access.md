# Who may do what

People manage this themselves, on the screens at `/access/`. Nothing is sent by e-mail and there are no invite links.

## Inviting someone

![An invite waits in the product until the person signs in](diagrams/invite.svg)

An invite is for one Google address. It lasts 14 days unless you choose otherwise, from 1 to 30. Only the person who signs in with that address sees it.

## Roles

![One person's rights: their own role plus the roles of their teams](diagrams/permissions.svg)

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

**A role for an agent.** Make a role with **Read the graph**, **Ask the graph** and **Suggest facts**. An agent with it can use all the agent tools over MCP. It can suggest a fact or report a wrong answer, but a person still accepts or rejects it, and the agent cannot change anything itself.

**Cloning a namespace.** Someone who may edit the ontology can [clone the namespace](https://github.com/gstamatakis95/argus-core/blob/main/docs/cloning.md). Rights given on one namespace do not carry over to its clones, so an admin has to give them there too. Rights on the whole workspace cover the clones as well.

These rules always hold:

- You can only give what you have yourself, and only an owner can make another owner.
- A workspace always keeps at least one owner.
- Someone who is removed loses their roles and teams at once.
- Every change is in the audit log, with who did it.

## Under the hood

The choices on the screens are saved in Postgres and turned into [Cedar](https://www.cedarpolicy.com) policies, one for each role given. The service decides with the library `cedar-go`. In the cloud it also asks Amazon Verified Permissions, which holds a copy of the policies. If the two ever disagree, the answer is no.

A change counts right away in the access service. The app remembers an answer for 5 seconds (`ARGUS_ACCESS_CACHE_S`).

| Where | What |
| --- | --- |
| `internal/access/policy/catalog.go` | The list of actions and the built-in roles |
| `internal/access/service` | The rules above, with their tests |
| `internal/access/store` | Where it is kept, as an interface: Postgres in `pg`, in memory in `mem`, and the tests both must pass in `storetest` |
| `internal/app/gate` | The check in front of every request |
| `proto/argus/access/v1` | The API, over gRPC and JSON |

## Trying it

```sh
make access       # http://localhost:8790/access/, everything in memory
make access-e2e   # the same screens, driven by a browser
```

On a laptop a stand-in replaces Google, and any address signs in. It only starts when `ARGUS_ENV` is `local` or `test`. Set `ARGUS_ACCESS_DATABASE_URL` to a Postgres to keep what you enter.

## Not there yet

- The edge does not check the Google token or pass it on yet, so the app's check only sees callers that send the token themselves.
- Sign-in with Google through Cognito is written in Terraform but has never been applied.
- There are no screens yet to delete a workspace or to rename a namespace.
