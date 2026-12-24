package pack

import (
	"sync"

	"example.com/tessora/examples"
	"example.com/tessora/internal/registry"
)

const AgentDigest = "8c2d4d8f436c50ddeec111011eb98278bba8ff915ad5eec59381451e5eadac71"
const agentKey = "6d657cde2092edd94f8b110ee7ce8e1e98bcff40b61432e2a1bf685de6a12760"
const agentSignature = "ffbdaa07b3ba1f5eebec23fa9fe03762cbbc13421d5e9620b206fb98ec3f9d24c97c8b8aa1a6f8a8f5e0b13dbebd2296ed7448bd5d98740b0b3c36136910340d"

// Catalog construction also visits inactive packs. Verify only on first use.
var loadAgents = sync.OnceValues(func() (*registry.AgentBundle, error) {
	b, err := examples.Manifests.ReadFile("agents.json")
	if err != nil {
		return nil, err
	}
	return registry.VerifyAgents(b, agentKey, agentSignature, registry.Package{
		Digest: AgentDigest, Publisher: "Tessora development", Isolation: "Python worker process", Egress: "none", Cost: "640 micro-USD per simulated call", Review: "signed fixture",
	})
})
