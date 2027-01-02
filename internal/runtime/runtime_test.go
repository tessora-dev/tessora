package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func TestSpool(t *testing.T) {
	dir := t.TempDir()
	for name, s := range map[string]Spool{"memory": &Memory{}, "dir": Dir(dir)} {
		t.Run(name, func(t *testing.T) {
			expires := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
			a := Stored{ID: "ATTEMPT-a", Subject: "evt.v1.acme.echo.result", Data: []byte(`{"n":1}`), Trace: "00-trace", Expires: expires}
			b := Stored{ID: "ATTEMPT-b", Subject: "evt.v1.acme.echo.result", Data: []byte(`{"n":2}`), Expires: expires}
			for _, v := range []Stored{a, b, a} {
				if err := s.Put(v); err != nil {
					t.Fatal(err)
				}
			}
			all := func() []Stored {
				got, err := s.All()
				if err != nil {
					t.Fatal(err)
				}
				sort.Slice(got, func(i, j int) bool { return got[i].ID < got[j].ID })
				return got
			}
			if got := all(); !reflect.DeepEqual(got, []Stored{a, b}) {
				t.Fatal(got)
			}
			// One result is read by its ID.
			if got, ok, err := s.Get(b.ID); err != nil || !ok || !reflect.DeepEqual(got, b) {
				t.Fatal(got, ok, err)
			}
			if got, ok, err := s.Get("ATTEMPT-c"); err != nil || ok {
				t.Fatal(got, ok, err)
			}
			// Deleting is safe to repeat: a crash may come between the
			// broker's acknowledgement and the delete.
			for range 2 {
				if err := s.Delete(a.ID); err != nil {
					t.Fatal(err)
				}
			}
			if got := all(); !reflect.DeepEqual(got, []Stored{b}) {
				t.Fatal(got)
			}
			if err := s.Delete(b.ID); err != nil {
				t.Fatal(err)
			}
		})
	}

	// The directory holds result payloads. Only its owner reads them, a name
	// cannot leave it, and a file that Put did not write is not a result.
	d := Dir(dir)
	for _, id := range []string{"", "../escape", "a/b", "a.b", string(make([]byte, 129))} {
		if d.Put(Stored{ID: id}) == nil || d.Delete(id) == nil {
			t.Fatal("accepted the ID ", id)
		}
		if _, ok, err := d.Get(id); ok || err == nil {
			t.Fatal("read the ID ", id)
		}
	}
	if err := d.Put(Stored{ID: "kept", Data: []byte("secret")}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "kept.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("mode of a stored result: ", info, err)
	}
	other, _ := json.Marshal(Stored{ID: "kept"})
	for name, data := range map[string]string{"broken.json": "{", "renamed.json": string(other), ".put-1": string(other), "note.txt": "x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := d.All()
	if err != nil || len(got) != 1 || got[0].ID != "kept" || string(got[0].Data) != "secret" {
		t.Fatal(got, err)
	}
	for _, id := range []string{"broken", "renamed", "absent"} {
		if v, ok, err := d.Get(id); ok || err != nil {
			t.Fatal("read ", id, ": ", v, err)
		}
	}
	if _, err = Dir(filepath.Join(dir, "missing")).All(); err != nil {
		t.Fatal("an empty spool is not an error: ", err)
	}
	if Dir(filepath.Join(dir, "missing")).Put(Stored{ID: "x"}) == nil {
		t.Fatal("stored a result nowhere")
	}
}

func TestDispatch(t *testing.T) {
	o := Options{Tenant: "acme", Namespace: "lab", Pool: "echo"}
	message := func(change func(map[string]any)) []byte {
		m := map[string]any{"id": "D1", "version": 1, "kind": "dispatch", "tenant": "acme", "namespace": "lab", "taskId": "T1", "executionId": "R1",
			"dispatchId": "D1", "pool": "echo", "capability": "text.echo@1.0.0", "input": map[string]any{"text": "hello"}}
		if change != nil {
			change(m)
		}
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	const subject = "cmd.v1.acme.echo.pure"
	d, ok := o.accepts(subject, "D1", message(nil))
	if !ok || d.TaskID != "T1" || d.DispatchID != "D1" || d.ExecutionID != "R1" || d.Capability != "text.echo@1.0.0" || d.Input["text"] != "hello" {
		t.Fatal(d, ok)
	}
	for name, data := range map[string][]byte{
		"another tenant":    message(func(m map[string]any) { m["tenant"] = "other" }),
		"another namespace": message(func(m map[string]any) { m["namespace"] = "other" }),
		"another pool":      message(func(m map[string]any) { m["pool"] = "length" }),
		"a result":          message(func(m map[string]any) { m["kind"] = "result" }),
		"two identities":    message(func(m map[string]any) { m["dispatchId"] = "D2" }),
		"an unknown field":  message(func(m map[string]any) { m["actor"] = "admin" }),
		"no task":           message(func(m map[string]any) { delete(m, "taskId") }),
		"not JSON":          []byte("dispatch"),
	} {
		if _, ok := o.accepts(subject, "D1", data); ok {
			t.Fatal("accepted a dispatch with ", name)
		}
	}
	for _, at := range [][2]string{{"cmd.v1.other.echo.pure", "D1"}, {"cmd.v1.acme.length.pure", "D1"}, {"cmd.v1.acme.echo.effect", "D1"}, {subject, "D2"}, {subject, ""}} {
		if _, ok := o.accepts(at[0], at[1], message(nil)); ok {
			t.Fatal("accepted a dispatch on ", at)
		}
	}
}

// refusing is a spool that counts what it is asked to keep, and keeps none
// of it, so that nothing is ever sent.
type refusing struct {
	Memory
	puts int
}

func (s *refusing) Put(Stored) error {
	s.puts++
	return errors.New("refused")
}

// clock is a Runtime without a broker. Nothing in these tests sends.
func clock(now *time.Time) *Runtime {
	return &Runtime{o: Options{Now: func() time.Time { return *now }, Spool: &refusing{}, Tick: time.Second}, holds: map[string]*hold{}, orphans: map[string]*hold{}, asked: map[string]time.Time{},
		changed: make(chan struct{}), renew: 20 * time.Second, lease: time.Minute}
}

func TestRenewable(t *testing.T) {
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	r := clock(&now)
	h := &hold{deadline: now.Add(45 * time.Second)}
	// A worker that never sends a heartbeat is carried until its deadline.
	for _, c := range []struct {
		after time.Duration
		want  bool
	}{{0, true}, {44 * time.Second, true}, {45 * time.Second, false}, {5 * time.Minute, false}} {
		if got := r.renewable(h, now.Add(c.after)); got != c.want {
			t.Fatal("without a heartbeat after ", c.after, ": ", got)
		}
	}
	// One that does is carried for as long as heartbeats keep coming, and
	// its silence ends the task before the deadline would.
	h.beat = now.Add(10 * time.Second)
	for _, c := range []struct {
		after time.Duration
		want  bool
	}{{10 * time.Second, true}, {25 * time.Second, true}, {26 * time.Second, false}, {5 * time.Minute, false}} {
		if got := r.renewable(h, now.Add(c.after)); got != c.want {
			t.Fatal("with a heartbeat after ", c.after, ": ", got)
		}
	}
	h.beat = now.Add(3 * time.Minute)
	if !r.renewable(h, now.Add(3*time.Minute+HeartbeatSilence)) {
		t.Fatal("heartbeats carry a task past its first deadline")
	}
}

// publisher is a broker that takes a result, or does not.
type publisher struct {
	jetstream.JetStream
	down bool
	took chan string
}

func (p *publisher) PublishMsg(_ context.Context, m *nats.Msg, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	if p.down {
		return nil, errors.New("no acknowledgement")
	}
	p.took <- string(m.Data)
	return &jetstream.PubAck{}, nil
}

// Work item 42. A result that the broker does not take is renewed until the
// task's deadline and no longer. Each renewal is written to the spool, so
// that a process which starts later knows how long the result still counts.
// counting counts the reads of a spool.
type counting struct {
	Dir
	all, gets int
}

func (s *counting) All() ([]Stored, error) { s.all++; return s.Dir.All() }

func (s *counting) Get(id string) (Stored, bool, error) { s.gets++; return s.Dir.Get(id) }

// A renewal of one stored result reads and writes that result alone. Many
// may wait for the broker at once, and the write is made under the lock
// that every call of the worker takes.
func TestRespool(t *testing.T) {
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	spool := &counting{Dir: Dir(t.TempDir())}
	r := clock(&now)
	r.o.Spool = spool
	for _, id := range []string{"A", "B"} {
		if err := spool.Put(Stored{ID: id, Data: []byte(id), Expires: now}); err != nil {
			t.Fatal(err)
		}
	}
	h := &hold{attempt: "A", state: stored, expires: now.Add(time.Minute)}
	respool := func() { r.mu.Lock(); r.respool(h); r.mu.Unlock() }
	respool()
	if spool.all != 0 || spool.gets != 1 {
		t.Fatalf("a renewal read the spool %d times as a whole and %d times by ID", spool.all, spool.gets)
	}
	a, _, _ := spool.Dir.Get("A")
	b, _, _ := spool.Dir.Get("B")
	if !a.Expires.Equal(now.Add(time.Minute)) || string(a.Data) != "A" || !b.Expires.Equal(now) {
		t.Fatal("after the renewal the spool holds ", a, b)
	}
	// A result that the broker took is not written back.
	if err := spool.Delete("A"); err != nil {
		t.Fatal(err)
	}
	h.expires = now.Add(2 * time.Minute)
	respool()
	if _, ok, err := spool.Dir.Get("A"); ok || err != nil {
		t.Fatal("a delivered result is in the spool again: ", err)
	}
}

func TestStoredResult(t *testing.T) {
	start := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	now := start
	var mu sync.Mutex
	at := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	set := func(v time.Time) { mu.Lock(); now = v; mu.Unlock() }
	dir := Dir(t.TempDir())
	runtime := func(broker *publisher) *Runtime {
		r := clock(&now)
		r.o.Now, r.o.Spool, r.o.JS, r.registered = at, dir, broker, true
		return r
	}
	ctx := context.Background()
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("timed out waiting for ", what)
			}
		}
	}
	spooled := func() time.Time {
		t.Helper()
		all, err := dir.All()
		if err != nil || len(all) != 1 || all[0].ID != "ATTEMPT" {
			t.Fatal("the spool holds ", all, err)
		}
		return all[0].Expires
	}

	// The Controller answers and grants every renewal. The broker does not
	// take the result.
	first := runtime(&publisher{down: true})
	renewals := 0
	first.ask = func(_ context.Context, op, _ string, _ map[string]string, _, _ any) error {
		if op != "renew" {
			t.Error("asked for ", op)
		}
		renewals++
		return nil
	}
	const limit = 10 * time.Minute
	h := &hold{id: "a", attempt: "ATTEMPT", epoch: 1, d: dispatch{ID: "D", DispatchID: "D", TaskID: "T", Tenant: "acme", Namespace: "lab", Pool: "echo"},
		claimed: start, renewed: start, expires: start.Add(time.Minute), deadline: start.Add(limit), beat: start, sent: make(chan struct{})}
	// The worker sent a heartbeat once. It is done, and its silence since
	// does not end the renewal of its result.
	first.holds["a"] = h
	if delivered, err := first.Complete(ctx, "a", map[string]any{"n": 1}); err != nil || delivered {
		t.Fatal(delivered, err)
	}
	if !spooled().Equal(start.Add(time.Minute)) {
		t.Fatal("stored with another lease than the task had: ", spooled())
	}
	held := func(f func(*hold) bool) func() bool {
		return func() bool { first.mu.Lock(); defer first.mu.Unlock(); return f(h) }
	}
	// Five minutes, a renewal every 20 seconds.
	for after := 20 * time.Second; after <= 5*time.Minute; after += 20 * time.Second {
		set(start.Add(after))
		first.step(ctx)
		wait("a renewal", held(func(h *hold) bool { return h.renewed.Equal(at()) && !h.renewing && !h.sending }))
	}
	restart := at()
	if renewals != 15 || !spooled().Equal(restart.Add(time.Minute)) {
		t.Fatalf("%d renewals, and the spool says the lease ends at %s, want %s", renewals, spooled(), restart.Add(time.Minute))
	}

	// The process ends here and another starts on the same spool, four
	// minutes after the lease that the result was stored with. The lease was
	// renewed, so the result is sent and not dropped.
	broker := &publisher{took: make(chan string, 1)}
	second := runtime(broker)
	kept, err := dir.All()
	if err != nil {
		t.Fatal(err)
	}
	second.adopt(kept)
	second.step(ctx)
	select {
	case data := <-broker.took:
		if !strings.Contains(data, `"attemptId":"ATTEMPT"`) || !strings.Contains(data, `"payload":{"n":1}`) {
			t.Fatal("sent ", data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a result whose lease was renewed did not survive the restart")
	}
	wait("an empty spool", func() bool { all, _ := dir.All(); return len(all) == 0 })

	// Without that restart the first process renews until the task's
	// deadline, and then lets the lease end.
	check := Stored{ID: "ATTEMPT", Subject: "evt.v1.acme.echo.result", Data: []byte("{}"), Expires: restart.Add(time.Minute)}
	if err = dir.Put(check); err != nil {
		t.Fatal(err)
	}
	for after := 5*time.Minute + 20*time.Second; after < limit; after += 20 * time.Second {
		set(start.Add(after))
		first.step(ctx)
		wait("a renewal", held(func(h *hold) bool { return h.renewed.Equal(at()) && !h.renewing && !h.sending }))
	}
	last := at()
	if renewals != 29 || !spooled().Equal(last.Add(time.Minute)) {
		t.Fatalf("%d renewals until %s, and the spool says %s", renewals, last.Sub(start), spooled())
	}
	for _, after := range []time.Duration{limit, limit + 20*time.Second, limit + 39*time.Second} {
		set(start.Add(after))
		first.step(ctx)
		wait("the send", held(func(h *hold) bool { return !h.sending }))
		if renewals != 29 || !held(func(h *hold) bool { return h.state == stored && !h.renewing })() {
			t.Fatal("a stored result was renewed past the task's deadline, at ", after)
		}
	}
	// The lease that the last renewal gave is over. The Controller
	// dispatches the task again, and the result is no longer kept.
	set(last.Add(time.Minute))
	first.step(ctx)
	if cancelled, reason := first.Heartbeat("a"); !cancelled || reason != "lease_lost" {
		t.Fatal(cancelled, reason)
	}
	if all, _ := dir.All(); len(all) != 0 {
		t.Fatal("the result of a lease that ended is still in the spool: ", all)
	}
}

func TestLeaseEnds(t *testing.T) {
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	r := clock(&now)
	add := func(id string, beat time.Time) *hold {
		h := &hold{id: id, attempt: "A" + id, epoch: 1, d: dispatch{ID: "D" + id, DispatchID: "D" + id, TaskID: "T" + id, Tenant: "acme", Namespace: "lab", Pool: "echo"},
			claimed: now, renewed: now, expires: now.Add(time.Minute), deadline: now.Add(45 * time.Second), beat: beat, sent: make(chan struct{})}
		r.holds[id] = h
		return h
	}
	ctx := context.Background()
	quiet, alive := add("quiet", time.Time{}), add("alive", now)
	if r.step(ctx) || quiet.state != running || alive.state != running {
		t.Fatal("a valid lease ended")
	}
	if cancelled, _ := r.Heartbeat("quiet"); cancelled {
		t.Fatal("cancelled under a valid lease")
	}
	if len(r.Metadata().Tasks) != 2 {
		t.Fatal(r.Metadata().Tasks)
	}

	// The lease is over by this Runtime's own clock. The Controller may have
	// given the task away, so the worker's result is not taken.
	now = now.Add(time.Minute)
	if _, err := r.Complete(ctx, "quiet", map[string]any{"n": 1}); !errors.Is(err, ErrTaskLost) {
		t.Fatal("complete after the lease: ", err)
	}
	if r.o.Spool.(*refusing).puts != 0 {
		t.Fatal("a late result went to the spool")
	}
	if cancelled, reason := r.Heartbeat("quiet"); !cancelled || reason != "lease_lost" {
		t.Fatal(cancelled, reason)
	}
	// The other one is found by the periodic check. Its heartbeats stopped
	// long ago, which is why nobody renewed it.
	r.step(ctx)
	if cancelled, reason := r.Heartbeat("alive"); !cancelled || reason != "deadline" || alive.state != lost {
		t.Fatal(cancelled, reason)
	}
	if _, err := r.Fail(ctx, "alive", false); !errors.Is(err, ErrTaskLost) {
		t.Fatal("fail after the lease: ", err)
	}
	if len(r.Metadata().Tasks) != 0 {
		t.Fatal("lost tasks are still reported: ", r.Metadata().Tasks)
	}
	// What is over is forgotten after the time a worker could still ask.
	now = now.Add(5*time.Minute + time.Second)
	r.step(ctx)
	if len(r.holds) != 0 {
		t.Fatal("holds are kept for ever")
	}
	if cancelled, reason := r.Heartbeat("alive"); !cancelled || reason != "lease_lost" {
		t.Fatal(cancelled, reason)
	}
}

// An embedded host reads the lease of a task in hand, and may give a task up
// without a result. Neither is served to a sidecar's worker. A task that was
// given up keeps its slot until its lease ends, as it does at the
// Controller (work item 41).
func TestEmbeddedHost(t *testing.T) {
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	r := clock(&now)
	r.holds["a"] = &hold{id: "a", attempt: "ATTEMPT", epoch: 2, trace: "00-trace", tracing: "vendor=1", d: dispatch{TaskID: "T"},
		expires: now.Add(time.Minute), deadline: now.Add(45 * time.Second), sent: make(chan struct{})}
	if h, ok := r.Held("a"); !ok || h != (Held{AttemptID: "ATTEMPT", Epoch: 2, Traceparent: "00-trace", Tracestate: "vendor=1"}) {
		t.Fatal(h, ok)
	}
	if _, ok := r.Held("unknown"); ok {
		t.Fatal("a lease for an unknown task")
	}
	r.Abandon("unknown")
	r.Abandon("a")
	if _, ok := r.Held("a"); ok {
		t.Fatal("an abandoned task still has a lease to show")
	}
	if cancelled, reason := r.Heartbeat("a"); !cancelled || reason != "abandoned" {
		t.Fatal(cancelled, reason)
	}
	if _, err := r.Complete(context.Background(), "a", map[string]any{}); !errors.Is(err, ErrTaskLost) {
		t.Fatal("a result for an abandoned task: ", err)
	}
	if r.busy() != 1 {
		t.Fatal("an abandoned task holds no slot while its lease runs")
	}
	// A caller of Next that waits for the slot hears when the lease ends.
	changed := r.changed
	now = now.Add(time.Minute - time.Millisecond)
	r.step(context.Background())
	if r.busy() != 1 || changed != r.changed {
		t.Fatal("the slot is free before the lease ends")
	}
	now = now.Add(time.Millisecond)
	if r.busy() != 0 {
		t.Fatal("an abandoned task holds a slot after its lease ended")
	}
	r.step(context.Background())
	if r.busy() != 0 || changed == r.changed {
		t.Fatal("nobody hears that the slot is free")
	}
	if cancelled, reason := r.Heartbeat("a"); !cancelled || reason != "abandoned" {
		t.Fatal(cancelled, reason)
	}
	// A pool may set a lease of an hour. What is over is forgotten after
	// five minutes, and a task that still counts is not: its slot would be
	// free here and taken at the Controller.
	r.holds["long"] = &hold{id: "long", attempt: "LONG", epoch: 1, d: dispatch{TaskID: "U"},
		expires: now.Add(time.Hour), deadline: now.Add(time.Minute), sent: make(chan struct{})}
	r.Abandon("long")
	now = now.Add(5*time.Minute + time.Second)
	r.step(context.Background())
	if _, kept := r.holds["a"]; kept || r.holds["long"] == nil || r.busy() != 1 {
		t.Fatal("forgotten after five minutes of a lease of an hour: ", len(r.holds), r.busy())
	}
	now = now.Add(time.Hour)
	r.step(context.Background())
	if r.busy() != 0 {
		t.Fatal("the slot is taken after the lease of an hour")
	}
	r.step(context.Background())
	if len(r.holds) != 0 {
		t.Fatal("holds are kept for ever")
	}
}

// Only a claim that can never succeed finishes its dispatch. A refusal that
// may pass, or that says nothing certain, leaves it for another delivery.
func TestClaimDisposition(t *testing.T) {
	for code, done := range map[string]bool{
		"STALE_LEASE": true, "KEY_REUSED": true, "HIDDEN_RESOURCE": true,
		"REVISION_CONFLICT": false, "RUNTIME_PAUSED": false, "RUNTIME_FULL": false, "RUNTIME_UNOBSERVED": false, "RUNTIME_DISABLED": false,
		"SESSION_CLOSED": false, "ACCESS_DENIED": false, "UNAVAILABLE": false, "REQUEST_EXPIRED": false, "": false,
	} {
		if spent(code) != done {
			t.Fatalf("%q finishes its dispatch: %v", code, !done)
		}
	}
}

// The Runtime returns an object only when it is the one that the dispatch
// names, whatever the answers say.
func TestInputIntegrity(t *testing.T) {
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	r := clock(&now)
	object := bytes.Repeat([]byte("0123456789abcdef"), 20000) // 320 000 bytes: two pieces
	sum := sha256.Sum256(object)
	descriptor := map[string]any{"id": "o1", "media": "application/octet-stream", "size": float64(len(object)), "sha256": hex.EncodeToString(sum[:])}
	r.holds["h"] = &hold{id: "h", attempt: "A", epoch: 2, d: dispatch{TaskID: "T", Input: map[string]any{"file": descriptor, "label": "x", "odd": map[string]any{"sha256": "abc"}}},
		expires: now.Add(time.Minute), deadline: now.Add(time.Minute), sent: make(chan struct{})}
	served := object
	var size func() int
	calls, refuse := 0, error(nil)
	limit := InputPiece
	r.ask = func(_ context.Context, op, id string, path map[string]string, body, out any) error {
		calls++
		in := body.(map[string]any)
		if op != "input" || !word.MatchString(id) || len(path) != 2 || path["task"] != "T" || path["port"] != "file" || len(in) != 3 || in["attemptId"] != "A" || in["epoch"] != 2 {
			t.Fatal("the request: ", op, path, in)
		}
		if refuse != nil {
			return refuse
		}
		offset := in["offset"].(int)
		raw, _ := json.Marshal(map[string]any{"size": size(), "offset": offset, "data": served[offset:min(len(served), offset+limit)]})
		return json.Unmarshal(raw, out)
	}
	size = func() int { return len(served) }
	ctx := context.Background()
	if got, err := r.Input(ctx, "h", "file"); err != nil || !bytes.Equal(got, object) || calls != 2 {
		t.Fatal("the object in two pieces: ", err, len(got), calls)
	}
	for _, port := range []string{"label", "odd", "absent"} {
		if got, err := r.Input(ctx, "h", port); !errors.Is(err, ErrNoObject) || got != nil || calls != 2 {
			t.Fatal(port, ": ", err)
		}
	}
	if _, err := r.Input(ctx, "other", "file"); !errors.Is(err, ErrTaskLost) || calls != 2 {
		t.Fatal("a task that is not held: ", err)
	}
	// Other bytes of the same length.
	served = bytes.Repeat([]byte("0123456789abcdeX"), 20000)
	if got, err := r.Input(ctx, "h", "file"); !errors.Is(err, ErrInput) || got != nil {
		t.Fatal("another object: ", err)
	}
	// A longer object, and a size that does not match the dispatch.
	served = append(bytes.Clone(object), 'x')
	if got, err := r.Input(ctx, "h", "file"); !errors.Is(err, ErrInput) || got != nil {
		t.Fatal("another size: ", err)
	}
	size = func() int { return len(object) }
	if got, err := r.Input(ctx, "h", "file"); !errors.Is(err, ErrInput) || got != nil {
		t.Fatal("more bytes than the size: ", err)
	}
	// A piece over the limit, and an empty one that would never end.
	served, limit = object, InputPiece+1
	if got, err := r.Input(ctx, "h", "file"); !errors.Is(err, ErrInput) || got != nil {
		t.Fatal("a piece over the limit: ", err)
	}
	limit, calls = 0, 0
	if got, err := r.Input(ctx, "h", "file"); !errors.Is(err, ErrInput) || got != nil || calls != 1 {
		t.Fatal("an empty piece: ", err, calls)
	}
	limit = InputPiece
	refuse = &Error{Status: 409, Code: "STALE_LEASE"}
	if _, err := r.Input(ctx, "h", "file"); !errors.Is(err, ErrTaskLost) {
		t.Fatal("a lost lease: ", err)
	}
	refuse = ErrNoReply
	if _, err := r.Input(ctx, "h", "file"); !errors.Is(err, ErrInput) {
		t.Fatal("no answer: ", err)
	}
	refuse = nil
	// An object over the limit is not asked for.
	descriptor["size"], calls = float64(MaxInput+1), 0
	if _, err := r.Input(ctx, "h", "file"); !errors.Is(err, ErrNoObject) || calls != 0 {
		t.Fatal("an object over the limit: ", err)
	}
	descriptor["size"] = float64(len(object))
	r.holds["h"].state = stored
	if _, err := r.Input(ctx, "h", "file"); !errors.Is(err, ErrTaskLost) || calls != 0 {
		t.Fatal("a task whose result was handed over: ", err)
	}
}
