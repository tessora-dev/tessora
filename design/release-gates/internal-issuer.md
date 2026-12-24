# Internal issuer for the 0.6.2 candidate

The internal issuer attests to the [five-line candidate message](candidate-signing.md).
Release approval is separate. Every issuer audit record has `releaseEligible=false`.
The signer never imports a private key. The release verifier never calls a signing agent.

## Responsibilities and inputs

1. The registry custodian supplies the 23 public bindings from independently maintained records as `TESSORA_TRUST`. Obtain the exact file SHA-256 separately as `TESSORA_TRUST_SHA256`. Reject copies derived from the distribution. A byte match alone cannot prove origin.
2. The key custodian provisions a dedicated passphrase-protected Ed25519 key under a separate signing account with no forwarding. Keep private material outside source, build, chat and report directories. Enroll only its OpenSSH public line. Keep the dedicated agent stopped until the signing window.
3. An independent approver verifies control, issuer identity, edition authority, the registry digest, UTC interval and revocation state, then authenticates the policy digest and raw issuer public key. Record the approval reference, authorized purpose, fingerprints and expiry outside the checkout. Distribute the **current** lowercase digests and key through authenticated channels independent of the candidate and proposal.
4. The operator and verifier each fetch those values afresh. Use a trusted clock and an isolated checkout built from the reviewed commit. Policy and registry must be ordinary single-link files external to the checkout, parent and candidate trees. Protect all ancestor directories and use a fresh, private output directory.

## Build and propose

Run from the root of the original build checkout on macOS or Linux. Build locally without `-trimpath`. The CLI checks the local module root against the build location. Path identity cannot authenticate source code. Do not rely on a relocated binary. Configure absolute paths for `OUT` (fresh private directory), `PUBLIC_LINE`, `TESSORA_VERIFY_ROOT` (extracted parent spec), `TESSORA_ARCHIVE` (authenticated consolidated 0.6.1 ZIP), and the independent registry. Supply short approved UTC bounds in RFC3339 form ending in Z. Validity includes the start and excludes the end. The operator sets the maximum lifetime.

```sh
set -euC
umask 077
unset SSH_AUTH_SOCK SSH_AGENT_PID GOPRIVATE GONOPROXY
export GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOENV=off
go build -o "$OUT/issuer" ./cmd/tessora-issuer
python3 -B tests/check_issuer.py
"$OUT/issuer" enroll --not-before "$START_UTC" --not-after "$END_UTC" \
  --trust-sha256 "$TESSORA_TRUST_SHA256" < "$PUBLIC_LINE" \
  > "$OUT/proposal.json" 2> "$OUT/enroll.jsonl"
```

Enrollment outputs the proposed `tessora/issuer/v1` policy with status `active`, edition, issuerKey, trustSHA256, notBefore and notAfter. A future proposal is allowed. The audit says `unapproved_proposal`. Stop here until the independent approval is recorded. Never use a digest generated from an unapproved proposal as authority.

## Preflight and signing

Set `TESSORA_ISSUER_POLICY` to the approved file, `TESSORA_ISSUER_POLICY_SHA256` to the independently supplied full-file digest (including the final LF) and `TESSORA_ISSUER_KEY` to the independently confirmed 32-byte public key as 64 lowercase hex characters. Retain the registry and parent variables above. This preflight checks the exact candidate, direct parent, control replay, registry and inherited signatures without agent access.

```sh
set -- --root "$TESSORA_VERIFY_ROOT" --archive "$TESSORA_ARCHIVE" \
  --candidate profiles/edition-0.6.2 --trust "$TESSORA_TRUST" \
  --trust-sha256 "$TESSORA_TRUST_SHA256" --issuer-key "$TESSORA_ISSUER_KEY" \
  --policy "$TESSORA_ISSUER_POLICY" --policy-sha256 "$TESSORA_ISSUER_POLICY_SHA256"
"$OUT/issuer" check "$@" 2> "$OUT/check.jsonl"
```

Only a separately authorized custodian should perform the following operation.
Start a dedicated foreground agent in a separate terminal with `ssh-agent -D -a "$SOCKET"` and a working confirmation helper. Use a new, short, physical absolute socket path without symlinks in an owner-only 0700 directory. The socket must be owned by the effective user and cannot be group or world writable. Other processes under the same user could still request unrelated signatures. The CLI cannot establish agent exclusivity. Isolate the account and confirm each request. Stop if the request is unexpected.

```sh
SSH_AUTH_SOCK="$SOCKET" ssh-add -c -t 600 "$DEDICATED_KEY_PATH"
"$OUT/issuer" sign "$@" --socket "$SOCKET" \
  > "$OUT/attestation.hex" 2> "$OUT/sign.jsonl"
```

Stop the foreground agent after the operation, including on failure. Connection and response deadlines are five and thirty seconds. Deliver only the verified detached public signature (128 lowercase hex characters without its output newline) through the approved channel. On a nonzero exit discard any output. Review the audit before retrying. Records with exit -1 denote a pending request or pending delivery. The final written_to_stdout event confirms a successful local write. Confirm receipt separately. An attempted call, timeout, interrupted audit or delivery failure can leave issuance uncertain. A final `agentContact=signed` with failure indicates the agent returned a valid signature but the command failed. A changed policy during signing suppresses delivery. Archive stderr in a protected audit system with the external approval reference. The local JSON lines alone provide no tamper resistance or proof of delivery.

## Independent verification and revocation

On the verification host rebuild from the reviewed checkout. Export the eight public inputs above including `TESSORA_ATTESTATION` (the received detached signature). Use a new report path. The internal gate checks the current policy and signature before and after a successful [seven-suite run](Verification.md), which needs Docker and the documented service prerequisites.

```sh
unset TESSORA_PARENT TESSORA_BASELINE TESSORA_SCHEDULE_CORRECTION
sh tests/verify-internal.sh "$OUT/new-reports"
```

Require exit 0, both issuer checks, every report and separate release authorization. Exit 1 indicates rejection, 2 indicates missing inputs or blocked checks, and 3 indicates usage or tool failure. An old candidate-only report omits the internal policy checks.

On revocation, stop signing, unload the dedicated key, withdraw the old pin, publish a policy with status `revoked` and authenticate its new digest. Reject old deliveries and repeat independent approval for any replacement. The signed message binds the registry and candidate. It carries no policy revision or trusted timestamp. A stale active file with its old pin can still validate before expiry. If freshness cannot be confirmed, stop. Store the approval history separately and recheck outstanding releases after rotation.
