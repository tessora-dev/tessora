package verify

import (
	"bytes"
	"os"
	"testing"
)

func TestReissueInvalidRoot(t *testing.T) {
	for _, root := range []string{"", t.TempDir()} {
		if r, e, err := ReissueFixtures(root); err == nil || r != nil || e != nil {
			t.Fatal("unverified source yielded artifacts")
		}
	}
}

func TestReissueFixtures(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT to extracted spec")
	}
	f := readTree(root)
	registry, envelopes, err := ReissueFixtures(root)
	must(t, err)
	ev := object{}
	verifyLegacyCorpus(f, ev)
	verifyReissue(f, registry, envelopes, ev)
	for _, report := range []object{ev, ev["legacyCorpus"].(object)} {
		if report["signatures"] != 52 || report["mutations"] != 156 || report["wrongPurposeControls"] != 2 || len(report["requiredBindings"].(object)) != 23 || report["trust"] != nil {
			t.Fatal("incorrect corpus coverage")
		}
	}
	if ev["legacyIdentityVerified"] != false || ev["legacyCorpus"].(object)["vendors"] == nil || ev["legacyCorpus"].(object)["blockedmail"] == nil {
		t.Fatal("legacy compatibility evidence")
	}
	if got := execute("signatures", options{root: root}, object{}); got != (result{2, "independent_trust_required"}) {
		t.Fatal(got)
	}
	again, second, err := ReissueFixtures(root)
	must(t, err)
	used := map[any]bool{}
	for _, k := range fixtureKeys(f) {
		used[k["x"]] = true
	}
	for _, raw := range [][]byte{registry, again} {
		for _, entry := range parse(raw).([]any) {
			k := entry.(object)
			if used[k["x"]] || k["d"] != nil {
				t.Fatal("reused or private key")
			}
			used[k["x"]] = true
		}
	}
	reject := func(reason string, r, e []byte) {
		t.Helper()
		fails(t, reason, func() { verifyReissue(f, r, e, object{}) })
	}
	reject("signature", registry, second)
	reject("duplicate_key", registry, bytes.Replace(envelopes, []byte(`"name":`), []byte(`"na\u006de":"","name":`), 1))
	reject("duplicate_key", bytes.Replace(registry, []byte(`"kid":`), []byte(`"kid":"","kid":`), 1), envelopes)
	keys := parse(registry).([]any)
	rows := parse(envelopes).([]any)
	reject("reissue_registry", canon(keys[1:]), envelopes)
	reject("reissue_envelopes", registry, canon(rows[1:]))
	reject("reissue_envelopes", registry, canon(append(rows, rows[0])))
	keys[0], keys[1] = keys[1], keys[0]
	reject("reissue_binding", canon(keys), envelopes)
	keys[0], keys[1] = keys[1], keys[0]
	k := keys[0].(object)
	k["d"] = "unexpected"
	reject("reissue_binding", canon(keys), envelopes)
	delete(k, "d")
	k["x"] = keys[1].(object)["x"]
	reject("reissue_key", canon(keys), envelopes)
	k["x"] = fixtureKeys(f)["demo-matcher"]["x"]
	reject("reissue_key", canon(keys), envelopes)
	rows[0], rows[1] = rows[1], rows[0]
	reject("reissue_row", registry, canon(rows))
	rows[0] = rows[1]
	reject("reissue_row", registry, canon(rows))
	rows = parse(envelopes).([]any)
	row := rows[0].(object)
	row["payload"] = object{}
	reject("reissue_row", registry, canon(rows))
	delete(row, "payload")
	row["jws"] = rows[1].(object)["jws"]
	reject("signature", registry, canon(rows))
	// A nested legacy grant is authenticated as data by the new outer
	// signature. Replacing its JWS must invalidate that signature.
	path := frozen + "examples/publish-begin-rpc.json"
	original := f[path]
	rpc := f.obj(path)
	pointer(rpc, "/payload/grant").(object)["jws"] = "replacement"
	f[path] = canon(rpc)
	reject("signature", registry, envelopes)
	f[path] = original
	f[eng+"research.json"] = append(f[eng+"research.json"], ' ')
	fails(t, "member_digest", func() { verifyLegacyCorpus(f, object{}) })
}
