package pack

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestPackRelease(t *testing.T) {
	pk, sk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key := hex.EncodeToString(pk)
	task := Task{Uses: "equipment.inspect@1.0.0", Effect: "pure", Inputs: Ports{"defect": "boolean"}, Outputs: Ports{"action": "string"}}
	b := Bundle{Version, []Edition{{Identity{"equipment", "1.0.0", "Inspection"}, []Task{task}}}}
	data, err := b.Encode()
	if err != nil {
		t.Fatal(err)
	}
	image := "sha256:" + strings.Repeat("a", 64)
	other := "sha256:" + strings.Repeat("b", 64)
	r := Release{ReleaseVersion, Pin(pk), "team", "test", Pin(data), map[string]string{task.Uses: image}, 1234, 5678}
	encode := func(s Release) []byte {
		msg, err := s.Message()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := (Envelope{s, hex.EncodeToString(ed25519.Sign(sk, msg))}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	receipt := encode(r)
	verify := func(e []byte, tenant, ns, key string, at int64) (Verified, error) {
		return VerifyRelease(data, e, Pin(data), key, tenant, ns, time.Unix(at, 0))
	}
	v, err := verify(receipt, "team", "test", key, 1234)
	if err != nil {
		t.Fatal(err)
	}
	deny := func(e []byte, tenant, ns, k string, at int64) {
		t.Helper()
		if _, err := verify(e, tenant, ns, k, at); err == nil {
			t.Fatal("accepted invalid release")
		}
	}
	deny(receipt, "other", "test", key, 1234)
	deny(receipt, "team", "other", key, 1234)
	deny(receipt, "team", "test", key, 1233)
	deny(receipt, "team", "test", key, 5678)
	deny(receipt, "team", "test", strings.Repeat("0", 64), 1234)
	for _, change := range [][2]string{{image, other}, {"5678", "9999"}, {"test", "test2"}, {task.Uses, "equipment.other@1.0.0"}, {`"tenant":`, `"tenant":"team","tenant":`}, {`"release":`, `"secret":"x","release":`}} {
		deny(bytes.Replace(receipt, []byte(change[0]), []byte(change[1]), 1), "team", "test", key, 1234)
	}
	for _, images := range []map[string]string{nil, {task.Uses: "latest"}, {task.Uses: image, "extra": other}, {"equipment.wrong@1.0.0": image}} {
		bad := r
		bad.Images = images
		deny(encode(bad), "team", "test", key, 1234)
	}
	b.Editions[0].Title = "Changed"
	replaced, _ := b.Encode()
	if _, err = VerifyRelease(replaced, receipt, Pin(replaced), key, "team", "test", time.Unix(1234, 0)); err == nil {
		t.Fatal("bundle replaced")
	}
	copyTask, got, first, err := v.Binding(task.Uses)
	if err != nil || got != image {
		t.Fatal("image binding")
	}
	copyTask.Inputs["x"] = "boolean"
	v.Bundle().Editions[0].Tasks[0].Outputs["action"] = "boolean"
	_, _, next, err := v.Binding(task.Uses)
	if err != nil || next != first {
		t.Fatal("mutable verified task")
	}
	if _, _, _, err = v.Binding("unknown"); err == nil {
		t.Fatal("missing task")
	}
	r.Images[task.Uses] = other
	newer, err := verify(encode(r), "team", "test", key, 1234)
	if err != nil {
		t.Fatal(err)
	}
	_, _, changed, err := newer.Binding(task.Uses)
	if err != nil || changed == first {
		t.Fatal("image substitution reused old binding")
	}
}
