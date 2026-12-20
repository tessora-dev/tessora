// Package shadow implements the isolated W09 pure-fork profile. It has no
// production listener, legacy store access, broker or provider credentials.
package shadow

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"example.com/tessora/internal/verify"
	"github.com/gowebpki/jcs"
	"go.yaml.in/yaml/v3"
)

type Diagnostic struct{ Code, Pointer, Message string }

func (d *Diagnostic) Error() string { return d.Code + " " + d.Pointer + " " + d.Message }

type obj = map[string]any
type Plan struct {
	Source, IR, Release string
	Levels              [][]string
	files               map[string][]byte
	caps                map[string]string
}

func jsonBytes(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}
func hash(v any) string {
	c, e := jcs.Transform(jsonBytes(v))
	if e != nil {
		panic(e)
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(c))
}
func bad(code, path string) *Diagnostic {
	return &Diagnostic{Code: code, Pointer: path, Message: "frozen fork validation failed"}
}
func escape(s string) string { return strings.NewReplacer("~", "~0", "/", "~1").Replace(s) }
func strict(n *yaml.Node, p string, depth int) *Diagnostic {
	if depth > 64 {
		return bad("LIMIT", p)
	}
	if n.Anchor != "" || n.Kind == yaml.AliasNode || n.Style&yaml.TaggedStyle != 0 || n.ShortTag() == "!!merge" {
		return bad("TAG_ALIAS", p)
	}
	switch n.Kind {
	case yaml.MappingNode:
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			path := p + "/" + escape(k.Value)
			if d := strict(k, path, depth+1); d != nil {
				return d
			}
			if k.ShortTag() != "!!str" {
				return bad("KEY", path)
			}
			if seen[k.Value] {
				return bad("DUPLICATE", path)
			}
			seen[k.Value] = true
			if d := strict(n.Content[i+1], path, depth+1); d != nil {
				return d
			}
		}
	case yaml.SequenceNode:
		for i, v := range n.Content {
			if d := strict(v, p+"/"+strconv.Itoa(i), depth+1); d != nil {
				return d
			}
		}
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!int":
			x, e := strconv.ParseInt(n.Value, 10, 64)
			if e != nil || x > 9007199254740991 || x < -9007199254740991 || strconv.FormatInt(x, 10) != n.Value {
				return bad("INTEGER", p)
			}
		case "!!str":
			if n.Style == 0 {
				switch strings.ToLower(n.Value) {
				case "yes", "no", "on", "off", "y", "n":
					return bad("AMBIGUOUS", p)
				}
			}
		case "!!bool", "!!null":
			if n.Value != "true" && n.Value != "false" && n.Value != "null" {
				return bad("AMBIGUOUS", p)
			}
		default:
			return bad("AMBIGUOUS", p)
		}
	default:
		return bad("YAML", p)
	}
	return nil
}

type node struct {
	ID, Type, Uses string
	Needs          []string
	Bind           map[string]string
}
type definition struct {
	Name            string
	Inputs, Outputs map[string]string
	Nodes           []node
}

func Compile(src []byte, root string) (*Plan, *Diagnostic) {
	if len(src) > 1<<20 {
		return nil, bad("LIMIT", "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(src))
	var doc yaml.Node
	if !utf8.Valid(src) {
		return nil, bad("YAML", "")
	}
	e := dec.Decode(&doc)
	if e == io.EOF {
		return nil, bad("EMPTY", "")
	}
	if e != nil || dec.Decode(new(yaml.Node)) != io.EOF {
		return nil, bad("YAML", "")
	}
	if d := strict(doc.Content[0], "", 1); d != nil {
		return nil, d
	}
	var raw obj
	if doc.Decode(&raw) != nil || raw == nil {
		return nil, bad("SCHEMA", "")
	}
	if raw["apiVersion"] != "tessora.io/v1alpha3" {
		return nil, bad("PROFILE", "/apiVersion")
	}
	f, e := verify.FrozenFiles(root)
	if e != nil || !compatible(f) {
		return nil, bad("MANIFEST", "")
	}
	b := jsonBytes(raw)
	var w definition
	if json.Unmarshal(b, &w) != nil || !verify.FixtureShape(b, f["contracts/workflow.schema.json"]) {
		return nil, bad("SCHEMA", "")
	}
	if w.Name != "fork@1.0.0" {
		return nil, bad("PROFILE", "/name")
	}
	levels, d := order(w.Nodes)
	if d != nil {
		return nil, d
	}
	var catalog, types obj
	if json.Unmarshal(f["examples/catalog.json"], &catalog) != nil || json.Unmarshal(f["examples/types.json"], &types) != nil {
		return nil, bad("MANIFEST", "")
	}
	var names []string
	for name := range types {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		v, _ := types[name].(obj)
		if d := portable(v, "/types/"+escape(name)); d != nil {
			return nil, d
		}
	}
	outputs := map[string]any{}
	caps := map[string]string{}
	for i, n := range w.Nodes {
		path := fmt.Sprintf("/nodes/%d", i)
		switch n.Type {
		case "start":
			outputs[n.ID] = w.Inputs
		case "task":
			m, ok := catalog[n.Uses].(obj)
			if !ok || m["effect"] != "pure" {
				return nil, bad("MANIFEST", path+"/uses")
			}
			if len(n.Bind) != 1 {
				return nil, bad("PORTS", path+"/bind")
			}
			ref := n.Bind["text"]
			ptr := path + "/bind/text"
			if strings.HasPrefix(ref, "steps.") {
				return nil, bad("ANCESTRY", ptr)
			}
			if ref != "inputs.text" || w.Inputs["text"] == "" {
				return nil, bad("BIND", ptr)
			}
			srcType, _ := types[w.Inputs["text"]].(obj)
			targetType, _ := types[m["inputs"].(obj)["text"].(string)].(obj)
			if !assignable(srcType, targetType) {
				return nil, bad("TYPE", ptr)
			}
			outputs[n.ID] = m["outputs"]
			caps[n.ID] = hash(m)
		case "join":
			ports := map[string]string{}
			for _, id := range n.Needs {
				switch id {
				case "count":
					ports[id] = "CountResult"
				case "echo":
					ports[id] = "EchoResult"
				default:
					return nil, bad("JOIN_TYPE", path+"/needs")
				}
			}
			outputs[n.ID] = ports
		case "end":
			for _, port := range []string{"count", "echo"} {
				if n.Bind[port] != "steps.join."+port {
					return nil, bad("BIND", path+"/bind/"+port)
				}
			}
			outputs[n.ID] = w.Outputs
		default:
			return nil, bad("PROFILE", path+"/type")
		}
	}
	deps := obj{"types": hash(types), "capabilities": caps, "children": obj{}}
	ir := obj{"semantics": "0.4.1", "definition": raw, "levels": levels, "outputTypes": outputs, "dependencies": deps}
	var keys struct {
		Bindings []struct {
			Purpose string
			JWK     obj
		}
	}
	if json.Unmarshal(f["examples/fixture-keys.json"], &keys) != nil {
		return nil, bad("ISSUER", "")
	}
	var key obj
	for _, k := range keys.Bindings {
		if k.Purpose == "release" && k.JWK["kid"] == "fixture" {
			key = k.JWK
			key["typ"] = k.Purpose
		}
	}
	lock, ok := verify.SignedFixture(f["examples/fork-release.json"], jsonBytes(key), "release", time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC))
	if !ok {
		return nil, bad("SIGNATURE", "")
	}
	if lock["source"] != hash(raw) || lock["ir"] != hash(ir) || lock["types"] != hash(types) || hash(lock["capabilities"]) != hash(caps) {
		return nil, bad("PROFILE", "/nodes")
	}
	if d := execution(f, catalog, lock, caps); d != nil {
		return nil, d
	}
	// No expected history, reply, or golden matrix is visible to the executor.
	inputs := map[string][]byte{}
	for _, name := range []string{"examples/inputs.json", "examples/fork-release.json", "bridge/CreateAuthorization.schema.json", "bridge/StartAuthorization.schema.json", "bridge/public-key.json", "acceptance/schedules/fork-history.json", "acceptance/schedules/fork-history-reversed.json"} {
		inputs[name] = f[name]
	}
	for _, name := range []string{"fixture-keys", "runtime-manifest", "signed-runtime-manifest", "signed-worker-set", "worker-set", "runtime-desired", "runtime-observed", "work", "worker-register", "runtime-cancel"} {
		path := "examples/" + name + ".json"
		inputs[path] = f[path]
	}
	for name, data := range f {
		if (strings.HasPrefix(name, "contracts/") || strings.HasPrefix(name, "bridge/")) && strings.HasSuffix(name, ".schema.json") {
			inputs[name] = data
		}
	}
	inputs["bridge/authority.json"] = f["bridge/authority.json"]
	return &Plan{hash(raw), hash(ir), hash(lock), levels, inputs, caps}, nil
}

func order(nodes []node) ([][]string, *Diagnostic) {
	idx := map[string]int{}
	for i, n := range nodes {
		if _, ok := idx[n.ID]; ok {
			return nil, bad("DUP_ID", fmt.Sprintf("/nodes/%d/id", i))
		}
		idx[n.ID] = i
	}
	var levels [][]string
	done := map[string]bool{}
	for len(done) < len(nodes) {
		var level []string
		first := -1
		for i, n := range nodes {
			if done[n.ID] {
				continue
			}
			if first < 0 {
				first = i
			}
			ready := true
			for j, k := range n.Needs {
				if _, ok := idx[k]; !ok {
					return nil, bad("MISSING", fmt.Sprintf("/nodes/%d/needs/%d", i, j))
				}
				ready = ready && done[k]
			}
			if ready {
				level = append(level, n.ID)
			}
		}
		if len(level) == 0 {
			return nil, bad("CYCLE", fmt.Sprintf("/nodes/%d/needs", first))
		}
		sort.Strings(level)
		levels = append(levels, level)
		for _, id := range level {
			done[id] = true
		}
	}
	return levels, nil
}

// Reject extensions to the revision 3 vocabulary before constructing a reader.
func compatible(f map[string][]byte) bool {
	var freeze obj
	if json.Unmarshal(f["planning/core-freeze.json"], &freeze) != nil || freeze["historyRevision"] != float64(3) || freeze["interpreter"] != "0.4.1" || freeze["source"] != "tessora.io/v1alpha3" {
		return false
	}
	for field, path := range map[string]string{"eventCatalog": "contracts/event-catalog.json", "historySchema": "contracts/history-event.schema.json", "goldenMatrix": "acceptance/golden-matrix.json"} {
		var v any
		if json.Unmarshal(f[path], &v) != nil || freeze[field] != hash(v) {
			return false
		}
	}
	return true
}
