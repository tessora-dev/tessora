package verify

import "strings"

// Evaluate each alternative as a complete requirement. The service path
// must bind the peer as well as the bearer, even on mixed-principal routes.
func checkSecurity(op, api, a object, bridge bool) {
	identity := object{"identity": []string{}}
	service := object{"identity": []string{}, "peer": []string{}}
	var want []object
	if bridge {
		require(hash(a["x-principal"]) == hash([]string{"service"}) && hash(op["x-require-mtls-for"]) == hash(a["x-require-mtls-for"]), "peer_binding")
		want = []object{service}
	} else {
		switch a["x-principal"] {
		case "human":
			want = []object{identity}
		case "service":
			want = []object{service}
		case "both":
			want = []object{identity, service}
		default:
			require(false, "principal")
		}
	}
	security, ok := op["security"]
	if !ok {
		security = api["security"]
	}
	require(hash(security) == hash(want), "peer_binding")
	errors, listed := a["errors"].(object)
	count := 0
	for status, resp := range op["responses"].(object) {
		if strings.HasPrefix(status, "2") {
			continue
		}
		count++
		schema := pointer(resp, "/content/application~1json/schema")
		if !bridge {
			schema = pointer(schema, "/allOf/1")
		}
		reasons := pointer(schema, "/properties/reason/enum").([]any)
		require(len(reasons) > 0, "missing_reason")
		if listed {
			value := errors[status]
			if text, ok := value.(string); ok {
				value = strings.Fields(text)
			}
			require(hash(reasons) == hash(value), "error_binding")
		}
	}
	require(count > 0 && (!listed || count == len(errors)), "error_count")
}
