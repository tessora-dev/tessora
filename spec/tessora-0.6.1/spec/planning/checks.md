# Historical 0.5.2 record · Release evidence and limitations

The 0.5.2 preparation checks used temporary tools outside the deliverable. All results refer to design artifacts. Production execution, concurrent sessions, migrations, external providers, NATS delivery and the benchmark suite remain NOT_RUN.

| Evidence | Preparation result |
|---|---|
| Frozen source | Parent ZIP digest matched the prior delivery. All 571 frozen members matched the parent byte for byte |
| Shapes | 83 standalone profile schemas and 11 application schemas checked. Positive controls and explicit bindings validated. 49 negative controls checked for expected structural phase only |
| HTTP | OpenAPI 3.1 validated. 30 operation IDs and authority extensions checked, embedded components compared to standalone schemas, request and success examples checked, response reason enums compared |
| History | 21 paired schedules and histories with 437 records. Chain order, canonical digests, previous links and terminal commitments checked |
| Offline evidence | Six signed envelopes verified with the supplied public keys. Digest invariant targets recomputed |
| Database | Empty isolated PGlite store, eight groups, 27 forced-RLS tables. Enumerated effective UPDATE roles for 260 columns. Tested two-scope visibility, enterprise case insertion, contiguous watermarks, delegation and overage accounting. Exercised the last 14 negative probes of the 35-probe suite under role switching |
| Planning | 98 case IDs matched ticket ownership and coverage. T16 owned once. D52 contract paths checked |

A role-switched embedded engine does not establish real login isolation or multi-client scheduling. Effective column grants do not prove service enforcement. No throughput, runtime conformance, independent certification or live side effect is claimed. No executable verifier, application code, migration utility, live credentials or distribution signature is included. SHA256SUMS detects corruption against a trusted manifest.
