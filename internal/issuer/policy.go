package issuer

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"time"

	"filippo.io/edwards25519"
)

// Policy contains the active issuer and trust binding for the parsed edition.
type Policy struct {
	IssuerKey, TrustSHA256 string
	NotBefore, NotAfter    time.Time
}

// ValidAt rechecks the half-open validity interval of a parsed policy.
// A change to the authenticated policy or pin requires parsing it again.
func (p Policy) ValidAt(now time.Time) bool {
	return !now.Before(p.NotBefore) && now.Before(p.NotAfter)
}

// ParsePolicy requires edition 0.6.2 and the authenticated SHA-256 of the exact
// policy bytes. The trust registry digest inside the policy is a separate pin.
func ParsePolicy(raw []byte, pin string, now time.Time) (Policy, error) {
	return parsePolicy(raw, pin, now, "0.6.2")
}

// ParsePolicy063 requires a separately authenticated policy for edition 0.6.3.
func ParsePolicy063(raw []byte, pin string, now time.Time) (Policy, error) {
	return parsePolicy(raw, pin, now, "0.6.3")
}

func parsePolicy(raw []byte, pin string, now time.Time, edition string) (Policy, error) {
	sum := sha256.Sum256(raw)
	if pin != hex.EncodeToString(sum[:]) {
		return Policy{}, errors.New("issuer policy pin mismatch")
	}
	fields, err := policyFields(raw)
	if err != nil {
		return Policy{}, err
	}
	if fields["schema"] != "tessora/issuer/v1" || fields["edition"] != edition {
		return Policy{}, errors.New("unsupported issuer policy schema or edition")
	}
	if fields["status"] != "active" {
		return Policy{}, errors.New("issuer policy is not active")
	}
	p := Policy{IssuerKey: fields["issuerKey"], TrustSHA256: fields["trustSHA256"]}
	if !validPolicyKey(p.IssuerKey) {
		return Policy{}, errors.New("invalid issuer public key")
	}
	if len(p.TrustSHA256) != sha256.Size*2 {
		return Policy{}, errors.New("invalid issuer trust digest length")
	}
	if b, err := hex.DecodeString(p.TrustSHA256); err != nil || hex.EncodeToString(b) != p.TrustSHA256 {
		return Policy{}, errors.New("invalid issuer trust digest")
	}
	p.NotBefore, err = policyTime(fields["notBefore"])
	if err != nil {
		return Policy{}, err
	}
	p.NotAfter, err = policyTime(fields["notAfter"])
	if err != nil {
		return Policy{}, err
	}
	if !p.ValidAt(now) {
		return Policy{}, errors.New("outside issuer policy validity interval")
	}
	return p, nil
}

// Read decoded names before insertion so escaped duplicates cannot overwrite
// values. All seven names are required by the value checks in parsePolicy.
func policyFields(raw []byte) (map[string]string, error) {
	invalid := errors.New("invalid issuer policy JSON")
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, invalid
	}
	fields := make(map[string]string, 7)
	for d.More() {
		tok, err := d.Token()
		name, ok := tok.(string)
		if _, seen := fields[name]; err != nil || !ok || seen || len(fields) == 7 {
			return nil, invalid
		}
		tok, err = d.Token()
		value, ok := tok.(string)
		if err != nil || !ok {
			return nil, invalid
		}
		fields[name] = value
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') || len(fields) != 7 {
		return nil, invalid
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, invalid
	}
	return fields, nil
}

// Match the candidate verifier's canonical encoding and small-order checks.
func validPolicyKey(s string) bool {
	if len(s) != ed25519.PublicKeySize*2 {
		return false
	}
	b, err := hex.DecodeString(s)
	if err != nil || hex.EncodeToString(b) != s {
		return false
	}
	point, err := new(edwards25519.Point).SetBytes(b)
	return err == nil && bytes.Equal(point.Bytes(), b) &&
		new(edwards25519.Point).MultByCofactor(point).Equal(edwards25519.NewIdentityPoint()) == 0
}

// Go also parses single-digit hours, comma fractions and truncated sub-nanoseconds.
var policyUTC = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$`)

func policyTime(s string) (time.Time, error) {
	if policyUTC.MatchString(s) {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("invalid UTC issuer policy timestamp")
}
