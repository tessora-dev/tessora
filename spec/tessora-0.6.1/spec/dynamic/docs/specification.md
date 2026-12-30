# Plan, boundary and execution protocol

For 0.6.0 apply engineering/docs/execution.md and edition.json first. The five-file installation, scoped delegation tree and preparation rules override earlier deployment assumptions.

## Definitions and modes

H, scope, detached signatures, command receipts, cursor handling, status reasons, journal hashes and queue IDs inherit registry/docs/specification.md. The two additional signing constraints for admission are typ tessora-admission-v1 and a dedicated trusted governance issuer. Validate the payload digest and every referenced record. A signed admission is scoped evidence for the coordinator, never a provider credential or native grant. Recheck time, issuer, policy, head and run generation on every dispatch. An expired admission may be retained for accounting only.

| Mode | Admission and authority | Lifetime |
|---|---|---|
| draft | Editable by creating revisions. Deny execution | Retain source per policy |
| simulation | Stubs only. No model, broker, live tool, charge or remote lookup | Isolated fixture history |
| ephemeral | Automatic only inside existing grants, read or pure, no persistent triggers | One activation per plan, no schedule |
| personal | Owner confirmation and revocable personal delegation | Owner-bound, explicit schedule permission |
| shared | Independent namespace review and approved release | Versioned team ownership |
| managed | Verified release, publisher separation, approved deployment | Managed lifecycle with independent review |
| restricted | Managed rules plus fresh independent approval for each sensitive operation | Single use approval, never unattended protected I/O |

Every source begins as a draft record in SQL regardless of intended execution mode. Changing mode creates a new immutable version. Any valid proposal may use stub-only simulation. Draft and simulation modes cannot obtain live admissions. Treat a request above the authorized risk ceiling as a rejection. Do not silently substitute a more permissive mode. Paid inference to create a plan is a separate already-authorized session outside simulation.

## Authoring and deterministic validation

Authenticate the current human or workload and resolve the acting mandate. Require dynamic.propose or dynamic.revise and registry.compose for every dependency. Enforce actor/author match on new submissions. A later authorized editor becomes the new version's author. Only a live owner mandate permits authoring for someone else. Require normalized exact scope, immutable owner at submission, unique id within scope, version 1 with null parent or exact current parent and next version. No fork under the same id. Store H(plan) over submitted bytes in RFC 8785 form. The requested boundary is content-addressed and the preflight must provide the matching bytes. Source skill requires an exact verified skill digest in an authorized pinned bundle. Human and agent source use null skill unless declared skill-driven.

Resolve bundle payload, capability body and binding body by digest from one approved graph for each node. Require a workflow exposure, exact effect and output schema, unambiguous binding and valid input under its pinned schema. Validate labels and retention before dereferencing input. Reject duplicate node IDs, missing predecessors, self-edges, cycles, unresolved tags and hidden transitive operations. Remove all currently ready nodes per round, sorting each level by UTF-8 node id. Empty ready set with nodes left is invalid. Record levels, required evidence and effective boundary hash. Use the same order for merge and deterministic history, independent of completion order. Parallelize only independently admitted operations up to the stricter concurrency grant. A failure fences dependent steps, records partial effects and reconciles in-flight operations. No implicit rollback.

## Effective boundary and delegated authority

Compute a signed decision from tenant, namespace, authenticated principal, acting service, current delegation chain, workflow release, agent profile, capability, implementation, execution environment and current policy. Deny missing evidence. Intersect permitted capabilities, permissions, effects and destinations. Union explicit prohibitions, required reviews and audit obligations. Empty allowlists deny. Take the most restrictive expiry and minimum numeric ceilings. Schedule and delegation flags require unanimous permission. Take the lowest permitted sensitivity ceiling, but the highest actual label over inputs, prompts, retrievals, intermediate outputs and summaries. A lower actual label requires independent signed reclassification. Compare every selected implementation against the effective boundary again. Boundary.actor must match the enrolled acting identity. The delegated principal remains fixed. A new independent grant is a separate authorization with an explicit lineage edge.

Persist the compiled effective boundary as H(boundary). It must be a subset of both the request and current authority. Reject an overbroad child request before any reservation. A narrowed preflight requiring new evidence returns a new assessment. Admit only against an exact assessment, using its retained requested bytes, after recomputing current policy. A changed hash forces another preflight. A proposal does not confer authority even if it includes a valid old signature.

| Dimension | Enforcement |
|---|---|
| Identity and scope | Check tenant, namespace, owner status, initiator and actor at admission, resume, dispatch and result acceptance |
| Permissions and capability | Check digest-level allowlist, exact required permissions, effect class and registry generation |
| Data and network | Classify before loading. Egress denied except approved logical destinations. Resolve peer and address at gateway, recheck redirects, block unauthorized DNS changes |
| Compute | Enforce CPU millicores, memory MiB, GPU count and concurrency at scheduler and sandbox. Deny deployment without an enforceable resource limit |
| Spend | Bound tokens, microUSD, calls, held sibling reservations and known liabilities. One call is one actual provider request |
| Time and recursion | Use trusted UTC deadline and monotonic elapsed time. Count child activations, transitive depth, plan revisions and bounded concurrency |
| Effects | Immutable target, input, resource version, policy and approval proof. Native grant remains independently necessary |

A credential broker releases only short-lived destination-specific credentials to the authorized gateway. Never copy credentials into a prompt, artifact, child or broker message. Enforce network denial outside the application process. A shared pod network without independently enforceable egress is insufficient for untrusted scripts. Use an isolated sandbox or refuse the operation.

## Admission and transaction protocol

1. Resolve external evidence with no transaction open. Verify trusted signed declarations, current publisher status, input identity, classification and approvals. approval-target binds plan, effective boundary, activation, input, resource version, policy and expiry. Require owner evidence for personal use, publisher evidence for shared and managed releases, independent approver evidence for restricted use or protected effects and destination evidence for foreign work. Bind evidence to the exact subject, scope and target. An approval request suspends work through M2 Human Task. No model assertion, Skill or ordinary Signal satisfies it.
2. For initial admission pick the run ID server-side. For per-step approval after admission bind the concrete run activation. A pre-admission review uses a reserved run ID from the retained assessment, disclosed only through the authorized review record. A protected effect still requires a fresh final approval at its own dispatch. Avoid reserving spend while waiting for people.
3. Request an idempotent Host Case and resolve its case budget under integrity/docs/execution.md. Check current headroom without posting. Recheck scope, owner, ancestors, budget and registry before committing admission. Only the metering authority may reserve a single concrete outbound operation.
4. Commit run, signed admission commitment, initial history, receipt and queue atomically. A plan record uses id H(plan), category plan and content H(plan). A run stream uses H([tenant,namespace,run]), category run and the signed envelope digest as content. Use the activation domains in integrity/docs/execution.md.
5. The dispatcher verifies the signed admission and live boundary at its final fence. Node activation is H([run,generation,node]) within the scoped run. Persist intent, logical operation key and provider evidence before acknowledging delivery. A retry of the same logical work keeps its original operation key across generation changes. Link replacement activations to original intents and never derive another send key to escape an unresolved disposition. Use the inherited M2 tool/model operation keys for real provider calls. For writes require independently authorized effect evidence and reconciliation. Cancel after the final fence treats the operation as potentially sent.
6. Validate returned artifacts and usage independently of the worker. Persist checkpoint, output and immutable lineage references with the matching transition. Unknown calls remain held. Resolve by trusted lookup or independent manual review. Evidence for an old generation may settle spend but cannot advance the new plan. Reject completion with any unresolved descendants.

## Delegation, isolation and external adapters

For dynamic.delegate enforce the parent admission, identity, approved child plan, remaining depth, count, activation and ceiling checks in integrity/docs/execution.md. The result AUTHORIZED is a bounded delegation, never spendable funds.

Compare all cumulative limits when real operations reserve. Only metering may allocate spend. Compute occupancy is enforced independently by the scheduler.

Cross-tenant direct delegation is denied. Cross-namespace delegation requires a shared exposure, separate signed export and recipient authorization, scope-acceptance attestation bound to the source activation, destination, policy, purpose and expiry, plus reclassification clearance if required. The recipient checks its own scope under its own credentials. No SQL transaction spans scopes. Sender reserves first. Recipient deduplicates on parent and activation, admits independently and returns a scoped receipt. A missing response remains pending, never a reason for another execution. Reconcile both sides on cancellation. Revoke either side to fence new work. Do not send a source credential, raw boundary or inaccessible ancestor into the destination.

A2A handoff and MCP projection use registry review, server identity, correlation and compatibility rules. A remote task is opaque. Preserve external task mapping before polling. A remote request for input becomes a bounded waiting state. Verify terminal evidence against the pinned task and current generation. Reconcile late replies. Treat a changed MCP descriptor as a new quarantined candidate. No compatibility is certified by these fixtures.

## API, lifecycle and recovery

Use dynamic/contracts/openapi.json alongside registry and M2. Every operation requires its advertised dynamic permission plus current resource access. Both means human bearer or workload bearer and verified peer. Binder fields come from authenticated evidence. Do not rely on the request actor alone. Validate envelopes and current permissions before replay. Compare canonical request and expanded path under scope, effective actor and command identity. Persist receipts atomically. Return original result for an authorized exact replay, 409 conflict for key reuse and 409 stale for outdated version. Signed responses do not extend their expiry on replay. Return 410 expired on a fresh attempt using expired evidence. Reuse the registry error precedence and pointers. Scope and visibility checks precede error disclosure.

| Operation | Required check and output |
|---|---|
| propose, read | Authorized author or scoped reader. Return draft identity or exact plan. Restrict private source to authoring reviewers |
| validate, simulate | Require permission to compose every node. Return assessment or stub report. No deployment, real side effect, model request or durable grant |
| revise | Require current parent digest and expected plan version. Store child at version+1. Fence active predecessor under the same barrier. Never overwrite old bytes |
| admit | Expected plan version, authenticated mandate for the owner, complete evidence, current boundary, budget and approved mode. Return signed evidence only |
| status, lineage | Assigned user or purpose-bound investigator. Return current run or visible direct lineage edge. Protect private parent as null with truncated true. Require separate investigator access to follow the edge |
| control | Human owner or delegated operator with fresh MFA and current expected run version. Ownership and resume need independent policy approval |
| delegate | Authenticated controller only. Enforce the complete chain, current budget and receipt uniqueness. Agent output is a proposal only |

History seq is run version and lastSeq. Plan version is independent. Genesis DRAFT is a separate immutable plan stream. A fresh admitted run starts ADMITTED at generation 1. The DDL guards transitions. RUNNING can self-transition for checkpoints. WAITING releases execution slots without waiving outstanding obligations. Pause, fence, begin cancellation and resume from pause each increment generation. Same-generation continuation from a wait requires fresh authority. A terminal state is immutable. Ordinary stop uses CANCELLING, followed by CANCELLED only after all obligations resolve. FENCED may cancel or fail after reconciliation. Cancellation is an intent, never a claim that an external action was reversed.

Transfer requires a distinct eligible owner and signed acceptance. Fence the predecessor and retain the ownership evidence with the immutable successor. Resume from PAUSED requires a fresh admission for the same run and generation advance. Keep the original admission commitment. Schedule actions are not run controls.

Schedules are independent plan aggregates governed by integrity/docs/operations.md. A completed run cannot disable the next eligible tick.

Each replan consumes one unit of the ancestor replan budget. Revalidate transitive capability pins, full input classification, human approval and existing spending. Never adopt committed writes as new requests. A replacement must reference prior effect dispositions, carry forward spend and unresolved reservations, and fence the old execution before new admission. Default to blocking replacement until ambiguous operations are resolved. Compensation is a new authorized business action. Keep the old history available for replay with no live outbound requests.

Persist protected input, trace, principal, actor, owner, parent admission, boundary, approval, plan, grant, budget, provider, case and output references with every relevant transition. Trace parent and child spans across boundaries with redaction. Metrics use bounded labels for mode, state, outcome, queue and region. Measure admission latency, blocked work age, descendant count, held spend, stale completions, denied delegations and revocation latency. Alert immediately on any post-fence unauthorized send, duplicate settlement or lost lineage. On recovery enumerate authorized scope heads, compare heads and receipts, reconstruct active schedules and allocations, repair unacknowledged intents and restore authority before external I/O. Maintain M2 retention and legal holds. Never log prompts, credentials or hidden reasoning.

## Retained evidence and limits of the reference DDL

Stage plan goals, input, requested boundary and proposal provenance through the scoped content handoff. The requestedBoundary digest is resolved at submission and compared with the preflight object. Store the assessment, proposed run ID, proof of actor mandate and signed evidence under the scoped artifact authority. Recompute on admission. Approval records link the reserved ID through the activation digest. A stale assessment or mismatched proof cannot be used to choose a different run. Use the admission payload digest for the lineage admission reference and the parent delegation link. An initial admission with no parent has parent null. Protect direct child references under independent recipient visibility.

Each immutable transition evidence object commits the associated decision, plan and boundary hashes, retained input and output references, schedule and owner changes, accounting references and approval evidence that apply to the transition. Log operational observations separately from the SQL state stream. A denied attempt need not consume a stream version. Use the scoped audit service to record denials without leaking artifact contents. Queue items are references only. Recheck the committed record before constructing a consumer request. A checkpoint example describes a successful node. For an unknown or unproduced output store H(null) until a new immutable disposition. A DAG with zero nodes is invalid.

The planner handles plan and run state only. Service checks enforce signed content equality, resource arithmetic, evidence, ownership and scheduling conditions. Reproduce a generation transition under the run lock in a real database before approving a deployment. The SQL role tests cannot certify workload identity or sandbox enforcement.
