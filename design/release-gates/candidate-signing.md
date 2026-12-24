# Candidate 0.6.2 issuer attestation

For internal issuance follow the [custody and verification procedure](internal-issuer.md). Use its policy-aware gate for internal acceptance.

## Delivery

Obtain the [23 public bindings](Signing-request.md) from independent issuer
records. Keep the exact JSON file outside both trees as `TESSORA_TRUST`.
Obtain its SHA-256 separately through an authenticated channel as
`TESSORA_TRUST_SHA256`. Authenticate the issuer's authority for 0.6.2 and
its current Ed25519 public key through a channel independent of the bundle
and attestation. Reject revoked, unconfirmed or fixture keys. A matching
digest alone cannot establish provenance.

Export the raw 32-byte issuer public key as `TESSORA_ISSUER_KEY` (64 lowercase
hex characters) and the detached 64-byte issuer signature as
`TESSORA_ATTESTATION` (128 lowercase hex characters). Supply no prefixes,
whitespace, private material or locally generated substitutes.

## Signed bytes

Use pure Ed25519 over the following five UTF-8 lines in order. Replace
`<trust>` with the 64 lowercase hex characters of `TESSORA_TRUST_SHA256`.
Each line, **including the last**, ends in one LF byte (0x0a). There is no
BOM, CR, indentation, blank line, prehash or Ed25519 context.

```text
tessora/candidate/v1
0.6.2
c553478287b0cd296c2293c563e15ada19f69211499ce913d4a98bfaefc3c8ba
a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a
<trust>
```

The first line separates this protocol from other uses of the key.
Lines three through five are SHA-256 over the exact bytes of
`profiles/edition-0.6.2/edition.json`, the direct parent v0.6.1 consolidated
ZIP and the independent public binding file, respectively. Preserve every
file byte including any terminal newline. Check all three against the
issuer's records before acceptance.

## Acceptance

Set `TESSORA_VERIFY_ROOT` to the authenticated extracted parent. Run the
offline signature suite from the repository root with a fresh report path.

```sh
out=$(mktemp -d)
go build -o "$out/tessora" ./cmd/tessora &&
"$out/tessora" verify signatures --root "$TESSORA_VERIFY_ROOT" \
  --candidate profiles/edition-0.6.2 \
  --trust "$TESSORA_TRUST" --trust-sha256 "$TESSORA_TRUST_SHA256" \
  --issuer-key "$TESSORA_ISSUER_KEY" --attestation "$TESSORA_ATTESTATION" \
  --report "$out/signatures.json"
```

Require exit 0 and PASS. The independent binding and fixture signature
checks must succeed first. A fixture issuer fails with `fixture_issuer`.
At the attestation step, absent inputs block with
`candidate_signature_required` (exit 2). Malformed or mismatched inputs
fail with `candidate_signature_invalid` (exit 1). Require
`candidateSignatureVerified` to be true and compare `issuerKeySHA256`
over the decoded public key and `candidateMessageSHA256` over the signed
bytes against independent calculations. Keep the raw key and signature
out of reports.

For the full seven suites on a provisioned service host, export the same
inputs and set `TESSORA_ARCHIVE` to the authenticated direct parent ZIP.
Use a new output directory and retain legacy evidence separately.

```sh
unset TESSORA_PARENT TESSORA_BASELINE TESSORA_SCHEDULE_CORRECTION
tests/verify-edition.sh --candidate "$out/candidate"
```

Review every suite independently. This attestation cannot change the
legacy strict results or authorize publication.
