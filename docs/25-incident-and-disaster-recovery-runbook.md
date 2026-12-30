# Incident and disaster recovery runbook

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [recovery](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/recovery.md), [maintenance](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/maintenance.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

## Contain, diagnose, repair, prove
|Symptom|Operator procedure and exit condition|
|---|---|
|No dispatch|Check admission denials, pending outbox, publisher lease, stream health and eligible image. Restore capacity. Confirm oldest pending age declines.|
|Repeated deliveries|Inspect attempt epoch and effect ledger. Stop the bad image. Replay one pure job under a fresh lease. Verify one successor.|
|Stuck join|Compare expected branch IDs with committed arrivals. Rebuild missing notifications from history. Never synthesize an approval.|
|Expired signer|Revoke assignment, re-resolve authority and notify the new signer. Verify the old action returns conflict or denial.|
|Uncertain external operation|Freeze dependent writes for the operation. Reconcile by provider key and approved digest. Record independent review and one receipt before resuming.|
|Revoked package|Disable new claims, inventory affected locks, approve migration or compensation. Verify no claims for the digest.|

## Regional restore
1. Fence the old writer and block external writes. Record restore epoch and last confirmed transaction. Revoke stale worker credentials.
2. Restore PostgreSQL to a selected point. Restore matching object versions, manifests, keys and policy dependencies. Check every active artifact digest and lock.
3. Start the control plane in reconciliation mode. Rotate epochs, invalidate abandoned leases, quarantine outstanding external effects and compare with provider records **including effects later than the backup**.
4. Rebuild dispatch only for proven safe work. Reconnect event sources using deduplicated event IDs. Validate a synthetic fork, approval and receipt before lifting the write block.

Target RPO of five minutes for platform records and RTO of one hour for read access. External writes remain paused until reconciliation. Run a quarterly isolated restore and retain the measured timeline, exceptions and release sign-off.
