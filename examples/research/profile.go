// Package research owns the edition's synthetic records and approval example.
// Its fixture keys and price assumptions have no deployment authority.
package research

import (
	"encoding/json"
	"errors"
	"time"

	"example.com/tessora/internal/dataflow"
	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
)

type Profile struct {
	Schema, Layout, Source, Positions []byte
	Resolve                           dataflow.Resolver
}

func Load(files map[string][]byte) (Profile, error) {
	at := time.Date(2026, 12, 19, 0, 0, 20, 0, time.UTC)
	payload, ok := verify.SignedFixture(files["registry/fixtures/signed-bundle.json"], files["registry/fixtures/bundle-key.json"], "tessora-bundle-v1", at)
	if !ok {
		return Profile{}, errors.New("bundle signature")
	}
	var input, output, capability, binding dataflow.Object
	for path, out := range map[string]*dataflow.Object{
		"fixtures/tool-input-shape.json": &input, "fixtures/tool-output-shape.json": &output,
		"registry/fixtures/capability.json": &capability, "registry/fixtures/binding.json": &binding,
	} {
		if e := json.Unmarshal(files[path], out); e != nil {
			return Profile{}, e
		}
	}
	resolver := func(n dataflow.Node) (dataflow.Contract, error) {
		if n.Bundle != native.Digest(payload) || n.Capability != native.Digest(capability) || n.Binding != native.Digest(binding) || binding["capability"] != n.Capability || capability["inputSchema"] != native.Digest(input) || capability["outputSchema"] != native.Digest(output) || capability["effect"] != n.Effect {
			return dataflow.Contract{}, errors.New("unreviewed capability")
		}
		return dataflow.Contract{Input: input, Output: output, Estimated: 95, Maximum: 200}, nil
	}
	return Profile{files["engineering/contracts/flow.schema.json"], files["engineering/contracts/layout.schema.json"], files["engineering/fixtures/flow.json"], files["engineering/fixtures/layout.json"], resolver}, nil
}
