# F11 | Storage, operations and recovery

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


## Schema boundary

[001-reference.sql](001-reference.sql) is the PostgreSQL physical design for an empty Tessora schema inside a populated database. Review it as a specification. An operator-owned migration wraps it in a transaction. It requires pre-provisioned roles and grants only the listed group privileges. It creates no login credentials. Abort before commit on failed validation. After links to new data exist, preserve it and use a reviewed forward migration. A destructive down migration is prohibited for live evidence.

Scoped references include tenant and namespace. Subject ownership additionally binds authority and subject. Parent deletion is restricted. Actor, run and object IDs use opaque tokens. Cases have a distinct business key. Releases use a pinned digest, outputs one reference per task, history one sequence per run. Effects are the deliberate uniqueness exception across namespaces within a tenant and provider authority. The effects relation stores generic commitments only. Application-specific state belongs to separately installed schemas. Application transitions additionally enforce state and approval policy. DDL alone does not enforce them.

Application roles must be non-owner, non-superuser and lack BYPASSRLS. Set trusted transaction-local app.tenant and app.ns only after authentication. Never offer arbitrary SQL to clients. Missing scope denies access. The dedicated ledger reader exceptions are defined below. A privileged scheduler may enumerate opaque scope IDs through a restricted audited service. Each relay, sweeper and consumer opens a separate scoped transaction with least privilege. Do not pool sessions with residual scope. Deny UPDATE and DELETE on immutable evidence to application roles. The effect service checks subject authority before attempting insertion to avoid leaking cross-namespace uniqueness errors.

For M1 follow the full [six-script storage contract](persistence.md). The following historical dependency list describes the original targets. Worker sessions are now in 002.

| Later migration | Additional keys and invariants before use |
|---|---|
| K02 | Immutable event IDs, versioned body decoders, append-only case events keyed by case and sequence, variables keyed by run and name with version CAS |
| K03 | Attempts by task and epoch, timers by owner/kind/generation, dispatch reservations by dispatch, outbox by event, inbox by producer/message with partial unique accepted task, quarantine by evidence ID, staged artifact by ID and revision |
| K04 | Quota dimensions by scope/window, tenant counter separate, holds by call/scope/dimension, page manifests by run/node/generation/ordinal |
| K05 | Extend the initial evidence relation with provider-indexed lookup and append-only operation attempts by authority/key/version, grants by grant ID and consumed operation, incident escalation and resolution evidence |
| B01–B03 | Signal declarations by release/node, events by source/event ID, assertions with signed digest, human seats by task/revision/seat, delegations, decisions, revision chain and decision table version |
| B04–B05 | Sessions and turns, tool invocations by turn/index, model usage holds, registry versions, independent registry audit and worker identity leases |
| R01 | Snapshot by run/sequence, source and target releases, migration plan digest, mappings and rollback evidence |

Use partial indexes for due tasks, expired leases, pending inbox, unacknowledged outbox, unresolved effects and active subscriptions. Lock hot run state briefly. Benchmark before sharding. No network calls under row locks.

## Data and observability

Follow delivery.md for upload and artifact states, quota and collection deadlines. Store bytes encrypted under tenant-controlled key policy. Rotate wrapping keys without rewriting evidence digests. Erasure follows classification and legal hold review. Retain redacted tombstones where permitted.

| Class | Access and disposition |
|---|---|
| Operational telemetry | Restricted operators, low-cardinality metrics, remove raw payloads, age out by deployment policy |
| Prompts, quotes, decision comments and signal bodies | Authorized case participants, encrypted external references, classification-specific expiry |
| Effect and approval evidence | Reviewer and scoped audit readers, retain through required business horizon and active holds |
| Secrets and private signing keys | Credential service only, never embedded in immutable run history |

Correlate case, release, run, node, task, epoch, session, operation and trace in protected logs. Export OpenTelemetry spans across dispatch and link asynchronous waits. Keep infrastructure health, execution, business timeline, AI use, governance and reviewer views distinct. Page on any UNKNOWN effect. Investigate outbox age above 60 s for five minutes, result lag above 30 s or usage holds older than 15 minutes. These are proposed alerts.

## Recovery and replay

Stop new effects and claims before restoring. Establish a common trusted database checkpoint and note object, stream and provider high-water marks. Revalidate referenced bytes and snapshots. Rebuild projections from verified sequence and versioned decoders. Reject gaps and unsupported upcasts. Fence pre-restore epochs, invalidate stale grants and quarantine unmatched messages. Compare inbox and outbox with restored state before recreating work. Look up provider operations over the entire possible loss interval, including transactions missing from the restored database. Require independently retained provider evidence. If completeness cannot be established, leave protected writes blocked. Reconcile holds and overdue timers. Resume nonprotected work separately and document the decision to reopen writes.

Current-state recovery, historical reconstruction and simulated evaluation have separate semantics. Simulations use an isolated namespace, independent credentials, blocked production egress, redacted immutable fixtures and a virtual clock. Pin, mock, selected-node, from-node and until-node execution require complete predecessor data. Compare ordered causal decisions and sets across independent branches. Report the first divergence. New model evaluation creates new results. Backfill freezes authorized case IDs, release, time range, cost preview, concurrency and reprocessing policy. No production write or live effect may occur.

## Ownership, roles and integrity · V3-B1, S2 and S6

Pre-provision seven distinct NOLOGIN, NOSUPERUSER, NOBYPASSRLS group roles. Their members must not own tables or receive privileges from another group. The 001 reference assumes a dedicated migration owner and trusted scope-setting backend. Only verified identity context may set the transaction-local tenant and namespace. A role with arbitrary SQL or arbitrary setting access is outside this trust boundary. Untrusted clients never connect directly.

| Role | Visibility | Write boundary |
|---|---|---|
| tessora_issuer | Trusted document issuance context | Insert a binding in the authenticated owner scope, never update ownership |
| tessora_effect | Same tenant's authority mappings, ledger and evidence | Insert or transition only under the verified owning namespace |
| tessora_reconcile | Same tenant's authority, ledger and evidence for audited recovery | Read only. Submit proposed evidence through the separately authenticated effect service |
| tessora_kernel | Scoped operational state and append-only evidence | No effect ledger mutations |
| tessora_controller | Scoped configuration and audit | Append assignments, provision immutable sources and adjust drained ceilings and weights |
| tessora_directory | Only assignments to the directory login | Append matching scan audit records |
| tessora_retention | Scoped pulse timestamps and active holds | Expired unheld pulse detail only |
| Ordinary application | No direct effect grants. Existing namespace policy constrains separately approved reads | No direct effect mutation |

The special tenant SELECT policies are additive only for the dedicated groups. The namespace-scoped write policy remains in force. The composite ownership foreign key prevents accidental use of an unrelated scope. Subject issuance is immutable in this release. Foreign and missing ownership fail before any data-dependent write. During recovery the read-only role enumerates one verified tenant at a time and never reports unredacted data to an unauthorized caller.

The task state check follows the runtime vocabulary. All transitions use one explicit timestamp after locks. The run view always includes outcome. The database rejects a completed run without an outcome and any other state with a non-null outcome. Effect identity, normalized intent digest, protected fields and confirmed records are immutable. Column permissions and the integrity trigger independently constrain changes. Each transition increments version by one. Only FAILED → PENDING replaces the grant. Require a new, previously unconsumed grant in the service's consumption ledger. The current grant uniqueness constraint alone does not represent prior grants. The 001 grant tables preserve reservation and consumption history from the first operation.



## Frozen core addendum

For the frozen store include 007-recovery.sql. Recovery decisions, profiles and lookup slots are insert-only for their owning roles. Enforce the scope, actor, order and digest checks in recovery.md inside the transaction.
