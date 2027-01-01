package registry

import (
	"encoding/json"
	"sync"
	"unicode/utf8"

	"github.com/gowebpki/jcs"
	schema "github.com/santhosh-tekuri/jsonschema/v6"

	"example.com/tessora/contracts"
)

var wire = sync.OnceValues(func() (map[string]*schema.Schema, error) {
	msg, err := contract("message")
	if err != nil {
		return nil, err
	}
	schemas := map[string]*schema.Schema{"message": msg}
	versions, err := contract("workflow-versions")
	if err != nil {
		return nil, err
	}
	schemas["workflowVersions"] = versions
	packs, err := contract("pack-lifecycle")
	if err != nil {
		return nil, err
	}
	schemas["managePacks"] = packs
	recovery, err := contract("workflow-recovery")
	if err != nil {
		return nil, err
	}
	schemas["recoverWorkflow"] = recovery
	traffic, err := contract("traffic-start")
	if err != nil {
		return nil, err
	}
	schemas["startRouted"] = traffic
	incidents, err := contract("workflow-incidents")
	if err != nil {
		return nil, err
	}
	schemas["reviewIncidents"] = incidents
	effects, err := contract("workflow-effects")
	if err != nil {
		return nil, err
	}
	schemas["reviewEffects"] = effects
	runtimes, err := contract("workflow-runtimes")
	if err != nil {
		return nil, err
	}
	schemas["manageRuntimes"] = runtimes
	reply, err := contract("workflow-reply")
	if err != nil {
		return nil, err
	}
	schemas["replyWait"] = reply
	b, err := contracts.Schemas.ReadFile("openapi.json")
	if err != nil {
		return nil, err
	}
	var api struct {
		Paths map[string]map[string]struct {
			OperationID string
			RequestBody struct {
				Content map[string]struct{ Schema any }
			}
		}
	}
	if err = json.Unmarshal(b, &api); err != nil {
		return nil, err
	}
	for _, ops := range api.Paths {
		op, ok := ops["post"]
		if !ok {
			continue
		}
		s, err := compile(op.RequestBody.Content["application/json"].Schema)
		if err != nil {
			return nil, err
		}
		schemas[op.OperationID] = s
	}
	return schemas, nil
})

// Decode verifies strict JSON (including duplicate names) before typed decoding.
func Decode(op string, b []byte, dst any) bool {
	schemas, err := wire()
	if err != nil || schemas[op] == nil || !utf8.Valid(b) || !json.Valid(b) {
		return false
	}
	var v any
	if json.Unmarshal(b, &v) != nil || schemas[op].Validate(v) != nil {
		return false
	}
	if _, err = jcs.Transform(b); err != nil {
		return false
	}
	return json.Unmarshal(b, dst) == nil
}
