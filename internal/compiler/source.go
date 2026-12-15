package compiler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	schema "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"go.yaml.in/yaml/v3"
)

const MaxSource = 1 << 20

type Diagnostic struct {
	Code    string   `json:"code"`
	Node    string   `json:"node,omitempty"`
	Pointer string   `json:"pointer"`
	Message string   `json:"message"`
	Legal   []string `json:"legal,omitempty"`
}

func (d *Diagnostic) Error() string {
	s := fmt.Sprintf("%s node=%s %s %s", d.Code, d.Node, d.Pointer, d.Message)
	if len(d.Legal) > 0 {
		s += " (expected " + strings.Join(d.Legal, ", ") + ")"
	}
	return s
}
func issue(code, node, path, msg string, legal ...string) *Diagnostic {
	return &Diagnostic{code, node, path, msg, legal}
}
func child(path, key string) string {
	return path + "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(key)
}

func parse(src []byte) (map[string]any, error) {
	if len(src) > MaxSource {
		return nil, issue("LIMIT_EXCEEDED", "", "", "source exceeds 1 MiB")
	}
	dec := yaml.NewDecoder(bytes.NewReader(src))
	var doc yaml.Node
	if !utf8.Valid(src) || dec.Decode(&doc) != nil || dec.Decode(new(yaml.Node)) != io.EOF {
		return nil, issue("INVALID_SCHEMA", "", "", "expected one UTF-8 YAML or JSON document")
	}
	v, err := value(doc.Content[0], "", "", 0)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, issue("INVALID_SCHEMA", "", "", "expected workflow object")
	}
	return m, nil
}

// Convert the syntax tree explicitly so duplicate keys and non-JSON
// scalars cannot be silently normalized by decoding into Go structs.
func value(n *yaml.Node, path, id string, depth int) (any, error) {
	if depth > 128 {
		return nil, issue("LIMIT_EXCEEDED", id, path, "source nesting exceeds 128")
	}
	invalid := func(msg string) *Diagnostic { return issue("INVALID_SCHEMA", id, path, msg) }
	if n.Anchor != "" || n.Kind == yaml.AliasNode || n.Style&yaml.TaggedStyle != 0 {
		return nil, invalid("anchors, aliases and explicit tags are disabled")
	}
	switch n.Kind {
	case yaml.MappingNode:
		obj := map[string]any{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode || k.Tag != "!!str" || k.Anchor != "" || k.Style&yaml.TaggedStyle != 0 {
				return nil, invalid("expected string key")
			}
			p := child(path, k.Value)
			if _, ok := obj[k.Value]; ok {
				return nil, issue("INVALID_SCHEMA", id, p, "duplicate key")
			}
			v, err := value(n.Content[i+1], p, id, depth+1)
			if err != nil {
				return nil, err
			}
			obj[k.Value] = v
			if k.Value == "id" && strings.HasPrefix(path, "/nodes/") && strings.Count(path, "/") == 2 {
				id, _ = v.(string)
			}
		}
		return obj, nil
	case yaml.SequenceNode:
		a := make([]any, len(n.Content))
		if path == "/nodes" && len(a) > 512 {
			return nil, issue("LIMIT_EXCEEDED", id, path, "maximum 512 nodes")
		}
		for i, c := range n.Content {
			v, err := value(c, child(path, strconv.Itoa(i)), id, depth+1)
			if err != nil {
				return nil, err
			}
			a[i] = v
		}
		return a, nil
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!str":
			return n.Value, nil
		case "!!bool":
			return strings.EqualFold(n.Value, "true"), nil
		case "!!null":
			return nil, nil
		case "!!int", "!!float":
			var f float64
			if json.Unmarshal([]byte(n.Value), &f) == nil {
				return f, nil
			}
		}
	}
	return nil, invalid("expected JSON-compatible value")
}

func structural(m map[string]any, err error) error {
	e := err.(*schema.ValidationError)
	for len(e.Causes) > 0 {
		e = e.Causes[0]
	}
	parts := e.InstanceLocation
	path, id := "", ""
	for _, part := range parts {
		path = child(path, part)
	}
	if len(parts) > 1 && parts[0] == "nodes" {
		i, _ := strconv.Atoi(parts[1])
		if a, ok := m["nodes"].([]any); ok && i < len(a) {
			obj, _ := a[i].(map[string]any)
			id, _ = obj["id"].(string)
		}
	}
	msg := "value violates workflow schema"
	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		path = child(path, slices.Min(k.Missing))
		msg = "missing required property"
	case *kind.AdditionalProperties:
		path = child(path, slices.Min(k.Properties))
		msg = "unknown property"
	}
	return issue("INVALID_SCHEMA", id, path, msg)
}
