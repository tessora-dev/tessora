package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"example.com/tessora/examples/packs"
	"example.com/tessora/examples/procurement/replay"
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/shadow"
	"example.com/tessora/internal/verify"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

type report struct {
	ID          string                 `json:"correlationId"`
	Diagnostics []*compiler.Diagnostic `json:"diagnostics"`
	Nodes       int                    `json:"nodes,omitempty"`
	Digest      string                 `json:"digest,omitempty"`
	LockDigest  string                 `json:"lockDigest,omitempty"`
	Lock        map[string]string      `json:"lock,omitempty"`
}

func run(args []string, out, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "check-history-profile" {
		return verify.CheckHistoryProfile(args[1:], out, stderr, replay.Application())
	}
	if len(args) > 0 && args[0] == "verify" {
		return verify.Run(args[1:], out, stderr, replay.Application())
	}
	machine := slices.Contains(args, "--json")
	args = slices.DeleteFunc(args, func(s string) bool { return s == "--json" })
	r := report{ID: rand.Text(), Diagnostics: []*compiler.Diagnostic{}}
	if machine {
		defer func() { json.NewEncoder(out).Encode(r) }()
	}
	fail := func(code int, d *compiler.Diagnostic) int {
		r.Diagnostics = append(r.Diagnostics, d)
		if !machine {
			fmt.Fprintln(stderr, d)
		}
		return code
	}
	var frozenRoot string
	if len(args) == 6 && args[0] == "validate" && args[1] == "--profile" && args[2] == "tessora.io/v1alpha3" && args[3] == "--root" {
		frozenRoot = args[4]
		if frozenRoot == "" {
			return fail(2, &compiler.Diagnostic{Code: "MANIFEST", Message: "expected frozen root"})
		}
		args = []string{args[0], args[5]}
	}
	if len(args) != 2 || args[0] != "validate" {
		return fail(2, &compiler.Diagnostic{Code: "INVALID_SCHEMA", Message: "usage: tessora validate [--json] FILE"})
	}
	f, err := os.Open(args[1])
	if err != nil {
		return fail(2, &compiler.Diagnostic{Code: "INVALID_SCHEMA", Message: "cannot open workflow"})
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, compiler.MaxSource+1))
	if err != nil {
		return fail(4, &compiler.Diagnostic{Code: "UNAVAILABLE", Message: "cannot read workflow"})
	}
	if frozenRoot != "" {
		plan, d := shadow.Compile(b, frozenRoot)
		if d != nil {
			return fail(2, &compiler.Diagnostic{Code: d.Code, Pointer: d.Pointer, Message: d.Message})
		}
		for _, level := range plan.Levels {
			r.Nodes += len(level)
		}
		r.Digest, r.LockDigest = plan.IR, plan.Release
		if !machine {
			fmt.Fprintf(out, "valid frozen fork\nsource %s\nir %s\nrelease %s\n", plan.Source, plan.IR, plan.Release)
		}
		return 0
	}
	pack, err := packs.Load(os.Getenv("TESSORA_DOMAIN_PACK"))
	if err != nil {
		return fail(2, &compiler.Diagnostic{Code: "INVALID_SCHEMA", Message: "unknown domain pack"})
	}
	p, err := pack.Compile(b)
	if err != nil {
		var d *compiler.Diagnostic
		if errors.As(err, &d) {
			return fail(2, d)
		}
		return fail(4, &compiler.Diagnostic{Code: "UNAVAILABLE", Message: "compiler unavailable"})
	}
	r.Nodes, r.Digest, r.LockDigest, r.Lock = p.Len(), p.Digest(), p.LockDigest(), p.Lock()
	if !machine {
		profile, entries := "M1", "capabilities"
		if p.Extended() {
			profile, entries = "B03", "locked definitions"
		}
		fmt.Fprintf(out, "valid %s workflow (%d reachable nodes, %d %s)\ndigest %s\nlockDigest %s\n", profile, r.Nodes, len(r.Lock), entries, r.Digest, r.LockDigest)
	}
	return 0
}
