# Historical record only

# Runtime engineering and conformance gates

The 0.4.2 design is complete for review. Implementation, test tooling and repository migration are separate tasks. Retain the K tickets as logical kernel dependencies. Exercise the worker operations through their canonical command types in K03, then use X02 to bind them to NATS before any native deployment. X05 and X06 are optional independent gates. Neither blocks business and agent specification work.

| Ticket | Entry and delivery | Required evidence |
|---|---|---|
| X01 | K01 and K02. Verify manifest signature, runtime enrollment, controller permission and journal DDL | Denied cross-scope lookup, manifest substitution, invalid handler and repeated reservation |
| X02 | X01 and K03. Bind all 16 RPC operations, desired/observed state and cancellation delivery | Broker subject isolation, duplicate receipt, out-of-order generation, no responder and lost ACK |
| X03 | X02. Implement local HTTP and gRPC parity and invocation supervision | Same input, terminal result and cancellation semantics in both transports |
| X04 | X03. Certify Kubernetes and standalone profiles separately | Crash matrix, UDS isolation, no worker signing authority, memory, latency and staged throughput |
| X05 | X04. Restricted Conductor polling facade | Pinned real client, request capture with secrets removed, loss and duplicate tests, unsupported calls denied |
| X06 | X04. Temporal connector | Pinned native Service and SDK, one Activity execution, timeout reconciliation, cancellation, preview isolation |

## Static verification procedure

Follow acceptance/verifier.md for all 91 controls and unchanged 0.4.1 workflow fixtures. Check four OpenAPI documents. Only the control and gateway APIs share the HTTP error registry. Check local and polling adapter status codes against their own documents. Resolve NATS operation pointers into the core API or standalone schemas. Check signed RPC request, correlated reply and manifest separately from the inherited signed fixtures. Compile local.proto to a descriptor. Require four methods and one status disposition per response. Validate all five SQL files in one transaction and enforce forced RLS on every base table.

## Dynamic verification procedure

Execute C109–C132 and the relevant C159–C172 cases in isolated environments. Use real broker credentials, independent logins and a fixed clock. At every external boundary inject loss before commit, after commit and before the caller observes success. Capture authoritative epoch, journal phase, desired generation, observed time, remote identity, delivery count, result digest, invocation count and any stale evidence. Redact identities and omit credentials from shared traces. Assert the state after restart and again after the deduplication window. Keep a failed or unavailable profile disabled.

For a compatibility claim publish the tested matrix, client configuration diff and required wrappers. Include exact SDK and server build, profile, allowed task types, restrictions, negative cases, evidence digest and approval date. Label preview results separately. A static fixture is insufficient to advertise compatibility.
