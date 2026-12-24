package registry

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
)

// AgentBundle keeps execution and package discovery bound to the same signed bytes.
type AgentBundle struct {
	providers map[string]Capability
	raw       string
	metadata  Package
}

func (a *AgentBundle) Empty() bool { return a == nil || len(a.providers) == 0 }

func (a *AgentBundle) Digest() string { return a.metadata.Digest }

func (a *AgentBundle) Capabilities() map[string]Capability { return maps.Clone(a.providers) }

func (a *AgentBundle) Package() (Package, error) {
	pkg := a.metadata
	err := json.Unmarshal([]byte(a.raw), &pkg.Manifests)
	return pkg, err
}

// VerifyAgents accepts pins supplied by trusted native assembly only.
func VerifyAgents(b []byte, publicKey, signature string, metadata Package) (*AgentBundle, error) {
	key, kerr := hex.DecodeString(publicKey)
	sig, serr := hex.DecodeString(signature)
	if kerr != nil || serr != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, b, sig) || fmt.Sprintf("%x", sha256.Sum256(b)) != metadata.Digest {
		return nil, errors.New("untrusted agent bundle")
	}
	schema, err := contract("capability")
	if err != nil {
		return nil, err
	}
	var manifests []map[string]any
	if err = json.Unmarshal(b, &manifests); err != nil {
		return nil, err
	}
	result := map[string]Capability{}
	for _, m := range manifests {
		if err = schema.Validate(m); err != nil {
			return nil, err
		}
		in, err := compile(m["inputs"])
		if err != nil {
			return nil, err
		}
		out, err := compile(m["outputs"])
		if err != nil {
			return nil, err
		}
		result[m["name"].(string)+"@"+m["version"].(string)] = Capability{metadata.Digest, in, out}
	}
	metadata.Manifests = nil
	return &AgentBundle{result, string(b), metadata}, nil
}
