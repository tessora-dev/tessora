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

const verifierVersion = "stabilization.2"
const frozen = "frozen/tessora-0.4.7-errata-2/"
const manifestPin = "7fde7e5a66f6f6febaba3355342ae0c26bee808ad4d9cbbaa9c05e56dc62cd7e"
const frozenPin = "e64188031d186505f4bd39aaa223f7d62803e66f41ea119effa2255fd0b8a930"

//go:embed verification.schema.json
var summary []byte

type options struct {
	is063                                                       bool
	delta                                                       files
	issuerKey, attestation                                      string
	candidateInputs                                             files
	apps                                                        []driver.Profile
	correction, historyProfile, candidate                       string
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
	if o.candidate != "" {
		require(o.historyProfile == "" && o.correction == "" && o.parent == "" && o.baseline == "", "candidate_conflict")
		o.delta = readTree(o.candidate)
		o.candidateInputs = o.snapshot(f, ev)
		ev["edition"] = o.edition()
		ev["scope"] = o.scope(s)
		ev["releaseEligible"] = false
		ev["clientOperations"] = 43
		if s == "signatures" {
			ev["candidateSignatureVerified"] = false
		}
	}
	switch s {
	case "contracts":
		if o.candidate != "" {
			candidateContracts(f, o.archive, ev)
		} else {
			contracts(f, o, ev)
		}
	case "schemas":
		schemas(f, ev)
	case "signatures":
		o.checkSignatures(f, ev)
		if o.candidate != "" {
			checkCandidateIssuer(f, o.issuerKey)
			verifyCandidateSignature(o, ev)
		}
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
	for _, input := range []string{o.root, o.baseline, o.historyProfile, o.candidate} {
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

// Keep the directory open throughout verification. Re-resolving the original
// argument detects retargeting, while handle-relative I/O closes the gap
// between that check and each file operation.
type reportTarget struct {
	dir      *os.Root
	identity os.FileInfo
	path     string
	opts     options
}

func (o options) openReport() *reportTarget {
	path := resolvedExternal(o.report, o)
	if path == "" {
		return nil
	}
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil
	}
	info, err := dir.Stat(".")
	d := &reportTarget{dir, info, path, o}
	if err != nil || !d.current() {
		dir.Close()
		return nil
	}
	return d
}

func (d *reportTarget) current() bool {
	if resolvedExternal(d.opts.report, d.opts) != d.path {
		return false
	}
	info, err := os.Lstat(filepath.Dir(d.path))
	return err == nil && os.SameFile(info, d.identity)
}

func (d *reportTarget) writeReport(data []byte) error {
	return d.writeNew(filepath.Base(d.path), data)
}

func (d *reportTarget) writeEvidence(id string, data []byte) error {
	name := id + ".json"
	if err := d.writeNew(name, data); !os.IsExist(err) {
		return err
	}
	if !d.current() {
		return os.ErrInvalid
	}
	st, err := d.dir.Lstat(name)
	if err != nil || !st.Mode().IsRegular() {
		return os.ErrInvalid
	}
	f, err := d.dir.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(st, info) || info.Size() != int64(len(data)) {
		return os.ErrInvalid
	}
	prev, err := io.ReadAll(io.LimitReader(f, int64(len(data))+1))
	if err != nil || !bytes.Equal(prev, data) {
		return os.ErrInvalid
	}
	return nil
}

func (d *reportTarget) writeNew(name string, data []byte) error {
	if !d.current() {
		return os.ErrInvalid
	}
	f, e := d.dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(data)
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr == nil && !d.current() {
		return os.ErrInvalid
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
	flags.Func("candidate", "versioned 0.6.2 spec delta directory", func(dir string) error {
		if dir == "" || o.candidate != "" {
			return fmt.Errorf("expected one candidate directory")
		}
		o.candidate = dir
		return nil
	})
	flags.Func("edition-063", "0.6.3 reissued delta directory", func(dir string) error {
		if dir == "" || o.candidate != "" {
			return fmt.Errorf("expected one candidate directory")
		}
		o.candidate, o.is063 = dir, true
		return nil
	})
	flags.StringVar(&o.report, "report", "", "new report outside inputs")
	switch s {
	case "contracts":
		flags.StringVar(&o.baseline, "baseline", "", "independent frozen directory")
		flags.StringVar(&o.parent, "parent", "", "authenticated parent ZIP")
		flags.StringVar(&o.archive, "archive", "", "consolidated ZIP")
	case "signatures":
		flags.StringVar(&o.parent, "parent", "", "compare inherited fixture keys against the pinned parent ZIP")
		flags.StringVar(&o.trust, "trust", "", "test keys")
		flags.StringVar(&o.issuerKey, "issuer-key", "", "independently authenticated candidate issuer public key (hex)")
		flags.StringVar(&o.attestation, "attestation", "", "candidate attestation (hex)")
		flags.StringVar(&o.pin, "trust-sha256", "", "trusted document digest")
	case "database", "authority":
		flags.StringVar(&o.driver, "database", "", "docker-local runs the trusted checkout on a fresh database")
	case "histories", "integration":
		if s == "histories" {
			flags.StringVar(&o.correction, "schedule-correction", "", "explicitly apply "+correctionID+" after strict replay")
		}
		flags.StringVar(&o.driver, "sandbox", "", "docker-local runs the trusted checkout in isolation")
	}
	var dest *reportTarget
	if flags.Parse(args[1:]) == nil && flags.NArg() == 0 && (o.correction == "" || o.correction == correctionID) {
		if (o.candidate == "" && o.issuerKey == "" && o.attestation == "") || (o.candidate != "" && o.parent == "" && o.baseline == "" && o.correction == "") {
			dest = o.openReport()
		}
	}
	if dest == nil {
		fmt.Fprintln(stderr, "invalid options or unsafe report destination")
		return 3
	}
	defer dest.dir.Close()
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
	edition := "0.6.0"
	if o.candidate != "" {
		edition = o.edition()
	}
	record := object{"suite": s, "edition": edition, "status": status, "exit": r.code, "reason": r.reason, "evidence": []string{"sha256:" + id}}
	if o.candidate != "" {
		record["scope"] = o.scope(s)
		record["releaseEligible"] = false
		if s == "signatures" {
			record["candidateSignatureVerified"] = ev["candidateSignatureVerified"] == true
		}
	}
	report, _ := json.Marshal(record)
	schema, e := compile(parse(summary))
	if e != nil || schema.Validate(parse(report)) != nil {
		return 3
	}
	if err := dest.writeEvidence(id, data); err != nil {
		return 3
	}
	if err := dest.writeReport(append(report, '\n')); err != nil {
		fmt.Fprintln(stderr, "cannot create fresh report")
		return 3
	}
	fmt.Fprintln(out, string(report))
	return r.code
}
