# Acceptance oracle index

Each row in scenarios.json supplies a prerequisite, intervention, required observation and forbidden outcome. Use profiles.json and the independent checker contract in verifier.md. T scenarios retain their original IDs. D01–D20 map to C173–C192. Historical V42 labels in the decision register use the original reviewer prefixes.

For the fork compare the final canonical value {"echo":{"text":"Tessora"},"count":{"count":7}} across both interleavings. Hold a run row while renewing in another connection. Neither history sequence nor run version can change. Renew at second 20 and replay at 40. The lease expires at 80, subject to all earlier cutoffs. Require ongoing valid session advertisements. Treat history-loss-exhausted.json as a separate last-attempt fixture.

For the 48-hour steady-state test take samples at hours 0, 24, 25, 36 and 48. Exclude held rows explicitly and prove the count bound in operations.md. Submit a closed attempt key after purge, a changed current sequence and a valid next sequence. Only the last may advance. Preserve a non-heartbeat tombstone and one active hold throughout.

Collect generation and admissionGeneration independently. When a replica-only update is followed by a credential change, the former must preserve admission and the latter must block old credentials even on a dropped hint. Recovery requires fresh trust, matching deployment and a report at or above the new floor.


C207–C213 require recovery.md. C214–C216 require simulation.md. C217–C218 require maintenance.md and 007. Require zero accepted worker results for delayed and crash adoption, exactly one RecoveryAccepted, no second dispatch and one graph exit. In the automatic trace require zero human commands, one system resolution, one ordinary accepted result and zero adoptions.

## Errata 1

C219–C223 use the parity and diagnostic tables in docs/contract-integrity.md. C224–C225 use the isolated lookup probes and two-connection protocol. C226 expects two OPEN → CLAIMED → RESOLVED incident cycles, one for each incident ID. Verify version 1, 2, 3 independently. Require one automatic resolution, one human adoption, two human commands, one provider write, one commit, one lookup, zero ResultAccepted and exactly one exit. Reject substitution of inc1 evidence for inc2. C227 compares the prior frozen catalog before invoking any reducer.
