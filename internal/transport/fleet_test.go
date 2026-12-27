package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/trigger"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestFleetDrain(t *testing.T) {
	b, _, fast := triggerLab(t)
	ctx := t.Context()
	legacy, e := b.prepareTrigger(ctx, store.Trigger{ID: "fork", Kind: "jetstream", Release: fast, Limit: 4, Version: 1}, eventKey)
	check(t, e)
	d := legacy.def
	d.Version++
	d.Previous = pinForTest(t, legacy)
	next := bytes.Repeat([]byte{8}, 32)
	f := store.Fleet{Current: legacy.def, Next: d, CurrentKey: legacy.def.KeyHash, NextKey: keyFingerprint(next), Replicas: []string{"first", "second"}, Producers: map[string]string{}}
	keys := map[string]ed25519.PrivateKey{}
	for _, name := range []string{"x", "y"} {
		pub, k, e := ed25519.GenerateKey(rand.Reader)
		check(t, e)
		keys[name] = k
		f.Producers[name] = hex.EncodeToString(pub)
	}
	a, e := b.prepareFleet(ctx, "first", f, rotationFixture)
	check(t, e)
	if _, e = b.prepareFleet(ctx, "second", f, eventKey); e == nil {
		t.Fatal("missing key")
	}
	phase := func(step int) store.Transition {
		t.Helper()
		s, e := a.tick(ctx, false, nil)
		check(t, e)
		if s.Step != step {
			t.Fatal(s.Step, step)
		}
		return s
	}
	saved := a.target.read
	a.target.read = eventKey
	if _, e = a.tick(ctx, false, nil); e == nil {
		t.Fatal("renewed without next key")
	}
	a.target.read = saved
	phase(0)
	push := func(h *triggerHost, id string) jetstream.Msg {
		addr := h.def.Address(h.scope)
		raw, hdr, e := addr.Encode(trigger.Event{ID: id, Input: obj{"text": "sample"}}, h.key, time.Now())
		check(t, e)
		_, e = b.JS.PublishMsg(ctx, &nats.Msg{Subject: addr.Subject(), Data: raw, Header: nats.Header(hdr)})
		check(t, e)
		m, e := h.consumer.Next(jetstream.FetchMaxWait(2 * time.Second))
		check(t, e)
		return m
	}
	held := push(legacy, "one")
	c, e := b.prepareFleet(ctx, "second", f, rotationFixture)
	check(t, e)
	if legacy.canPull(ctx) {
		t.Fatal("unmanaged receiver")
	}
	s := phase(1)
	check(t, c.base.receive(ctx, push(c.target, "two")))
	sign := func(name string) *store.DrainProof {
		return &store.DrainProof{Producer: name, Signature: hex.EncodeToString(ed25519.Sign(keys[name], trigger.DrainMessage(s.Plan, s.Challenge, name)))}
	}
	fake := sign("x")
	fake.Producer = "y"
	if _, e = a.tick(ctx, false, fake); e == nil {
		t.Fatal("fake proof")
	}
	_, e = a.tick(ctx, false, sign("x"))
	check(t, e)
	phase(1)
	_, e = c.tick(ctx, false, sign("y"))
	check(t, e)
	if phase(2).Barrier != 2 {
		t.Fatal("barrier")
	}
	phase(2)
	check(t, a.base.receive(ctx, held))
	phase(3)
	check(t, c.base.receive(ctx, push(c.target, "one")))
	if testSQL(t, b, "SELECT count(*) FROM wf.runs") != 2 {
		t.Fatal("duplicate")
	}
	if b.DB.CheckReceiver(ctx, a.base.scope, a.base.def) == nil {
		t.Fatal("old rule")
	}
	admin, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, e)
	defer admin.Close()
	_, e = admin.Exec(ctx, "UPDATE wf.trigger_replica SET expires_at=now() WHERE tenant=$1 AND replica='first'", b.Service.Tenant)
	check(t, e)
	if a.base.canPull(ctx) {
		t.Fatal("expired")
	}
	phase(3)
	if !a.base.canPull(ctx) {
		t.Fatal("did not reclaim after outage")
	}
	_, e = admin.Exec(ctx, "UPDATE wf.trigger_replica SET expires_at=now() WHERE tenant=$1 AND replica='first'", b.Service.Tenant)
	check(t, e)
	_, e = b.prepareFleet(ctx, "first", f, func(string) ([]byte, error) { return next, nil })
	check(t, e)
	if _, e = a.tick(ctx, false, nil); e == nil || a.base.canPull(ctx) {
		t.Fatal("resurrected")
	}
}

func TestFleetHTTP(t *testing.T) {
	b, _, fast := triggerLab(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	legacy, op := governedHost(t, b, fast)
	old := legacy.key
	target := legacy.def
	target.Version++
	target.Previous = pinForTest(t, legacy)
	target.Match = store.Object{"text": b.Service.Tenant}
	next := bytes.Repeat([]byte{8}, 32)
	pub, k, e := ed25519.GenerateKey(rand.Reader)
	check(t, e)
	f := store.Fleet{Current: legacy.def, Next: target, CurrentKey: legacy.def.KeyHash, NextKey: keyFingerprint(next), Replicas: []string{"a", "b"}, Producers: map[string]string{"sender": hex.EncodeToString(pub)}}
	a, z := http.NewServeMux(), http.NewServeMux()
	check(t, b.MountFleets(ctx, a, "a", []store.Fleet{f}, rotationFixture))
	send := func(m *http.ServeMux, d store.Trigger, key []byte, want int) {
		t.Helper()
		r, e := d.Address(legacy.scope).Request(ctx, "http://localhost", trigger.Event{ID: "one", Input: obj{"text": b.Service.Tenant}}, key, time.Now())
		check(t, e)
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(w.Code, want)
		}
	}
	send(a, legacy.def, old, 200)
	send(a, target, next, 503)
	check(t, b.MountFleets(ctx, z, "b", []store.Fleet{f}, rotationFixture))
	send(z, legacy.def, old, 200)
	for range 18 {
		send(a, target, next, 200)
	}
	const routePath = "/trigger-drain/v1/fork"
	read := func() store.Transition {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", routePath, nil))
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		var s store.Transition
		check(t, json.Unmarshal(w.Body.Bytes(), &s))
		return s
	}
	s := read()
	if s.Step != 1 {
		t.Fatal(s.Step)
	}
	proof := store.DrainProof{Producer: "sender", Signature: hex.EncodeToString(ed25519.Sign(k, trigger.DrainMessage(s.Plan, s.Challenge, "sender")))}
	raw, e := json.Marshal(proof)
	check(t, e)
	w := httptest.NewRecorder()
	z.ServeHTTP(w, httptest.NewRequest("POST", routePath, bytes.NewReader(raw)))
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	for until := time.Now().Add(15 * time.Second); read().Step != 3; {
		if time.Now().After(until) {
			t.Fatal("heartbeat did not complete")
		}
		time.Sleep(time.Second)
	}
	gen := int64(0)
	control, _ := json.Marshal(store.TriggerCommand{Action: "stageKey", Version: target.Version, Expected: &gen, Fingerprint: keyFingerprint(bytes.Repeat([]byte{9}, 32)), Reference: "OPS-21"})
	req := httptest.NewRequest("POST", "/trigger-control/v1/fork", bytes.NewReader(control))
	req.Header.Set("Authorization", "Bearer "+op.Token)
	w = httptest.NewRecorder()
	z.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("uncoordinated rotation", w.Code)
	}
	send(z, legacy.def, old, 401)
	send(z, target, next, 200)
	if testSQL(t, b, "SELECT count(*) FROM wf.runs") != 1 {
		t.Fatal("multiple executions")
	}
}
