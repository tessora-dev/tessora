# Controlled exception E48 · Bridge v1

## Boundary and rationale

C50-02 demonstrates implementation impossibility. A background workload cannot start a run on the human endpoint. Case creation and cancellation also require human authority there. Errata 2 adds an opt-in admission surface to the kernel. Only the Bridge profile installs 008 after 001–007 in the same empty-store transaction. Never use it as an in-place migration. Keep the original listener, worker ACLs, interpreter, event catalog, effect ledger, seven role groups and authorization matrix unchanged. The default installation has no Bridge. An absent or unrecognized profile blocks bridge-dependent work.

The normative artifacts in this directory form one unit. openapi.json owns the six HTTP operations. authority.json fixes each service permission, status reason and request and response name. Standalone schemas are the source of embedded shapes. acceptance.json maps E48-01 through E48-06 to BR01 through BR06. The parent core-freeze record still describes the inherited Errata 1 semantics. The Bridge release record identifies the corrected distribution and independently pins the new surface. Never use this extension to authorize a worker or model to decide, migrate, claim an incident, issue a grant or execute a provider write.

```mermaid
flowchart TD
    C["Case coordinator"] --> O["Durable intent"]
    O --> B["Bridge workload"]
    I["Independent authorization issuer"] --> B
    B --> A["Kernel Bridge admission"]
    A --> P{"Scope and evidence valid?"}
    P -->|No| D["Deny and audit"]
    P -->|Yes| R["Receipt and ownership lock"]
    R --> K["Existing kernel transaction"]
    K --> E["Audit and durable result"]
```

## Authority and canonical input

Use TLS peer proof, workload access token and an independent signed authorization for every request, including read. Derive service identity from the trusted workload binding. Require its exact permission and a current assignment to the path scope and allowed release. Compare token and peer identities. Check active issuer purpose, audience kernel-bridge, tenant, namespace, service, operation, target run, release, approved input and initiator. A service cannot self-sign. The origin records case ID, revision, node, generation, item, initiating identity and policy commitment. A human, authorized service or registered schedule may initiate. Store the actual actor in the authoritative audit evidence. No human credential is delegated or retained.

The issuer verifies current policy and signs the full payload. For protected starts origin.approval is the digest of independently verified evidence binding the human approver, scoped action, case and input revision, policy, resource precondition and authorized effect. Require both evidence and a separately valid core approval under existing rules. For pure actions use null. A subsequent lifecycle request carries the original evidence reference for lineage. Its authorization derives from current lifecycle permission. Revocation must not prevent a separately authorized operator from fencing unsafe work. The test fixture uses a pure fork.

Use the existing canonical hash H. Detached Ed25519 JWS signs base64url(protected header), a dot and base64url(canonical payload), without padding. Wire form is header..signature. Allow only alg EdDSA and typ tessora-bridge-v1, bound kid and a trusted current public key. Require issued ≤ database UTC < expires, positive lifetime at most 30 seconds. Reject a wrong audience, wrong key purpose, expired proof or invalid signature. Reject a valid proof for another operation or resource. The supplied public key is only a test key. No secret is distributed.

## Identity, ordering and recovery

All paths use POST to carry proof. Read never changes the graph. Compute key = H({tenant,namespace,service,operation,origin,request}) using exactly these six payload fields. For mutations the Idempotency-Key header is the 64 lowercase hex digits without prefix. Store the same key under bridge_commands and the canonical stable preimage digest as request_hash. Fresh signatures may change nonce, issuer proof time and signature only after renewed authority. Never mint a new start identity after timeout.

1. Reject malformed bodies before execution. Authenticate, check peer binding, signature and effective permission, then resolve target visibility. Recheck revocation on every replay. Serialize the scoped command and issuer nonce before the existing ordered kernel locks. Use separate advisory domains bridge_command and bridge_nonce. Verify the nonce is new or identifies the identical proof and key. Reusing it for different bytes returns 409 nonce_reuse. Expired identical proofs still fail.
2. For an existing authorized key compare the canonical stable request with the original before accepting a replay. Changed body under an existing key returns 409 key_reuse. Missing or incorrect recomputed key on a fresh request gives 422 origin_mismatch. Return the recorded response on an exact mutation replay before checking the now-advanced version. Reads always recompute visible state. Audit all attempts. Store authenticated proof digests and resolve original evidence from protected retention. Never log tokens. An unauthenticated denial belongs to the edge audit without a trusted scope.
3. Create maps one source case per workload and scope to one existing kernel case identity allocated by the normal case constructor. Use the signed case origin, node entry, item single and generation 1. Core business_key is the hex portion of H([tenant,namespace,service,source case]). Never attach to a case created outside the mapping. A changed creation under the same source fails binding_conflict.
4. Start requires this case mapping. Serialize by scope, service, source case, node, generation and item. Verify request.caseId equals core_case. Match the original immutable release and input commitments and validate ordinary start rules. The service admission substitutes only for the human caller check. Commit the ordinary core start, mapping, nonce, audit, durable receipt and native outbox together. A different key for the same activation conflicts. Record the source case in source_case and the kernel identity in core_case. Store H(origin) on the binding. Allocate an independent run per item.
5. Read and commands require identical ownership, origin hash, path and body run. Resolve through the mapping before exposing state. No cross-workload access. Read returns the frozen RunView projection. Suspend, resume and cancel require distinct permissions and a current expectedVersion. Apply the original legal transition and fencing rules. No command can migrate, bypass suspension or suppress unresolved effects. Return the resulting version and state. The fixture assumes an active run with no unresolved writes, and drain changes version 2 to 3 before resume.
6. If the connection drops after commit, reauthorize and resend the same stable preimage. An unavailable issuer or unresolved binding blocks progression. Preserve mappings and receipts through all recovery obligations. Once retention permits redaction, keep the non-reusable identity tombstone. Never interpret a missing reply as absence of work. Lost revocation checks fail closed.

## Test profile

requests.json and responses.json are indexed by operation. The golden scenarios use separate stores and the public test key. Resolve fixture paths as JSON basename plus RFC 6901 pointer. At each UTC instant issue the indicated request with its derived header, simulated certificate status and policy revocation status. First trace uses KC and run allocators returning kc1 and kr1, completing the suspended drain before second 9. Second trace drops the successful start reply and uses a freshly signed proof at second 35. Third trace fails before resource lookup. The rejected missingOrigin fixture lacks a usable origin but retains a correlation key. For every trace compare canonical history hash, linked previous row hashes and independent counts of committed cases and runs. These are Bridge audit projections only. Do not append them to the kernel journal.

Verify the original human endpoints still reject workload credentials. Mutate each permission, peer, audience, route, signature, input, tenant, expiry and downstream approval separately. Run two transactions against one activation and prove only one durable run and native dispatch exist. An unavailable optional listener is an explicit blocked dependency. The design has no runtime certification.

## Engineering handoff and freeze check

The kernel admission owner maintains BR01–BR06. F11 owns same-transaction installation, foreign keys, role denial, RLS and two-connection serialization. F12 owns route parity, proof mutations, the inherited checks and audit projections. M2 B03 depends on this profile when it reaches invoke. B05 must record the Bridge contract digest with deployment evidence. Store the original archive digest and explicit exception disposition in the release dossier.

Preparation checked all six request and response pairs, the detached example signatures and three audit projections. The optional schema installed after 007 in a temporary PGlite transaction with the original storage probes. The original Errata 1 files are byte-identical except for the README entry point. The five added tables belong to the Bridge profile. No actual workload, endpoint, issuer, concurrent PostgreSQL client or broker ran. BR01–BR06 remain NOT_RUN.
