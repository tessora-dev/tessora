package registry

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"example.com/tessora/examples"
)

const AgentDigest = "8c2d4d8f436c50ddeec111011eb98278bba8ff915ad5eec59381451e5eadac71"

var Agents = sync.OnceValues(func() (map[string]Capability, error) {
	b, err := examples.Manifests.ReadFile("agents.json")
	if err != nil {
		return nil, err
	}
	return verifyAgents(b)
})

func verifyAgents(b []byte) (map[string]Capability, error) {
	key, _ := hex.DecodeString("6d657cde2092edd94f8b110ee7ce8e1e98bcff40b61432e2a1bf685de6a12760")
	sig, _ := hex.DecodeString("ffbdaa07b3ba1f5eebec23fa9fe03762cbbc13421d5e9620b206fb98ec3f9d24c97c8b8aa1a6f8a8f5e0b13dbebd2296ed7448bd5d98740b0b3c36136910340d")
	if !ed25519.Verify(key, b, sig) || fmt.Sprintf("%x", sha256.Sum256(b)) != AgentDigest {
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
		result[m["name"].(string)+"@"+m["version"].(string)] = Capability{AgentDigest, in, out}
	}
	return result, nil
}
