# Protected write conformance and recovery

## Architectural boundary

K05 exercises the generic protected path in an isolated namespace with an offline issuer and a persistent fake adapter. It must work after removing applications. The two current workflow sources serve different proof obligations. The fork checks independent scheduling. Publication checks admission through confirmed output and ambiguous recovery. No new interpreter node, grant format, history version or worker transport is introduced. Real provider credentials and network egress are forbidden in this profile.

```mermaid
flowchart TD
    A[Source and type registry] --> B[Compiler]
    C[Verified extension] --> B
    B --> D[Signed release]
    D --> E[Claim and fenced grant]
    E --> F[Effect service]
    G[Signed approval and assertion] --> F
    F --> H[Fake provider]
    H --> I{Reply observed}
    I -->|Yes| J[Confirmation]
    I -->|No| K[Lookup original key]
    K --> J
    J --> L[Import consecutive versions]
    L --> M[Promote accepted output]
```

## Compile and admit

Use examples/publish.yaml, publish-types.json and the publish@1.0.0 entry in catalog.json. Parse the source using the same strict loader as fork.yaml. Reject missing ports and ambiguous values. Bind inputs.payload to the single typed payload port. Its value is the full object validated by the extension input schema. Project that object, without a payload wrapper, into effect-begin.arguments. The result port publication has type Token. Verify the complete output against output-schema.json. The grant reference is control metadata. Do not pass the grant to application code.

Only in the isolated k05_fixture profile may inputs.grant identify a synthetic authorization installed by the test harness. It is an opaque reference to the signed approval and preverified assertion. It cannot create authority. Resolve g1 against immutable preloaded evidence and the exact run. The evidence labels check and review designate external fixture issuers' steps, not executable nodes of this workflow. Production rejects this test path and these issuers. There is exactly one authorized consumer. Reuse by a second task fails publication. No business inbox or human runtime is enabled.

Rebuild the three levels and outputTypes in publish-ir. The capability digest is H(publish-capability). The interface includes H(publish-types) as defined in distributed.md. The release binds source, IR, types, image, effective limits and all administrative inputs. Its policies map contains exactly the extension-backed invocation IDs. For publish it is {"publish": H(extension-manifest)}. The extension names its policy by H(policy), equal to the capability policy. Pure fork has an empty policies map. Never infer a missing extension pin from registry defaults. A valid signature over a missing pin fails semantic publication at /payload/policies/publish.

Use publish-manifest, publish-set, publish-deployment, publish-enrollment, publish-register, publish-session, publish-desired, publish-observed and publish-advertise for the publishing pool. Registration initially returns sequence zero. The session fixture is the post-advertise view at one. The publish offer is nested in publish-register. Do not use the count pool's protocol selection for this session. Deliver publish-work, bind its dispatch dp to epoch one and session sp and return publish-claim containing the exact signed publish-grant. Verify publish-begin-rpc against the full signed-task-grant schema and BeginRequest. Check the operation path, manifest, grant, task and epoch before entering the ledger. The separately named work, result and task-grant examples remain isolated count controls.

## Deterministic test inputs

Each publication history starts from a fresh store and virtual UTC at 2026-12-19T00:00:00Z. Never concatenate alternatives. Load publish-inputs, resource-precondition, assertion, signed-approval, policy and the activated fixture wait. The issuer binds article1 at revision 3 to H(["article1",3,"ready"]). Derive subject from contentRef and unit from the literal edition followed by the decimal version. Resolve authority and action from the pinned extension. Attach its digest and the binding and derive argumentsDigest from the unwrapped payload. H uses canonical typed JSON, never raw YAML bytes. Follow effects.md for the exact operation, assertion and approval preimages. Approval needs the verified assertion envelope, policy and expiry in addition to the source inputs. It cannot be derived from the workflow text alone. Verify target and evidence before consuming the grant.

The fake provider stores operationKey, intentDigest, output and receipt independently of the kernel. Its first accepted request stores publication pub1 and receipt-001. A lookup returns those same bytes. An operation with changed intent is rejected. Its write counter increments only on creation. Provider write attempts must also be counted so a hidden resend cannot pass merely through provider deduplication. The effect service never returns a reusable dispatch permit on receipt replay.

## History interpretation

| Trace | Intervention | Required outcome |
|---|---|---|
| history-publish-success | Persist reservation and dispatch at second 1. Accept reply at 2. | PENDING, EXECUTING, CONFIRMED at versions 1–3. One send, no lookup, one output. |
| history-publish-lost | Provider commits, then the adapter reports an ambiguous connection loss at second 2. | UNKNOWN opens an incident. RECONCILING at 3 looks up the same key. CONFIRMED v5 at 4. Dana claims then resolves the cleared blocker before output. One send and one lookup. |
| history-publish-stale | Publish revision 4 after claim and before begin. | 409 precondition_failed, policy_denied blocker, no reservation, no dispatch. |
| history-publish-revoked | Revoke the approval issuer before begin while keeping the worker session valid. | Deny permission, permission_revoked blocker, no provider call. |

A reported connection loss is distinct from the no-evidence timeout sweeper. An unchanged EXECUTING row with no report must still follow execute_by. A known ambiguous disposition can be reported earlier. Import one EffectObserved per committed ledger version with no gaps. Only one of them may be CONFIRMED. The success confirmation is v3, the recovered confirmation is v5. Each projection omits recordedAt. The open incident blocks promotion even though the authorized attempt is still live. Recovery after an actual epoch fence cannot use that old attempt to advance.

For both successful traces ResultAccepted.content is H(the complete signed publish-result), TaskSucceeded.output and RunCompleted.output are H(publish-output). Require exactly one exit token. Test the provider ledger, receipt count, authority consumption and graph advancement separately. A graph trace does not prove how many calls crossed a network.

For the fork, the two original interleavings demonstrate a successful join. The five retry and failure baselines cover permanent failure, exhausted results, terminal ownership loss, transient recovery and lease loss with budget. Four additional traces cover cancellation of both active branches, suspend and resume before dispatch, replacement after expiry and a completed sibling with a blocked join. For replacement, inject an old-session proposal after the second claim and require zero new graph events from it. For partial failure, replay the completed sibling's result and require no change to the blocked join. These interventions are external test inputs and are intentionally absent from the accepted history.

## Distinguishing commit loss from process loss

C194 replays the two live-session success alternatives. C188 additionally terminates the Runtime after the provider commits. For that fault inject a separate ledger lookup by the authorized recovery service, preserve the original business key, and retain the confirmed output as evidence. A new Runtime must register anew. Reject any old result on a closed session. If the original proposal already reached RESULT_PENDING, the kernel can finish the committed proposal after consecutive imports and normal guards. If the process died before proposal persistence, block graph promotion until the separate authorized recovery decision binds the confirmed output. Do not invent a new worker result, implicitly grant a new epoch, or silently advance the run. The C188 output count is one after approved recovery and zero before it. C188 remains a dynamic test, not a claim that a static trace demonstrates a crash.


## Frozen core addendum

The original lost trace runs with manual-policy.json. Add history-publish-auto, history-publish-delayed and history-publish-crash under simulation.md. A static crash history specifies the expected acceptance sequence for C188. The actual process kill, restart, stale rejection and provider counters still require separate live evidence.

## Post-resolution loss

All seven original publication traces remain unchanged. The eighth, history-publish-post-auto-loss, covers C226. Compare the two incident cycles, original effect digest and the final output with history-publish-auto and history-publish-crash. At seq 13 inc1 is RESOLVED. At seq 14 block with execution_lost and loss cause session_expired. Open inc2 at 15. Require a fresh claim and evidence before adoption at seq 20. No worker result can be synthesized.
