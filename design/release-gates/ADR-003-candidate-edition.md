# ADR 003 · Tessora specification 0.6.2 candidate

**Local candidate, 24 December 2026.** The owner authorized the Tessora team
to revise its own specification. This decision implements [ADR 001](ADR-001-confirm-before-claim.md)
and [ADR 002](ADR-002-legacy-api.md). Publication and issuer attestation remain separate.

## Composition and precedence

The candidate is the [versioned delta](../../profiles/edition-0.6.2/edition.json)
over the original consolidated 0.6.1 ZIP. Its embedded spec says 0.6.0. That
explains the different version shown by a legacy verifier. For 0.6.2 the direct
parent is that ZIP, SHA-256
`a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a`.
Authenticate it against the maintained pin and compare all 1,297 extracted
specification files, including all 571 frozen members, to the same ZIP bytes.
This checks immediate ancestry. It makes no assertion about separately
retrieving 0.5.5 or independently reestablishing the pre-0.6.1 baseline.
Those requirements remain in force for the old edition.

The new descriptor commits to precisely three members. For the inherited
frozen history suite, the supplied schedule and matrix take precedence at
their corresponding paths. At virtual time 4,000 ms in history-publish-lost
the provider lookup precedes the claim. The new matrix binds this order.
No other tie, payload, golden row, counter or transition changes. Replay
the original schedule as a separate negative control and require only the
known divergence. The candidate must then match strictly without a
correction flag, including both disputed envelopes.

For the development client, client.openapi.json selects the 2.0.0 contract.
Remove the unmounted resolveIncident operation and supply the namespace path
parameter. Keep all 43 remaining operations and their authorization and wire
shapes. The URL prefix stays /v1. The verifier reconstructs the exact permitted
transformation from the embedded legacy document. The wrapper checks the
route inventory, and the integration suite requires a live TestRouteParity
pass on staging, minimal and full fixture compositions. These checks do not
constitute a general-purpose OpenAPI linter.

Everything else inherits the authenticated parent, including schemas,
fixtures, SQL, authority policy and service inputs. No application, stored
run, payment or tenant migration is required. The client migration and
rollback are in [the client guide](api-client.md). To reproduce an old run,
omit candidate selection, keep the original edition and its own independent
inputs, and use a separate report directory. Never overwrite a historical
input or replay an unknown write during this transition.

## Issuer and review

The [candidate attestation](candidate-signing.md) binds the new descriptor,
the parent archive and the independent fixture registry digest. A test key
cannot serve as the issuer. An authorized internal signer must supply the
detached signature. A reviewer authenticates the key independently, checks
its authority and revocation status and validates the registry delivery.
No private key is needed by the verifier. Synthetic tests, pins authored in
this checkout and transport ZIP checksums cannot establish issuer identity.

Every candidate summary states its scope and releaseEligible=false. A
successful check establishes only the indicated technical property. The
signatures suite additionally reports candidateSignatureVerified. No suite
approves deployment. Retain the seven reports and referenced evidence
together with the review record. Record any future change to these inputs
in a new edition.
