package pack

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestBuildEvidence(t *testing.T) {
	publisher, pk, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	builder, bk, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	key := hex.EncodeToString(builder)
	task := Task{Uses: "inspection.check@1.0.0", Effect: "pure", Inputs: Ports{"asset": "string"}, Outputs: Ports{"hold": "boolean"}}
	data, e := (Bundle{Version, []Edition{{Identity{"inspection", "1.0.0", "Inspection"}, []Task{task}}}}).Encode()
	if e != nil {
		t.Fatal(e)
	}
	r := Release{ReleaseVersion, Pin(publisher), "team", "lab", Pin(data), map[string]string{task.Uses: "sha256:" + strings.Repeat("a", 64)}, 1, 100}
	release := func(r Release) Verified {
		m, e := r.Message()
		if e != nil {
			t.Fatal(e)
		}
		raw, e := (Envelope{r, hex.EncodeToString(ed25519.Sign(pk, m))}).Encode()
		if e != nil {
			t.Fatal(e)
		}
		v, e := VerifyRelease(data, raw, Pin(data), hex.EncodeToString(publisher), r.Tenant, r.Namespace, time.Unix(20, 0))
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	v := release(r)
	b := Build{BuildVersion, "inspection", Pin(builder), Pin([]byte("archive")), v.Permit().Digest}
	sign := func(b Build, k ed25519.PrivateKey) []byte {
		m, e := b.Message()
		if e != nil {
			t.Fatal(e)
		}
		raw, e := (Attestation{b, hex.EncodeToString(ed25519.Sign(k, m))}).Encode()
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	proof := sign(b, bk)
	a, e := v.WithBuild(proof, key)
	if e != nil || a.Permit().Digest != Pin(proof) || a.Provenance() != b || !a.VerifySource(strings.NewReader("archive")) || a.VerifySource(strings.NewReader("different")) {
		t.Fatal("source verification")
	}
	deny := func(v Verified, raw []byte, k string) {
		t.Helper()
		if _, e := v.WithBuild(raw, k); e == nil {
			t.Fatal("invalid provenance accepted")
		}
	}
	deny(Verified{}, proof, key)
	deny(a, proof, key)
	deny(v, proof, "")
	deny(v, proof, strings.ToUpper(key))
	deny(v, sign(b, pk), key)
	deny(v, append(proof, ' '), key)
	deny(v, bytes.Replace(proof, []byte(`"build":`), []byte(`"build":{},"build":`), 1), key)
	deny(v, bytes.Replace(proof, []byte("inspection"), []byte("partner"), 1), key)
	bad := b
	bad.Builder = Pin(publisher)
	deny(v, sign(bad, pk), hex.EncodeToString(publisher))
	bad = b
	bad.Developer = "bad/role"
	deny(v, sign(bad, bk), key)
	bad = b
	bad.SourceSHA256 = strings.Repeat("0", 64)
	deny(v, sign(bad, bk), key)
	bad = b
	bad.API = "v2"
	deny(v, sign(bad, bk), key)
	other := r
	other.Namespace = "other"
	deny(release(other), proof, key)
	other = r
	other.Tenant = "other"
	deny(release(other), proof, key)
	other = r
	other.Expires++
	deny(release(other), proof, key)
	r.Images[task.Uses] = "sha256:" + strings.Repeat("b", 64)
	deny(release(r), proof, key)
}
