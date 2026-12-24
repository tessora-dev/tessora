# Tessora Internal Release Issuer 01

**Key provisioned · 0.6.2 candidate only · Authorization and signing BLOCKED**

The owner authorized establishment of this internal issuer. Its sole purpose
is to attest to the [0.6.2 candidate message](candidate-signing.md).
The key custodian controls signing in isolation. An independent approver
authorizes the binding and an independent verifier checks the delivery.
Publication and deployment require a separate owner decision. Neither
enrollment, signature delivery nor a successful verification grants it.

## Local provisioning record

The owner selected this Mac's user Keychain with independent approval retained.
One dedicated item was created on 2026-12-24 at 12:52:26 UTC. Service
`dev.tessora.issuer.0.6.2`, account `issuer-01`. The public metadata matched
on readback. The provisioning build included `keychain-check`. Recheck any rebuilt executable before use. The provisioning executable SHA-256 was
`f584d39dba29f921b29ce723b36d4384255f190bfa705a689daa35b0d36ad1e2`.
The follow-up build with error classification and negative tests produced SHA-256
`3371d2819b22fcfab6f49a4f777cf2e35885fb5bbea62dc93ef2effa80f8b309`.
The OpenSSH wire fingerprint was
`SHA256:jL9gG6uaYJlXz93g9zgwqGtrBbX+K6aT7ATJevjdtC8`.
The digest below covers the raw public key. Neither value replaces a policy
pin or a separately authenticated registry digest. Follow the
[Keychain procedure](internal-issuer.md) before enrollment. The macOS path
supersedes the earlier SSH-only provisioning plan for this issuer.

## Completed local control check

The original request at 12:52:46 UTC on 2026-12-24 completed at
13:04:29 UTC (21:04:29 in Taipei). The provisioning build returned
`local_key_match_only` with exit 0. The public key derived from the
Keychain seed matched the expected public key. The creation, readback
and control records carry the same raw-key digest. The SHA-256 of the
complete two-record `control.jsonl` is
`3e447474d4e42aec258d17a608a834e99f206a098935c35ab4b39ae20ac32952`.

The original evidence bundle predates the result. Preserve that snapshot
and use the completed audit for local control evidence. Independent witness
and enrollment approval remain pending. This check produced no signature.
The seven diagnostic reports below still refer to the earlier unsigned run.

## Authorization index

Use references to the protected approval history outside the checkout.
Each PENDING entry leaves the corresponding decision open. Never pass
placeholders to a tool or treat this record as a source of trust.

| Record | Value |
|---|---|
| Owner mandate reference and scope confirmation | Orca 2026-12-24, issuer provisioning and signing of candidate 0.6.2 subject to independent approval |
| Key custodian and independent proof of control reference | PENDING |
| Registry custodian, source system and snapshot revision | PENDING |
| Independent approver, approval ID and decision UTC | PENDING |
| Approved policy revision and authenticated channel reference | PENDING |
| UTC validity start `notBefore` (inclusive) | PENDING |
| UTC validity end `notAfter` (exclusive) | PENDING |
| Revocation authority, current status, lookup reference and UTC | PENDING |
| Superseded approval, withdrawal or replacement reference | PENDING |
| Signing authorization and protected ceremony audit reference | PENDING |
| Detached attestation delivery and independent receipt references | PENDING |
| Separate owner publication decision, reference and UTC | No publication authority granted |

## Independent public inputs

Obtain all 23 bindings from the specification issuer's independently
maintained signing registry for the v0.6.1 Consolidated Edition. Use the
[request](Signing-request.md) as a checklist only. Verify each unique
`kid`, purpose, optional `use` and public Ed25519 JWK against its source
record. Reject omissions, extras, duplicates, disagreements and revoked
keys. Never reconstruct the registry from fixtures, archives or tests.
A matching file digest cannot establish origin.

| Public input or verification record | Value |
|---|---|
| Registry export reference and 23 individual source checks | PENDING |
| Separately authenticated registry pin channel and UTC | PENDING |
| `TESSORA_TRUST_SHA256` and exact-file comparison result | PENDING |
| Independently authenticated OpenSSH public line reference and channel | PENDING |
| `TESSORA_ISSUER_KEY` (raw Ed25519 public key in lowercase hex) | Local metadata only. `84052528206864fa40396861c6878255dd59337111dca5d715c670e6fc5b07be` |
| SHA-256 of the decoded 32 bytes and independent key comparison | `eceb589a0c19c502bf7455adceb8259327d2723dbe924e6a29a32786c0f3e236`. Independent comparison PENDING |
| `TESSORA_ISSUER_POLICY_SHA256` and exact-file comparison result | PENDING |
| Candidate manifest and direct parent ZIP digest checks against issuer records | PENDING |
| Independent five-line message SHA-256 including final LF | PENDING |
| Preflight `check` exit and audit reference | PENDING |

Follow the [custody procedure](internal-issuer.md). Keep registry and policy
as single-link regular files outside the checkout, parent and candidate.
Operator and verifier must each obtain current authenticated values afresh,
independently of the proposal and bundle. Compare both file hashes over
all bytes including any final newline to their respective 64-character
lowercase hex pins. Decode the public line and compare its canonical,
non-small-order key with the independent 64-character hex key and policy
`issuerKey`. Reject any fixture issuer.

Require an independently approved `tessora/issuer/v1` policy with edition
`0.6.2`, matching `trustSHA256`, status `active` and a trusted clock inside
the approved UTC window. An active proposal alone remains unapproved.
Stop on missing, stale or conflicting authority before signing or acceptance.

## Revocation and replacement

On revocation stop signing, have the custodian unload the key, withdraw the
old pin through the approval channel and authenticate the new digest of the
`revoked` policy. Reject outstanding deliveries and preserve the old index.
A stale active policy paired with its old pin can still pass locally before
expiry. The message contains neither a policy revision nor a trusted time.
Require a fresh independent approval for a replacement, link both records,
retire superseded pins and reverify pending releases.

## Measured candidate verification

After confirmed delivery, the verifier follows the [candidate setup](Verification.md#062-candidate)
on a provisioned service host and runs `sh tests/verify-internal.sh "$OUT/new-reports"`
with fresh output and no legacy inputs. Keep synthetic and legacy results
separate. Record actual observations from one run and retain failures.

| Run evidence | Value |
|---|---|
| Reviewed commit, host, toolchain and service versions | PENDING |
| Verifier, run ID, UTC start and end, protected output reference | PENDING |
| Current approval lookup and pre-suite issuer verify audit and exit | PENDING |
| Post-suite issuer verify audit, exit and final freshness check | PENDING |
| Wrapper exit and independent review decision | PENDING |
| `candidateSignatureVerified`, `issuerKeySHA256` and `candidateMessageSHA256` comparisons | PENDING |

### Pre-issuance diagnostics, separate from internal acceptance

Orca run `intake8301` used commit `8301c71d1520b2cce0b522486241b1fe7bbe458c`
before the Keychain extension, 2026-12-24 12:39:50 to 12:48:21 UTC. Go 1.25.3
on macOS arm64, Docker 29.8.2 and nats-server 2.14.1. The registry preflight
and internal wrapper stopped at missing inputs (2). The separate candidate
wrapper ran all seven suites (2). Signature verification remained blocked.
The candidate manifest, scope, report exits and seven referenced evidence
digests were checked locally. No candidate attestation was supplied.

| Suite report | Status | Exit | Reason | Report SHA-256 | Evidence SHA-256 |
|---|---|---|---|---|---|
| contracts.json | PASS | 0 | verified | f703a9f9c13e0420f2b926934319424d5c4431c39fa696677f23350d88381d68 | d3fcdd18dbebd60321aafbc444a754d759c598180c7abc1373d664943d69fbd8 |
| schemas.json | PASS | 0 | verified | 4d34a6b68029f23366abcbd8051f3945fb53627cd590217337d6859d5597b217 | f58c2f94a391f8d15c39f99910ebe4ecd25cedf31a9008a51f79241c4686c415 |
| signatures.json | BLOCKED | 2 | independent_trust_required | 9e4e69c730eccfdb6d54150cf417f2432bca386f4f2a1c4fcbfae3b3a529222b | cf4878b64dd836e60051ef781527015e6fc48fd1f7000f7fdce8ce68f7f8016c |
| histories.json | PASS | 0 | verified | cd2b128f0c8ed3f9e6ba09ca64289fcfcc1b3582530fb34e150c1be9f4ac21e2 | 4ce949b71a17ae0e873e978477f37587c5fc5488bbf21a7268a4457c68439d96 |
| database.json | PASS | 0 | verified | ee6486b8bb741f849f1255dc38434f4c25ada40b51336c91e1a47142e1dd69a0 | 9afde09b34d792e281d59f77586d2cb1bc4af8a1c3e081725c7a2b752ccfcb54 |
| authority.json | PASS | 0 | verified | f2897864a02ab6e0d0a2c26810a736bad13f25a1ae37e3ce45492d1badcb6145 | 80a4e3250b3cd3fd051f66e986568d8b4349c969c208b73b3b9db83d838116f7 |
| integration.json | PASS | 0 | verified | 16c2091b3ee2d2a0376ea7837b89f8dca7f713245c2148497b99f9915d7b2415 | 9669cf5135f0d4a69dde5bd6d8da3404e14194cc58c3a2228fb11b4be3211dee |

### Requirements for the next signed run

Require wrapper exit 0 and both issuer audits with exit 0,
`attestationVerified=true` and matching policy, key and message hashes.
Check each report's suite, edition, scope and referenced evidence bytes.
Require seven PASS results with exit 0 and `releaseEligible=false`.
Require `candidateSignatureVerified=true` and independently match the
key and message digests in the signature evidence. Keep raw keys and
signatures out of run reports. Missing checks leave acceptance blocked.
