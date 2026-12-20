package shadow

import (
	"encoding/json"
)

var fields = []string{"attemptSeconds", "maxAttempts", "maxMicroUSD", "maxParallel", "maxTokens", "overallSeconds", "queueSeconds", "recoveryAllowance"}

func resolve(defaults, ceiling, overrides obj) (obj, *Diagnostic) {
	effective := obj{}
	for _, name := range fields {
		v, ok := defaults[name].(float64)
		limit, valid := ceiling[name].(float64)
		if !ok || !valid || v < 0 || limit < 0 {
			return nil, bad("MANIFEST", "/limits/"+name)
		}
		if x, found := overrides[name]; found {
			n, ok := x.(float64)
			if !ok || n < 0 || n > v {
				return nil, bad("PROFILE", "/limits/"+name)
			}
			v = n
		}
		effective[name] = min(v, limit)
	}
	for _, name := range []string{"maxAttempts", "maxParallel", "overallSeconds", "attemptSeconds", "queueSeconds"} {
		v := effective[name].(float64)
		if v < 1 || ((name == "queueSeconds" || name == "attemptSeconds") && v > effective["overallSeconds"].(float64)) {
			return nil, bad("PROFILE", "/limits/"+name)
		}
	}
	return effective, nil
}

// Reconstruct the signed execution bindings from the pinned registry inputs.
// The immutable package signature alone does not establish their consistency.
func execution(f map[string][]byte, catalog, lock obj, caps map[string]string) *Diagnostic {
	var class, ceiling obj
	if json.Unmarshal(f["examples/resource-class.json"], &class) != nil || json.Unmarshal(f["examples/administrative-ceiling.json"], &ceiling) != nil {
		return bad("MANIFEST", "/execution")
	}
	bindings := lock["execution"].(obj)
	if len(bindings) != len(caps) {
		return bad("MANIFEST", "/execution")
	}
	for _, n := range []string{"count", "echo"} {
		path := "/execution/" + n
		var defaults obj
		if json.Unmarshal(f["examples/defaults-"+n+".json"], &defaults) != nil {
			return bad("MANIFEST", path)
		}
		m := catalog[n+"@1.0.0"].(obj)
		iface := obj{"types": lock["types"]}
		for _, k := range []string{"uses", "inputs", "outputs", "effect", "approval", "reconcile", "permissions", "replay"} {
			iface[k] = m[k]
		}
		b := bindings[n].(obj)
		if b["interface"] != hash(iface) || b["implementation"] != caps[n] || defaults["implementation"] != caps[n] || lock["images"].(obj)[n] != m["image"] {
			return bad("MANIFEST", path)
		}
		if b["classDigest"] != hash(class) || b["ceilingDigest"] != hash(ceiling) || b["defaultsDigest"] != hash(defaults) || b["executionClass"] != class["executionClass"] || defaults["executionClass"] != b["executionClass"] || defaults["priority"] != b["priority"] {
			return bad("MANIFEST", path)
		}
		values, d := resolve(defaults["limits"].(obj), ceiling["limits"].(obj), nil)
		if d != nil {
			return d
		}
		if hash(b["defaults"]) != hash(defaults["limits"]) || hash(b["ceiling"]) != hash(ceiling["limits"]) || hash(b["effective"]) != hash(values) {
			return bad("MANIFEST", path+"/effective")
		}
	}
	return nil
}
