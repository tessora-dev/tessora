# 0.6 design investigations

These are planning assignments. None changes case-1, interval-1, existing budget semantics, tool cardinality, or any frozen kernel reader. No client can opt in using an unrecognized field. Preserve prior 0.6 work on repository reconciliation, migrations, editing, certification and recovery. Each proposal needs an ADR, independent review, capability negotiation, explicit downgrade rejection, versioned schemas and adversarial histories before adoption.

| ID | Investigation and owner | Entry evidence | Required proof and stop condition |
|---|---|---|---|
| R60-01 | Budget Credit Lease · metering | D52-18 shows sustained shared-parent contention after simpler tuning | Compare identical workloads with and without bounded allocations. Verify used + held + unspent delegated credit never exceeds funding. Fence every lease generation, preserve unresolved spend on partition and reclaim only after reconciliation. Reject double allocation or no material p99 improvement |
| R60-02 | Parallel Tool Batch · agent | Profile representative multi-lookup workloads and token cost | Start with independent read-only operations. Pin ordered proposal IDs, bound fan-out, reserve worst case for the batch, deduplicate child receipts, join in proposal order and recover partial failure without replaying successful calls. Reject protected writes and any ambiguity about cancellation or charge cardinality |
| R60-03 | Multi-column Decision Profile · compiler | Model amount, category, region and risk in one approval table | Define typed predicates, missing values, exact units, priority, overlap and completeness per hit policy. Bound compilation cost. Show deterministic traces at adjacent thresholds and conflict cells, explicit unsupported DMN import diagnostics and unchanged interval-1 replay |

Keep the 0.5.2 defaults until versioned profiles are separately approved. Do not claim general DMN or BPMN compatibility.
