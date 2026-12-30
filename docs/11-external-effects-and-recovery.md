# External effects and recovery

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [effects](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/effects.md), [recovery](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/recovery.md), [conformance](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/conformance.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

## Operation identity

Bind an operation key to tenant, namespace, workflow instance, logical step
and approved revision. Persist intent, payload digest and provider reference
before transmission. Keep the key stable across recovery. Block replacement
while the previous outcome is unknown.

## Adapter contract

The provider owns external records. The platform verifies approval and
cancellation before submit. Record the provider receipt before reporting
success. On a lost response, look up the same operation. A timeout or a
missing record alone cannot prove non-execution. Keep unresolved operations
fenced for independent reconciliation. Only definitive evidence, an explicit
provider contract and fresh authorization can permit a replacement.
The [0.14.0 series](../design/stabilization/effects-0.14.0.md) reserves a
key once and forbids resubmission.

## Compensation

Record confirmed reversible steps, then undo in reverse dependency order.
A domain adapter defines prerequisites and irreversibility. Give each undo
a separate key, deadline, audit record and incident route. Stop on uncertainty.
Irreversible changes require a separately authorized correction.
See the [procurement example](../examples/procurement/effect-policy.md).

## What a retry means
Read jobs can retry automatically. Metered generation first checks recorded provider usage. A job with an external write cannot use automatic retries until its effect policy and recovery path pass review. Killing a pod cannot guarantee reversal. For an expired running lease with an external intent, inspect the intent ledger before assigning another attempt.
