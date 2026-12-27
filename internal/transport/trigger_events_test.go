package transport

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/trigger"
)

func eventKey(string) ([]byte, error) { return bytes.Repeat([]byte{7}, 32), nil }
func (h *triggerHost) deliver(t *testing.T, e trigger.Event) (store.Run, error) {
	return h.db.FireTrigger(t.Context(), h.scope, h.def, &e)
}
func (h *triggerHost) command(t *testing.T, s store.Session, c store.TriggerCommand, want int) obj {
	t.Helper()
	c.Version = h.def.Version
	raw, err := json.Marshal(c)
	check(t, err)
	req := httptest.NewRequest("POST", "/trigger-control/v1/"+h.def.ID, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+s.Token)
	w := httptest.NewRecorder()
	h.control(w, req)
	if w.Code != want {
		t.Fatalf("%s got %d want %d", c.Action, w.Code, want)
	}
	var out obj
	if want == 200 {
		check(t, json.Unmarshal(w.Body.Bytes(), &out))
	}
	return out
}
func TestTriggerDeadAndRotate(t *testing.T) {
	l := accessLab(t)
	ctx := t.Context()
	l.exec("UPDATE wf.member SET role='workflow-operator' WHERE ns=$1 AND actor='may'")
	op, err := l.db.NewSession(ctx, l.scope, "https://test.invalid", "may", l.now.Add(time.Hour))
	check(t, err)
	rel, err := l.publishChild(immediateChild)
	check(t, err)
	b := Broker{DB: l.db, Service: l.scope}
	d := store.Trigger{ID: "hook", Kind: "webhook", Version: 1, Limit: 2, Release: rel.ID, Match: obj{"meta.ok": true}, Map: map[string]string{"text": "value.text"}}
	h, err := b.prepareTrigger(ctx, d, eventKey)
	check(t, err)
	e := trigger.Event{ID: "dead", Input: obj{"meta": obj{"ok": true}, "value": obj{"other": "value"}}}
	for range 2 {
		if _, err = h.deliver(t, e); !errors.Is(err, store.ErrDead) {
			t.Fatal(err)
		}
	}
	skip := trigger.Event{ID: "skip", Input: obj{}}
	if _, err = h.deliver(t, skip); !errors.Is(err, store.ErrFiltered) {
		t.Fatal(err)
	}
	good := trigger.Event{ID: "first", Input: obj{"meta": obj{"ok": true}, "value": obj{"text": "ok"}}}
	r, err := h.deliver(t, good)
	check(t, err)
	status := store.TriggerCommand{Action: "status"}
	h.command(t, l.sessions["bob"], status, 403)
	h.command(t, store.Session{}, status, 401)
	s := h.command(t, op, status, 200)
	if s["dead"] != float64(1) || s["filtered"] != float64(1) {
		t.Fatal(s)
	}
	old := d
	d.Version++
	d.Previous = s["definition"].(string)
	d.Map = map[string]string{"text": "value.other"}
	d.Match = nil
	bad := d
	bad.Previous = "bad"
	if _, err = b.prepareTrigger(ctx, bad, eventKey); err == nil {
		t.Fatal("wrong predecessor")
	}
	next, err := b.prepareTrigger(ctx, d, func(string) ([]byte, error) { return bytes.Repeat([]byte{8}, 32), nil })
	check(t, err)
	if _, err = b.prepareTrigger(ctx, old, eventKey); err == nil {
		t.Fatal("rollback")
	}
	if _, err = h.deliver(t, good); err == nil {
		t.Fatal("stale host")
	}
	req, err := old.Address(h.scope).Request(ctx, "http://local", good, next.key, time.Now())
	check(t, err)
	w := httptest.NewRecorder()
	next.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatal("wrong MAC revision")
	}
	again, err := next.deliver(t, good)
	check(t, err)
	if again != r {
		t.Fatal("receipt lost")
	}
	if _, err = next.deliver(t, skip); err != store.ErrFiltered {
		t.Fatal(err)
	}
	good.Input = obj{"value": obj{"other": "changed"}}
	if _, err = next.deliver(t, good); err != store.ErrReused {
		t.Fatal(err)
	}
	cmd := store.TriggerCommand{Action: "replay", Event: good}
	next.command(t, op, cmd, 403)
	cmd.Event = e
	next.command(t, l.sessions["bob"], cmd, 403)
	results := make(chan any, 2)
	for range 2 {
		go func() {
			a, err := l.db.TriggerControl(ctx, next.scope, store.Credentials{Token: op.Token}, next.def, store.TriggerCommand{Action: "replay", Version: 2, Event: e})
			if err != nil {
				results <- err
				return
			}
			results <- a
		}()
	}
	v := <-results
	other := <-results
	if _, ok := v.(store.Run); !ok || v != other {
		t.Fatal(v, other)
	}
	if s = next.command(t, op, status, 200); s["dead"] != float64(0) {
		t.Fatal(s)
	}
	archive := store.TriggerCommand{Action: "archive", Before: time.Now().Add(time.Hour), Batch: 1, Reference: "OPS-20"}
	next.command(t, l.sessions["bob"], archive, 403)
	for _, n := range []int{1, 1, 0} {
		if got := next.command(t, op, archive, 200)["archived"]; got != float64(n) {
			t.Fatal(got)
		}
	}
	l.count("trigger_archive WHERE ns=$1", 2)
	l.count("trigger_firing WHERE ns=$1 AND receipt IS NULL", 2)
	if got := next.command(t, op, cmd, 200); got["id"] != v.(store.Run).ID {
		t.Fatal(got)
	}
	if _, err = next.deliver(t, good); err != store.ErrReused {
		t.Fatal(err)
	}
	l.count("trigger_firing WHERE ns=$1 AND replay_actor='may'", 1)
	l.count("runs WHERE ns=$1", 2)
}

func TestTriggerScopeCapacity(t *testing.T) {
	b, slow, _ := triggerLab(t)
	done := make(chan error, 2)
	for _, id := range []string{"left", "right"} {
		h, err := b.prepareTrigger(t.Context(), store.Trigger{ID: id, Kind: "custom", Version: 1, Quota: 1, Limit: 1, Release: slow}, eventKey)
		check(t, err)
		go func() { _, e := h.deliver(t, trigger.Event{ID: "same", Input: obj{"text": "busy"}}); done <- e }()
	}
	one, two := <-done, <-done
	if !(one == nil && two == store.ErrLimit || two == nil && one == store.ErrLimit) {
		t.Fatal(one, two)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing") != 1 {
		t.Fatal("quota")
	}
}

func TestTriggerOwnerConsent(t *testing.T) {
	l := evidenceLab(t)
	ctx := t.Context()
	in := l.caseInput()
	rel, err := l.publishChild(waiting)
	check(t, err)
	b := Broker{DB: l.db, Service: l.scope}
	d := store.Trigger{ID: "gate", Kind: "custom", Version: 1, Workflow: true, Limit: 1, Release: rel.ID}
	if _, err = b.prepareTrigger(ctx, d, eventKey); err == nil {
		t.Fatal("unbound wait")
	}
	d.Case = true
	h, err := b.prepareTrigger(ctx, d, eventKey)
	check(t, err)
	e := trigger.Event{ID: "granted", Input: obj{"caseRef": d.Address(l.scope).CaseRef("bob", in["caseId"].(string)), "poId": "order", "amount": "50000", "currency": "TWD"}}
	grant := store.TriggerCommand{Action: "grant", Event: e, CaseID: in["caseId"].(string), Revision: 1}
	h.command(t, l.sessions["john"], grant, 403)
	wrong := grant
	wrong.Event.Input = obj{"caseRef": "guess"}
	h.command(t, l.sessions["bob"], wrong, 403)
	h.command(t, l.sessions["bob"], grant, 200)
	l.exec("UPDATE wf.trigger_consent SET expires_at=now()-interval '1 minute' WHERE ns=$1")

	h.command(t, l.sessions["bob"], grant, 200)
	r, err := h.deliver(t, e)
	check(t, err)
	if r.Status != "WAITING" {
		t.Fatal(r)
	}
	l.sendReceipt(in)
	path := l.path(r.ID)
	body := decision(l.call("john", path, nil, 200))
	l.call("john", path+"/decisions", body, 200)
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 1)
	e.ID = "unbound"
	if _, err = h.deliver(t, e); err != store.ErrDead {
		t.Fatal(err)
	}
	grant.Event = e
	h.command(t, l.sessions["bob"], grant, 200)
	l.exec("UPDATE wf.member SET role='workflow-operator' WHERE ns=$1 AND actor='may'")
	op, err := l.db.NewSession(ctx, l.scope, "https://test.invalid", "may", l.now.Add(time.Hour))
	check(t, err)
	h.command(t, op, store.TriggerCommand{Action: "replay", Event: e}, 200)
	e.ID = "revoked"
	grant.Event = e
	h.command(t, l.sessions["bob"], grant, 200)
	l.exec("UPDATE wf.member SET active=false WHERE ns=$1 AND actor='bob'")
	if _, err = h.deliver(t, e); err != store.ErrDead {
		t.Fatal(err)
	}
	l.count("runs WHERE ns=$1", 2)
}

func TestTriggerLineage(t *testing.T) {
	l := accessLab(t)
	ctx := t.Context()
	b := Broker{DB: l.db, Service: l.scope}
	pub := func(src string) store.Release { rel, e := l.publishChild(src); check(t, e); return rel }
	a := pub(immediateChild)
	mid := pub(strings.ReplaceAll(immediateChild, "text:", "msg:"))
	z := pub(strings.ReplaceAll(immediateChild, "text:", "out:"))
	d := store.Trigger{ID: "root", Kind: "custom", Version: 1, Release: a.ID, Limit: 2}
	h, err := b.prepareTrigger(ctx, d, eventKey)
	check(t, err)
	_, err = h.deliver(t, trigger.Event{ID: "event", Input: obj{"text": "ok"}})
	check(t, err)
	l.exec("UPDATE wf.member SET role='workflow-operator' WHERE ns=$1 AND actor='may'")
	op, err := l.db.NewSession(ctx, l.scope, "https://test.invalid", "may", l.now.Add(time.Hour))
	check(t, err)
	archive := store.TriggerCommand{Action: "archive", Before: time.Now().Add(time.Hour), Batch: 2, Reference: "OPS-20"}
	h.command(t, op, archive, 200)
	link := func(id, src, dst, key string) store.Run {
		rule := store.Trigger{ID: id, Version: 1, Kind: "completion", Release: dst, Source: src, Chained: true, Limit: 1, Batch: 1, Input: obj{}, Map: map[string]string{"text": key}, From: l.now.Add(-time.Hour)}
		host, err := b.prepareTrigger(ctx, rule, nil)
		check(t, err)
		r, err := l.db.FireTrigger(ctx, host.scope, host.def, nil)
		check(t, err)
		if r.ID != "" {
			host.command(t, op, archive, 200)
		}
		return r
	}
	if link("middle", a.ID, mid.ID, "text").ID == "" || link("last", mid.ID, z.ID, "msg").ID == "" || link("cycle", z.ID, a.ID, "out").ID != "" {
		t.Fatal("bad chain")
	}
	l.count("trigger_archive WHERE ns=$1", 3)
	l.count("trigger_firing WHERE ns=$1 AND cardinality(ancestry)=3", 1)
	child := pub(strings.ReplaceAll(immediateChild, "text:", "leaf:"))
	root := pub(callRelease(child.Digest))
	d.ID = "parent"
	d.Release = root.ID
	d.Workflow = true
	h, err = b.prepareTrigger(ctx, d, eventKey)
	check(t, err)
	_, err = h.deliver(t, trigger.Event{ID: "call", Input: obj{"text": "ok"}})
	check(t, err)
	l.count("children WHERE ns=$1", 1)
	if link("from_child", child.ID, z.ID, "leaf").ID != "" {
		t.Fatal("child escaped")
	}
}

func pinForTest(t *testing.T, h *triggerHost) string {
	t.Helper()
	pin, err := registry.Digest([]any{"trigger/v1", h.def, h.def.KeyHash})
	check(t, err)
	return pin
}

func TestTriggerCompletionReplay(t *testing.T) {
	l := accessLab(t)
	ctx := t.Context()
	l.exec("UPDATE wf.member SET role='workflow-operator' WHERE ns=$1 AND actor='may'")
	op, err := l.db.NewSession(ctx, l.scope, "https://test.invalid", "may", l.now.Add(time.Hour))
	check(t, err)
	a, err := l.publishChild(immediateChild)
	check(t, err)
	b, err := l.publishChild(strings.ReplaceAll(immediateChild, "text:", "out:"))
	check(t, err)
	upstream, err := l.db.Start(ctx, l.scope, "one", a.ID, "from", obj{"text": "original"})
	check(t, err)
	broker := Broker{DB: l.db, Service: l.scope}
	d := store.Trigger{ID: "next", Version: 1, Kind: "completion", Batch: 1, Limit: 1, Release: b.ID, Source: a.ID, From: l.now.Add(-time.Hour), Input: obj{}, Map: map[string]string{"text": "absent"}}
	h, err := broker.prepareTrigger(ctx, d, nil)
	check(t, err)
	status := store.TriggerCommand{Action: "status"}
	if h.command(t, op, status, 200)["pending"] != float64(1) {
		t.Fatal("missing backlog")
	}
	check(t, triggerSweep(ctx, h))
	l.count("trigger_decision WHERE ns=$1 AND disposition='DEAD'", 1)
	d.Version++
	d.Previous = pinForTest(t, h)
	d.Map["text"] = "text"
	h, err = broker.prepareTrigger(ctx, d, nil)
	check(t, err)
	cmd := store.TriggerCommand{Action: "replay", Event: trigger.Event{ID: upstream.ID, Input: obj{"text": "forged"}}}
	h.command(t, op, cmd, 422)
	cmd.Event.Input = nil
	for range 2 {
		h.command(t, op, cmd, 200)
	}
	l.count("runs WHERE ns=$1 AND snapshot->'Summary'->>'out'='original'", 1)
	if h.command(t, op, status, 200)["dead"] != float64(0) {
		t.Fatal("replayed still pending")
	}
}

func TestTriggerBatch(t *testing.T) {
	l := accessLab(t)
	ctx := t.Context()
	rel, err := l.publishChild(immediateChild)
	check(t, err)
	b := Broker{DB: l.db, Service: l.scope}
	d := store.Trigger{ID: "web", Kind: "custom", Release: rel.ID, Limit: 1}
	old, err := b.prepareTrigger(ctx, d, eventKey)
	check(t, err)
	d.Version = 1
	d.Previous = pinForTest(t, old)
	bad := store.Trigger{ID: "bad", Kind: "custom", Release: "absent", Limit: 1}
	if err = b.MountTriggers(ctx, http.NewServeMux(), []store.Trigger{d, bad}, eventKey); err == nil {
		t.Fatal("partial profile")
	}
	e := trigger.Event{ID: "original", Input: obj{"text": "ok"}}
	prior, err := old.deliver(t, e)
	check(t, err)
	h, err := b.prepareTrigger(ctx, d, eventKey)
	check(t, err)
	again, err := h.deliver(t, e)
	check(t, err)
	if prior != again {
		t.Fatal("legacy dedup lost")
	}
	l.exec("UPDATE wf.trigger_cursor SET enabled=false WHERE ns=$1")
	check(t, l.db.CheckTriggerVersion(ctx, h.scope, h.def))
	if _, err = h.deliver(t, e); err == nil {
		t.Fatal("disabled version fired")
	}
}
