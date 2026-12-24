package registry

import (
	"encoding/json"
	"sync"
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

// TextPackage returns a fresh projection of the signed M1 catalog.
func TextPackage() (Package, error) {
	text, err := TextDigest()
	if err != nil {
		return Package{}, err
	}
	pkg := Package{Digest: text, Publisher: "Tessora development", Isolation: "Go worker process", Egress: "none", Cost: "0", Review: "signed fixture"}
	for _, file := range []string{"echo.json", "length.json"} {
		b, err := textManifests.ReadFile(file)
		if err != nil {
			return Package{}, err
		}
		var m map[string]any
		if err = json.Unmarshal(b, &m); err != nil {
			return Package{}, err
		}
		pkg.Manifests = append(pkg.Manifests, m)
	}
	return pkg, nil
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
