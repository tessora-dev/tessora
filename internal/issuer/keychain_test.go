package issuer

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func TestKeychainCustody(t *testing.T) {
	var seed, metadata [32]byte
	var reads int
	var exists bool
	duplicate := errors.New("duplicate")
	item := func(op int, d, p *[32]byte) error {
		switch op {
		case createItem:
			if exists {
				return duplicate
			}
			exists = true
			seed, metadata = *d, *p
		case readMetadata:
			*d = metadata
		case readSecret:
			reads++
			*d = seed
		default:
			t.Fatal("unknown operation")
		}
		return nil
	}
	pub, err := publicItem(true, item)
	if err != nil || !bytes.Equal(pub, metadata[:]) {
		t.Fatal("create")
	}
	prior := seed
	if _, err := publicItem(true, item); err != duplicate || seed != prior {
		t.Fatal("overwrite")
	}
	if got, err := publicItem(false, item); err != nil || !bytes.Equal(pub, got) || reads != 0 {
		t.Fatal("public read accessed secret")
	}
	key := hex.EncodeToString(pub)
	alternate := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)).Public().(ed25519.PublicKey)
	if checkControl(hex.EncodeToString(alternate), item) != ErrKeychainMismatch || reads != 0 {
		t.Fatal("wrong public key read the secret")
	}
	if err := checkControl(key, func(int, *[32]byte, *[32]byte) error { return duplicate }); err != duplicate {
		t.Fatal("metadata error hidden")
	}
	msg := []byte(agentPrefix + strings.Repeat("a", 64) + "\n")
	for _, bad := range [][]byte{nil, msg[1:], append(bytes.Clone(msg), 'x'), []byte(agentPrefix + strings.Repeat("A", 64) + "\n")} {
		if sig, err := signItem(key, bad, item); err == nil || sig != "" {
			t.Fatal("message accepted")
		}
	}
	metadata[0] ^= 1
	if sig, err := signItem(key, msg, item); err == nil || sig != "" || reads != 0 {
		t.Fatal("metadata mismatch")
	}
	metadata[0] ^= 1
	denied := func(op int, d, p *[32]byte) error {
		if op == readSecret {
			return errors.New("denied")
		}
		return item(op, d, p)
	}
	if sig, err := signItem(key, msg, denied); err == nil || sig != "" {
		t.Fatal("denied read")
	}
	if checkControl(key, denied) == nil || checkControl("", item) == nil {
		t.Fatal("control fail-open")
	}
	seed[0] ^= 1
	if checkControl(key, item) == nil {
		t.Fatal("control accepted wrong seed")
	}
	if sig, err := signItem(key, msg, item); err == nil || sig != "" {
		t.Fatal("wrong seed")
	}
	seed[0] ^= 1
	sig, err := signItem(key, msg, item)
	raw, e := hex.DecodeString(sig)
	if err != nil || e != nil || reads != 3 || !ed25519.Verify(pub, msg, raw) {
		t.Fatal("in-memory signature failed")
	}
	if err := checkControl(key, item); err != nil {
		t.Fatal("control check")
	}
}

func TestKeychainPublicReadback(t *testing.T) {
	bad := func(_ int, d, _ *[32]byte) error { clear(d[:]); return nil }
	if pub, err := publicItem(true, bad); err == nil || pub != nil {
		t.Fatal("unverified creation")
	}
	if pub, err := publicItem(false, bad); err == nil || pub != nil {
		t.Fatal("invalid metadata")
	}
}
