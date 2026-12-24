package registry

import (
	"encoding/json"
	"sync"

	"example.com/tessora/examples"
)

type Package struct {
	Digest    string           `json:"digest"`
	Publisher string           `json:"publisher"`
	Isolation string           `json:"isolation"`
	Egress    string           `json:"egress"`
	Cost      string           `json:"cost"`
	Review    string           `json:"review"`
	Manifests []map[string]any `json:"manifests"`
}

// Each installation selects an immutable signed bundle. A network URL,
// manifest supplied by a client or new isolation class is never loadable.
var TextDigest = sync.OnceValues(func() (string, error) {
	c, err := Development()
	if err != nil {
		return "", err
	}
	lock := map[string]string{}
	for k, v := range c.Providers {
		lock[k] = v.Digest
	}
	return Digest(lock)
})

// Keep the base catalog independent of the optional signed agent bundle.
var basePackages = sync.OnceValues(func() ([]Package, error) { return readPackages(false) })
var agentPackages = sync.OnceValues(func() ([]Package, error) { return readPackages(true) })

func Packages(includeAgents bool) ([]Package, error) {
	if includeAgents {
		return agentPackages()
	}
	return basePackages()
}

func readPackages(includeAgents bool) ([]Package, error) {
	text, err := TextDigest()
	if err != nil {
		return nil, err
	}

	out := []Package{
		{text, "Tessora development", "Go worker process", "none", "0", "signed fixture", nil},
	}
	files := []string{"echo.json", "length.json"}
	if includeAgents {
		if _, err = Agents(); err != nil {
			return nil, err
		}
		out = append(out, Package{AgentDigest, "Tessora development", "Python worker process", "none", "640 micro-USD per simulated call", "signed fixture", nil})
		files = append(files, "agents.json")
	}
	for _, file := range files {
		b, err := examples.Manifests.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if file == "agents.json" {
			if err = json.Unmarshal(b, &out[1].Manifests); err != nil {
				return nil, err
			}
			continue
		}
		var m map[string]any
		if err = json.Unmarshal(b, &m); err != nil {
			return nil, err
		}
		out[0].Manifests = append(out[0].Manifests, m)
	}
	return out, nil
}

// Compare treats every unproven contract change as incompatible. It never
// compiles, resolves references from, or registers the proposed manifest.
func Compare(current, proposed map[string]any) []string {
	changes := []string{}
	for _, field := range []string{"name", "inputs", "outputs", "effect", "permissions", "resources", "timeoutSeconds", "errors"} {
		a, e1 := Digest(current[field])
		b, e2 := Digest(proposed[field])
		if e1 != nil || e2 != nil || a != b {
			changes = append(changes, "/"+field)
		}
	}
	return changes
}
