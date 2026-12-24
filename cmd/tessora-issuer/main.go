// Command tessora-issuer prepares, signs and checks 0.6.2 and 0.6.3 candidate attestations.
// Signing requires explicit custody. No private key files or ambient agents.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"example.com/tessora/internal/issuer"
	"example.com/tessora/internal/verify"
	"golang.org/x/crypto/ssh"
)

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, time.Now)) }

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func run(args []string, in io.Reader, out, log io.Writer, now func() time.Time) int {
	action := "usage"
	audit := map[string]any{"edition": "0.6.2", "releaseEligible": false, "agentContact": "none"}
	record := func(code int, reason string) int {
		audit["action"] = action
		audit["exit"] = code
		audit["reason"] = reason
		audit["time"] = now().UTC().Format(time.RFC3339Nano)
		if err := json.NewEncoder(log).Encode(audit); err != nil {
			return 3
		}
		return code
	}
	stop := record
	custodyFailure := func(err error) int {
		switch err {
		case issuer.ErrKeychainExpected, issuer.ErrKeychainMismatch, issuer.ErrKeychainBinding:
			return stop(1, err.Error())
		}
		return stop(3, err.Error())
	}
	if len(args) == 0 {
		return stop(3, "usage: tessora-issuer keychain-create|keychain-public|keychain-check|enroll|check|sign|verify [flags]")
	}
	edition := "0.6.2"
	parsePolicy, prepare, signKey := issuer.ParsePolicy, verify.PrepareIssuance, issuer.SignKeychain
	if args[0] == "--edition-063" {
		edition = "0.6.3"
		audit["edition"] = edition
		args = args[1:]
		if len(args) == 0 {
			return stop(3, "usage")
		}
		switch args[0] {
		case "enroll", "check", "sign", "verify":
		default:
			return stop(3, "unsupported_command")
		}
		parsePolicy, prepare, signKey = issuer.ParsePolicy063, verify.PrepareIssuance063, issuer.SignKeychain063
	}
	mode := args[0]
	fs := flag.NewFlagSet(mode, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var socket, sig, expectKey, expectTrust string
	var useKeychain bool
	switch mode {
	case "keychain-check":
		action = mode
		if len(args) != 3 || args[1] != "--issuer-key" {
			return stop(3, "invalid_keychain_options")
		}
		expected, err := hex.DecodeString(args[2])
		if err != nil || len(expected) != ed25519.PublicKeySize {
			return stop(1, "invalid_expected_key")
		}
		audit["issuerKeySHA256"] = sum(expected)
		if record(-1, "checking_control") != -1 {
			return 3
		}
		if err = issuer.CheckKeychainControl(args[2]); err != nil {
			return custodyFailure(err)
		}
		return record(0, "local_key_match_only")
	case "keychain-create", "keychain-public":
		action = mode
		create := mode == "keychain-create"
		if (create && (len(args) != 3 || args[1] != "--confirm" || args[2] != "issuer-01")) || (!create && len(args) != 1) {
			return stop(3, "invalid_keychain_options")
		}
		if create && record(-1, "provisioning") != -1 {
			return 3
		}
		pub, err := issuer.KeychainPublic(create)
		if err != nil {
			return stop(3, err.Error())
		}
		audit["issuerKeySHA256"] = sum(pub)
		key, err := ssh.NewPublicKey(pub)
		if err != nil {
			return stop(3, "public_key_invalid")
		}
		if _, err = out.Write(ssh.MarshalAuthorizedKey(key)); err != nil {
			return stop(3, "public_delivery_failed")
		}
		return record(0, "public_metadata_only")
	case "enroll":
		action = mode
		code := enroll(fs, args[1:], in, out, now(), edition)
		switch code {
		case 0:
			return record(0, "unapproved_proposal")
		case 2:
			return stop(2, "enrollment_inputs_required")
		default:
			return stop(code, "enrollment_failed")
		}
	case "sign":
		fs.BoolVar(&useKeychain, "keychain", false, "use the designated macOS Keychain item")
		fs.StringVar(&socket, "socket", "", "dedicated issuer agent socket")
	case "check", "verify":
		if mode == "verify" {
			fs.StringVar(&sig, "attestation", "", "detached signature")
		}
	default:
		return stop(3, "unknown issuer command")
	}
	action = mode
	fs.StringVar(&expectKey, "issuer-key", "", "independently received issuer key")
	fs.StringVar(&expectTrust, "trust-sha256", "", "independent registry digest")
	root := fs.String("root", "", "parent spec")
	archive := fs.String("archive", "", "parent archive")
	candidate := fs.String("candidate", "", "candidate delta directory")
	trust := fs.String("trust", "", "independent public bindings")
	policy := fs.String("policy", "", "issuer policy")
	pin := fs.String("policy-sha256", "", "authenticated current policy digest")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 {
		return stop(3, "invalid issuer options")
	}
	if (useKeychain || edition == "0.6.3") && socket != "" {
		return stop(3, "conflicting_custody")
	}
	if *root == "" || *archive == "" || *candidate == "" || *trust == "" || *policy == "" || *pin == "" ||
		(mode == "sign" && socket == "" && !useKeychain) || (mode == "verify" && sig == "") || expectKey == "" || expectTrust == "" {
		return stop(2, "issuer_inputs_required")
	}

	if decoded, err := hex.DecodeString(*pin); err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == *pin {
		audit["policySHA256"] = *pin
	}
	load := func() (issuer.Policy, int) {
		b, code, reason := verify.ReadIssuerPolicy(*policy, *pin, *root, *candidate)
		if code != 0 {
			return issuer.Policy{}, stop(code, reason)
		}
		p, err := parsePolicy(b, *pin, now())
		if err != nil {
			return issuer.Policy{}, stop(1, "invalid_or_inactive_policy")
		}
		return p, 0
	}
	p, code := load()
	if code != 0 {
		return code
	}
	pub, _ := hex.DecodeString(p.IssuerKey)
	audit["issuerKeySHA256"] = sum(pub)
	if expectKey != p.IssuerKey || expectTrust != p.TrustSHA256 {
		return stop(1, "policy_binding_mismatch")
	}
	msg, code, reason := prepare(*root, *archive, *candidate, *trust, p.TrustSHA256, p.IssuerKey)
	if code != 0 {
		return stop(code, reason)
	}
	// Recheck the pinned active document on both sides of the signing call.
	if _, code = load(); code != 0 {
		return code
	}
	audit["messageSHA256"] = sum(msg)
	if mode == "sign" {
		if record(-1, "requesting_signature") != -1 {
			return 3
		}
		var err error
		if useKeychain {
			audit["keychainContact"] = "attempted"
			sig, err = signKey(p.IssuerKey, msg)
			if err != nil {
				return custodyFailure(err)
			}
			audit["keychainContact"] = "signed"
		} else {
			audit["agentContact"] = "attempted"
			sig, err = issuer.Sign(socket, p.IssuerKey, msg)
			if err != nil {
				return stop(3, "issuer_agent_failed")
			}
			audit["agentContact"] = "signed"
		}
	}
	if mode != "check" {
		b, err := hex.DecodeString(sig)
		if err != nil || hex.EncodeToString(b) != sig || !ed25519.Verify(pub, msg, b) {
			return stop(1, "invalid_attestation")
		}
	}
	if _, code = load(); code != 0 {
		return code
	}
	audit["attestationVerified"] = mode != "check"
	if mode != "sign" {
		return record(0, "checked")
	}
	if record(-1, "delivering_signature") != -1 {
		return 3
	}
	if _, err := fmt.Fprintln(out, sig); err != nil {
		return stop(3, "delivery_failed")
	}
	return record(0, "written_to_stdout")
}

// Enrollment prepares a public proposal only. Authentication of the resulting
// document and delivery of its digest happen outside this process.
func enroll(fs *flag.FlagSet, args []string, in io.Reader, out io.Writer, now time.Time, edition string) int {
	pin := fs.String("trust-sha256", "", "authenticated public registry digest")
	start := fs.String("not-before", "", "UTC RFC3339")
	end := fs.String("not-after", "", "UTC RFC3339")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return 3
	}
	if *pin == "" || *start == "" || *end == "" {
		return 2
	}
	data, err := io.ReadAll(io.LimitReader(in, 4097))
	if err != nil || len(data) > 4096 || !bytes.HasPrefix(data, []byte("ssh-ed25519 ")) || bytes.ContainsAny(bytes.TrimSuffix(data, []byte("\n")), "\r\n") {
		return 1
	}
	pub, _, opts, rest, err := ssh.ParseAuthorizedKey(data)
	if err != nil || len(opts) != 0 || len(rest) != 0 || pub.Type() != ssh.KeyAlgoED25519 {
		return 1
	}
	key, ok := pub.(ssh.CryptoPublicKey)
	if !ok {
		return 1
	}
	raw, ok := key.CryptoPublicKey().(ed25519.PublicKey)
	if !ok {
		return 1
	}
	b, err := json.Marshal(map[string]string{"schema": "tessora/issuer/v1", "edition": edition, "status": "active", "issuerKey": hex.EncodeToString(raw), "trustSHA256": *pin, "notBefore": *start, "notAfter": *end})
	if err != nil {
		return 3
	}
	b = append(b, '\n')
	// A future enrollment is a proposal. Check its shape at the start
	// instant, while all signing and verification use the actual clock.
	if t, err := time.Parse(time.RFC3339Nano, *start); err == nil && t.After(now) {
		now = t
	}
	parsePolicy := issuer.ParsePolicy
	if edition == "0.6.3" {
		parsePolicy = issuer.ParsePolicy063
	}
	if _, err := parsePolicy(b, sum(b), now); err != nil {
		return 1
	}
	if _, err = out.Write(b); err != nil {
		return 3
	}
	return 0
}
