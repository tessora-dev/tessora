package verify

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	js "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"go.yaml.in/yaml/v3"
)

func compile(v any) (*js.Schema, error) {
	c := js.NewCompiler()
	c.DefaultDraft(js.Draft2020)
	c.AssertFormat()
	c.UseLoader(js.SchemeURLLoader{})
	const name = "urn:tessora:offline"
	if err := c.AddResource(name, v); err != nil {
		return nil, err
	}
	return c.Compile(name)
}
func pointer(v any, path string) any {
	if path == "" {
		return v
	}
	require(strings.HasPrefix(path, "/"), "bad_pointer")
	for _, token := range strings.Split(path[1:], "/") {
		token = strings.NewReplacer("~1", "/", "~0", "~").Replace(token)
		switch a := v.(type) {
		case object:
			var ok bool
			v, ok = a[token]
			require(ok, "unresolved_reference")
		case []any:
			var i int
			_, e := fmt.Sscan(token, &i)
			require(e == nil && fmt.Sprint(i) == token && i >= 0 && i < len(a), "bad_index")
			v = a[i]
		default:
			require(false, "bad_reference")
		}
	}
	return v
}
func local(v, doc any) {
	switch a := v.(type) {
	case []any:
		for _, x := range a {
			local(x, doc)
		}
	case object:
		for _, k := range slices.Sorted(maps.Keys(a)) {
			x := a[k]
			if k == "$ref" {
				s := x.(string)
				require(strings.HasPrefix(s, "#"), "external_reference")
				pointer(doc, s[1:])
			}
			local(x, doc)
		}
	}
}
func failure(e *js.ValidationError, want string) bool {
	p := ""
	for _, s := range e.InstanceLocation {
		p += "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(s)
	}
	var keys []string
	switch k := e.ErrorKind.(type) {
	case *kind.AnyOf:
		// A rejected nullable union fails at the union value.
		return p == want
	case *kind.OneOf:
		// Discriminated fixtures isolate one error in the selected branch.
		// Ignore alternatives with multiple errors and reject ambiguous cases.
		var selected *js.ValidationError
		for _, c := range e.Causes {
			if n := len(c.InstanceLocation); n > 0 && c.InstanceLocation[n-1] == "action" {
				continue // Wrong action discriminator.
			}
			if len(c.Causes) == 0 {
				if selected != nil {
					return false
				}
				selected = c
			}
		}
		return selected != nil && failure(selected, want)
	case *kind.Required:
		keys = k.Missing
	case *kind.AdditionalProperties:
		keys = k.Properties
	}
	if len(keys) > 0 {
		return p+"/"+strings.NewReplacer("~", "~0", "/", "~1").Replace(keys[0]) == want
	}
	if len(e.Causes) > 0 {
		return failure(e.Causes[0], want)
	}
	return p == want
}

func schemas(f files, ev object) {
	total, negative, examples, ops := 0, 0, 0, 0
	var diagnostics []object
	keys := fixtureKeys(f)
	for _, p := range append(profiles, frozen) {
		controls := "controls"
		if p == "" || p == frozen {
			controls = "positive-controls"
		}
		set := map[string]*js.Schema{}
		location := p + "acceptance/" + controls + ".json"
		entries := f.obj(location)
		for i, name := range slices.Sorted(maps.Keys(entries)) {
			file := entries[name]
			key := "contracts/" + name + ".schema.json"
			ev["case"] = p + key
			raw := f.obj(p + key)
			local(raw, raw)
			schema, e := compile(raw)
			require(e == nil, "bad_schema")
			path, ref, _ := strings.Cut(file.(string), "#")
			var example any
			if path == "examples/fork.yaml" {
				require(yaml.Unmarshal(f[p+path], &example) == nil, "invalid_yaml")
				example = parse(canon(example))
			} else {
				example = pointer(f.get(p+path), ref)
			}
			if schema.Validate(example) != nil {
				// The index identifies the sorted control without echoing
				// attacker-controlled keys, paths or example contents.
				ev["location"] = location
				ev["sortedControlIndex"] = i
				require(false, "invalid_example")
			}
			set[key] = schema
			total++
		}
		for _, entry := range f.list(p + "acceptance/negative.json") {
			row := entry.(object)

			ev["case"] = p + row["id"].(string)
			ev["pointer"] = row["pointer"]
			key, input, control := row["schema"], row["input"], row["control"]
			if p == frozen {
				key, input, control = row["documentSchema"], row["fixture"], row["positiveControl"]
			} else if p != "" {
				key = "contracts/" + key.(string) + ".schema.json"
			}
			schema := set[key.(string)]
			require(schema != nil && schema.Validate(f.get(p+control.(string))) == nil, "negative_control")
			err, ok := schema.Validate(f.get(p + input.(string))).(*js.ValidationError)
			diag := object{"case": ev["case"], "expectedPhase": row["phase"], "pointer": row["pointer"], "observed": "schema"}
			diagnostics = append(diagnostics, diag)
			if row["phase"] != "schema" {
				require(!ok, "premature_rejection")
				kind := strings.TrimSuffix(strings.TrimPrefix(key.(string), "contracts/"), ".schema.json")
				ctx := negativeContext{f, keys, p, kind, control.(string)}
				phase, ptr := ctx.reject(f.obj(p + control.(string)))
				require(phase == "" && ptr == "", "rejected_control")
				phase, ptr = ctx.reject(f.obj(p + input.(string)))
				require(phase != "" && phase == row["phase"], "rejection_phase")
				require(ptr == row["pointer"], "semantic_pointer")
				diag["observed"] = phase
				diag["pointer"] = ptr
				continue
			}
			require(ok && failure(err, row["pointer"].(string)), "negative_pointer")
			negative++
		}
		ev["pointer"] = ""
		docs := []string{"openapi"}
		if p == frozen {
			docs = append(docs, "local.openapi", "gateway.openapi", "conductor.openapi")
		}
		for _, doc := range docs {
			name := p + "contracts/" + doc + ".json"
			ev["case"] = name
			api := f.obj(name)
			checkAuthority(f, p, doc, api)
			checkAPI(api, ev, &ops, &examples)
		}
	}
	for _, dir := range []string{"bridge", "applications/payment", "applications/procurement"} {
		name := frozen + dir + "/openapi.json"
		ev["case"] = name
		api := f.obj(name)
		if dir == "bridge" {
			checkAuthority(f, frozen+"bridge/", "openapi", api)
		}
		checkAPI(api, ev, &ops, &examples)
	}
	additional := 0
	for _, name := range slices.Sorted(maps.Keys(f)) {
		raw := f[name]
		if !strings.HasPrefix(name, frozen) || strings.Contains(name, "/legacy/") || !strings.HasSuffix(name, ".schema.json") || strings.HasPrefix(name, frozen+"contracts/") {
			continue
		}
		ev["case"] = name
		schema, e := compile(parse(raw))
		require(e == nil, "additional_schema")
		if strings.Contains(name, "/applications/") {
			require(schema.Validate(f.get(strings.TrimSuffix(name, ".schema.json")+".json")) == nil, "application_example")
		}
		additional++
	}
	ev["additionalSchemas"] = additional
	require(additional == 24, "additional_count")

	require(total == 301 && negative == 45 && ops == 113 && examples == 123 && len(diagnostics) == 118, "coverage")
	ev["case"] = "schemas"
	require(digest(f["SHA256SUMS"]) == manifestPin && manifest(f, "") == 1297, "edition_manifest")
	ev["diagnostics"] = diagnostics
	ev["controls"] = total
	ev["negative"] = negative
	ev["examples"] = examples
	ev["operations"] = ops
	require(manifest(f, "") == 1297 && digest(f["SHA256SUMS"]) == manifestPin, "edition_manifest")
}

// Compare static HTTP declarations only. Service roles and RLS need the
// separate authority driver, even when every contract agrees.
func checkAuthority(f files, p, doc string, api object) {
	name := "authority.json"
	bridge := p == frozen+"bridge/"

	if p == frozen {
		name = "authority-matrix.json"
	}
	paths := api["paths"].(object)
	seen := map[string]bool{}
	authority := p + "contracts/" + name
	if bridge {
		authority = p + "authority.json"
	}
	for _, entry := range f.list(authority) {
		a := entry.(object)
		if p == frozen && a["document"] != doc {
			continue
		}
		method, path := a["method"].(string), a["path"].(string)
		op := paths[path].(object)[method].(object)
		id := op["operationId"].(string)
		expected := a["operation"].(string)
		if bridge {
			expected = "bridge_" + expected
		}
		require(!seen[id] && id == expected, "operation_id")
		seen[id] = true
		if p == frozen {
			security, ok := op["security"]
			if !ok {
				security = api["security"]
			}
			require(hash(security) == hash(a["security"]), "security")
			for k, v := range a["extensions"].(object) {
				value, ok := op[k]
				if !ok {
					value = api[k]
				}
				require(hash(value) == hash(v), "authority_extension")
			}
			continue
		}
		checkSecurity(op, api, a, bridge)
		for _, k := range []string{"x-principal", "x-permission", "x-idempotency"} {
			require(hash(op[k]) == hash(a[k]), "authority_extension")
		}
		shape := func(body any) any {
			if body == nil {
				return nil
			}
			return strings.TrimPrefix(pointer(body, "/content/application~1json/schema/$ref").(string), "#/components/schemas/")
		}
		require(shape(op["requestBody"]) == a["request"], "request_binding")
		for code, response := range op["responses"].(object) {
			if strings.HasPrefix(code, "2") {
				require(shape(response) == a["response"], "response_binding")
			}
		}
	}
	for _, entry := range paths {
		for method, op := range entry.(object) {
			if method != "parameters" {
				require(seen[op.(object)["operationId"].(string)], "unlisted_operation")
			}
		}
	}
}

func checkAPI(api object, ev object, operations, exampleCount *int) {
	ops, examples := 0, 0
	require(strings.HasPrefix(api["openapi"].(string), "3.1."), "openapi_version")
	local(api, api)
	paths := api["paths"].(object)
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		item := paths[path].(object)
		for _, method := range slices.Sorted(maps.Keys(item)) {
			op := item[method]
			if method == "parameters" {
				continue
			}
			a := op.(object)
			ev["case"] = a["operationId"].(string)
			ops++
			check := func(body any) {
				content, _ := body.(object)["content"].(object)
				for _, mediaType := range slices.Sorted(maps.Keys(content)) {
					v := content[mediaType]
					media := v.(object)
					schema, e := compile(object{"components": api["components"], "allOf": []any{media["schema"]}})
					require(e == nil, "openapi_schema")
					valid := func(example any) { require(schema.Validate(example) == nil, "openapi_example"); examples++ }
					if x, ok := media["example"]; ok {
						valid(x)
					}
					xs, _ := media["examples"].(object)
					for _, name := range slices.Sorted(maps.Keys(xs)) {
						x := xs[name]
						valid(x.(object)["value"])
					}
				}
			}
			if body, ok := a["requestBody"]; ok {
				check(body)
			}
			responses := a["responses"].(object)
			for _, code := range slices.Sorted(maps.Keys(responses)) {
				check(responses[code])
			}
		}
	}
	*operations += ops
	*exampleCount += examples
}
