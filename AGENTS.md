# Implementation instructions for coding agents

Tessora is a native Go workflow platform on PostgreSQL and NATS. Read this file, then
[architecture](docs/architecture.md), [the documentation map](docs/README.md) and
[implementation status](docs/implementation-status.md) before changing code. For Studio
work also read [internal/AGENTS.md](internal/AGENTS.md).

## Where work comes from

The phase-by-phase assignment in issue #1 and the K01-first ordering in
`design/backlog.md` are retired by owner decision of 30 December 2026. Do not pick the
next item from the backlog, the v0.6.1 roadmap or a release record's "next" section.
Take scope only from the owner's current request, or from `design/worklist.md` once
the owner has approved one. If the request is a bounded slice, honor that scope.
`design/backlog.md` remains the evidence log.

## Order of authority

1. Current explicit owner decisions and the rules protecting tenant boundaries, transaction evidence and payment safety.
2. The specification in [`spec/`](spec/README.md) as changed by the revisions listed there, newest first. It is the current design baseline, it is under architecture review, and the owner may revise it. A conflict involving a financial write must fail closed.
3. Versioned JSON contracts of the running `wf/v1` line in `contracts/` and `profiles/` for the field names and wire shapes that existing clients and stored runs use, then examples and tests.
4. `design/protocol.md` and `design/extensions.md`, the notes for the `wf/v1` line. Where one disagrees with the specification, treat it as the older text.
5. A deliberate incompatible change requires a new major profile, a migration path, an ADR and tests for old runs. Do not loosen a test to hide a conflict.

Release records under `design/` describe what was built. They never change a contract.

## Before you design anything

- Find the subject in [`spec/`](spec/README.md) first. Quote the document and section you are implementing in the pull request.
- Check [implementation status](docs/implementation-status.md). `main` runs the `wf/v1` line. The specification line (`internal/native`, `internal/dataflow`, `sdk/go/native`) is isolated and no server or worker uses it. State which line your change touches.
- Do not build on `internal/dataflow`. The owner decided on 30 December 2026 to retire it and to evolve the running `wf/v1` line. See [scope decisions](docs/architecture.md#scope-decisions-of-30-december-2026). Do not delete it either, unless the request says so.
- If the specification and the request disagree, or the specification is silent, stop and report it. Do not fill the gap from existing code or from a `wf/v1` note. Record the difference in implementation status. The owner decides whether the design or the code changes.
- `spec/tessora-0.6.1/` is a snapshot of that edition. Do not edit it in place. A design revision goes into a new edition beside it, when the owner asks for one.

## Worker plane

Decided by the owner on 30 December 2026. NATS is the only path between a worker pod and
the Controller (ADR 042 in the specification). A worker reaches it in one of two ways.

- **Sidecar mode.** The pod holds the worker process and a Runtime sidecar. The worker calls the sidecar over REST, so a language without an SDK needs only an HTTP client. Only the sidecar holds Tessora's NATS credentials. The worker gets none of them. The Controller pauses dispatch, drains and reads status through the sidecar, without help from the worker.
- **Embedded mode.** The Go SDK embeds the same Runtime code and speaks the same protocol to the Controller over NATS. There is no second protocol for a direct connection.
- Nothing in a worker pod calls the Controller over HTTP. On `main` the Go SDK claims, renews and reads an input object through the embedded Runtime, and `tests/check_architecture.py` fails on an HTTP call from it. An agent worker, which is the Python SDK, calls a sidecar that forwards its two commands. The control API has no route for a worker: [ADR 007](design/release-gates/ADR-007-worker-http-retired.md) retired the HTTP worker binding, and `TestRouteParity` fails if one of its four routes is mounted again. Do not add a worker route to the control API. The sidecar (`cmd/runtime`) runs in tests only, one of which is the deployed end-to-end test.
- This differs from the 0.6.1 specification in two places: there the Runtime calls a handler that the worker serves, and embedded mode is not allowed. [ADR 005](design/release-gates/ADR-005-worker-runtime-modes.md) records the revision and governs those points. Its contract is [`design/runtime-contract.md`](design/runtime-contract.md). Both Controller binaries answer it, and the Go SDK uses it.
- HTTP and gRPC remain correct for human and service APIs and for large bytes on the data plane.

## Layers

Decided by the owner on 1 January 2027, [ADR 008](design/release-gates/ADR-008-layering.md). The orchestration core is always installed. The process management module (BPM, `internal/bpm`) and the AI module (`internal/ai`) are optional.

- A core package does not import a module, and a module does not import the other. A command under `cmd/` composes the parts and may import both. `tests/check_architecture.py` fails otherwise.
- The same check lists, in `tests/architecture.json`, every file that names a table of a module it is not part of. Do not add a file or a table to that list. Remove an entry when it stops being true.
- `internal/bpm` holds human tasks, cases, the review of an incident by two people and the review of an external write. A binary registers it with `bpm.Install`. A store without it opens no `human` node and mounts none of the module's operations. The core offers a module the exported names of `internal/store/module.go`: add to them there, and do not export a store function for one caller elsewhere.
- A flow that must stop for an answer without BPM uses a `wait` node with `reply`. Its one entry is `ReplyWait` in `internal/store/replies.go`. Do not add a second way to answer a wait, and do not let a request name its actor or role.
- What one operator may do to an incident is `IncidentPolicy` in `internal/store/module.go`. A policy can only refuse. Do not move into it the rules of ADR 008 section 5 that the core keeps: no close by one operator in a scope with a `wf.incident_policy` row, beside a proposal, or while the history shows a compensation outstanding.
- `tests/layers/core` is the gate of phase 3a on a composition that links neither module. Import no module there, in a test file either: the architecture check reads `layers.alone` in `tests/architecture.json`.
- `cmd/control` has two builds. The default registers BPM. With the Go build tag `core` it is the core alone, the image `core`. Only `compose.go` and `compose_core.go` may differ between them, and a test file of that package imports no module. After a change there, run `go vet -tags core ./cmd/control` and `go test -tags core ./cmd/control` as well: the plain commands do not compile the second build. `tests/staging/deployed.py` starts its cell on the core alone and then adds BPM.
- `internal/ai` does not exist yet. Agent turns are still in `internal/store` (item 39).

## Engineering loop

- Use Go 1.24-compatible source with a maintained toolchain, standard library HTTP, pgx/v5, nats.go JetStream and an offline draft-2020-12 validator. Keep one module. Do not import Camunda, Flowable, Temporal or n8n as an execution kernel.
- Implement a vertical slice including durable behavior and observable failure. Use an injected clock, generated IDs and repeatable fixtures. Keep outbound network and live credentials disabled in tests.
- Run `gofmt` on changed Go files, `go vet ./...`, `go test -race ./...`, `python tests/verify.py` and `python3 tests/check_docs.py`. Run migrations and integration tests against ephemeral PostgreSQL and a real JetStream. Use the fixture ERP only.
- Without GitHub Actions, `python3 -B tests/ci_local.py` runs what the workflow runs, on one machine. It reads the commands and suites from `.github/workflows/verify.yml` and fails on any skipped test. Its last line and `summary.txt` are the result to quote in the pull request.
- When a phase ends, run `python3 -B tests/mutation.py run` and each long run of `tests/phase_end.sh`, one at a time on an otherwise idle machine. The first breaks each check listed in `tests/mutants.json` and requires a named test to turn red. A change that adds a tenant, lease, evidence or signature check adds its mutant in the same pull request.
- Do not replace database and broker tests with mocks. A missing dependency means that check is unverified. Report its exact name. Never mark a production release ready based on the bundle verifier.
- Preserve unrelated edits. Record evidence with issue ID, changed interfaces, checks, observed results, gaps and a runnable reproduction. Keep synthetic evidence separate from measured data.
- When a change closes or opens a gap against the specification, update [implementation status](docs/implementation-status.md) in the same pull request. A release record must say which specification section it implements, or that it extends the `wf/v1` line only.

## Non-negotiable behavior

No worker database credentials, dynamic shell evaluation, ambient tenant access, secret payload logging, user-selected actor, unbounded cycle, automatic replay of unknown writes or in-memory authority for a long wait. All mutations use scoped identities. Runtime effects must remain fenced even if an author removes a node. For ambiguous data stop the affected transition and return a typed incident. Human signatures and external receipts cannot be fabricated.
