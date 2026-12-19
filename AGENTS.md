# Implementation instructions for coding agents

Build Tessora, a native Go workflow platform, in this repository. The initial tree is a design baseline. Start at the first unverified issue in design/backlog.md. Work in dependency order. If the user requests a bounded slice, honor that scope. Read README.md, the issue, its referenced chapters, contracts and tests before changing code. Do not require a product decision where a baseline default exists.

## Order of authority
1. Current explicit owner decisions and the rules protecting tenant boundaries, transaction evidence and payment safety.
2. The transition and consistency invariants in chapters 7–15. A conflict involving a financial write must fail closed.
3. Versioned JSON contracts for field names and wire shapes, then examples and tests. M1 graph profile is the starting subset. Chapter 22 describes M1 plus extensions.
4. A deliberate incompatible change requires a new major profile, a migration path, an ADR and tests for old runs. Do not loosen a test to hide a conflict.

## First working session
Run `python tests/verify.py` from this root using Python 3.11+, PyYAML 6 and jsonschema 4. Start K01. Initialize a Go module using the checkout's existing module path or `example.com/tessora` for an unbound local checkout. Use Go 1.24-compatible source with a maintained toolchain, standard library HTTP, pgx/v5, nats.go JetStream and an offline draft-2020-12 validator. Commit module checksums. Do not import Camunda, Flowable, Temporal or n8n as an execution kernel.

Build `cmd/tessora`, `cmd/server`, `cmd/worker`, `internal/{kernel,compiler,store,policy,transport,registry}` and `sdk/go` as the corresponding stories require. Keep one module initially. The first acceptance command is `go run ./cmd/tessora validate examples/fork.yaml`. It must resolve both manifests from examples, return zero, and reject missing branches and unknown ports with source paths. Keep unsupported node kinds explicit. Do not claim procurement support until M2.

## Engineering loop
- Implement a vertical slice including durable behavior and observable failure. Use an injected clock, generated IDs and repeatable fixtures. Keep outbound network and live credentials disabled in tests.
- Run `gofmt` on changed Go files, `go vet ./...`, `go test -race ./...` and the offline verifier. From K03 run migrations and integration tests against ephemeral PostgreSQL. From K04 add JetStream and process restarts. Use the fixture ERP only.
- Do not replace database and broker tests with mocks. A missing dependency means that check is unverified. Report its exact name. Never mark a production release ready based on the bundle verifier.
- Preserve unrelated edits. Update the backlog evidence record with issue ID, changed interfaces, checks, observed results, gaps and next unblocked issue. Include a runnable reproduction. Keep synthetic evidence separate from measured data.

## Non-negotiable behavior
No worker database credentials, dynamic shell evaluation, ambient tenant access, secret payload logging, user-selected actor, unbounded cycle, automatic replay of unknown writes or in-memory authority for a long wait. All mutations use scoped identities. Runtime effects must remain fenced even if an author removes a node. For ambiguous data stop the affected transition and return a typed incident. Human signatures and external receipts cannot be fabricated.
