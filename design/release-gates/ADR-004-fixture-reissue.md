# ADR 004 — Reissue the test corpus for 0.6.3

The owner requested a new internal edition with fresh test signatures.
Independent approval is still required. The proposal covers this candidate
only. It neither attributes historical keys to people nor authorizes release.

## Inputs and scope

The immutable 0.6.1 ZIP remains the direct content parent. The 0.6.2
descriptor is the predecessor. Its three members are byte-identical in
0.6.3. [ADR 003](ADR-003-candidate-edition.md) still governs the client
surface and replay order. The original strict checks and the independent
registry requirement for 0.6.2 stay in place. To roll back, use the original
0.6.2 directory with --candidate and its own approved inputs. Never substitute
a reissued registry for missing historical trust.

The test-only generator creates 23 ephemeral Ed25519 key pairs in memory,
preserves key IDs, purposes and payloads, and signs the 52 canonical samples.
It emits only registry.json and envelopes.json. Nested signed values remain
original payload data. The legacy corpus is checked for internal consistency.
The evidence records legacyIdentityVerified=false. No production key signs
an individual fixture. A fresh invocation makes a different proposal.

## Reproduce and inspect

Run in the reviewed checkout with the expanded authenticated parent in
TESSORA_VERIFY_ROOT and the corresponding ZIP in TESSORA_ARCHIVE.
Use a new private evidence directory outside the source and input trees.

```sh
python3 -B tests/build_063.py "$OUT/first.zip"
python3 -B tests/build_063.py "$OUT/second.zip"
cmp "$OUT/first.zip" "$OUT/second.zip"
go test -race -count=1 ./internal/issuer ./internal/verify -run '063|TestReissue'
sh tests/verify-edition.sh --edition-063 "$OUT/seven"
```

Only when creating a **new** proposal, run
`go run ./cmd/reissue-fixtures "$TESSORA_VERIFY_ROOT" "$OUT/fresh"`.
Do not replace this approved-for-review snapshot in place. Version and
review new pins, payloads and compatibility evidence together.

| Object | SHA-256 |
|---|---|
| Parent ZIP | a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a |
| Predecessor descriptor | c553478287b0cd296c2293c563e15ada19f69211499ce913d4a98bfaefc3c8ba |
| Candidate descriptor | 2a8ba9765158c6b3deb7629e85df4f635c1b85fc77e9fbb187da8dac2c8d3e7d |
| Public fixture registry | d312fa8d0f77fd744229de0f70e0c259e87162d81ad7ac6d71aabc83b7a283a7 |
| Reproducible delta ZIP | 238f07e4348bccfd33efe7726805df969193cb726aa258dcecc52c76731da0f2 |
| Five-line signing input | 29f18004e0808d2b9a2b7e5f9d6b9fcf6f3baa061d10f22ca63cca54c92bcc95 |

## Custody and decision

The five UTF-8 lines are tessora/candidate/v1, 0.6.3, the descriptor digest,
the direct parent ZIP digest and the registry digest. Each ends with LF.
The pinned issuer-01 public key must be distinct from both fixture sets.
This edition only supports the designated Mac Keychain for signing.

Use the [internal issuer procedure](internal-issuer.md) with
`tessora-issuer --edition-063 enroll|check|sign|verify` and
`--candidate profiles/edition-0.6.3` for check, sign and verify.
Use --keychain for sign. Enrollment creates a proposal only.
The registry outside the checkout was created by the same generator as
the packaged registry. Equality and pins demonstrate consistency only.
An independent approver must validate the source record, witness key control,
authenticate the issuer, policy and registry pins, check current validity
and revocation, and record the authorization reference before signing.
An earlier Keychain prompt does not establish approval. Do not submit a
private key, a secret, or the Keychain prompt to any agent.

With the approved inputs and attestation set as in the internal procedure,
run `sh tests/verify-internal.sh --edition-063 "$OUT/approved"`.
Require two successful policy checks surrounding seven fresh PASS reports
and candidateSignatureVerified=true. A missing attestation returns 2.
No successful check grants publication rights. All candidate reports keep
releaseEligible=false. Recheck current pins externally to prevent reuse of
a stale but unexpired policy.
