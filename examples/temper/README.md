# Follow-ups: an app that acts on what Argus knows

Argus knows what customers said. This demo shows how another app can use that to act, with a person in charge. An agent reads the graph and proposes a task, such as a call before a plan ends. A person approves it, and only then is the task made.

<picture><source media="(max-width: 1199px)" srcset="../../docs/diagrams/follow-ups-phone.svg">
<img src="../../docs/diagrams/follow-ups.svg" alt="argus knows, an agent proposes, and a person decides, with the proposals in memory or on Temper"></picture>

[Temper](https://github.com/nerdsane/temper) is a server for apps whose rules are proven before they run. It is optional here. Without it the demo does the same with the version in memory. Nothing in Argus depends on this folder or on Temper.

## Run it

Start Argus with its sample calls, from a checkout of [argus-knowledge-base](https://github.com/gstamatakis95/argus-knowledge-base):

```sh
ARGUS_DATABASE_URL=memory:// go run ./cmd/argus demo --domain temporal --backdate
```

Then start the demo from this repository and open http://127.0.0.1:8099:

```sh
go run ./examples/temper
```

No model is asked, so it costs nothing. The agent follows two plain rules in [agent.go](agent.go): a plan that ends gets a call about renewing, and a customer who changed plan gets a welcome.

Things to try:

1. Click **Let the agent read argus**. Each proposal shows the quote it rests on.
2. Approve one as **Ann's agent**, then as **Ann**, then as **Ben**. All three are refused.
3. Approve it as **Cara**. The task appears about a second later, after you load the page again.
4. Open Argus at http://127.0.0.1:8080, correct the plan of a customer, and approve the proposal about that customer. It ends as outdated and no task is made.

## What happens to a proposal

<picture><source media="(max-width: 1199px)" srcset="../../docs/diagrams/proposal-life-phone.svg">
<img src="../../docs/diagrams/proposal-life.svg" alt="A proposal goes from proposed to approved, acting and done, or ends as rejected, expired, outdated, failed or unsure"></picture>

Just before the agent acts it asks Argus again. When Argus does not answer, the proposal stays approved and the agent tries again.

## Run it on Temper

You need Docker, `openssl`, `zstd`, `m4`, Rust with `rustup`, and a checkout of Temper that is built, with its tools:

```sh
git clone https://github.com/nerdsane/temper && cd temper
tools/setup/setup.sh                                  # its provers, in ~/opt
cargo build --locked -p temper-serve -p temper-admission -p temper-sim
```

Then, from this repository:

```sh
examples/temper/start-temper.sh ../temper             # leave it running
go run ./examples/temper -temper examples/temper/.temper/keys
```

The first start has Temper prove the rules in [proposals.qnt](proposals.qnt) and puts the app on the server. A later start goes on with what is there. Kill the server while a proposal waits and start it again: the proposal is still there.

Temper proves these three rules for every order of events, not only for those a test tries:

- Each start of a task has its own yes from a person.
- The yes behind a task came from a person, never from an agent.
- Every proposal names the fact it rests on.

That the person whose agent asked cannot approve is a line in the policy of the app. Temper checks it on every call but does not prove it.

## The parts

| File | What |
| --- | --- |
| [proposals.go](proposals.go) | The interface `Proposals` and the people of the demo |
| [memory.go](memory.go) | The default version, in memory |
| [temper.go](temper.go), [proposals.qnt](proposals.qnt) | The version on Temper, and the app that runs there |
| [argus.go](argus.go) | Reads Argus over MCP, with the tools `search_facts`, `entity_timeline` and `fact_history` |
| [agent.go](agent.go) | Proposes, asks again, and makes the task |
| [keys.go](keys.go), [setup.go](setup.go), [start-temper.sh](start-temper.sh) | Set up a Temper server for the demo |

`go test ./examples/temper` checks all of it without a server. With `ARGUS_TEST_TEMPER=<folder>/keys` the test that both versions must pass also runs on a Temper that is up.

After a change to `proposals.qnt`, the part between the `temper:generated` lines must be written again. `checks/authoring-pilot/fill.rs` in the Temper repository does it.

## Limits

- This is a demo on one machine. Everything listens on 127.0.0.1, you choose who you are on the page, and the demo signs the tokens that Temper reads.
- The tasks are kept in the process and are gone when it stops. A real app puts its own system behind the interface `Desk`.
- Temper calls itself pre-release. This was tried with its commit of 19 December 2026 in a debug build.
- The tools of Temper are pinned to exact builds. On an up-to-date Ubuntu 24.04 the C compiler is newer than the one it expects, and its admission refuses to run until the pin in `crates/temper-admission/src/tool_lock.rs` is changed.
