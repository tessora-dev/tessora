package verify

import "runtime"

// PrepareIssuance returns the exact unsigned candidate message after offline
// verification. The caller must independently authenticate the registry pin
// and issuer authority. Failures return no bytes and the verifier's exit code.
func PrepareIssuance(root, archive, candidate, trust, pin, issuerKey string) (message []byte, code int, reason string) {
	return prepareIssuance(root, archive, candidate, trust, pin, issuerKey, false)
}

// PrepareIssuance063 requires the reissued registry and the approved public identity.
func PrepareIssuance063(root, archive, candidate, trust, pin, issuerKey string) ([]byte, int, string) {
	return prepareIssuance(root, archive, candidate, trust, pin, issuerKey, true)
}
func prepareIssuance(root, archive, candidate, trust, pin, issuerKey string, newer bool) (message []byte, code int, reason string) {
	defer func() {
		if p := recover(); p != nil {
			message = nil
			switch v := p.(type) {
			case result:
				code, reason = v.code, v.reason
			case *runtime.TypeAssertionError:
				code, reason = 1, "invalid_shape"
			default:
				code, reason = 3, "tool_failure"
			}
		}
	}()
	if root == "" {
		blocked("root_required")
	}
	if archive == "" {
		blocked("parent_required")
	}
	if candidate == "" {
		blocked("candidate_required")
	}
	if trust == "" || pin == "" {
		blocked("independent_trust_required")
	}
	if issuerKey == "" {
		blocked("candidate_signature_required")
	}

	// Keep the original parent snapshot for every gate. Only the replay
	// comparison consumes the overlaid candidate inputs.
	f := readTree(root)
	ev := object{}
	o := options{root: root, candidate: candidate, trust: trust, pin: pin, is063: newer, issuerKey: issuerKey, delta: readTree(candidate)}
	inputs := o.snapshot(f, ev)
	candidateContracts(f, archive, ev)
	candidateControl(f, inputs, ev)
	o.checkSignatures(f, ev)
	checkCandidateIssuer(f, issuerKey)
	candidatePublicKey(issuerKey)
	return o.message(), 0, "verified"
}
