# Dual-tenant workflow pilot 0.44.0

Run from a clean integration checkout with Git, the project Go toolchain,
Python 3.9+, OpenSSL, Docker, and nats-server on PATH. The CI version of
nats-server is v2.14.1. Docker needs postgres:16-alpine and
chrislusf/seaweedfs:3.96. Use a local Docker context. The pilot binds
ephemeral loopback ports and generates all test identities. No existing
tenant, live token, ERP or external provider is needed.

## Operator rehearsal

1. Record the operator and revision with the change ticket. Confirm
   `git status --short` is empty. Use the defaults
   `TESSORA_PILOT_BATCH=4` and `TESSORA_PILOT_ROUNDS=2`. Run
   `sh tests/pilot044/run.sh`.
2. The command prints a private evidence directory. Require exit zero,
   the explicit TestPilot044 PASS line, and both ok and database_verified
   in summary.json. Each tenant must have 10 maps, 2 reviews, 12 root
   receipts, 32 attempts, 32 outputs and zero residual work, incidents or
   unmatched rows. Expect 2–4 migrations per tenant. Random job IDs affect
   bucket assignments. Two keys force both sides of the split.
3. Recompute from the same directory after the containers exit. Replace
   DIR with the printed path. Require an exact match to summary.json.
   A second operator should repeat step 1 with
   fresh services and record a separate directory, counts and verdict.

```sh
python3 -B tests/pilot044/audit044.py DIR/roots.json 4 2 > DIR/recomputed.json &&
  cmp DIR/recomputed.json DIR/summary.json
TESSORA_PILOT_BATCH=4 TESSORA_PILOT_ROUNDS=25 sh tests/pilot044/run.sh
```

Batch B accepts 2–10, rounds R accepts 1–100. Pass those same numbers
to audit044.py for a custom run. Each tenant starts B × R + 2 maps and
R reviews. Each map requires three ordered results. Each review requires
one echo result, one consumed signal despite duplicate delivery, and an
assigned human decision. The fixtures exercise parallel workflows in the
same workload. The human response is scripted. All service tests run with
the Go race detector and a six-minute test timeout.

## What crosses the boundary

Each tenant has a separate HTTP listener, static test sessions, login
bound to its own tenant and lab namespace, a JetStream process with
separate accounts and an SDK echo worker subprocess. Only the worker's
scoped API and messaging credentials pass through its input pipe. Both
tenants share PostgreSQL and SeaweedFS. The harness provisions releases
and fixtures, runs the relay, results, upgrade and timer loops and observes
state. The procurement pack supplies sample review data only.

Before dispatch, try the other tenant's credentials, job and queued task.
Reject worker starts and owner claims. Check broker restrictions and
database isolation in both directions. Start a seed on the old release,
exercise 30% and 70% routes, roll each back to zero, reject a competing
cutover and restore the split. Both first Map windows must settle before
either cutover proceeds. Route all new starts to the destination and let
the upgrade scheduler move existing eligible roots. Continue with more
mixed rounds. Stop routing, replay every admission for its original
receipt, then reject a fresh routed request.

## Evidence and stop conditions

Keep run.txt, service.log (including the test binary SHA-256), roots.json,
both roots.json.*.json SQL exports and summary.json together. The client
follows upgrade items. Independent read-only transactions use each runtime
login to enumerate chain positions, children, tasks, attempts, outputs
and inbox receipts. Only IDs, state, counts, migration and timing data
are exported. Compare every root and successor, including cardinality.
The client separately checks ordered output and all remaining run states.
Latency is admission to observed completion including deliberate holds.
The per-kind nearest-rank percentiles are diagnostic only.

On failure stop expansion. Preserve the failing directory and exit code,
inspect the first failed check, and use a fresh directory for a rerun.
A missing PASS, missing SQL export or partial summary cannot pass. Normal
exit removes disposable services. After a hard kill identify only this
run's resources before cleanup. Use
`docker ps --no-trunc` and compare creation times, image and loopback
ports to the test window. Rehearsals can overlap. If ownership is
ambiguous, leave the resources in place for operator review. Never retry an unknown external write.

This exercises handlers and scheduler methods directly on one host.
Production OIDC, shared-broker contention, independent human sign-off,
provider settlement, failover and a sustained fairness SLA remain separate
gates. No production configuration or schema change is required.
