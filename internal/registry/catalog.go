// Package registry resolves the pinned, offline development catalog.
package registry

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	schema "github.com/santhosh-tekuri/jsonschema/v6"

	"example.com/tessora/contracts"
	"example.com/tessora/internal/canonical"
	"example.com/tessora/sdk/go/pack"
)

//go:embed echo.json length.json
var textManifests embed.FS

func Digest(v any) (string, error) { return canonical.Digest(v) }

type offline struct{}

func (offline) Load(string) (any, error) { return nil, errors.New("unregistered schema") }

func compile(doc any) (*schema.Schema, error) {
	c := schema.NewCompiler()
	c.DefaultDraft(schema.Draft2020)
	c.UseLoader(offline{})
	const url = "https://wf.example/local"
	if err := c.AddResource(url, doc); err != nil {
		return nil, err
	}
	return c.Compile(url)
}

func contract(name string) (*schema.Schema, error) {
	b, err := contracts.Schemas.ReadFile(name + ".schema.json")
	if err != nil {
		return nil, err
	}
	var doc any
	if err = json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	return compile(doc)
}

type Capability struct {
	Digest          string
	Inputs, Outputs *schema.Schema
}
type Catalog struct {
	Tasks     map[string]pack.Task
	Workflow  *schema.Schema
	Providers map[string]Capability
}

// Development returns shared read-only schemas. Only the shipped pure
// providers are trusted. A workflow cannot select a catalog path.
var Development = sync.OnceValues(func() (*Catalog, error) {
	workflow, err := contract("workflow")
	if err != nil {
		return nil, err
	}
	manifest, err := contract("capability")
	if err != nil {
		return nil, err
	}
	cat := &Catalog{Workflow: workflow, Providers: map[string]Capability{}}
	for _, file := range []string{"echo.json", "length.json"} {
		b, err := textManifests.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var m map[string]any
		if json.Unmarshal(b, &m) != nil || manifest.Validate(m) != nil || m["effect"] != "pure" || len(m["permissions"].([]any)) != 0 {
			return nil, fmt.Errorf("invalid M1 manifest %s", file)
		}
		key := m["name"].(string) + "@" + m["version"].(string)
		if _, ok := cat.Providers[key]; ok {
			return nil, errors.New("ambiguous manifest")
		}
		digest, err := Digest(m)
		if err != nil {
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
		cat.Providers[key] = Capability{digest, in, out}
	}
	if !signed(cat) {
		return nil, errors.New("untrusted development catalog")
	}
	return cat, nil
})

var ControlSchema = sync.OnceValues(func() (*schema.Schema, error) { return contract("workflow-control") })
