package m2

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"example.com/tessora/examples/research"
	"example.com/tessora/internal/dataflow"
	"example.com/tessora/internal/native"
)

func (l *lab) typed(base intent, p planner) {
	t, ctx := l.t, l.ctx
	profile, e := research.Load(l.f)
	check(t, e)
	g, e := dataflow.Compile(profile.Source, profile.Schema, profile.Resolve)
	check(t, e)
	var expected struct {
		Plan  string
		Order []string
	}
	fixture := func(name string, out any) {
		t.Helper()
		check(t, json.Unmarshal(l.f["engineering/"+name+".json"], out))
	}
	fixture("fixtures/compile-result", &expected)
	if g.Digest != expected.Plan || native.Digest(g.Order) != native.Digest(expected.Order) {
		t.Fatal(g.Digest, g.Order)
	}
	check(t, l.sql("planner", `insert into tessora_dynamic.records values('company','demo',$1,'plan',$1)`, g.Digest))
	check(t, l.sql("planner", `insert into tessora_dynamic.plans values('company','demo',$1,1,$2,null,$3,$4)`, g.ID, g.Digest, g.Author, g.Owner))
	base.Run = "typed"
	base.Plan = g.Digest
	base.Activation = h(base.Run)
	base.Boundary = g.Boundary
	a, e := p.prepare(ctx, base)
	check(t, e)
	check(t, p.admit(ctx, base, func(v preparation, _ time.Time) (string, error) { return native.Digest(v), nil }))
	var proof dataflow.Proof
	var r dataflow.Resolution
	var reports struct{ Branches []struct{ Report obj } }
	fixture("fixtures/provenance", &proof)
	fixture("fixtures/resolution", &r)
	fixture("fixtures/research", &reports)
	read, dispatch := true, true
	objects := vault(t.TempDir())
	typed := typedPlanner{p.store, g, objects, dataflow.Language, func(run, node, action string, v *dataflow.Proof) bool {
		if run != a.Run || g.Nodes[node].ID == "" {
			return false
		}
		if action == "dispatch" {
			return dispatch
		}
		return v == nil || read && v.Classification == "internal" && v.Receipt == proof.Receipt
	}}
	if _, _, e = typed.resolve(ctx, r); e != waiting {
		t.Fatal(e)
	}
	report := reports.Branches[0].Report
	var stale dataflow.Proof
	fixture("acceptance/wrong-provenance", &stale)
	if e = typed.commit(ctx, stale, report); e == nil || e.Error() != "/generation" {
		t.Fatal(e)
	}
	check(t, typed.commit(ctx, proof, report))
	check(t, typed.commit(ctx, proof, report))
	var wrong dataflow.Resolution
	fixture("acceptance/wrong-resolution", &wrong)
	if _, _, e = typed.resolve(ctx, wrong); e == nil || e.Error() != "/proofs" {
		t.Fatal(e)
	}
	// Make just one immutable object unavailable, preserving its bytes.
	outage := func(key string) {
		t.Helper()
		path := filepath.Join(string(objects), key)
		check(t, os.Rename(path, path+".offline"))
		input, replayed, err := typed.resolve(ctx, r)
		check(t, os.Rename(path+".offline", path))
		if !errors.Is(err, os.ErrNotExist) || input != nil || replayed {
			t.Fatalf("unavailable object returned %v, replay=%v, error=%v", input, replayed, err)
		}
	}
	outage(native.Digest(proof))
	outage(proof.Artifact)
	dispatch = false
	if _, _, e = typed.resolve(ctx, r); e != denied {
		t.Fatal("dispatch fence", e)
	}
	dispatch = true
	for _, retry := range []bool{false, true} {
		if retry {
			var ref string
			check(t, l.run("planner", func(tx *transaction) error {
				return tx.row("select response from tessora_dynamic.receipts where operation='resolve' and actor=$1", g.Owner).Scan(&ref)
			}))
			outage(ref)
		}
		typed.store = l.client("planner")
		input, replayed, e := typed.resolve(ctx, r)
		check(t, e)
		if input["record"] != "ratinga" || native.Digest(input) != r.Input || retry != replayed {
			t.Fatal("projection", input)
		}
	}
	read = false
	if _, _, e = typed.resolve(ctx, r); e != denied {
		t.Fatal("replay after revoke", e)
	}
	read = true
	check(t, os.WriteFile(filepath.Join(string(objects), proof.Artifact), []byte("{}"), 0600))
	if _, _, e = typed.resolve(ctx, r); !errors.Is(e, corrupt) {
		t.Fatal(e)
	}
	var sends, quarantined int
	check(t, l.run("planner", func(tx *transaction) error {
		return tx.row("select count(*) filter(where topic='dispatch'),count(*) filter(where topic='quarantine') from tessora_dynamic.queue").Scan(&sends, &quarantined)
	}))
	if sends != 1 || quarantined != 1 {
		t.Fatal(sends, quarantined)
	}
	t.Log("C396–397 typed plan", g.Digest, "input", r.Input, "one dispatch, one quarantine, stale generation refused")
}

func TestVaultRequiresDirectorySync(t *testing.T) {
	v := vault(t.TempDir())
	value := obj{"key": "value"}
	want := native.Digest(value)
	fault := errors.New("directory sync failed")
	// The first link can survive a failed sync. Every deduplicating
	// retry must sync the directory too before returning the key.
	for range 2 {
		key, err := v.putWithSync(value, func(dir *os.File) error {
			info, err := dir.Stat()
			check(t, err)
			if !info.IsDir() || dir.Name() != string(v) {
				t.Fatal("expected vault directory")
			}
			check(t, v.get(want, nil))
			return fault
		})
		if key != "" || !errors.Is(err, fault) {
			t.Fatalf("sync failure returned %q, %v", key, err)
		}
	}
	key, err := v.put(value)
	check(t, err)
	if key != want {
		t.Fatal("retry did not recover the original key")
	}
}
