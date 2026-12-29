# Workflow failure recovery 0.34.0

[Architecture issue #15](https://github.com/tessora-dev/tessora/issues/15) asks
whether the same workflow guarantees survive different application failures.
These tests exercise the existing engine. They introduce no production node,
migration, permission, automatic retry or public API. Business decisions and
target-specific operations stay in examples and test adapters.

## Run the three scenarios

From the repository root, use a populated Go module cache, the local Go
toolchain, Docker with the images used by [integration.sh](../../tests/integration.sh),
OpenSSL, Python 3 and a JetStream-capable `nats-server` on PATH.

```sh
sh tests/portability/run.sh
```

The [runner](../../tests/portability/run.sh) clears load selection to run
the race-enabled integration path. It starts disposable PostgreSQL and
SeaweedFS instances. The tests start local JetStream servers. The runner
requires all 15 named leaves exactly once and rejects skips. Redirect stdout
to keep the filtered evidence. A service-free Go run skips this suite.

## Lost external response

[The host test](../../internal/transport/portability_test.go) adds an approved
operation to a completed root. The host has a restricted scheduler login.
The parent retains admin access and the ephemeral signing key. A test-only
JetStream stream delivers a root ID to the first host. A second process
receives the same sequence after the explicit acknowledgement deadline.
The initial host exits without acknowledging. The test requires delivery
counts 1 and 2, an initial ACK floor of 0 and a final floor of 1.

| First process exits | Evidence before settlement | After independent test reconciliation |
| --- | --- | --- |
| 73 after reservation, before Submit | Empty provider directory. Missing lookup leaves the operation escalated. | Atomic seal, zero Submit calls, one signed negative observation, STOPPED |
| 74 after external persistence, before return | One invocation journal entry and one immutable positive fact under the original key | One signed positive observation, SETTLED |

The parent revokes the send grant before restart. Rebuild and both revision
attempts must preserve UNKNOWN_OUTCOME. The conflict alone cannot prove
revocation because the state already prevents resubmission. The separate
promotion test revokes a valid grant while the operation can still start.

An operator escalates. A separate reconciler's revoked session returns 401,
a fresh unauthorized session returns 403, and a different namespace sees 404.
The host performs no lookup for those requests. After access is restored,
the lab registers the provider evidence and signs the exact observation
with a test key. One receipt and one attestation survive a second settlement
attempt. The seal alone cannot settle an operation. See also
[TestEffectSeal](../../internal/transport/effect_series_test.go) for the
provider race with late delivery. A provider without a terminal fact or
atomic seal must leave the outcome unresolved.

## Budget and report recovery

[The agent tests](../../internal/transport/portability_agent_test.go) use
the existing example pack, a synthetic model decision, the AGENTS consumer
and the Python worker. The worker receives only its scoped session and
endpoint. The test hosts share an injected clock.

| Case | Required observation |
| --- | --- |
| held | Exit 75 after claim. At lease expiry a late result and a replacement model claim fail. Both namespace and case keep 1,000 held units each. No usage or tool job. |
| done | Exit 76 after committing the decision. The same command retrieves the receipt. A new key cannot apply it again. One usage row, 320 units and 640 micro-USD, one tool report and one human task. |
| tool | After the model cut, exit 77 after the object write and readback, immediately before the SQL report insert. The object was absent before the attempt. It survives with no report row. Expiry and repeated recovery publish a replacement job. Worker two finishes the same child with identical bytes and one report row. |
| revoked | Revoke the manifest after decision commit. Deny tool claim, leave no tool lease or report, retain one usage charge. |
| exhausted | A 999-unit limit cannot reserve 1,000. No reservation, provider dispatch, child or report. |

The report child supports a repeatable same-key write. Its job was
acknowledged at claim, so recovery uses the expired lease and a new outbox
entry. The test checks both publication markers and the final worker,
without attributing a particular broker sequence to the second worker.
The parent runs recovery after host termination. The model never makes a
live request and the fixture cost is synthetic.

## Conditional promotion and reversal

[The promotion adapter](../../internal/transport/portability_promotion_test.go)
uses temporary target and receipt tables in a separate database session.
Approval binds the plan digest. The plan identifies the environment, old and
new artifact and generation. The adapter checks the original receipt before
undo and commits the target comparison and provider fact together.

| Cases | Decision |
| --- | --- |
| artifact, destination | Reject plan substitution before creating the series. The second environment starts with the same artifact and generation. |
| generation, revoke | A stale generation or revoked grant prevents even a reservation. |
| rollback | A definitive refusal of the next step reverses the first confirmed step. Generation increases on reversal. |
| intervening, aba | A competing write, even one followed by restoring the candidate bytes, fails preflight with ErrEvidence. Reverse remains READY with no reservation. Stop and re-evaluate the plan. |
| race | A competing write after validation defeats the conditional update. A final negative receipt for the reversal requires CORRECTION_REQUIRED. Match the operation key to the reverse reservation because terminal rows carry the next cursor. |

## Evidence boundary

The fault model stops trusted host processes while the database, broker
and object store remain available. INTENTS is a test driver. Target tables
share the database cluster and last for the session. This suite cannot
certify site failover, broker or database restart, an actual release,
production provider behavior, independent human approval or billing.
See the [backlog](../backlog.md) for results and remaining work.
