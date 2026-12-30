# Context, artifacts and lineage

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [transport, artifact access](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md), [delivery](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/delivery.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

Each task receives a minimal projection and a read grant for named artifacts. Store the normalized input digest and the exact source versions used. A downstream worker cannot enumerate the entire execution. The editor uses the same projection rules as the API.

## Scopes and writes
The case owns mutable document heads through compare-and-swap. Input and accepted activity outputs are immutable. An activity sees its ancestors and declared imports. Branch and loop locals are isolated. Under parallelism, only a declared merge can write shared output. Reject overlapping keys unless a reducer is defined. Deduplicate reducer contributions by logical task and sort noncommutative inputs by original index.

## Artifact commit
1. Issue a short-lived upload grant for the attempt and a random staging key. Enforce byte quota, media type and content policy.
2. Check actual length and SHA-256. Mark clean objects available for finalization. Use a versioned object key. A worker never chooses another tenant's destination.
3. Accept the result and insert artifact references and lineage edges in the same database commit. Deny reads until committed. Missing bytes suspend affected consumers.
4. On download recheck policy and issue a short-lived URL or use a proxy for revocable access. Log actor, purpose, object version and decision.

## Collection
Clean uncommitted staging objects after 24 hours and a second ownership check. Mark from active runs, cases, release fixtures, investigations and legal holds. Recheck references under lock before deleting. Keep tombstones for expired objects. Replay reports unavailable inputs. Do not silently replace missing evidence. Operational defaults are 30 days for logs, 7 for sampled traces and 90 for closed synthetic runs. Production finance records require a configured retention policy.
