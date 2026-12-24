# Issuer handoff for v0.6.1 Consolidated Edition (specification 0.6.0)

For the **0.6.2 candidate**, use [the new signing procedure](candidate-signing.md)
and [candidate verification](Verification.md#062-candidate). The parent ZIP
flag in this section applies only to the historical edition.

Keep signatures BLOCKED until the reviewer has authenticated both deliveries.
Record issuer identity, authority, edition, purpose, revocation status, review
time and the independent channel reference. Stop on disagreement or revocation.
The verifier can compare bytes and bindings. It cannot authenticate the channel.

1. Obtain one UTF-8 JSON array from the issuer's own registry covering all 23
   [requested public fixture bindings](Signing-request.md) exactly once.
   Match each `kid`, `typ`, `alg=EdDSA`, `kty=OKP`, `crv=Ed25519`, unpadded
   base64url `x` and only the listed `use=sig` fields. Reject additional fields,
   private material, production keys and credentials.
2. Obtain the issuer's SHA-256 through a separately authenticated channel.
   Require 64 lowercase hex digits covering the exact entire file including
   whitespace and final newline. Never generate the expected pin from the
   received file, checkout, archive, fixture tests or binding fingerprints.
   The parent archive covers only 19 bindings and grants no trust.

## Offline acceptance

Use a stable regular file of at most 1,048,576 bytes outside the expanded
edition, with one filesystem link and no symlink leaf. Keep the directory
under reviewer control. Use separate new output paths outside all inputs.
Set TESSORA_TRUST and TESSORA_TRUST_SHA256 from the two deliveries above.
Use the authenticated edition and pinned parent from [Verification](Verification.md).

```sh
out=$(mktemp -d) || exit 1
go build -o "$out/tessora" ./cmd/tessora || exit 1
"$out/tessora" verify signatures --root "$TESSORA_VERIFY_ROOT" \
  --parent "${TESSORA_PARENT:?pinned parent required}" \
  --trust "${TESSORA_TRUST:-}" --trust-sha256 "${TESSORA_TRUST_SHA256:-}" \
  --report "$out/signatures.json"
```

Require exit 0, PASS and verified. Preserve the summary and its referenced
evidence. Check the evidence digest, `trust` against the independent pin,
all 23 `requiredBindings` against the issuer record, 52 signatures, 156
mutations and two wrong-purpose controls. Missing file or pin blocks (2).
Wrong pin, unsafe file, malformed input or mismatched bindings fail (1).
An incomplete array fails with `untrusted_key` and `missingKeyIDs`.
Stop on any other error. Never fill gaps using distribution keys.

Run `go test -count=1 ./internal/verify -run '^TestTrustInput'` for local
file handling only. The same-size replacement test takes a fresh file
identity snapshot before opening the input. On Windows, run the suite on a
filesystem supporting hard links with permission to create symlinks. A
cross-build alone cannot validate native file replacement behavior.
These tests grant no trust. Repeat the seven strict
suites separately. ADR 001 preserves the strict history failure and ADR 002
preserves historical API parity at 43/44. Neither profile grants release.
