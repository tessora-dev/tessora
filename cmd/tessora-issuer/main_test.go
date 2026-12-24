package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestEnroll(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	raw := ssh.MarshalAuthorizedKey(key)
	args := []string{"enroll", "--trust-sha256", strings.Repeat("a", 64), "--not-before", "2026-12-01T00:00:00Z", "--not-after", "2027-01-01T00:00:00Z"}
	for _, tc := range []struct {
		input []byte
		ok    bool
	}{
		{raw, true}, {bytes.Repeat(raw, 2), false}, {[]byte("confidential-placeholder"), false}, {append([]byte("restrict "), raw...), false},
	} {
		var out, log bytes.Buffer
		code := run(args, bytes.NewReader(tc.input), &out, &log, clock)
		if (code == 0) != tc.ok || (tc.ok && !strings.Contains(out.String(), hex.EncodeToString(pub))) || (!tc.ok && out.Len() != 0) || strings.Contains(log.String(), "confidential-placeholder") {
			t.Fatalf("unexpected result %d", code)
		}
	}
}

func clock() time.Time { return time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC) }

func TestIssuerMissingInputs(t *testing.T) {
	for _, cmd := range []string{"check", "verify", "sign"} {
		var out, log bytes.Buffer
		if code := run([]string{cmd}, strings.NewReader(""), &out, &log, clock); code != 2 || out.Len() != 0 {
			t.Fatalf("%s code=%d", cmd, code)
		}
	}
}
