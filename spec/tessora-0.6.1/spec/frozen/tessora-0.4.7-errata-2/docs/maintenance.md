# Retention, maintenance and issuer resilience

## Targeted holds

Map retention-hold.target.type and id to target_type and target_id. Tenant and namespace come from verified context. Validate the target exists within the scope before inserting any order. Only the issuer may place or release an order after checking policy and a signed evidence digest. Treat classes as a nonempty set. No wildcard or implicit scope expansion. A client proposing a routine hold should select business, execution, command and artifact. Heartbeat must be selected explicitly. A namespace hold must name its own namespace. A release applies only to its own ID. Preserve all other holds.

| Target | Relationship and behavior |
|---|---|
| namespace | All records of explicitly selected classes within the scoped namespace |
| case | Case records and all descendant runs, tasks, effects and referenced artifacts |
| run | This run and descendants bound by recorded lineage |
| task | All epochs of that scoped task and its associated evidence |
| effect | The specific external operation and referenced proof |
| artifact | All retained revisions of the identified artifact and their references |

Derive relationships from authoritative state before mutation. The kernel stores all applicable opaque tokens such as case/c and run/r in receipts.retention_targets in the same transaction as insert. These tags and retention_class are immutable to service roles. Derive the class from replay policy and owner. Explicitly classify business receipts as business, operational graph evidence as execution, artifact receipts as artifact and remaining durable commands as command. Empty arrays are valid only for true scope-only commands. Deny insertion if required associations cannot be resolved. The SQL redaction guard matches the namespace or a stored target and class. The trusted mapper must verify completeness. Backends archiving history, business evidence or blobs must independently evaluate these same target rules. A shared object is collectible only after the final protected reference is released and ordinary retention has expired. Re-evaluate every live reference at collection, including cross-run consumers. Do not expose other consumers to the requesting actor.

A renewal's task, run and case are derived by the tag_pulse trigger. Advertise and observe are session-level, with no case relationship. They match only namespace heartbeat holds. Reject effect or artifact heartbeat orders. A hold placed after a cutoff but before a batch lock still applies. Release cannot resurrect deleted data. Use the shared/exclusive retention lock described in operations.md and a fresh statement snapshot after acquisition. Audit exceptions without logging payloads.

## Least-privilege cleanup

Use a separate authenticated login for tessora_retention. Resolve the highest scope_directory revision for each tenant and namespace assigned to session_user, then check enabled. Never filter disabled rows before choosing the highest revision. Do not impersonate an assignee by SET ROLE. Append a directory_audit scan referencing the selected revision, set verified transaction-local app.tenant and app.ns and acquire the scoped cleanup lock. Recheck current assignment for every batch. A newly disabled assignment must prevent the next batch. No use of migration credentials.

The parent grants SELECT on all seven primary-key columns and DELETE. A restrictive policy filters both candidate selection and deletion by assignment, expiry and matching hold. Read no body, credential, report, response or physical row identifier. The exact statement in acceptance/retention-batch.sql selects at most 5,000 keys ordered by received and the remaining primary key. Commit, measure the affected count and repeat with a new snapshot. Serialize cleaners per assigned scope. Restart at the oldest eligible key, never advance a permanent time cursor past a held row. A zero batch ends a scan. A failed batch rolls back and reselects. Verify a held row ahead of 5,001 eligible rows produces 5,000, 1 and 0 while preserving the held row.

## Partition lifecycle

At installation 006 creates disjoint half-open UTC day partitions from day −3 through day +90 inclusive. The reference date is the database's UTC date at installation. Every child has forced RLS and no service grants. Only parent access is allowed. No default partition. A restricted deployment maintenance job runs at least every 30 days using the schema owner's isolated migration channel. No runtime login receives DDL or ownership rights. The job accepts only the fixed pulses parent and computed dates. Under one maintenance lock provision through UTC today +90. Validate existing bounds, attached parent, indexes, effective permissions and forced RLS before skipping an existing leaf. Abort and alert on ambiguity. Rerunning the same plan must be harmless. Never detach populated partitions.

Every hour compare the actual contiguous horizon to database UTC, including tomorrow's boundary. Alert below 30 full future days and page below two. At critical coverage stop admitting work whose maximum lifetime extends beyond verified coverage. Maintain control-plane recovery and existing pulse writes where covered. With an uncovered current timestamp refuse any mutation requiring that pulse. Do not advance a watermark or lease without its detail. Restore partitions through the maintenance channel, verify a scoped canary and resume gradually. Record the gap, affected leases and recovery outcome. Retire only empty, verified historical leaves under the maintenance lock.

Budget for the 94 bootstrap leaves, growth during monthly rotation, head rows per session and task epoch, active holds, audit records and backup copies separately from the 24-hour sliding detail. Monitor oldest eligible row, last successful batch, blocked bytes by class, uncovered days and queue age. Split metrics by bounded environment and component. Keep identifiers in restricted traces.

## Credential lifetime and outages

The example credential-policy is a proposed availability profile. Require a redundant issuer with an independent revocation channel. Target 99.95% monthly issuance availability and uninterrupted renewal for a 600-second issuer-only outage affecting previously healthy sessions. New enrollment may remain unavailable. No availability percentage alone bounds outage length.

Use a 1,800-second lifetime only where early revocation is enforceable. Schedule the first rotation at a uniformly jittered age from 720 to 900 seconds per credential. The worst healthy residual lifetime at the latest first attempt is 900 seconds. Require lifetime minus latest rotation age ≥ outage budget + recovery spread + clock margin, here 900 ≥ 600 + 120 + 30. This holds for a previously healthy rotation schedule. An already overdue identity has no such guarantee. The guard margin is separate from the two-second RPC skew rule.

On issuer timeout enter degraded mode and stop new claims. Preserve a proven live binding for renew, completion and evidence only, subject to all session, grant, broker, resource and task cutoffs. Continue normal 15-second advertisements and observations with empty availability and 20-second renewal under current credentials. Never extend the 45-second session from a failed advertisement. Stop new claims unconditionally within 180 seconds of credential expiry. Retry issuer access with full jitter, a 1-second base and 30-second cap. Explicit rejection, revocation, unavailable revocation evidence or expiry fences immediately. No grace permits an expired credential. A simultaneous broker outage is outside the issuer-only target.

On recovery distribute attempts across a 120-second window, bounded by remaining safe validity. Limit the issuer queue by approved capacity, reserve renewal capacity before new enrollment and meter resumed pulls. Verify peer identity and current revision, reconnect, sync and prove readiness before accepting new claims. Permit at most 15 seconds of same-session overlap with a single pull owner. Reject late replies from retired credentials. Measure renewal success, expiry count, queue age, reconnect rate, revocation delay and provider duplicates. Test 600 seconds, over-budget expiry, mid-outage revocation and simultaneous restart separately. Never advertise compliance from arithmetic alone.


## Hold placement and cleanup serialization

Apply 007 after 006. Use one retention advisory key H(["retention",tenant,namespace]) with the two-word conversion in operations.md for all target types. The issuer takes exclusive mode for placement and release. Redaction, artifact disposal and each cleanup batch take shared mode. Take the key in a separate statement under READ COMMITTED, then acquire a fresh statement snapshot. Keep the transaction open through mutation and audit commit. Never perform the eligibility scan before acquiring this lock. Abort on lock timeout, retry with the original command identity and a fresh snapshot. A cleanup worker never takes graph locks.

Check caller authority first. Verify each target exists in the same tenant and namespace. Namespace ID must equal ns. Generated columns reference the case, run, task or effect directly. For an artifact map target.anchorRevision to anchor_revision and require an existing scoped ID and revision. This proves existence at placement. Protection follows the artifact ID across all revisions. Prohibit the anchor field for other types. Use explicit INSERT column names. Keep referenced identity rows as minimal tombstones even after release. Remove retained payloads only under the independent retention policy. Foreign keys prevent physical removal of referenced identities.

Missing scoped references abort with 23503, invalid class or anchor shape with 23514. Never report an active hold after failure. Map foreign-only and unknown identifiers to the same invisible resource response. Scope and signed evidence verification remain issuer duties. The lock protocol is mandatory for every writer. Foreign keys alone cannot prevent snapshot races.

| First transaction to commit | Required second transaction |
|---|---|
| Place hold | Cleanup rescans and skips matching rows. Redaction must fail for protected bytes |
| Cleanup or redaction | Issuer records coverage from placement, reports earlier loss or unknown coverage from audit evidence and never claims retroactive preservation |
| Release | Cleanup rechecks other holds and expiry before deleting |
| First transaction rolls back | Recompute eligibility from committed state only |

Use two independent connections for C218. Pause the first after taking its lock, assert the second waits, commit or roll back, then inspect remaining bytes, affected rows and audit facts. Repeat with overlapping holds, distinct scopes, existing and absent targets, and an interrupted retry.
