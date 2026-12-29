package verify

import "testing"

// Multiple bad examples must not make the evidence depend on Go map order.
func TestIssue18StableErrorOrder(t *testing.T) {
	paths := object{}
	for _, id := range []string{"d", "c", "b", "a"} {
		media := object{"schema": object{"type": "integer"}, "example": "bad"}
		paths["/"+id] = object{"get": object{"operationId": id, "responses": object{"200": object{"content": object{"application/json": media}}}}}
	}
	doc := object{"openapi": "3.1.0", "paths": paths, "components": object{}}
	seen := map[string]int{}
	for range 64 {
		ev := object{}
		var ops, examples int
		fails(t, "openapi_example", func() { checkAPI(doc, ev, &ops, &examples) })
		seen[ev["case"].(string)]++
	}
	if seen["a"] != 64 {
		t.Fatalf("unstable first error: %v", seen)
	}
	refs := object{"a": object{"$ref": "#/missing"}, "z": object{"$ref": "external"}}
	for range 64 {
		fails(t, "unresolved_reference", func() { local(refs, refs) })
	}
}
