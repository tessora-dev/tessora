package transport

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// ServeMux has no public pattern iterator. Check the registration sites in
// addition to the runtime probes, including methods captured as values.
// New syntax must be reviewed even after refreshing source hashes.
func TestRouteRegistrations(t *testing.T) {
	var evidence struct{ Excluded []string }
	raw, err := os.ReadFile("../../design/phase2/routes.json")
	check(t, err)
	check(t, json.Unmarshal(raw, &evidence))
	want := append(evidence.Excluded,
		// Forwarding mounts in control, server and AccessWithAdapter.
		"/", "/", "/", "/", "/", "/auth/", "/auth/",
		"/v1/namespaces/{namespace}/agent/",
		`"/v1/namespaces/{namespace}/" + prefix`,
		// Execution and identity closures, agent loop and shipment adapter.
		`method + " /v1/namespaces/{namespace}/" + path`,
		`method + " /v1/namespaces/{namespace}/" + path`,
		`"POST /v1/namespaces/{namespace}/agent/" + path`,
		"POST /v1/namespaces/{namespace}/signals",
	)
	var got []string
	for _, dir := range []string{"../../cmd/control", "../../cmd/server", "."} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		check(t, err)
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			fs := token.NewFileSet()
			f, err := parser.ParseFile(fs, name, nil, parser.SkipObjectResolution)
			check(t, err)
			direct := map[*ast.Ident]bool{}
			ast.Inspect(f, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					sel, ok := x.Fun.(*ast.SelectorExpr)
					if !ok || (sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc") || len(x.Args) != 2 {
						break
					}
					direct[sel.Sel] = true
					pattern := types.ExprString(x.Args[0])
					if literal, err := strconv.Unquote(pattern); err == nil {
						pattern = literal
					}
					got = append(got, pattern)
				case *ast.Ident:
					if (x.Name == "Handle" || x.Name == "HandleFunc") && !direct[x] {
						t.Errorf("review indirect registration at %s", fs.Position(x.Pos()))
					}
				}
				return true
			})
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("registration drift\ngot  %q\nwant %q", got, want)
	}
}
