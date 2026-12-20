// Package verify checks edition inputs offline unless an isolated local driver is explicitly selected.
package verify

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"unicode/utf8"

	"example.com/tessora/internal/verify/driver"
	"github.com/gowebpki/jcs"
)

type object = map[string]any
type files map[string][]byte

var suites = []string{"contracts", "schemas", "signatures", "histories", "database", "authority", "integration"}
var profiles = []string{"", "registry/", "dynamic/", "integrity/", "engineering/"}

const verifierVersion = "stabilization.1"
const frozen = "frozen/tessora-0.4.7-errata-2/"
const manifestPin = "7fde7e5a66f6f6febaba3355342ae0c26bee808ad4d9cbbaa9c05e56dc62cd7e"
const frozenPin = "e64188031d186505f4bd39aaa223f7d62803e66f41ea119effa2255fd0b8a930"

//go:embed verification.schema.json
var summary []byte

type options struct {
	apps                                                        []driver.Profile
	correction, historyProfile                                  string
	root, report, baseline, trust, pin, parent, archive, driver string
}
type result struct {
	code   int
	reason string
}

func require(ok bool, why string) {
	if !ok {
		panic(result{1, why})
	}
}
func blocked(reason string)  { panic(result{2, reason}) }
func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func canon(v any) []byte {
	b, e := json.Marshal(v)
	require(e == nil, "invalid_json")
	c, e := jcs.Transform(b)
	require(e == nil, "canonical_encoding")
	return c
}
func hash(v any) string { return "sha256:" + digest(canon(v)) }
func parse(b []byte) any {
	require(utf8.Valid(b) && json.Valid(b), "invalid_json")
	// encoding/json alone silently accepts repeated names, including escaped aliases.
	d := json.NewDecoder(bytes.NewReader(b))
	var value func() any
	value = func() any {
		t, err := d.Token()
		require(err == nil, "invalid_json")
		switch t {
		case json.Delim('{'):
			m := object{}
			for d.More() {
				k, _ := d.Token()
				name := k.(string)
				_, seen := m[name]
				require(!seen, "duplicate_key")
				m[name] = value()
			}
			_, err = d.Token()
			require(err == nil, "invalid_json")
			return m
		case json.Delim('['):
			a := []any{}
			for d.More() {
				a = append(a, value())
			}
			_, err = d.Token()
			require(err == nil, "invalid_json")
			return a
		}
		return t
	}
	return value()
}
func (f files) get(name string) any    { require(f[name] != nil, "missing_member"); return parse(f[name]) }
func (f files) obj(name string) object { return f.get(name).(object) }
func (f files) list(name string) []any { return f.get(name).([]any) }
func execute(s string, o options, ev object) (r result) {
	defer func() {
		if p := recover(); p != nil {
			switch v := p.(type) {
			case result:
				r = v
			case *runtime.TypeAssertionError:
				r = result{1, "invalid_shape"}
			default:
				r = result{3, "tool_failure"}
			}
		}
	}()
	if o.root == "" {
		blocked("root_required")
	}
	f := readTree(o.root)
	ev["manifest"] = digest(f["SHA256SUMS"])
	switch s {
	case "contracts":
		contracts(f, o, ev)
	case "schemas":
		schemas(f, ev)
	case "signatures":
		signatures(f, o, ev)
	case "histories":
		matched := histories(f, ev, o)
		return finishHistories(matched, o.correction != "", ev, func() {
			if o.driver == "" {
				blocked("replay_unavailable")
			}
			liveSuite(s, o, f, ev)
		})
	case "database", "authority", "integration":
		liveSuite(s, o, f, ev)
	}
	return result{0, "verified"}
}

// A live prerequisite cannot erase an already observed strict mismatch.
// The separate profile compares its replacement inputs on their own terms.
func finishHistories(matched, corrected bool, ev object, live func()) (r result) {
	mismatch := !matched || corrected
	if mismatch {
		defer func() {
			if p := recover(); p != nil {
				if failure, ok := p.(result); ok && failure.code == 2 {
					ev["blocker"] = failure.reason
					r = result{1, "intervention_mismatch"}
					return
				}
				panic(p)
			}
		}()
	}
	live()
	if !matched {
		return result{1, "intervention_mismatch"}
	}
	ev["replay"] = "COMPLETE"
	if corrected {
		return result{1, "strict_mismatch_correction_matched"}
	}
	return result{0, "verified"}
}

// Split without cleaning. A symlink followed by ".." must be interpreted
// by the filesystem before checking containment. Write only the checked path.
func resolvedExternal(path string, o options) string {
	parent, leaf := filepath.Split(path)
	if leaf == "" || leaf == "." || leaf == ".." {
		return ""
	}
	if parent == "" {
		parent = "."
	}
	dir, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return ""
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for _, input := range []string{o.root, o.baseline, o.historyProfile} {
		if input == "" {
			continue
		}
		root, err := filepath.EvalSymlinks(input)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return ""
		}
		root, err = filepath.Abs(root)
		if err != nil {
			return ""
		}
		if _, e := os.Stat(filepath.Join(filepath.Dir(root), "START-HERE.md")); e == nil {
			root = filepath.Dir(root)
		}
		// Directory identity also catches case aliases on macOS.
		base, e := os.Stat(root)
		if e != nil {
			return ""
		}
		for ancestor := dir; ; ancestor = filepath.Dir(ancestor) {
			info, e := os.Stat(ancestor)
			if e != nil || os.SameFile(base, info) {
				return ""
			}
			if filepath.Dir(ancestor) == ancestor {
				break
			}
		}
	}
	return filepath.Join(dir, leaf)
}
func (o *options) resolveReport() bool {
	o.report = resolvedExternal(o.report, *o)
	return o.report != ""
}

func writeNew(path string, data []byte) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(data)
	closeErr := f.Close()
	if e != nil {
		return e
	}
	return closeErr
}
func Run(args []string, out, stderr io.Writer, apps ...driver.Profile) int {
	if len(args) == 0 || !slices.Contains(suites, args[0]) {
		fmt.Fprintln(stderr, "usage: tessora verify SUITE --root DIR --report FILE")
		return 3
	}
	s := args[0]
	o := options{apps: apps}
	flags := flag.NewFlagSet("verify", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&o.root, "root", "", "expanded spec")
	flags.StringVar(&o.report, "report", "", "new report outside inputs")
	switch s {
	case "contracts":
		flags.StringVar(&o.baseline, "baseline", "", "independent frozen directory")
		flags.StringVar(&o.parent, "parent", "", "authenticated parent ZIP")
		flags.StringVar(&o.archive, "archive", "", "consolidated ZIP")
	case "signatures":
		flags.StringVar(&o.parent, "parent", "", "compare inherited fixture keys against the pinned parent ZIP")
		flags.StringVar(&o.trust, "trust", "", "test keys")
		flags.StringVar(&o.pin, "trust-sha256", "", "trusted document digest")
	case "database", "authority":
		flags.StringVar(&o.driver, "database", "", "docker-local runs the trusted checkout on a fresh database")
	case "histories", "integration":
		if s == "histories" {
			flags.StringVar(&o.correction, "schedule-correction", "", "explicitly apply "+correctionID+" after strict replay")
		}
		flags.StringVar(&o.driver, "sandbox", "", "docker-local runs the trusted checkout in isolation")
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || (o.correction != "" && o.correction != correctionID) || !o.resolveReport() {
		fmt.Fprintln(stderr, "invalid options or unsafe report destination")
		return 3
	}
	ev := object{"command": "tessora verify " + s, "version": verifierVersion, "environment": runtime.GOOS + "/" + runtime.GOARCH + " " + runtime.Version(), "seed": 0, "clock": "fixture", "phase": "offline", "case": s, "expected": "verified", "pointer": "", "sqlstate": nil, "logs": []string{}}
	r := execute(s, o, ev)
	status := []string{"PASS", "FAIL", "BLOCKED", "BLOCKED"}[r.code]
	// Never echo a label supplied by a damaged input into a shared report.
	if r.code == 1 || r.code == 3 {
		delete(ev, "diagnostics")
		// Only tool-owned locations may appear in clear on damaged input.
		switch r.reason {
		case "frozen_manifest":
			ev["location"] = frozen + "SHA256SUMS"
		case "edition_manifest":
			ev["location"] = "SHA256SUMS"
		}
		for _, k := range []string{"case", "pointer"} {
			if value, ok := ev[k].(string); ok && value != "" {
				ev[k] = hash(value)
			}
		}
	}
	ev["actual"] = status
	ev["reason"] = r.reason
	data, _ := json.Marshal(ev)
	id := digest(data)
	report, _ := json.Marshal(object{"suite": s, "edition": "0.6.0", "status": status, "exit": r.code, "reason": r.reason, "evidence": []string{"sha256:" + id}})
	schema, e := compile(parse(summary))
	if e != nil || schema.Validate(parse(report)) != nil {
		return 3
	}
	evidence := filepath.Join(filepath.Dir(o.report), id+".json")
	if err := writeNew(evidence, data); err != nil {
		st, x := os.Lstat(evidence)
		if x != nil || !st.Mode().IsRegular() {
			return 3
		}
		prev, x := os.ReadFile(evidence)
		if x != nil || !bytes.Equal(prev, data) {
			return 3
		}
	}
	if err := writeNew(o.report, append(report, '\n')); err != nil {
		fmt.Fprintln(stderr, "cannot create fresh report")
		return 3
	}
	fmt.Fprintln(out, string(report))
	return r.code
}
