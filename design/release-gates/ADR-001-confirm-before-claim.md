# ADR 001 · Confirm before claiming a lost publish

**Accepted by the repository owner on 20 December 2026.** This records the owner's instruction to correct the schedule to confirm before claiming, consistent with the conformance guide. It applies to the local verifier for [Issue 1](https://github.com/tessora-dev/tessora/issues/1) and [PR 9](https://github.com/tessora-dev/tessora/pull/9).

## Context

Frozen `docs/simulation.md` and C215 require explicit step order at the same virtual time. The schedule `acceptance/schedules/history-publish-lost.json` puts the claim first at 4,000 ms. Frozen `docs/conformance.md` and `examples/history-publish-lost.json` put the provider confirmation at event 11 and the claim at event 12. Changing the expected rows would contradict the documented scenario.

## Decision

In the explicitly selected [correction](../../internal/verify/corrections/confirm-before-claim-v1.json), run the provider's `lookupReply` at step 6 and the human's `claimIncident` at step 7. Keep the payload references, clock, event IDs, golden rows and all other steps. Require the exact original schedule, replay discrepancy and counters first. Apply the correction only to a separate in-memory copy. Other ties continue to use the supplied order.

## Consequences

The frozen release gate still reports the strict mismatch as `FAIL` with exit 1. For a completed corrected run, inspect `scheduleCorrection.observation.match` and the reason `strict_mismatch_correction_matched`. Evidence must include two human commands, one provider write, one commit, one lookup and one exit in each observation. Neither the runtime nor the frozen files change. Drop the flag to reproduce strict mode. Reassess this decision only against a separately authenticated edition if the frozen conflict is resolved.
