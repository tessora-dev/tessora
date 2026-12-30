# Decisions and transaction evidence

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [decision tables](../spec/tessora-0.6.1/spec/docs/decision.md), [conformance](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/conformance.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

The v1 decision format supports unsigned integer intervals, exact string and boolean predicates, UNIQUE and COLLECT. Evaluate only declared inputs, with no clock or remote calls. UNIQUE requires exactly one match. Zero or overlapping matches open an incident. COLLECT deduplicates role IDs in declaration order. Do not evaluate arbitrary expressions copied from external decision files.

## Approval snapshot
Canonicalize case ID, document version IDs, target identity, resource versions, operation, all material parameters including financial amounts, currency and beneficiary where applicable, decision version and policy inputs. Hash with SHA-256. Bind the exact digest to the task and show significant values to the signer. Store the actor, represented principal, authentication evidence, decision ID, timestamp and comment.

Changing an affected field invalidates downstream approvals by lineage. Require a fresh review before performing the protected write. A digest identifies content. A regulated signature scheme needs its own identity, evidence and retention requirements. A rule change has an explicit migration path. Revoked signing authority takes effect immediately.
