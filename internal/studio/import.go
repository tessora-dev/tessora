package studio

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/gowebpki/jcs"
)

// Imports are forensic projections, never native executable nodes. Only
// allowlisted fields survive. Opaque code and parameter values contribute
// to the source fingerprint but cannot become bindings or stored secrets.
type report struct {
	Nodes        []Object `json:"nodes"`
	Layout       Object   `json:"layout"`
	Diagnostics  []Object `json:"diagnostics"`
	SourceDigest string   `json:"sourceDigest"`
	Format       string   `json:"format"`
}

func (r *report) block(ptr, src, id, reason string) {
	r.Diagnostics = append(r.Diagnostics, Object{"severity": "blocking", "pointer": ptr, "sourceNode": src, "targetNode": id, "reason": reason})
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
var reference = regexp.MustCompile(`^=?\{\{\s*\$json\.([a-zA-Z_][a-zA-Z0-9_]*)\s*\}\}$`)

func (r *report) add(src, kind string) Object {
	id := fmt.Sprintf("source_%d", len(r.Nodes))
	if !identifier.MatchString(src) {
		src = id
	}
	if !identifier.MatchString(kind) {
		kind = "unknown"
	}
	n := Object{"id": id, "sourceId": src, "sourceType": kind, "kind": "unsupported", "edges": Object{}}
	r.Nodes = append(r.Nodes, n)
	return n
}
func Import(format, source string) (Object, Object, Object) {
	r := report{SourceDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(source))), Format: format, Nodes: []Object{}, Layout: Object{}}
	switch format {
	case "n8n":
		r.n8n([]byte(source))
	case "bpmn":
		r.bpmn(source)
	default:
		r.block("", "", "", "UNKNOWN_FORMAT")
	}
	r.block("", "", "", "FIXTURE_EQUIVALENCE_REQUIRED")
	return Object{"profile": "inert/v1", "nodes": r.Nodes}, Object{"positions": r.Layout}, Object{"sourceDigest": r.SourceDigest, "format": format, "diagnostics": r.Diagnostics, "fragments": r.Nodes}
}
func (r *report) n8n(data []byte) {
	var doc struct {
		Nodes []struct {
			ID, Name, Type string
			Position       []float64
			Parameters     Object
			Credentials    json.RawMessage
		}
		Connections map[string]map[string][][]struct {
			Node, Type string
			Index      int
		}
	}
	if _, err := jcs.Transform(data); err != nil || json.Unmarshal(data, &doc) != nil || len(doc.Nodes) == 0 {
		r.block("", "", "", "INVALID_N8N")
		return
	}
	names := map[string]string{}
	for i, x := range doc.Nodes {
		n := r.add(x.ID, x.Type)
		id, src := n["id"].(string), n["sourceId"].(string)
		ptr := fmt.Sprintf("/nodes/%d", i)
		if names[x.Name] != "" || x.Name == "" {
			r.block(ptr, src, id, "AMBIGUOUS_NODE")
		}
		names[x.Name] = id
		if len(x.Position) == 2 {
			r.Layout[id] = x.Position
		}
		if x.Credentials != nil {
			r.block(ptr+"/credentials", src, id, "CREDENTIAL_REBIND_REQUIRED")
		}
		switch x.Type {
		case "n8n-nodes-base.webhook":
			n["kind"] = "webhook"
			r.block(ptr, src, id, "TRIGGER_BINDING_REQUIRED")
		case "n8n-nodes-base.httpRequest":
			n["kind"] = "http"
			r.block(ptr+"/parameters/url", src, id, "DESTINATION_NOT_APPROVED")
		case "n8n-nodes-base.if":
			n["kind"] = "if"
			r.block(ptr, src, id, "CONDITION_REVIEW_REQUIRED")
		case "n8n-nodes-base.code", "n8n-nodes-base.function", "n8n-nodes-base.functionItem":
			r.block(ptr, src, id, "ARBITRARY_CODE")
		default:
			r.block(ptr, src, id, "UNSUPPORTED_NODE")
		}
		for _, k := range slices.Sorted(maps.Keys(x.Parameters)) {
			v := x.Parameters[k]
			s, _ := v.(string)
			if m := reference.FindStringSubmatch(s); m != nil && (k == "value" || k == "text") {
				n["reference"] = "$input." + m[1]
			} else {
				r.block(ptr+"/parameters", src, id, "UNTRANSLATED_PARAMETER")
				break
			}
		}
	}
	for i, x := range doc.Nodes {
		n := r.Nodes[i]
		id, src := n["id"].(string), n["sourceId"].(string)
		for _, port := range slices.Sorted(maps.Keys(doc.Connections[x.Name])) {
			groups := doc.Connections[x.Name][port]
			for j, links := range groups {
				label := "ok"
				if n["kind"] == "if" && j < 2 {
					label = []string{"true", "false"}[j]
				} else if j != 0 {
					r.block("/connections", src, id, "UNSUPPORTED_OUTPUT")
					continue
				}
				if port != "main" || len(links) != 1 || links[0].Index != 0 || links[0].Type != "main" || names[links[0].Node] == "" {
					r.block("/connections", src, id, "AMBIGUOUS_ITEM_OR_BRANCH_ORDER")
					continue
				}
				n["edges"].(Object)[label] = names[links[0].Node]
			}
		}
	}
	colors := map[string]int{}
	by := map[string]Object{}
	for _, n := range r.Nodes {
		by[n["id"].(string)] = n
	}
	var visit func(Object)
	visit = func(n Object) {
		id := n["id"].(string)
		if colors[id] == 1 {
			r.block("/connections", n["sourceId"].(string), id, "UNBOUNDED_LOOP")
		}
		if colors[id] != 0 {
			return
		}
		colors[id] = 1
		edges := n["edges"].(Object)
		for _, port := range slices.Sorted(maps.Keys(edges)) {
			visit(by[edges[port].(string)])
		}
		colors[id] = 2
	}
	for _, n := range r.Nodes {
		visit(n)
	}
}
func (r *report) bpmn(source string) {
	d := xml.NewDecoder(strings.NewReader(source))
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			r.block("", "", "", "INVALID_BPMN")
			return
		}
		switch x := tok.(type) {
		case xml.Directive:
			r.block("", "", "", "XML_DIRECTIVE")
			return
		case xml.StartElement:
			kind := x.Name.Local
			if x.Name.Space == "http://www.omg.org/spec/BPMN/20100524/MODEL" && (kind == "definitions" || kind == "process") {
				continue
			}
			var src string
			for _, a := range x.Attr {
				if a.Name.Local == "id" {
					src = a.Value
				}
			}
			n := r.add(src, kind)
			r.block(fmt.Sprintf("/elements/%d", len(r.Nodes)-1), n["sourceId"].(string), n["id"].(string), "UNSUPPORTED_BPMN_ELEMENT")
		}
	}
}
