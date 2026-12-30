# Conductor and Temporal worker compatibility

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.

## Decision and release criteria

A capability can be backed by existing worker code in three ways. Select exactly one profile per implementation deployment. This edition is a contract proposal. No SDK version or external service has passed an interoperability run. Treat every profile as disabled until its certification record exists. Never claim general protocol compatibility from a matching task name.

| Profile | What can stay unchanged | Required deployment | Explicit exclusions |
|---|---|---|---|
| conductor_v1 | Poller code conforming to the restricted API | Configure private Runtime endpoint, task type and domain | Conductor server, workflow API, event tasks, SDK discovery and unrestricted task updates |
| temporal_workflow_v1 | Existing registered Activity handler and compatible polling worker | Native Temporal Service, connector and a dedicated one-Activity wrapper Workflow Worker | Emulating Temporal Frontend, importing Workflow history or running arbitrary user Workflows |
| temporal_standalone_preview | Activity with a certified standalone feature matrix | Native Temporal Service and supported client, explicit preview opt-in | Implicit upgrade, automatic fallback or a bundled Temporal server |
| http_v1 or grpc_v1 | Domain function after a small adapter | Neither external orchestrator required | Direct connection by unmodified Temporal SDKs |

Only pure deterministic, idempotent handlers with closed input and output objects are eligible for foreign adapters. Require explicit owner approval and verified absence of write credentials. Reject access to effect, protected approval, external writes, non-transferable artifacts, model budget and live secrets. A remote task name never grants a Tessora permission. Never send a Tessora signed grant, identity bearer, broker secret, artifact ticket or full run context across this boundary.

## Conductor polling facade

The adapter serves contracts/conductor.openapi.json locally. It is a server for an existing polling worker, not a poller against another Conductor cluster. It translates pulls to demand for a pinned implementation. Bind each port to a single approved client identity and one manifest. Restrict to loopback in a mutually trusted deployment or use an authenticated local reverse proxy. Validate the configured peer independently of workerid. Do not use any public listener. Clients needing vendor authentication, registration, different response encoding, additional body fields or discovery calls require a certified shim.

1. Resolve taskType and domain exactly. Omitted domain selects the bound domain. Reject mismatches before pulling. Limit batch count to 1–16 and timeout to 0–5000 milliseconds. Stop at the lesser of requested count and free local slots. Return 204 on an empty single poll or 200 and [] on an empty batch. Never claim extra work just to fill a batch.
2. Verify work and win a Tessora claim before exposing task data. Reserve one opaque local taskId per attempt and a scoped workflowInstanceId alias. Persist the pair as remoteRef and remoteRun through call_update before returning IN_PROGRESS. Do not derive identity from business input. Release unclaimed demand on timeout. If a response might have reached a client, never hand out the same invocation to another poller.
3. Map precisely the admitted input object to inputData. Require both IDs and the same authenticated poller. Map COMPLETED.outputData to the locked result. An empty result must be the explicit empty object. Map FAILED to unexpected/internal for investigation. Sanitize free text. Reject IN_PROGRESS updates, callbacks, terminal extensions, embedded logs and unrecognized keys with 422. No foreign retry loop is allowed.
4. Store an idempotent callback receipt keyed by the scoped pair and canonical update hash in the protected Runtime spool. Publish one signed result under a stable message ID. After PubAck return 200 text/plain taskId. Replay the same successful response for identical callbacks after authorization. For altered content return 409. Unknown pairs return 404. A lost receipt after restart requires read-only reconciliation. Do not infer success from the poll response.
5. This minimal polling subset has no task heartbeat or cancel acknowledgement. Admit only handlers whose hard execution limit fits the initial lease less a 10-second margin. Never renew from poll traffic. If the response is lost or cancellation occurs, fence the mapping, supervise worker isolation and reject late updates. A handler needing more time must implement the native protocol or wait for a separately specified extension.

Example mapping uses examples/conductor-manifest.json, conductor-task.json and conductor-update.json. The synthetic count handler counts Unicode scalar values. Its adapter label is count_chars. The default fork fixture has a longer task deadline. For an end-to-end poller test publish a separate release with attemptSeconds 45. The example mapping alone does not authorize the existing fork lock.

## Temporal native connector

Use standalone mode for a connector with a private outbound connection to a real Temporal Service. Resolve the connection identifier in the deployment's approved endpoint inventory. Pin namespace, queue, Activity Type, accepted worker build, SDK versions and data converter, including any codec. Isolate the queue to that approved worker population. The handler must accept one object and return one object without relying on a particular parent Workflow ID, signal, child Workflow or workflow-only context. A custom type or multiple arguments require a signed, versioned mapping outside this profile.

```mermaid
sequenceDiagram
    participant K as Kernel
    participant R as Runtime
    participant T as Temporal Service
    participant W as Activity Worker
    R->>K: Claim and reserve invocation
    R->>K: Persist remote ID
    R->>T: Start one approved execution
    T-->>R: Return handle
    R->>K: Bind native run ID
    W->>T: Poll native task queue
    T-->>W: Deliver Activity
    W->>T: Complete Activity
    R->>T: Read handle result
    R->>K: Submit signed result via JetStream
```

For the baseline profile deploy a separate deterministic wrapper named TessoraSingleActivityV1 on a dedicated control queue. The connector starts exactly this wrapper with approved Activity Type, queue, immutable arguments and remaining deadlines. The wrapper schedules one Activity and returns its terminal result. No workflow-level retry, additional Activities, child Workflows, Continue-As-New or side effects in workflow code. Set Activity maximum attempts to one and verify the effective policy. Set schedule-to-close, start-to-close and outer execution timeout within the Tessora deadline minus a 5-second reporting margin. Reject admission if no positive interval remains. A wrapper Worker is a separate deployment prerequisite. Existing Activity Workers do not have to register the wrapper.

For standalone preview, feature-probe the exact Service and SDK pair at enrollment and require an explicit per-deployment preview flag in the controller approval record. Start a standalone Activity through the native client using the same queue, type, argument and bounded retry rules. Record its Activity ID and run ID. No wrapper is needed. If unavailable, fail the binding before a claim. Do not switch profiles on uncertainty.

For either profile compute remote ID as 'ts-' plus lowercase SHA-256 hex over canonical [tenant, namespace, task, epoch, invocation, implementation]. Persist it before the first start. Set conflict and reuse policies to prevent replacement or a second start for that identity. Reject unsupported guarantees. On start timeout mark UNCERTAIN and query the original identity only. Require matching type, pinned inputs, scope, queue and execution identity before binding the returned run ID. If matching evidence is unavailable, freeze for reconciliation. Never infer absence from an expired retention window. No second execution is allowed after an ambiguous start.

Native task tokens remain inside Temporal. The Runtime checks the exact remote handle every ten seconds and never translates a Temporal heartbeat into a direct Tessora renewal. Renew only while the execution is verifiably current, owned and within its deadlines. A queued remote execution consumes a Tessora slot. A remote progress-enabled task requires a certified progress adapter or is rejected. On cancellation request native cancellation, observe actual termination and separately fence Tessora. Non-cooperative workers may continue. Remote success after fencing is evidence only. On terminal success decode and validate output before publishing once. Map application failures to unexpected/internal unless a separately certified closed mapping exists. Service transport errors during observation leave the call uncertain. Never convert uncertainty into a normal retryable application failure.

## Certification and evidence

The controller must record product distribution and version, client and worker SDK versions, immutable adapter and worker digests, endpoint inventory revision, transport security mode, supported route list, Activity codec and feature probes, service retention, effective timeouts, retry configuration, test evidence digest and approver. Bind the record to the exact manifest digest and environment. A changed component or feature status invalidates certification. Run cases C121–C128 on actual target clients before enabling either foreign profile. Record unsupported operations as explicit refusals.

Primary references consulted for protocol boundaries are listed below. Local restrictions, timeouts and eligibility rules are Tessora design decisions.

- [Conductor OSS workers](https://docs.conductor-oss.org/devguide/concepts/workers.html)
- [Orkes task API](https://orkes.io/content/reference-docs/api/task)
- [Temporal tasks](https://docs.temporal.io/tasks)
- [Temporal Activities](https://docs.temporal.io/activities)
- [Temporal standalone Activity client and handles](https://docs.temporal.io/develop/python/activities/standalone-activities)
- [Temporal retry policies](https://docs.temporal.io/encyclopedia/retry-policies)
- [NATS request and reply](https://docs.nats.io/concepts/request-reply)
- [Kubernetes sidecar containers](https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/)

Use adapter_certifications in 003 as an append-only decision log per scoped worker, manifest and environment. Serialize changes under the scope lock. The latest revision must be approved both at registration and at claim. A revocation immediately stops admission and triggers managed drain. The preview flag must be true only for a tested standalone preview deployment. Never rely on an SDK package name as proof of compatibility.


## Frozen core addendum

A reader for revision 3 must additionally match the execution edition and catalog digest. Fail closed on unknown RecoveryAccepted. Older clients may continue to issue supported human claim and resolve commands but cannot adopt through resolve.

Errata 1 preserves all original runtime pins. The prospective version table in contract-integrity.md applies to every future change. An unknown event catalog cannot be admitted as an errata update.
