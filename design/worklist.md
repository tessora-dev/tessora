# Work list

**Status: approved by the owner on 2026-12-30.** The phase order below is the official order. No dates or staffing are estimated, progress is decided by each phase gate. Phase 1 scope is control-plane configuration, incident review and the basic operator API. Triggers, auto-upgrade, traffic split and fair dispatch stay deferred until after phase 4. Inventory date 2026-12-30, against
main `a18c84d` (0.48.0). Once approved, this file replaces phase assignments,
issue handoffs and the "next" lines in [backlog.md](backlog.md) as the source
of what to do next. The backlog stays as the historical evidence record.

The AgentOps v0.2 dispatch ledger (#21) and its setup PR (#22) were closed at
the owner's request on 2026-12-30.

Later the same day the owner closed the remaining dispatch issues (#12, #14,
#15, #16 and #18, all reopenable) and withdrew the freeze directive of #1. The
v0.6.1 specification is now the current design baseline. It is kept in the
repository as an unmodified snapshot and is revised as a new version. Where
code and baseline differ, the difference is recorded in
`docs/implementation-status.md` and the owner decides which side changes.

## Working rules

1. The owner sets the order. An agent does not choose the next item or start a
   new version from a "next" line in an evidence record.
2. One item is in progress at a time. Each pull request names its item.
3. An item is done when the behavior runs in the deployed composition
   (`cmd/control` and the worker), matches the current design baseline or has
   its difference recorded for the owner, and has a test that runs in hosted CI. An isolated harness alone is not done.
4. If an item stops at an isolated harness, the missing mainline step stays on
   this list.
5. Agents acting as an operator, author or signer do not count as human
   acceptance.

## Open work, in order

| # | Item | Evidence of the gap | Done when |
|---|---|---|---|
| 1 | Put the v0.6.1 specification in the repository and align the documents (done, PR #33 merged as `f165814`) | `design/protocol.md` still says "Claim and renewal use HTTP". `AGENTS.md` does not mention the specification | The specification is verifiable in the checkout and the documents agree with it |
| 2 | Build the Runtime and route all worker traffic through NATS | Owner's design, decided 2026-12-30. The design is `design/release-gates/ADR-005-worker-runtime-modes.md`. One Runtime, two packagings: a sidecar in the worker Pod that any language reaches over local REST, and the same code embedded in the Go SDK. Both speak one NATS protocol to the Controller: request-reply for claim and renew, JetStream for dispatch and results. Nothing in the Pod calls the Controller over HTTP. The Controller can pause, drain and read status through the Runtime without the worker's cooperation, and enforces the same on its own side. Today `sdk/go/worker.go` claims and renews over HTTP against the control API, no Runtime process exists, and `internal/native` implements 6 of 16 operations in isolation with a listener fixed to tenant `company`. Agent claim and complete also use HTTP | A worker written with only an HTTP client completes a task through the sidecar with two local calls (next, complete). Health, heartbeat and fail also work. The Go SDK does the same with the embedded Runtime. A worker container beside a sidecar has no NATS credentials. Pause, drain and status work against a worker that does not implement them. No worker route to the control API remains. End-to-end tests run in hosted CI |
| 3 | Wait and retry after a retryable failure | The design intends a wait and automatic retry (`RETRY_WAIT`, see "Failure and retry" in `docs/architecture.md`). No Go code implements it. A reported failure opens an incident, and only an expired lease is redelivered, a fixed three times | A retryable failure requeues with bounded backoff, and a permanent one does not |
| 4 | Done for phase 0: `internal/shadow` removed in PR #35 (`a1974b2`) and `internal/m2` in PR #36 (`1fcc69f`). `internal/dataflow` waits until after phase 4. Resolve the parallel implementations | `cmd/server`, `cmd/control` and `cmd/worker` do not import `internal/shadow`, `internal/m2`, `internal/dataflow` or `internal/native` | Each is adopted on the mainline or retired, per owner decision D1 |
| 5 | Done in PR #34 (`9bfd197`). Run the skipped suites in hosted CI | The workflow reports `m2.sh`, `shadow.sh`, `restore.sh` and the remaining integration tests as UNVERIFIED | They run on pull requests, or the owner records why one cannot |
| 6 | Phase 1 part done in PR #38: tenant, namespace, worker pools and a signed Domain Pack come from deployment configuration, and signed-in operators have status, basic recovery and incident review, tested on a cluster by `tests/staging/deployed.py`. Bring the deployable control plane up to the lab server | Still only in `cmd/server`: triggers, auto-upgrade, traffic split and fair dispatch (deferred until after phase 4), changing the active Pack edition at run time, Studio, webhooks, object storage and multi-tenant scheduling | Agreed features run on Kubernetes |
| 7 | Human operator and developer acceptance | Listed as the next gate in several records since 0.37.0, with no completion recorded | A person outside development completes the handbook, and a separate developer completes the kit |
| 8 | Multi-tenant high availability with Domain Packs | `cmd/server/tenants.go` refuses extra tenants with Packs or three stream replicas | Two Pack scopes survive a broker failover, and one tenant is withdrawn under load |
| 9 | Remaining disaster recovery | R03 passed on two physical hosts and stays open. The recovery witness shares a PostgreSQL cluster | Three independent failure domains and a separate witness pass |
| 10 | Upgrade runs with parallel branches | 0.41.0 does not transfer parallel forks | A running parallel workflow upgrades without repeating settled work |
| 11 | Remaining P3 findings from #18 | Hard-coded matrix seed and duplicate rate, floating CI action and Go versions, evidence without a source revision, untyped liability and missing-artifact failures | Fixed or dismissed with a reason |
| 13 | Done in PR #34 (`9bfd197`). Make the image comparison tests independent of build attestations | `tests/pack_kit.py` and the `tests/developer047/preview.py` sample fail on Docker 29 with the containerd image store because provenance attestations change the image ID. They pass with `BUILDX_NO_DEFAULT_ATTESTATIONS=1` (rerun on `003945f`, 2026-12-30) | Both pass on a default Docker 29 installation |
| 12 | Make lease length, task time limit and per-pool concurrency configurable | The lease is fixed at 60 seconds, the SDK stops a task at 45 seconds and handles one message at a time, and each pool consumer has `MaxAckPending` 2 | A pool can run a task longer than a minute and more than two at once, by configuration |
| 14 | Stricter approval gate, off by default | `internal/m2/human.go` takes identity, directory revision and object ACL from a trusted resolver. `internal/store/human.go` does not | An approval is refused when the resolver reports a stale directory revision or a missing object permission, with the feature on. With it off, behaviour is unchanged |
| 15 | Hierarchical budgets, charging and liability review, off by default | `internal/m2/meter.go` and `liability.go` post along a budget path of several levels and release a hold only on verified evidence. `internal/store/budget.go` has namespace and case | A charge is refused when any ancestor budget is exhausted, and an unknown outcome keeps its hold until reviewed |
| 16 | External effects with a provider adapter and independent verifier, and agent turns under a pinned quote, as plugins | `internal/m2/effect.go` and `agent.go`. Mainline has `effect_series.go`, `effect_review.go`, `agents.go` and `domainpack.AgentFlow` | A Pack supplies an adapter and a verifier without a platform change. A model never receives a grant or credential |
| 17 | Catalog and provisioning comparison | `internal/m2/catalog.go`, `prepare.go`, `provision.go` against `internal/domainpack` bundles and `pack_lifecycle.go` | Each M2 check is either present on the mainline, added, or recorded as dropped |
| 18 | Explain endpoint and per-scope health as optional read-only services | `internal/m2/explain.go`, `health.go`. No mainline health forecast was found | The services can be left out of a deployment with no effect on runs. Metric labels carry no identifiers |
| 19 | Hash chain for every run | D9 requires a per-event hash chain. The mainline starts it only after a root run passes 256 events (`liveThreshold` in `internal/store/live.go`). Shorter runs, child runs and service runs have none. Found by the phase 0 work | Every run, of any length and kind, has a verifiable chain from its first event. Phase 3, decided by the owner on 2026-12-30, so that it is complete before the first release |
| 20 | To evaluate, no code change now (owner's choice, 2026-12-31): a write does not detect a rewrite of early history | If a database administrator bypasses the triggers and rewrites an early event, a reader that starts from the first event returns `MISSING_EVIDENCE`, but a single write compares only the last sequence and hash and still succeeds. Reproduced by the quiet rewrite mode of `TestLiveInvalidation` in `internal/transport/live_test.go`. Found by the phase 0 mutation check | The owner decides whether writes must detect it. Re-reading the whole history on every write would cost time that grows with history length |
| 21 | Studio shows what a node needs and where each value can come from. Proposal, added at the owner's request on 2027-01-01. Two parts: an API that returns, for a node in a draft, its input fields with required ones marked, and for each field the sources that are certain to be available there and whose type fits. Then Studio lists the required fields when a node is dropped in and offers those sources in a menu instead of a typed path. A third part reports every problem in a draft at once and as the draft changes | Read from main `b63f79d`, not run. `internal/transport/studio/studio.js` prints a node's schema as JSON, a binding is a typed path such as `$nodes.echo.output.text`, a new node is always filled with `{text: "$input.text"}` and only `text.*` capabilities can be inserted. Problems appear only on Preview, the first one only. `internal/compiler/compiler.go` already holds what is needed: the required inputs, the set of upstream nodes certain to have run (`Visible`) and the scalar type check (`compatibleScalar`). Nothing returns them to the front end | A designer adds a node that is not `text.*`, sees its required fields without reading the schema, binds each from the menu without typing a path, and a source of the wrong type or from a branch that may not have run is not offered |
| 22 | Put the Runtime sidecar in the Kubernetes deployment files | Left open when phase 2 closed. `deploy/kubernetes` has no sidecar pod. Only the fixture of `tests/staging/deployed.py` deploys one | A worker pod in `deploy/kubernetes` runs the sidecar beside the worker, and the deployed gate uses those files |
| 23 | Build the `runtime` image in a test | Left open when phase 2 closed. The `Dockerfile` has a `runtime` stage and no test builds it | A test builds the stage and starts the image |
| 24 | Give the short load test a floor, and explain the drop in throughput | Left open when phase 2 closed. The short load test in the full suite records its rate and fails on nothing. The 30-minute load fell from 80.0 tasks per second at the end of phase 1 to 70.1, its lowest minute was 3168 against a floor of 3000, and its first run failed | The short test fails below a stated rate, and the cause of the drop is recorded or removed |
| 25 | Let the binaries set the JetStream domain | Left open when phase 2 closed. `TestRuntimeInAnotherCluster` builds the Runtime's JetStream handle itself because no binary has the setting, so a worker in another cluster (form C of ADR 006) cannot be configured outside a test | The sidecar and the Go SDK take the domain from configuration, and the test uses it |
| 26 | Run the suites in hosted CI | Left open when phase 2 closed. Item 2 asked for end-to-end tests in hosted CI. GitHub Actions jobs do not start on this account (payment or spending limit), so since 2026-12-30 every merge has rested on runs in a container. Waits on the owner's account | The workflow runs on a pull request and passes |
| 27 | Make the sidecar's token file safe to rotate and to recover. Proposed from the sidecar review of 2027-01-01, findings 1, 2 and 14 | Reproduced on main `19e8303`. `tokenFile.token` in `cmd/runtime/main.go` reads the file again only when its size or modification time changes, so a new token of the same length and time is refused and the old one is still accepted. `tokenFile.create` keeps any existing file, so an empty file left by an interrupted start stays empty and `token` returns nothing. Read, not run: `bearer` in `internal/runtime/local.go` then answers every worker call with 401, and `Ready` in `internal/runtime/runtime.go` looks only at registration and the broker, so the ready probe would still answer 200 | A rotation is read whatever its size and time. A start that finds an unusable token file repairs it or fails, and a test covers both |
| 28 | Stop the sidecar's Unix listener from deleting files, and let a worker under another user connect to it. Proposed from the same review, findings 3, 9 and 11 | Reproduced on main `19e8303`: `listeners` in `cmd/runtime/main.go` removes whatever is at the `unix:` path before it checks the probe address, so `-listen unix:/var/run/tessora/token` deletes the token file. Not checked: the socket keeps its default mode, which on Linux would refuse a worker running as another user, and `localhost` is accepted by name without looking at what it resolves to | The listener removes only a socket it may replace, after every argument is checked. A worker container under another user completes a task over the socket, on Linux |
| 29 | Drain before the sidecar stops for an expiring certificate, and let requests in hand finish at shutdown. Proposed from the same review, findings 4 and 6 | Read, not run: one minute before the certificate expires the context ends, `Runtime.Run` in `internal/runtime/runtime.go` returns `context.DeadlineExceeded` without a call to `Drain`, and the sidecar exits with code 1. Not checked: both HTTP servers share one two-second shutdown limit and the errors of `Shutdown` are dropped, so a `complete` that is waiting for the broker may be cut off while the process exits 0 | A sidecar that stops for its certificate drains first and exits as planned. A `complete` in hand at the drain cutoff gets its answer, or the exit code says it did not |
| 30 | Make the probe commands use the configured probe address. Proposed from the same review, findings 5 and 12 | Read, not run: the `-probe` flag moves the probe listener, but `runtime live` and `runtime ready` read only `TESSORA_RUNTIME_PROBE` and otherwise ask `127.0.0.1:7411`. Both binary tests set the variable for the probe command (`internal/transport/runtime_worker_test.go`, `internal/transport/agents_test.go`). Not checked: the probe command does not require a loopback address and follows redirects | A sidecar started with `-probe` alone passes its own `live` and `ready` commands, in a test |
| 31 | Check the sidecar's relay and lab settings at start. Proposed from the same review, findings 7, 10 and 13. None of the three was checked | Reported by the reviewers only: relay mode does not validate `-agent` and `-instance`, so a name that is not one subject token makes every call fail while ready stays 200. A `-lab-broker` URL with its own user and password overrides the configured ones, and a malformed URL may put the password in the error log. A `-lab-session` file holding only white space counts as a password | Each of the three is confirmed or dismissed with a reason. A confirmed one is refused at start, with a test |
| 32 | Report the built version from the sidecar. Proposed from the same review, finding 8 | Read, not run: `version` in `cmd/runtime/main.go` is a variable fixed at `0.1.0` and the build line of the `Dockerfile` sets no version, so every sidecar image reports the same version at registration | A sidecar built from a tagged commit reports that version, or the owner records that the field is not used to tell builds apart |
| 33 | Remove the built `control` binary from the repository and add a `.gitignore`. Proposed on 2027-01-01 | `control` in the repository root is a Linux x86-64 executable of 36,514,979 bytes, tracked since PR #38 (`6d8386b`). The repository has no `.gitignore`, and `go build ./cmd/control` in the root writes a file of that name. In the sidecar review one reviewer's `go build ./cmd/runtime` left a `runtime` binary the same way | The binary is no longer tracked, and build outputs in the root and Python caches are ignored |
| 41 | Count an abandoned task the same way on both sides. Found in the review of PR #58 and already on main `19e8303`, so not fixed in that PR. | When a worker gives up a task at its time limit, `Abandon` in `internal/runtime/runtime.go` marks the hold lost and `busy` stops counting it, while the Controller counts it against the session's slots until the lease ends. The Runtime then claims a dispatch that the Controller refuses with `RUNTIME_FULL`. Each refusal spends one of the ten deliveries of the dispatch, and a dispatch with none left is not handed out again, so a task can be stuck. The window is 15 seconds by default and item 12 lets it be set longer. Reproduced by the phase 3 thread with a test (`TestAbandonedTaskKeepsItsSlot`, kept outside the repository), read but not run for this list. The fix reverses what `TestEmbeddedHost` asserts today, that an abandoned task shows no lease | The reproduction test is in the repository and passes, and a session with one slot that abandons a task is handed its next task when the lease ends, with no delivery spent meanwhile |
| 42 | Bound the renewal of a stored result and keep its expiry current. Found in the review of PR #58 and already on main `19e8303`, so not fixed in that PR. | Read from the code, not run. In `step`, a hold in the `stored` state is renewed without the deadline check that a running hold gets, so it is renewed without end while the broker does not take the result. The expiry written to the spool is the one at the time of `Complete` and is not updated by later renewals. After a restart the sidecar deletes a stored result that is more than two minutes past that expiry, so the result is dropped and the task runs again | A stored result stops being renewed at a stated limit, and a result whose lease was renewed survives a restart of the sidecar |
| 43 | Decide what happens to a handler that ignores its deadline. Found in the review of PR #58 and already on main `19e8303`, so not fixed in that PR. | Read from the code, not run. `handle` in `sdk/go/worker.go` abandons the task and returns when the deadline passes. A handler that does not watch its context keeps running, beside the next task | The behaviour is stated in the SDK documentation and a test holds it: the slot stays taken until the handler returns, or the worker stops |
| 44 | Make the sidecar's local API strict about field names. Found in the review of PR #58 and already on main `19e8303`, so not fixed in that PR. | Read from the code, not run. `read` in `internal/runtime/local.go` uses the standard JSON decoder, which matches field names without regard to case and accepts a repeated field, taking the last | A request with a field in the wrong case or given twice is refused with `INVALID_REQUEST` |
| 45 | Close two short gaps around a changed session. Found in the review of PR #58 and already on main `19e8303`, so not fixed in that PR. | Read from the code, not run. `take` puts a granted hold into the Runtime's table without checking again that the session is still the one that claimed it. `Held` looks only at the state of a hold, so a lease that has ended still shows as held until the next sweep | A grant that arrives after the session changed is not handed to the worker, and `Held` answers false once the lease time has passed |

## Phases

The development and verification plan of 2026-12-30 groups the items into five
phases, done one at a time. A phase ends only when its gate is a test that
passes in hosted CI against the deployed composition.

| Phase | Items | Gate |
|---|---|---|
| 0 Clear the ground. **Complete 2026-12-31**, main then at `649cf69`. All passed in a container, because GitHub Actions jobs do not start on this account. The runs were on the commits just before it: full suite of 540 tests with none skipped on `c1de015` (same content as `649cf69`), 41 of 41 mutants caught, 30-minute mixed load, write traces and fairness on `be19f4b`, and the 30-minute load at 78.9 tasks per second on `9af5840`. Between those commits only documents, tests and tools changed, not product code | 1, 4, 5, 13, and a migration ledger | The CI summary has no UNVERIFIED entry. No new internal package is unlinked from every binary, and each existing exception is listed with its reason in `tests/architecture.json` (today `internal/dataflow`, `internal/floweditor` and `internal/rollout`) |
| 1 Deployable control plane | 6 | A worker on a custom pool completes a run on Kubernetes, and a failed task's incident is reviewed there |
| 2 Runtime. **Closed by the owner 2027-01-01.** Verified in a container only, hosted CI did not run. The open points are items 22 to 26. See "Phase 2 status" below | 2 | A worker using only `curl` completes a task through the sidecar, pause works on a worker that does not cooperate, and no worker HTTP route to the control API remains |
| 3 Execution semantics | 3, 12, 19 | A task that fails twice and then succeeds completes unattended, a task runs longer than a minute, and a pool runs more than two tasks at once |
| 4 Human acceptance and first release | 7 | An operator and a developer outside development finish without help, and the first tag is cut |

## Phase 2 status

Recorded 2027-01-01 from the implementation thread's results and checked
against main `23b7e07`. The owner closed item 2 on 2027-01-01, with the points
under "Not met or not done" kept on this list as items 22 to 26.

Merged: PR #44, #45, #46, #49, #50 and #51. The design is ADR 005, with ADR
007 for the retired worker HTTP binding.

Passed, all in a container:

- The phase gate on the deployed composition (`tests/staging/deployed.py`): a
  worker that is a shell loop with `curl` completes a run through the
  sidecar, an operator's pause holds the next task while the loop keeps
  asking, and the two retired task routes (claim and renew) return 404.
- Full suite on `0ea3b19`, reported as the same content as main: 582 tests,
  10 listed exceptions, offline checks and 14 suites, nothing skipped.
- Phase-end runs: 94 of 94 mutants caught. 30-minute load at 70.1 tasks per
  second, lowest minute 3168 against a floor of 3000. This passed on the
  second run, the first run failed, and phase 1 measured 80.0. 30-minute
  mixed load, write traces, and fairness at a ratio of 1.05.
- The two multi-site checks (`TestSiteBehindLeaf` in
  `internal/transport/site_test.go`).
- The cross-cluster worker check (`TestRuntimeInAnotherCluster` in
  `internal/transport/runtime_worker_test.go`, added in PR #49): the worker's
  site joins the Controller's cluster as a leaf node and the link is cut in
  the middle of a task. It is part of the full suite above.

Not met or not done:

- Item 25. No binary has a setting for the JetStream domain. The cross-cluster test
  builds the Runtime's JetStream handle itself, so a worker in another
  cluster cannot yet be configured outside a test.
- Item 26. The item asks for end-to-end tests in hosted CI. GitHub Actions jobs do not
  start on this account, so nothing ran there.
- Item 22. `deploy/kubernetes` has no sidecar pod. Only the test fixture deploys one.
- Item 23. No test builds the `runtime` stage of the `Dockerfile`.
- Item 24. The short load test inside the full suite records its rate and has no
  floor.

The raw records are kept outside the repository by the implementation thread.

Items 8 to 11 and 14 to 18 wait until after phase 4. Item 19 is in phase 3. Item 20 has no phase and waits for evaluation. Items 22 to 26 are what phase 2 left open. Their placement is proposed and the owner has not confirmed it: 24 in phase 3 beside item 12, 22 and 23 in phase 4 before the first tag, 25 after phase 4 with the multi-site work, and 26 has no phase because it waits on the account. Items 27 to 33 are proposals from the sidecar review of 2027-01-01, described under "Sidecar review of 2027-01-01" below. The owner has not accepted them or placed them. The proposed placement is 27 to 32 in phase 4 before the first tag, beside items 22 and 23 which concern the same sidecar, and 33 at any time, since it changes no product code. Items 41 to 45 come from the review of PR #58 (numbers 34 to 40 are taken by PR #59, not yet merged). Their placement is proposed and the owner has not confirmed it: 41 and 42 in phase 4 before the first tag, because 41 can leave a task stuck and 42 runs a finished task again, and 43 to 45 after phase 4. Item 21 is placed after phase 4, with the Studio part of item 6. That placement is proposed and the owner has not confirmed it. The reason: Studio exists only in the lab server `cmd/server`, so before item 6 moves it nobody using the deployed product can reach it, and phases 3 and 4 keep their scope. The API part does not depend on which server hosts Studio and can be built first. If the developer acceptance in phase 4 is to include designing a flow in Studio, item 21 and the Studio part of item 6 have to move before it.

Since 2026-12-30 the merge condition is the full suite passing in a container,
run with `tests/ci_local.py`. Each phase ends with `tests/mutation.py` and
`tests/phase_end.sh`.

Provisionally placed in phase 3 with item 12. The owner has not yet answered,
so this can still change: when the
broker refuses a publish because a subject is full, the dispatcher releases
that task at once instead of pausing for a second and leaving the task until
its lease expires (`internal/transport/fair.go`). Found while fixing `TestT35`
in PR #35.

Additions approved by the owner on 2026-12-30, after an external architecture
audit of main `a18c84d` was checked against the code:

- Phase 0: architecture checks on every pull request (done in PR #34, `tests/check_architecture.py`; the migration ledger also landed there as `migrations/036_ledger.sql`). No internal package is
  unlinked from every binary. Platform packages and `cmd/control` do not import
  `examples/`. Worker-side code makes no HTTP call to the control API (enabled
  when phase 2 completes).
- Phase 1: nothing procurement-specific enters the deployed composition. A Pack
  declares its routes through a generic mechanism. Today `cmd/server` imports
  `examples/procurement/storage`, and `internal/transport/access.go` and
  `internal/store/purchase.go` carry purchase commands and routes behind the
  `procurement.purchase` extension. Cleaning the lab composition waits until
  after phase 4.
- Phase 2: the Runtime is addressed by tenant, namespace, worker, instance and
  session, as `internal/native` already does, so that one worker instance can
  be paused or drained on its own.
- Phase 2, from a comparison with Dapr 1.19 that the owner asked for: the
  sidecar adds `GET /v1/metadata` (pool, desired state, tasks in hand),
  reports liveness and broker connectivity separately, and on shutdown stops
  handing out tasks while accepting results for a configurable drain time.
  An optional probe of the worker is deferred. Dapr itself is not used as the
  sidecar, because it has no lease or epoch fencing and no per-worker pause.
- Phase 2 verification, approved by the owner on 2026-12-31: one test runs the
  worker in a different cluster from the Controller, cuts the connection
  partway through a task and restores it. That workers can run across
  clusters follows from the sidecar design (the worker side only connects
  out to NATS). It has not been checked against code or measured.
  This arrangement stays as it is. In the multi-site design it is the
  exception, not the default.
- Phase 2 verification, multi-site, approved by the owner on 2026-12-31. The
  owner's case is a company with several sites, each with its own cluster and
  database, joined by a global NATS super-cluster to which every site
  attaches as a leaf node with its own JetStream domain, so that a site keeps
  working when it is cut off. Two checks, which need configuration only and
  no product code. While the leaf connection is cut, a run inside the site
  starts and completes. A local work subject published in site A does not
  arrive in site B, which shows that the account Tessora uses inside a site
  does not cross the leaf connection. The design is ADR 006
  (`design/release-gates/ADR-006-multi-site-deployment.md`, accepted by the
  owner on 2026-12-31). Its items M1 to M7 for after phase 4 are proposed there and not
  approved by the owner, so they are not on this list.
- `internal/floweditor` is used only by `examples/research/cmd/editor`. Keeping
  or retiring it is decided after phase 4.

The audit's proposed roadmap (0.49 to 0.53) is not adopted. It would integrate
the retired packages and treat the v0.6.1 snapshot as the highest authority,
both of which the owner decided against.

Verification has eight layers. Unit and offline checks, full integration, an
end-to-end run of the deployed composition, and contract conformance with a
non-Go client run on every pull request. Fault injection runs before merge and
nightly. Mutation checks, long runs with measurements, and human acceptance run
at the end of a phase. The deployed end-to-end, conformance and fault-injection
layers do not exist yet. `tests/kubernetes.py` checks rendered manifests only.

## Sidecar review of 2027-01-01

Three coding agents reviewed the Runtime sidecar on main `19e8303`, each alone
in its own copy of the repository and with the same instructions: Codex,
Antigravity, and OpenCode with the Hy4 model. The files were
`cmd/runtime/main.go`, `cmd/runtime/main_test.go` and the `runtime` stage of
the `Dockerfile`. The reviewers were told to change nothing and to write only
their report. None changed a tracked file. Two ran `go build ./cmd/runtime`,
which wrote a `runtime` binary into the root of their copy. One removed it
and one left it. This is
agent review, not human acceptance, and nothing below is fixed. Items 27 to 32
group the findings. The owner decides whether each becomes work.

"Check" says what was done after the reviews, by the thread that ran them.
Reproduced: a temporary test printed the result on `19e8303`, and the test was
removed afterwards. Read: the code was read and agrees with the finding, and
nothing was run. Not checked: only the reviewers say so.

| # | Finding | Where | Found by | Check | Item |
|---|---|---|---|---|---|
| 1 | A new token with the same length and modification time as the old one is not read. The old token is still accepted | `main.go` `tokenFile.token` | all three | Reproduced | 27 |
| 2 | An empty token file left by an interrupted start is kept at every restart. Every worker call gets 401 and ready stays 200 | `main.go` `tokenFile.create` | all three | Reproduced: `create` returns no error and `token` returns nothing. The probe was not run | 27 |
| 3 | A `unix:` listener removes whatever is at its path before the other arguments are checked | `main.go` `listeners` | all three | Reproduced | 28 |
| 4 | The sidecar stops one minute before its certificate expires without a drain. OpenCode and Antigravity add that it exits with code 1 | `main.go` `run`, `internal/runtime/runtime.go` `Run` | all three | Read | 29 |
| 5 | `runtime live` and `runtime ready` ignore the `-probe` flag | `main.go` `probe` | Codex, OpenCode | Read | 30 |
| 6 | Shutdown gives both HTTP servers one two-second limit and drops the errors, so a `complete` in hand may be cut off with exit code 0 | `main.go` `run`, `serveRelay` | all three | Not checked | 29 |
| 7 | Relay mode does not validate `-agent` and `-instance`. A bad name fails every call while ready stays 200 | `main.go` `run` | OpenCode, Antigravity | Not checked | 31 |
| 8 | The version is fixed at `0.1.0` and the image build sets none | `main.go` `version`, `Dockerfile` build line | OpenCode. Antigravity in a side note | Read | 32 |
| 9 | The Unix socket keeps its default mode, so a worker under another user cannot connect | `main.go` `listeners` | Antigravity | Not checked, needs Linux | 28 |
| 10 | A `-lab-broker` URL with its own credentials overrides the configured ones, and a malformed one may log the password | `main.go` `run` | Codex | Not checked | 31 |
| 11 | `localhost` is accepted by name, whatever it resolves to | `main.go` `loopback` | Codex | Not checked. Needs an unusual hosts file | 28 |
| 12 | The probe command does not require a loopback address and follows redirects | `main.go` `probe` | Antigravity | Not checked | 30 |
| 13 | A `-lab-session` file holding only white space counts as a password | `main.go` `run` | Antigravity | Not checked | 31 |
| 14 | `token` reads the whole file before it checks the size | `main.go` `tokenFile.token` | Antigravity | Read. Small effect | 27 |

How the three were reproduced, each as a test in package `main` of
`cmd/runtime` run with `go test ./cmd/runtime/`:

- Finding 1. Write a token of 52 characters and set its time with
  `os.Chtimes`. Call `token`. Write another 52 characters and set the same
  time. `token` still returns the first.
- Finding 2. Create an empty file at the token path. `create` returns no
  error and `token` returns an empty string.
- Finding 3. Write a token file, then call
  `listeners("unix:"+path, "0.0.0.0:7411")`. It returns "the probe listener
  must be a loopback address" and the token file is gone.

Antigravity and OpenCode reported that `cmd/runtime` has two tests,
`TestLoopback` and `TestTokenFile`, and that none of the behaviour above is
covered by a test in that package. Codex said of single findings that the
existing tests miss them. All three found no defect in the `runtime` stage of
the `Dockerfile` itself.

## Owner decisions

| ID | Decision |
|---|---|
| D1 | Decided 2026-12-30: retire `internal/shadow`, `internal/dataflow` and `internal/m2`. `internal/native` becomes the start of the Runtime. Every M2 capability is still required and returns on the mainline as an optional part: stricter human approval, hierarchical budgets and charging, liability, agent turns with model quotes, external effects with receipts, and audit explanation. How each one is packaged is open (D10) |
| D2 | Record whether Phases 2 to 6 of #1 were authorized |
| D3 | Confirm ADR-001 and ADR-002. The numbering collision is gone, because the 0.1 baseline chapters with ADR-01 to ADR-10 were removed in PR #33 |
| D4 | Withdrawn. The 0.1 baseline chapters and the root `SHA256SUMS` were removed in PR #33 |
| D5 | Accept gRPC as a direct dependency. Item 2 may make it unnecessary |
| D6 | Decide whether an earlier reviewer may settle a liability. The code allows it |
| D7 | Decided 2026-12-30: #12, #14, #15 and #16 closed as not planned |
| D8 | Decided 2026-12-30: the worker calls the sidecar (pull, local REST). The Invoke contract of v0.6.1, where the Runtime calls a local handler, is deferred. Direct NATS means the embedded Runtime, which requires a new specification version because v0.6.1 reserves and rejects embedded mode. Local transport defaults to loopback with a mounted token file, with a Unix socket as an option. Heartbeats are optional: without them the sidecar renews up to the pool's task time limit, and with them it stops renewing after 15 seconds of silence. Also decided: `next` is a long poll, the sidecar is a native Kubernetes sidecar container that stores results before sending, the worker gets no Tessora credentials but may hold credentials of a separate account, attachments go through optional sidecar calls, and a pool can be restricted to sidecar-only |
| D9 | Decided 2026-12-30. Required: append-only history with a per-event hash chain, decision records committed with the privileged change, Domain Pack signature verification and revocation, and the split-brain check on restore. Dropped, not built: external witnessing of chain checkpoints, signed approval receipts with action-bound MFA (confirmed a second time by the owner after the overlap with the M2 list was raised), and an offline chain verifier. Release signing, build provenance and image comparison stay in CI only and are not product features. Phase 0 checks how tightly the dropped mechanisms are coupled to the required ones in the code before anything is removed |
| D10 | Decided 2026-12-30: split as listed in "M2 capabilities to carry over" below. Capabilities that must commit with a state transition are engine features, off by default, with pluggable policy. Capabilities that are work done for a run, or read-only output, are optional Domain Packs or services behind the Runtime |

## Already done, still unchecked in #18

#18 was closed on 2026-12-30. This section records what it left behind.

Fifteen of the 24 unchecked boxes are complete in code or recorded evidence.
They cover the three P0 findings, model accounting and overage, the stranded
hold, route drift, the lookup race, the sweeper, schema determinism, example
coupling, signed M2 receipts, the per-PR review follow-ups and the merged-tree
rerun. The other nine are in the tables above, except independent release
attestation: 0.6.3 has an internal one only, and no public release is planned
in this list.

## Not verified by this inventory

This inventory read code, documents and GitHub state. It did not rerun the
database, broker or Kubernetes suites. A separate rerun on `003945f` the same
day passed all of `tests/integration.sh` and `tests/restore.sh`. It did not run
`tests/m2.sh`, `tests/shadow.sh` or `tests/matrix.sh`, which need the
specification files outside the repository, and it confirmed the `cmd/control`
gap in item 6 and found item 13.

## M2 capabilities to carry over

`internal/m2` is retired only after each row below has an item on this list
or an explicit owner decision to drop it. The inventory was made from the
function list and comments of each file, not a line-by-line read, and the
mainline counterparts were located by file name. The exact gap in each row is
confirmed when the row is implemented. `internal/m2` is removed first, in phase 0. `internal/dataflow` stays retired
but is removed later: `internal/floweditor` and `examples/research` still use
it, so its removal is decided together with `internal/floweditor` after
phase 4.

After removal, the `internal/m2` files named here can be read at commit
`9bfd197`. Rows map to items as follows: `human.go` to item 14, `meter.go` and
`liability.go` to item 15, `effect.go` and `agent.go` to item 16, the catalog
and provisioning files to item 17, `explain.go`, the vault and `health.go` to
item 18. `migration.go` and `store.go` are not carried. Items 14 to 18 wait
until after phase 4, so the removal condition above is now met.

| M2 file | Capability | Mainline counterpart today | Packaging |
|---|---|---|---|
| `human.go` | Approval gate that takes identity, directory revision and object ACL from a trusted resolver. The signed receipt and action-bound MFA are dropped under D9 | `internal/store/human.go`, `domainpack.HumanPolicy` and `AssignmentPolicy` | Engine, off by default. Resolver and policy are pluggable |
| `meter.go` | Charges posted along a budget path of several levels, with separate authority to execute and to dispose of a hold | `internal/store/budget.go` (`reserveUsage`, `settleUsage`), `domainpack.Meter` | Engine, off by default. Rates and limits come from the Pack |
| `liability.go` | Review of an unknown external outcome. A reservation is released only on verified evidence | `internal/store/effect_review.go`, `reconciliation.go` | Engine, off by default. Verifier is pluggable |
| `effect.go` | External effect with a durable intent, provider submit and lookup, an independent verifier, and lookup-only recovery | `internal/store/effect_series.go`, `effect_review.go` | Intent and disposition in the engine. Provider adapter and verifier as a plugin |
| `agent.go` | Agent turns under a pinned model quote, cost estimate per plan, and a model that never sees grants or credentials | `internal/store/agents.go`, `domainpack.AgentFlow` | Plugin (Domain Pack plus worker). Budget hold stays in the engine |
| `catalog.go`, `prepare.go`, `provision.go` | Signed catalog inspect, validate, publish and preflight. Case provisioning and funding | `internal/domainpack` bundles, `internal/store/pack_lifecycle.go`, `pack_permit.go` | Engine. Compare before adding anything, most of this may already exist |
| `explain.go`, `resolve.go` (vault) | Audit decision committed with the privileged change, stored in a scoped immutable vault, with an explain endpoint | `internal/store/witness.go` | Decision record in the engine. Explain endpoint as an optional service |
| `health.go` | Per-scope health, storage capacity forecast from eight daily samples, metrics export without identifiers in labels | none found by name | Optional service, read only |
| `migration.go`, `store.go` | Own schema and migration command | mainline migrations | Not carried. Mainline migrations are used |
