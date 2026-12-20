package verify

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/tessora/examples/procurement/replay"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func fails(t *testing.T, reason string, fn func()) {
	t.Helper()
	defer func() {
		if v := recover(); v != (result{1, reason}) {
			t.Fatalf("wanted %s, got %v", reason, v)
		}
	}()
	fn()
}
func TestStrictInputs(t *testing.T) {
	fails(t, "duplicate_key", func() { parse([]byte(`{"a":{"x":1,"\u0078":2}}`)) })
	for _, p := range []string{"../other", "a/../b", "/abs", "a//b", "C:/outside", "a\\b", "."} {
		if safe(p) {
			t.Fatal(p)
		}
	}
	fails(t, "external_reference", func() { local(object{"$ref": "https://test.invalid/x"}, nil) })
	fails(t, "unresolved_reference", func() { local(object{"$ref": "#/unknown"}, object{}) })
	for _, names := range [][]string{{"a", "a"}, {"../a"}, {"link"}} {
		path := filepath.Join(t.TempDir(), "test.zip")
		out, e := os.Create(path)
		must(t, e)
		z := zip.NewWriter(out)
		for _, n := range names {
			h := &zip.FileHeader{Name: n}
			if n == "link" {
				h.SetMode(os.ModeSymlink | 0777)
			}
			_, e = z.CreateHeader(h)
			must(t, e)
		}
		must(t, z.Close())
		must(t, out.Close())
		fails(t, "archive_path", func() { archive(path, "") })
	}
}
func TestUsage(t *testing.T) {
	d := t.TempDir()
	for _, args := range [][]string{nil, {"bad"}, {"schemas", "--unknown"}, {"schemas", "--root", d, "--report", filepath.Join(d, "bad")}} {
		if Run(args, io.Discard, io.Discard) != 3 {
			t.Fatal(args)
		}
	}
	if files, _ := os.ReadDir(d); len(files) != 0 {
		t.Fatal("wrote into input")
	}
}
func runSuite(t *testing.T, s, root string, code int, reason string, extra ...string) object {
	t.Helper()
	dir := t.TempDir()
	report := filepath.Join(dir, "report.json")
	got := Run(append([]string{s, "--root", root, "--report", report}, extra...), io.Discard, io.Discard, replay.Application())
	raw, e := os.ReadFile(report)
	must(t, e)
	obj := parse(raw).(object)
	if got != code || obj["exit"] != float64(code) || obj["reason"] != reason {
		t.Fatalf("%s exit %d %s", s, got, raw)
	}
	id := strings.TrimPrefix(obj["evidence"].([]any)[0].(string), "sha256:")
	data, e := os.ReadFile(filepath.Join(dir, id+".json"))
	must(t, e)
	if digest(data) != id || !json.Valid(data) {
		t.Fatal("bad evidence")
	}
	return parse(data).(object)
}
func TestNoPrerequisites(t *testing.T) {
	root := t.TempDir()
	runSuite(t, "database", root, 2, "database_driver_unavailable")
	runSuite(t, "contracts", filepath.Join(root, "absent"), 2, "input_missing")
	must(t, os.Symlink("missing", filepath.Join(root, "link")))
	runSuite(t, "contracts", root, 1, "unsafe_member")
}

func TestEdition(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT to extracted spec")
	}
	runSuite(t, "schemas", root, 0, "verified")
	runSuite(t, "histories", root, 1, "intervention_mismatch")
	runSuite(t, "signatures", root, 2, "independent_trust_required")
	runSuite(t, "contracts", root, 2, "baseline_required")
	runSuite(t, "contracts", root, 2, "independent_baseline_required", "--baseline", filepath.Join(root, frozen))
	runSuite(t, "database", root, 2, "isolated_driver_required", "--database", "unsafe")
	runSuite(t, "integration", root, 2, "isolated_driver_required", "--sandbox", "unsafe")
	runSuite(t, "authority", root, 2, "authority_driver_unavailable")
	runSuite(t, "integration", root, 2, "sandbox_driver_unavailable")
	// Use a separate physical copy. Even refreshing both manifests cannot
	// change the pinned frozen commitment.
	temp := t.TempDir()
	tree := readTree(root)
	save := func(name string, content []byte) {
		path := filepath.Join(temp, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0700))
		must(t, os.WriteFile(path, content, 0600))
	}
	for name, b := range tree {
		save(name, b)
	}
	update := func(manifest, member string, next []byte) []byte {
		return bytes.ReplaceAll(tree[manifest], []byte(digest(tree[member])), []byte(digest(next)))
	}
	name := frozen + "README.md"
	changed := append(bytes.Clone(tree[name]), '!')
	inner := update(frozen+"SHA256SUMS", name, changed)
	outer := update("SHA256SUMS", name, changed)
	outer = bytes.ReplaceAll(outer, []byte(digest(tree[frozen+"SHA256SUMS"])), []byte(digest(inner)))
	save(name, changed)
	save(frozen+"SHA256SUMS", inner)
	save("SHA256SUMS", outer)
	if ev := runSuite(t, "contracts", temp, 1, "frozen_manifest"); ev["location"] != frozen+"SHA256SUMS" {
		t.Fatal(ev)
	}
	for _, p := range []string{name, frozen + "SHA256SUMS", "SHA256SUMS"} {
		save(p, tree[p])
	}
	for _, c := range []struct {
		suite, name, reason string
		change              func(object)
	}{
		{"signatures", eng + "signed-release.json", "signature", func(v object) { v["payload"].(object)["author"] = "other" }},
		{"schemas", eng + "verification.json", "invalid_example", func(v object) { v["exit"] = 8 }},
		{"histories", "integrity/acceptance/vendors.json", "broken_link", func(v object) { v["history"].([]any)[1].(object)["previous"] = nil }},
		{"histories", eng + "blockedmail-inputs.json", "mapping_commitment", nil},
	} {
		t.Run(c.reason, func(t *testing.T) {
			defer save(c.name, tree[c.name])
			v := tree.get(c.name)
			if c.change == nil {
				v.([]any)[0].(object)["action"] = "send"
			} else {
				c.change(v.(object))
			}
			save(c.name, canon(v))
			runSuite(t, c.suite, temp, 1, c.reason)
		})
	}
}

// Recheck the semantic result independently of the report and manifest.
// A passing control and the exact phase and pointer are all required.
func TestSemanticControls(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT to extracted spec")
	}
	f := readTree(root)
	keys := fixtureKeys(f)
	count := 0
	for _, profile := range append(profiles, frozen) {
		for _, raw := range f.list(profile + "acceptance/negative.json") {
			r := raw.(object)
			if r["phase"] == "schema" {
				continue
			}
			count++
			t.Run(profile+r["id"].(string), func(t *testing.T) {
				schema, control, input := r["schema"], r["control"], r["input"]
				if profile == frozen {
					schema, control, input = r["documentSchema"], r["positiveControl"], r["fixture"]
				}
				kind := strings.TrimSuffix(strings.TrimPrefix(schema.(string), "contracts/"), ".schema.json")
				c := negativeContext{f, keys, profile, kind, control.(string)}
				if phase, ptr := c.reject(f.obj(profile + c.control)); phase != "" || ptr != "" {
					t.Fatalf("control failed in %s at %s", phase, ptr)
				}
				if phase, ptr := c.reject(f.obj(profile + input.(string))); phase != r["phase"] || ptr != r["pointer"] {
					t.Fatalf("got %s %s, want %v %v", phase, ptr, r["phase"], r["pointer"])
				}
			})
		}
	}
	if count != 73 {
		t.Fatalf("coverage %d", count)
	}
}

func TestLiveObservationSources(t *testing.T) {
	key := "sha256:" + strings.Repeat("a", 64)
	row := func(name string) string {
		return "observed Bridge " + name + " rows=8 history=" + key + " tail=" + key + "\n"
	}
	log := row("life") + row("lost") + row("refused")
	projection := "scripted reference history " + key + "\n"
	if len(bridgeObservations(log+projection)) != 3 || oneObservation(reference, projection) != key {
		t.Fatal("mixed evidence")
	}
	fails(t, "duplicate_observation", func() { bridgeObservations(log + row("lost")) })
	fails(t, "duplicate_observation", func() { oneObservation(reference, projection+projection) })
	defer func() {
		if p := recover(); p != (result{2, "missing_observation"}) {
			t.Fatal("missing observation", p)
		}
	}()
	bridgeObservations(row("life") + row("lost") + "observed Bridge refused rows=0\n")
}

func TestReportResolvesBeforeValidation(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	sub := filepath.Join(root, "sub")
	must(t, os.Mkdir(sub, 0700))
	link := filepath.Join(outside, "link")
	must(t, os.Symlink(sub, link))
	for _, profile := range []bool{false, true} {
		name := "report.json"
		if profile {
			name = "profile.json"
		}
		args := []string{"--root", root, "--report", link + "/../" + name}
		var code int
		if profile {
			code = CheckHistoryProfile(append(args, "--profile", root), io.Discard, io.Discard)
		} else {
			code = Run(append([]string{"schemas"}, args...), io.Discard, io.Discard)
		}
		if _, e := os.Stat(filepath.Join(root, name)); code != 3 || !os.IsNotExist(e) {
			t.Errorf("report %s exit %d, stat %v", name, code, e)
		}
	}
	if entries, e := os.ReadDir(outside); e != nil || len(entries) != 1 {
		t.Fatal("created evidence on refusal", entries, e)
	}
}

func TestStableSchemaFailure(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT to extracted spec")
	}
	f := readTree(root)
	temp := t.TempDir()
	for name, data := range f {
		if name == "fixtures/agent.json" || name == "fixtures/budget.json" {
			data = []byte("null")
		}
		path := filepath.Join(temp, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0700))
		must(t, os.WriteFile(path, data, 0600))
	}
	var id string
	for range 8 {
		ev := runSuite(t, "schemas", temp, 1, "invalid_example")
		if ev["location"] != "acceptance/positive-controls.json" || ev["sortedControlIndex"] != float64(1) {
			t.Fatal(ev)
		}
		next := hash(ev)
		if id != "" && id != next {
			t.Fatal("unstable evidence IDs", id, next)
		}
		id = next
	}
}
