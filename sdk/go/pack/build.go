package pack

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"time"
)

const BuildVersion = "tessora.pack.build/v1"

// Build binds an independent builder's source snapshot to all the image IDs
// and scope in an exact signed release. Use one source archive per release.
type Build struct {
	API           string `json:"apiVersion"`
	Developer     string `json:"developer"`
	Builder       string `json:"builder"`
	SourceSHA256  string `json:"sourceSHA256"`
	ReleaseSHA256 string `json:"releaseSHA256"`
}
type Attestation struct {
	Build     Build  `json:"build"`
	Signature string `json:"signature"`
}

func (b Build) Message() ([]byte, error) {
	body, err := json.Marshal(b)
	if err != nil {
		return nil, invalid
	}
	return append([]byte(BuildVersion+"\n"), body...), nil
}
func (a Attestation) Encode() ([]byte, error) {
	raw, e := json.Marshal(a)
	if e != nil || len(raw) >= MaxSize {
		return nil, invalid
	}
	return append(raw, '\n'), nil
}

// WithBuild returns a new identity. A missing or invalid proof never
// falls back to the release-only identity.
func (v Verified) WithBuild(raw []byte, builderKey string) (Verified, error) {
	var a Attestation
	if v.digest == "" || v.build.API != "" || len(raw) > MaxSize || json.Unmarshal(raw, &a) != nil {
		return Verified{}, invalid
	}
	exact, e := a.Encode()
	b := a.Build
	if e != nil || !bytes.Equal(exact, raw) || b.API != BuildVersion || !id.MatchString(b.Developer) || b.ReleaseSHA256 != v.digest || !imageID.MatchString("sha256:"+b.SourceSHA256) || b.SourceSHA256 == strings.Repeat("0", 64) || b.Builder == v.release.Publisher {
		return Verified{}, invalid
	}
	msg, e := b.Message()
	if e != nil || !validSignature(builderKey, b.Builder, a.Signature, msg) {
		return Verified{}, invalid
	}
	v.build = b
	v.digest = Pin(raw)
	return v, nil
}

func LoadAttested(file, receipt, pin, publisher, tenant, ns, proof, builder string, now time.Time) (Verified, error) {
	v, e := LoadRelease(file, receipt, pin, publisher, tenant, ns, now)
	if e != nil {
		return Verified{}, invalid
	}
	// Existing 021 permits only. The host must still check the database.
	if proof == "" && builder == "" {
		return v, nil
	}
	raw, e := readFile(proof)
	if e != nil {
		return Verified{}, invalid
	}
	return v.WithBuild(raw, builder)
}

// VerifySource checks the bytes reviewed by an operator against the signed
// source pin. Only the builder can attest how the binary was produced.
func (v Verified) VerifySource(source io.Reader) bool {
	h := sha256.New()
	n, err := io.Copy(h, source)
	return err == nil && n > 0 && v.build.SourceSHA256 == hex.EncodeToString(h.Sum(nil))
}
func (v Verified) Provenance() Build { return v.build }
