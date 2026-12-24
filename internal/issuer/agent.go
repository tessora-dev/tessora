package issuer

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"net"
	"time"

	"filippo.io/edwards25519"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// See design/release-gates/candidate-signing.md. Only the registry digest varies.
const agentPrefix = "tessora/candidate/v1\n0.6.2\n" +
	"c553478287b0cd296c2293c563e15ada19f69211499ce913d4a98bfaefc3c8ba\n" +
	"a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a\n"

func agentHex32(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Sign requests a 0.6.2 attestation from one explicitly selected agent key.
// The caller must authenticate the issuer and registry independently.
func Sign(socket, publicHex string, message []byte) (string, error) {
	// Allow interactive ssh-add -c confirmation after the connection succeeds.
	return signWithTimeout(socket, publicHex, message, 30*time.Second)
}

func signWithTimeout(socket, publicHex string, message []byte, timeout time.Duration) (string, error) {
	if len(message) != len(agentPrefix)+65 {
		return "", errors.New("invalid candidate message length")
	}
	msg := bytes.Clone(message)
	if !bytes.HasPrefix(msg, []byte(agentPrefix)) || msg[len(msg)-1] != '\n' ||
		!agentHex32(string(msg[len(agentPrefix):len(msg)-1])) {
		return "", errors.New("invalid candidate message")
	}
	if !agentHex32(publicHex) {
		return "", errors.New("expected lowercase Ed25519 public key")
	}
	raw, _ := hex.DecodeString(publicHex)
	pub := ed25519.PublicKey(raw)
	point, err := new(edwards25519.Point).SetBytes(pub)
	if err != nil || !bytes.Equal(point.Bytes(), pub) ||
		new(edwards25519.Point).MultByCofactor(point).Equal(edwards25519.NewIdentityPoint()) == 1 {
		return "", errors.New("invalid Ed25519 public key")
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", err
	}

	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialAgent(socket, dialer.Dial)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return "", err
	}
	sig, err := requestSignature(conn, key, msg)
	if err != nil {
		return "", err
	}
	if sig == nil || sig.Format != ssh.KeyAlgoED25519 || len(sig.Rest) != 0 ||
		!ed25519.Verify(pub, msg, sig.Blob) {
		return "", errors.New("invalid Ed25519 agent signature")
	}
	return hex.EncodeToString(sig.Blob), nil
}

func requestSignature(conn net.Conn, key ssh.PublicKey, msg []byte) (sig *ssh.Signature, err error) {
	// x/crypto/ssh/agent v0.41 panics on unexpected response types (e.g. SSH_AGENT_SUCCESS).
	defer func() {
		if recover() != nil {
			sig, err = nil, errors.New("unexpected signing agent response")
		}
	}()
	return agent.NewClient(conn).Sign(key, msg)
}
