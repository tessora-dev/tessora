# ADR 007 · The worker HTTP binding is retired

**Decided by the owner on 31 December 2026: a new major profile, and all four routes
removed.** The owner chose that course from three on that day. The wording of this
record was written by an agent after the decision. It closes owner decision 3 of the
[Runtime contract](../runtime-contract.md#owner-decisions) and the last step of item 2
of the [work list](../worklist.md).

## Context

[ADR 005](ADR-005-worker-runtime-modes.md) puts a Runtime between every worker and the
Controller. The Runtime speaks NATS. Since then the Go SDK claims, renews and reads
input objects through its embedded Runtime, and an agent worker calls a sidecar that
forwards its two commands. No worker in the repository calls the control API.

Four operations of the control API existed only for workers:

| Operation | Route | Group |
|---|---|---|
| `claimWorkerTask` | `POST /v1/namespaces/{namespace}/tasks/{id}/claim` | execution |
| `renewWorkerTask` | `POST /v1/namespaces/{namespace}/tasks/{id}/renew` | execution |
| `claimAgent` | `POST /v1/namespaces/{namespace}/agent/claim` | agent |
| `completeAgent` | `POST /v1/namespaces/{namespace}/agent/complete` | agent |

All four are part of the pinned client contract
[legacy-supported-v2](../../profiles/legacy-supported-v2.json) of
[ADR 002](ADR-002-legacy-api.md). The route check allowed no registered operation to
disappear. Removing them is a deliberate incompatible change.

## Decision

The four operations are retired. No composition mounts them: not the lab server, and
not `cmd/control`. There is no alias, stub, redirect or answer that explains. A request
to one of them finds no handler and gets `404`, with or without credentials.

The deployed control API also stops accepting a worker's certificate. It admitted
`worker-POOL` identities only for the two task routes, and every other operation
refused them with `403`. Now it answers them `401`, like any identity that it does not
know. `GET /worker-ready` of `cmd/control` accepts the canary alone, which was its
only caller.

The store keeps its claim and renewal without a Runtime session. No route calls them.
Tests use them to make an attempt as the retired routes did.

The supported client contract is the new profile
[legacy-supported-v4](../../profiles/legacy-supported-v4.json), document version 4.0.0,
with 39 operations. The number 3 is taken: the documents `core-v3`, `procurement-v3`
and `newchat-v3` are partitions of version 2. The partitions of the new contract are
`core-v4` with 32 operations, `procurement-v4` with 3 and `newchat-v4` with 4. URLs stay
under `/v1`. The 39 operations are unchanged in request, response, headers and security.

These stay as they are, byte for byte:

- [OpenAPI 1.0.0](../../contracts/openapi.json) and its embedded reader. The shapes of
  `claimAgent` and `completeAgent` are still used: they are the bodies of the Runtime
  operations `agent_claim` and `agent_complete`.
- The historical route snapshot `design/phase1/routes.json`.
- The profile `legacy-supported-v2`, its client document and its three partitions. They
  are history. They describe trees up to the commit before this change.

## What the checks prove now

- `python3 tests/parity.py --known` compares the registrations of the current tree with
  the historical snapshot. The two must be equal once the four retired rows are put
  back as the snapshot has them, and those four must be absent from the current tree.
  A fifth absent operation, a retired operation that is mounted again, or any other
  difference fails as before.
- `python3 tests/parity.py --profile legacy-supported-v4` derives the client document
  from OpenAPI 1.0.0 and the profile, and requires a two-way match of its 39 route
  triples and their groups with the current registrations.
- `python3 tests/parity.py --profile legacy-supported-v2` still reproduces the version 2
  document, byte for byte. It matches it against the **snapshot**, and no longer
  against the current registrations, which lack four of its operations.
- `TestRouteParity` probes the staging, minimal and full handlers: 5, 5 and 39 routes.
  It sends each retired command with valid credentials and requires that no pattern
  matches.
- `python3 tests/core_profile.py` reproduces both sets of partitions.

## Migration

A worker moves to the Runtime before the Controller loses the routes. Both paths have
been served side by side since the Controller answers the Runtime protocol.

1. A Go worker is rebuilt with the current SDK. It needs no setting for the control
   API: `Worker` has no such field, and `cmd/pack-worker` does not read
   `TESSORA_PACK_API`.
2. A worker in another language runs beside the sidecar `cmd/runtime` and calls its
   [local REST interface](../runtime-contract.md#local-rest-interface).
3. An agent worker runs beside `runtime -agent NAME` and calls `/v1/agent/claim` and
   `/v1/agent/complete` there. The Python SDK does this.
4. The pool's broker identity needs the permissions of the
   [Runtime contract](../runtime-contract.md#embedded-mode). A worker pod needs no
   route to the API. In `deploy/kubernetes` it has none.
5. Then the Controller is upgraded.

**A worker that is not moved must be stopped before step 5.** If it still reaches the
API, it gets `404` on its next claim. The Go SDK before phase 2 treats `404` on a claim
like a task that is hidden from it and acknowledges the dispatch (`sdk/go/worker.go` at
revision `416a97e`: `status == 409 || status == 404` leads to `msg.Ack()`). The task
then stays `QUEUED` with no message on the broker, and the kernel does not dispatch a
queued task again by itself. Nothing runs twice, and no state is lost, but that task
waits until an operator pauses and resumes its execution, which gives every queued
task of the run a new dispatch. This reading of the old SDK was not run as a test.

In `deploy/kubernetes` a worker pod has no route to the API. There the old SDK's claim
fails in the network, it returns the dispatch to the broker, and a worker that has
been moved takes it.

An agent worker that is not moved gets `404` and stops. It loses nothing: the
Controller pulls the agent queue itself, so no turn leaves the queue for it.

**Runs in flight.** No stored run is converted. An attempt that was claimed over HTTP
before the upgrade keeps its lease until it ends. Its result is taken as before,
because results never travelled over HTTP. It can no longer be renewed, so a task that
needs more than the 60 seconds of one lease is dispatched again when the lease ends,
and a worker's Runtime claims the new dispatch. `TestAttemptClaimedBeforeRetirement`
covers both ends.

**Editions 0.6.2 and 0.6.3.** Their client contract is version 2.
`tests/verify-edition.sh` still compares a candidate's client document with the version
2 bytes, and its route check is the snapshot check above. The current tree does not
serve four operations of those editions. A later edition selects version 4.

To generate a client for the supported contract:

```sh
out=$(mktemp -d)
python3 tests/parity.py --profile legacy-supported-v4 --export-openapi "$out/openapi.json"
python3 -B -m unittest discover -s tests -p test_parity.py
tests/integration.sh -v -run '^TestRouteParity$'
python3 tests/parity.py --known
```

## To revert

Revert the change that removed the handlers and return client selection to version 2.
No database or broker change is needed, in either direction.

## Not verified

`tests/verify-edition.sh` needs the issuer's inputs and was not run for this change.
