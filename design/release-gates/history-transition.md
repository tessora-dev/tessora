# ADR 001 schedule transition

[ADR 001](ADR-001-confirm-before-claim.md) governs one frozen case in the v0.6.1 bundle. Both tools expire for new inputs at the edition boundary. Neither is a release waiver. [ADR 002](ADR-002-legacy-api.md) governs client parity separately.

## Issuer evidence

The [strict summary](../stabilization/evidence/histories.json) links the failed simulation. The [profile report](../stabilization/evidence/profile.json) preserves that control. Its corrected observation agrees with the [diagnostic evidence](evidence/1819306a0fba1850dcb3298724e4a206a396e143f9ffb489e935ae35d5433756.json). Both corrections reproduced the committed 17-row digest. Each simulation counted one write, one commit, one lookup, two human commands and one exit. These archived reports record only the first divergent event. They cannot independently establish the complete event 12 envelope.

For a new check, follow the [profile reproduction](history-v1/README.md#reproduce) with the authenticated original inputs. Extract the following from the new report. The filter requires agreement with the ordinary profile replay and retains the original failure.

```sh
jq -e 'select(.outcome=="MATCH" and .releaseEligible==false) | .evidence |
  select(.strictControl.match==false and .historyOrder!=null and
         .historyOrder.correctedReplay==.profileInterventions[.historyOrder.history]) |
  {decision,profileSHA256,replacements,strictControl,historyOrder}' "$out/profile.json"
```

Only the profile command emits `evidence.historyOrder`. Two fresh drivers consume their own schedules. The comparator checks all rows after both finish. The JSON carries the canonical schedule digests, correction pin, original and corrected observations via the enclosing evidence, and these differences.

- `steps.before` and `steps.after` contain complete steps 6 and 7 at 4000 ms. Move provider lookup ahead of human claim, keeping each payload reference with its actor. Preserve all other inputs. Update only the corresponding matrix schedule digest as in the [issuer patch](history-v1/schedule.patch).
- `events` records sequence, event ID and observed, expected and corrected kinds. At 11 strict emits IncidentClaimed where the golden requires EffectObserved. At 12 the order reverses. Only the event objects exchange positions. IDs, timestamps and all other envelope fields stay fixed.
- `strictDigest` binds the failed rows. `correctedReplay.digest` must equal `goldenDigest`. All counters, effect states and tail must agree. The original golden file must remain byte-identical.

Run `go test -count=1 -v ./internal/verify -run '^TestHistory(Order|Profile)'`. Without the authenticated root, archive checks and synthetic mutations run but TestHistoryProfile skips live comparison of both simulation paths. Run `python3 -B -m unittest discover -s tests/matrix -p test_history_profile.py` to reconstruct the original file pins from the patch.

## Retirement

1. Keep `--schedule-correction confirm-before-claim-v1` only for diagnosis of the pinned mismatch. Omit it for strict checks. Even a corrected match leaves strict FAIL (1). Retire the flag and wrapper option together once the issuer correction is authenticated and the replacement strict run succeeds without either mechanism.
2. Keep `history-v1` only for issuer review and old-edition comparison. Its MATCH always has `releaseEligible=false`. Never combine the two options. Retire the profile command from active checks after the same strict rerun and migration of report consumers to the new edition. Preserve the old verifier revision, immutable evidence and regression fixtures for historical reproduction.
3. Review new edition pins separately. Require the unchanged golden stream, exact schedule and matrix delta, matching counters and all strict histories. If another difference appears or the control stops reproducing, stop and reopen the decision. Never extend either correction by refreshing its pins. Independent signing trust and all other release gates still apply.
