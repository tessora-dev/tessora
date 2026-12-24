# Tessora history-v1 · Schedule erratum

**Repository profile, 20 December 2026.** This is a correction proposal for the specification issuer and a reproducible local replay target. It does not replace a signed edition. The [owner decision](../ADR-001-confirm-before-claim.md) applies only to the two inputs at 4,000 ms in `history-publish-lost`. The kernel, Bridge, provider protocol, golden events and all 571 frozen files remain unchanged.

## What changed

The [pinned profile](../../../profiles/history-v1/profile.json) names exactly two replacement inputs. The [schedule](../../../profiles/history-v1/acceptance/schedules/history-publish-lost.json) delivers the provider's `lookupReply` at step 6, then the human `claimIncident` at step 7. The [matrix](../../../profiles/history-v1/acceptance/golden-matrix.json) replaces only the commitment to that schedule. Both validate against the original schemas. Explicit order is still the sole tie breaker under frozen `docs/simulation.md` and C215. This order agrees with `docs/conformance.md`. No priority rule applies to other ties.

The verifier authenticates the original edition before reading any replacement as an input. It requires the original replay to reproduce the exact sequence 11 discrepancy, matching counters and 18 other successful frozen controls. It checks both file pins, the canonical schedule commitment, the decision and the entire revised matrix against the allowed change. It reads the profile as supplied and starts each simulation from reset. No diagnostic step swap is executed. The comparator alone sees the expected rows.

| Check | Observed result |
|---|---|
| [Repository history-v1](report.json) | MATCH, exit 0, `releaseEligible=false`. All 68 histories and 936 committed rows checked, with 63 simulations and five isolated service observations. |
| [Original edition histories](strict/histories.json) | FAIL, exit 1. Event 11 is `IncidentClaimed` instead of the expected `EffectObserved`. |
| [Independent signing trust](strict/signatures.json) | BLOCKED, exit 2. No trust file or digest supplied. |
| [Unmodified seven-suite gate](checks.txt) | Five local passes. A mismatch has precedence over missing trust, so the aggregate exits 1. |

The corrected history is identical to the 17 original expected rows, with canonical digest `e41c8ec63ff83a850b34fd4db500f61a74fba4f6b380e17717ef082c00db6727`. Sequence 11 records confirmation version 5. Sequence 12 claims the incident and 13 resolves it. Both orders recorded one provider write, one commit, one lookup, two human commands and one exit. This case is a simulation. The five isolated service observations cover the research and Bridge histories. Erratum (#19): the 68 histories comprise 63 simulations, three observed Bridge histories and two scripted research projections; the research runs record measured service counters separately. The historical MATCH above is retained as reported and is not upgraded by this note. `releaseEligible=false` and the strict event-11 FAIL are unchanged, and no rerun is claimed.

## Reproduce

Use checkout `2fe18f88616d903bf70bccad36f9d89a42637d3b` or the containing PR for the verifier. Use the containing PR for the archived checks. Follow [the release setup](../Verification.md) to supply the authenticated consolidated archive, read-only spec, separate v0.5.5 parent and frozen baseline, Chrome and disposable local services. Run at the repository root.

```sh
unset TESSORA_TRUST TESSORA_TRUST_SHA256 TESSORA_SCHEDULE_CORRECTION
out=$(mktemp -d)
go build -o "$out/tessora" ./cmd/tessora
"$out/tessora" check-history-profile --profile profiles/history-v1 \
  --root "$TESSORA_VERIFY_ROOT" --sandbox docker-local --report "$out/profile.json"
python3 -B -m unittest discover -s tests/matrix -v
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
python3 -B -m unittest discover -s sdk/python -v
python3 -B -m unittest discover -s tests -p test_parity.py
python3 tests/parity.py --profile legacy-supported-v2
tests/integration.sh -v
shasum -a 256 -c design/release-gates/history-v1/changed.sha256
tests/verify-edition.sh "$out/strict"
```

The last command should still exit 1 on this distribution. The profile command writes its own report outside both inputs and rejects overwrites. Without `--sandbox docker-local` it returns BLOCKED, exit 2. A mismatch returns 1 and usage or tool errors return 3. The W07 verifier accepts no profile flag. [The legacy supported API](../ADR-002-legacy-api.md) matched 43/43. The historical command still fails at 43/44. T35, the W17 matrix and restore were not rerun. The evidence tests rechecked their applicable archived controls.

## Issuer handoff and rollback

[The two-file patch](schedule.patch) is relative to the original frozen subtree. To review without touching the distribution, copy just the two original inputs into a fresh scratch directory. Run from the checkout.

```sh
tmp=$(mktemp -d)
mkdir -p "$tmp/acceptance/schedules"
cp "$TESSORA_BASELINE/acceptance/golden-matrix.json" "$tmp/acceptance/"
cp "$TESSORA_BASELINE/acceptance/schedules/history-publish-lost.json" "$tmp/acceptance/schedules/"
patchfile="$PWD/design/release-gates/history-v1/schedule.patch"
git -C "$tmp" apply --check "$patchfile"
git -C "$tmp" apply "$patchfile"
diff -qr "$tmp/acceptance" profiles/history-v1/acceptance
git -C "$tmp" apply --reverse "$patchfile"
for path in acceptance/golden-matrix.json acceptance/schedules/history-publish-lost.json
do
  cmp "$tmp/$path" "$TESSORA_BASELINE/$path"
done
```

The patch and reverse check passed. The issuer must publish any revised inputs under a distinct authenticated version, including its own manifests. Never apply this patch inside the pinned distribution or refresh its original checksums. Independent signing trust still awaits [issuer confirmation](../Signing-request.md). To withdraw the profile, stop invoking the separate command and return to `a66d6ce`. Keep both observations for review. No production rollback is required.
