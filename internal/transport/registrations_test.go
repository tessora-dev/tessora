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
// Fail closed on indirect or computed route helper arguments.
func TestRouteRegistrations(t *testing.T) {
	var evidence struct{ Excluded []string }
	raw, err := os.ReadFile("../../design/phase2/routes.json")
	check(t, err)
	check(t, json.Unmarshal(raw, &evidence))
	want := append(evidence.Excluded,
		// The two apiMux forwarding calls use their pattern parameter.
		"pattern", "pattern",
		// Opt-in traffic admission and fallback.
		"POST /v1/namespaces/{namespace}/traffic/{job}/executions", "/",
		// Dataflow v1 upload and fallback. The lease-bound read is an
		// operation of the Runtime protocol.
		"POST /v1/namespaces/{namespace}/flow-objects", "/",
		// The answer of an outside system to a wait (ADR 008, item 36) and
		// its fallback. One registration serves the lab and a deployed cell.
		"POST /v1/namespaces/{namespace}/executions/{id}/replies", "/",
		// Forwarding mounts in control, server and AccessWithAdapter. ADR
		// 007 removed the agent mount, its fallback and the agent loop.
		"/", "/", "/", "/", "/auth/", "/auth/",
		`"/v1/namespaces/{namespace}/" + prefix`,
		// Execution and identity closures and shipment adapter.
		`method + " /v1/namespaces/{namespace}/" + path`,
		`method + " /v1/namespaces/{namespace}/" + path`,
		"POST /v1/namespaces/{namespace}/signals",
		"/tenants/{tenant}/",
		`"POST /trigger-control/v1/" + h.def.ID`,
		// Fleet versions multiplex a single path and expose drain proofs.
		`"POST " + path`, `"GET " + path`,
		`"POST /trigger-control/v1/" + h.def.ID`,
		`"POST " + h.def.Address(h.scope).Path()`,
		// Optional signed ingress has its own versioned SDK contract.
		`"POST " + h.def.Address(h.scope).Path()`,
		// The deployed operator listener: sign-in and its one closure for
		// recovery, incident review and the routes a Pack declares.
		"/auth/",
		`method + " /v1/namespaces/{namespace}/" + path`,
	)
	var got []string
	for _, dir := range []string{"../../cmd/control", "../../cmd/server", "../workload", "."} {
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
				case *ast.FuncDecl:
					if filepath.Base(name) == "mounts.go" && x.Recv != nil {
						direct[x.Name] = true
					}
				case *ast.CallExpr:
					if fn, ok := x.Fun.(*ast.Ident); ok && fn.Name == "route" {
						direct[fn] = true
						for i, arg := range x.Args {
							want := token.STRING
							if i == 3 {
								want = token.INT
							}
							if literal, ok := arg.(*ast.BasicLit); !ok || literal.Kind != want {
								t.Errorf("nonliteral route at %s", fs.Position(arg.Pos()))
							}
						}
					}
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
				case *ast.AssignStmt:
					if x.Tok == token.DEFINE && len(x.Lhs) == 1 && len(x.Rhs) == 1 {
						if _, ok := x.Rhs[0].(*ast.FuncLit); ok {
							if id, ok := x.Lhs[0].(*ast.Ident); ok && id.Name == "route" {
								direct[id] = true
							}
						}
					}
				case *ast.Ident:
					if (x.Name == "route" || x.Name == "Handle" || x.Name == "HandleFunc") && !direct[x] {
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
