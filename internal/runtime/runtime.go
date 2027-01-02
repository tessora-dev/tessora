package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/registry"
)

// The Runtime is one body of code with two packagings: the sidecar serves it
// to a worker over local REST, and the Go SDK links it. It pulls dispatches,
// claims and renews over the Runtime protocol, stores and publishes results,
// follows the Controller's desired state and reports what it holds.

// Desired is what the Controller asks of this session.
type Desired struct {
	State      string `json:"state"`
	Generation int64  `json:"generation"`
	Slots      int    `json:"slots"`
}

type Options struct {
	NC *nats.Conn
	JS jetstream.JetStream
	// The pool is the worker token of the Runtime's address.
	Tenant, Namespace, Pool, Instance string
	// Mode is sidecar or embedded.
	Mode, Version string
	// Slots is the most tasks this Runtime holds at once.
	Slots int
	// Spool keeps results until the broker acknowledged them. Nil keeps
	// them in memory.
	Spool Spool
	// DrainTime is how long work in hand may finish after Drain. Default 30
	// seconds, at most 60.
	DrainTime time.Duration
	// Deliver is how long Complete waits for the broker. Default 10 seconds.
	Deliver time.Duration
	// Tick is the period of the Runtime's own loops. Default 500 ms.
	Tick time.Duration
	// Renew and Observe replace the periods that the Controller names at
	// registration. Zero keeps the Controller's. A test shortens them.
	Renew, Observe time.Duration
	Now            func() time.Time

	// The rest is for an embedded host, which is trusted code in the
	// worker's own process. A sidecar sets none of it.

	// Accept decides, before the claim, whether this worker can do the
	// task. A dispatch that it refuses is terminated and never claimed.
	Accept func(capability string, input map[string]any) bool
	// Trace reads the trace context that a result carries from the context
	// of the call that hands it over. Nil keeps the dispatch's own.
	Trace func(context.Context) (traceparent, tracestate string)
	// Duplicate sends every result twice. Fault injection for tests of the
	// kernel's deduplication.
	Duplicate bool
	// Claimed runs when the Controller has granted a claim and the Runtime
	// has not yet acted on it. Returning false leaves the claim unused, as a
	// worker does that dies at this point. Fault injection for tests.
	Claimed func(context.Context) bool
}

// Task is what a worker receives. ID is a local handle of this Runtime for
// this attempt. Lease, epoch and attempt ID stay inside the Runtime.
type Task struct {
	ID       string         `json:"id"`
	Input    map[string]any `json:"input"`
	Deadline time.Time      `json:"deadline"`
	Context  TaskContext    `json:"context"`
}

// TaskContext is read-only information about the task.
type TaskContext struct {
	ExecutionID string `json:"executionId"`
	TaskID      string `json:"taskId"`
	Attempt     int    `json:"attempt"`
	Capability  string `json:"capability"`
	Traceparent string `json:"traceparent,omitempty"`
}

var (
	// ErrTaskLost answers a call for a task that this Runtime does not
	// hold, or no longer holds.
	ErrTaskLost = errors.New("TASK_LOST")
	// ErrKeyReused answers a repeated Complete or Fail with another body.
	ErrKeyReused = errors.New("KEY_REUSED")
	// ErrLimit answers a result that is too large to send.
	ErrLimit = errors.New("LIMIT_EXCEEDED")
	// ErrSpool means that the result could not be stored. Nothing was sent.
	ErrSpool = errors.New("UNAVAILABLE")
	// ErrNoObject answers a read of an input port that refers to no object.
	ErrNoObject = errors.New("NO_OBJECT")
	// ErrInput means that the object could not be read, or that what came
	// is not the object that the task was given.
	ErrInput = errors.New("INPUT_UNAVAILABLE")
)

// MaxTaskTime is the longest time that a pool may give a task that sends no
// heartbeat. A claim that names a longer one is not a Controller's.
const MaxTaskTime = 24 * time.Hour

// HeartbeatSilence is how long a task that has sent a heartbeat is renewed
// without another.
const HeartbeatSilence = 15 * time.Second

// fullWait is the first wait before a claim that was refused as full is
// asked again. Each further wait is twice as long, up to the tick. The
// refused request itself takes about as long as the kernel needs to take a
// result, so the first wait is short.
const fullWait = 2 * time.Millisecond

const (
	running = iota
	stored
	delivered
	lost
)

type dispatch struct {
	ID, Tenant, Namespace, ExecutionID, TaskID, DispatchID, Pool, Kind, Capability string
	Input                                                                          map[string]any
}

type hold struct {
	id       string
	d        dispatch
	trace    string
	tracing  string // tracestate of the dispatch
	attempt  string
	epoch    int
	claimed  time.Time
	renewed  time.Time // when the last granted claim or renewal was sent
	expires  time.Time // renewed plus the lease: never later than the Controller's
	deadline time.Time
	beat     time.Time
	state    int
	reason   string
	digest   string
	sent     chan struct{} // closed when the broker acknowledged the result
	renewing bool
	final    bool // a renewal was refused: the lease ends at expires
	sending  bool
	done     time.Time
	// counted: the Runtime let the task go while its lease ran on, because
	// the worker gave it up or the Controller refused a renewal. The
	// Controller counts the task against the session's slots until that
	// lease ends, so the Runtime does too.
	counted bool
}

// unacked is a dispatch whose acknowledgement the broker did not confirm.
type unacked struct {
	msg   jetstream.Msg
	since time.Time
}

type Runtime struct {
	o Options

	mu         sync.Mutex
	session    string
	bootID     string
	registered bool
	silent     bool // the Controller left a claim unanswered or undecided
	refused    string
	tried      time.Time
	desired    Desired
	observe    time.Duration
	renew      time.Duration
	lease      time.Duration
	observed   time.Time
	sequence   int64
	holds      map[string]*hold
	orphans    map[string]*hold
	draining   bool
	drainTold  bool
	drainUntil time.Time
	workerBeat time.Time
	changed    chan struct{}
	consumer   jetstream.Consumer
	unacked    []unacked
	acking     bool
	// asked holds, by request ID, when a claim was first sent whose outcome
	// is not known yet. A repeat of that request may be answered with the
	// lease that an earlier send was granted.
	asked  map[string]time.Time
	taking bool // a caller of Next is between its pull and its claim's outcome

	kick chan struct{}
	pull chan struct{}

	// ask replaces the call to the Controller in a test that has no broker.
	ask func(ctx context.Context, op, requestID string, path map[string]string, body, out any) error
}

func New(o Options) (*Runtime, error) {
	a := Address{Tenant: o.Tenant, Namespace: o.Namespace, Worker: o.Pool, Instance: o.Instance}
	if o.NC == nil || o.JS == nil || !a.Valid() || o.Slots < 1 || o.Slots > 1024 || o.Mode != "sidecar" && o.Mode != "embedded" || o.Version == "" {
		return nil, errors.New("runtime: invalid options")
	}
	if o.Spool == nil {
		o.Spool = &Memory{}
	}
	if o.DrainTime <= 0 {
		o.DrainTime = 30 * time.Second
	}
	o.DrainTime = min(o.DrainTime, time.Minute)
	if o.Deliver <= 0 {
		o.Deliver = 10 * time.Second
	}
	if o.Tick <= 0 {
		o.Tick = 500 * time.Millisecond
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Runtime{o: o, holds: map[string]*hold{}, orphans: map[string]*hold{}, asked: map[string]time.Time{}, changed: make(chan struct{}),
		kick: make(chan struct{}, 1), pull: make(chan struct{}, 1),
		observe: 15 * time.Second, renew: 20 * time.Second, lease: time.Minute}, nil
}

func newID(prefix string) string { return prefix + strings.ToLower(rand.Text()) }

// notify wakes everything that waits for a change. The caller holds mu.
func (r *Runtime) notify() {
	close(r.changed)
	r.changed = make(chan struct{})
}

func (r *Runtime) poke() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

func (r *Runtime) client() Client {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Client{NC: r.o.NC, Now: r.o.Now, Address: Address{Tenant: r.o.Tenant, Namespace: r.o.Namespace, Worker: r.o.Pool, Instance: r.o.Instance, Session: r.session}}
}

// State is the one word that says whether this Runtime hands out work:
// active, paused, draining, disabled, disconnected, unreachable or starting.
func (r *Runtime) State() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state()
}

func (r *Runtime) state() string {
	switch {
	case r.draining:
		return "draining"
	case !r.o.NC.IsConnected():
		return "disconnected"
	case !r.registered:
		return "starting"
	case r.silent:
		return "unreachable"
	case r.desired.State == "DRAINING":
		return "draining"
	case r.desired.State == "PAUSED":
		return "paused"
	case r.desired.State == "DISABLED":
		return "disabled"
	}
	return "active"
}

// Run keeps the Runtime registered, reported and renewed until ctx ends. It
// returns nil when a drain has finished.
func (r *Runtime) Run(ctx context.Context) error {
	kept, err := r.o.Spool.All()
	if err != nil {
		return err
	}
	r.adopt(kept)
	hint, err := r.o.NC.Subscribe(Hint(r.o.Tenant, r.o.Namespace, r.o.Pool), func(*nats.Msg) { r.poke() })
	if err != nil {
		return err
	}
	defer hint.Unsubscribe()
	status := r.o.NC.StatusChanged(nats.CONNECTED, nats.DISCONNECTED, nats.RECONNECTING)
	defer r.o.NC.RemoveStatusListener(status)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go r.control(ctx)
	tick := time.NewTicker(r.o.Tick)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-status:
			r.mu.Lock()
			r.notify()
			r.mu.Unlock()
			r.poke()
		case <-tick.C:
		}
		if r.step(ctx) {
			return nil
		}
	}
}

// adopt takes over the results that an earlier process left in the spool.
// Their sessions are gone, but each is accepted for as long as its
// attempt's lease is valid. The spool holds the end of the lease as it was
// last renewed.
func (r *Runtime) adopt(kept []Stored) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range kept {
		r.orphans[s.ID] = &hold{attempt: s.ID, state: stored, expires: s.Expires, sent: make(chan struct{})}
	}
}

// step renews, expires and resends. It reports whether a drain is over.
func (r *Runtime) step(ctx context.Context) bool {
	now := r.o.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	busy := 0
	for id, h := range r.holds {
		switch h.state {
		case running, stored:
			if !now.Before(h.expires) {
				reason := "lease_lost"
				if h.state == running && !r.renewable(h, now) {
					reason = "deadline"
				}
				r.lose(h, reason)
				continue
			}
			busy++
			// A stored result is renewed while the broker does not have
			// it, so that it still counts when it arrives, and no longer
			// than the task's deadline.
			if !h.renewing && !h.final && r.registered && now.Sub(h.renewed) >= r.renew && r.renewable(h, now) {
				h.renewing = true
				go r.renewHold(ctx, h)
			}
			if h.state == stored && !h.sending {
				h.sending = true
				go r.send(ctx, h)
			}
		default:
			if h.counted && !now.Before(h.expires) {
				// The lease of a task that was let go is over. Its slot is
				// free, and a caller of Next that waits for one hears of it.
				h.counted = false
				r.notify()
			}
			// A hold that still counts is kept, however long the pool's
			// lease is: forgotten, it would free its slot here and not at
			// the Controller.
			if !h.counted && now.Sub(h.done) > 5*time.Minute {
				delete(r.holds, id)
			}
		}
	}
	if len(r.unacked) > 0 && !r.acking {
		r.acking = true
		go r.reack(ctx)
	}
	for id, h := range r.orphans {
		switch {
		case h.state != stored || now.Sub(h.expires) > 2*time.Minute:
			// Past any lease it could have had. The kernel would refuse it.
			_ = r.o.Spool.Delete(id)
			delete(r.orphans, id)
		case !h.sending:
			h.sending = true
			go r.send(ctx, h)
		}
	}
	// A claim under way may still become a task in hand. The drain waits
	// for its outcome as it waits for a task.
	return r.draining && (busy == 0 && !r.taking || !now.Before(r.drainUntil))
}

// ack tells the broker that a dispatch is finished with, and waits for the
// broker to confirm it. The work consumer has few pending places, and a
// lost acknowledgement holds one until the broker's wait is over, so one
// that was not confirmed is sent again.
func (r *Runtime) ack(ctx context.Context, msg jetstream.Msg) {
	if r.confirm(ctx, msg) {
		return
	}
	r.mu.Lock()
	r.unacked = append(r.unacked, unacked{msg, r.o.Now()})
	r.mu.Unlock()
}

func (r *Runtime) confirm(ctx context.Context, msg jetstream.Msg) bool {
	c, cancel := context.WithTimeout(ctx, Wait)
	defer cancel()
	err := msg.DoubleAck(c)
	return err == nil || errors.Is(err, jetstream.ErrMsgAlreadyAckd)
}

func (r *Runtime) reack(ctx context.Context) {
	r.mu.Lock()
	list := r.unacked
	r.unacked = nil
	r.mu.Unlock()
	var left []unacked
	for _, u := range list {
		// After the broker's wait the dispatch is delivered again, and that
		// delivery is the one to acknowledge.
		if r.o.Now().Sub(u.since) < 2*time.Minute && ctx.Err() == nil && !r.confirm(ctx, u.msg) {
			left = append(left, u)
		}
	}
	r.mu.Lock()
	r.unacked = append(left, r.unacked...)
	r.acking = false
	r.mu.Unlock()
}

// renewable says whether a task is still to be renewed. A running task is,
// until its deadline when the worker never sent a heartbeat, and after one
// for as long as heartbeats keep coming. A result that waits for the broker
// is, until the task's deadline: the worker is done and sends no heartbeat,
// and a broker that never takes the result must not keep the task from
// being dispatched again for ever (work item 42).
func (r *Runtime) renewable(h *hold, now time.Time) bool {
	if h.state == stored || h.beat.IsZero() {
		return now.Before(h.deadline)
	}
	return now.Sub(h.beat) <= HeartbeatSilence
}

// respool writes the end of a stored result's lease to the spool after a
// renewal. A process that starts later sends the result for as long as that
// lease is valid, and would drop a result whose spool entry still named the
// lease of the time when the worker handed it over. The caller holds mu, as
// the delete of a delivered result does, so that a result which the broker
// has taken is not written back. It reads and writes that one result: many
// results may wait at once, and every other call of the worker waits for mu.
func (r *Runtime) respool(h *hold) {
	s, ok, err := r.o.Spool.Get(h.attempt)
	if err != nil || !ok || s.Expires.Equal(h.expires) {
		return
	}
	s.Expires = h.expires
	// A spool that cannot be written keeps the older time. The result is
	// then dropped earlier after a restart, as before.
	_ = r.o.Spool.Put(s)
}

// lose ends a hold whose lease is gone. The caller holds mu.
func (r *Runtime) lose(h *hold, reason string) {
	if h.state == delivered || h.state == lost {
		return
	}
	if h.state == stored {
		_ = r.o.Spool.Delete(h.attempt)
	}
	h.state, h.reason, h.done = lost, reason, r.o.Now()
	r.notify()
}

func transient(err error) bool {
	var e *Error
	if errors.As(err, &e) {
		// 408 is a clock or delay problem of one send. 503 proves nothing.
		return e.Status == 408 || e.Status == 503
	}
	return true
}

func (r *Runtime) renewHold(ctx context.Context, h *hold) {
	defer func() {
		r.mu.Lock()
		h.renewing = false
		r.mu.Unlock()
	}()
	id := newID("n")
	// A repeat of this request is answered with what its first accepted
	// send was granted. The Controller counted that lease from no earlier
	// than the first send, so the first send bounds it from below.
	sent := r.o.Now()
	ask := r.ask
	if ask == nil {
		ask = r.client().Call
	}
	for ctx.Err() == nil {
		err := ask(ctx, "renew", id, map[string]string{"task": h.d.TaskID}, map[string]any{"attemptId": h.attempt, "epoch": h.epoch}, nil)
		r.mu.Lock()
		switch {
		case h.state == delivered || h.state == lost:
			r.mu.Unlock()
			return
		case err == nil:
			h.renewed, h.expires = sent, sent.Add(r.lease)
			if h.state == stored {
				r.respool(h)
			}
			r.mu.Unlock()
			return
		case !transient(err):
			if Code(err) == "SESSION_CLOSED" {
				r.registered = false
			}
			if h.state == stored {
				// The worker is done and the result is on its way. The
				// kernel takes it until the lease that was granted ends,
				// so keep sending it and ask for no more time.
				h.final = true
			} else {
				// The refusal does not say whether the lease is over. Where
				// a pool is disabled or a run is paused, the Controller
				// counts the task until the lease that it granted ends.
				h.counted = true
				r.lose(h, "lease_lost")
			}
			r.mu.Unlock()
			return
		}
		expired := !r.o.Now().Before(h.expires)
		r.mu.Unlock()
		if expired {
			return
		}
		// No reply leaves the outcome unknown. Repeat the same request.
		select {
		case <-ctx.Done():
		case <-time.After(r.o.Tick):
		}
	}
}

func (r *Runtime) send(ctx context.Context, h *hold) {
	var err error
	defer func() {
		r.mu.Lock()
		h.sending = false
		if err == nil && h.state == stored {
			h.state, h.done = delivered, r.o.Now()
			close(h.sent)
			_ = r.o.Spool.Delete(h.attempt)
			delete(r.orphans, h.attempt)
			r.notify()
		}
		r.mu.Unlock()
	}()
	var s Stored
	all, err := r.o.Spool.All()
	if err != nil {
		return
	}
	err = errors.New("runtime: result not in the spool")
	for _, v := range all {
		if v.ID == h.attempt {
			s, err = v, nil
		}
	}
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	msg := &nats.Msg{Subject: s.Subject, Data: s.Data, Header: nats.Header{}}
	if s.Trace != "" {
		msg.Header.Set("traceparent", s.Trace)
	}
	if s.State != "" {
		msg.Header.Set("tracestate", s.State)
	}
	// The attempt ID is the deduplication ID, as it is on the legacy path.
	_, err = r.o.JS.PublishMsg(ctx, msg, jetstream.WithMsgID(s.ID))
	if err == nil && r.o.Duplicate {
		_, err = r.o.JS.PublishMsg(ctx, msg, jetstream.WithMsgID(s.ID))
	}
}

// control registers, syncs and reports, one request at a time.
func (r *Runtime) control(ctx context.Context) {
	for {
		kicked := false
		select {
		case <-ctx.Done():
			return
		case <-r.kick:
			kicked = true
		case <-time.After(r.o.Tick):
		}
		if !r.o.NC.IsConnected() {
			continue
		}
		now := r.o.Now()
		r.mu.Lock()
		registered, tried, refused, due := r.registered, r.tried, r.refused, now.Sub(r.observed) >= r.observe
		drain := r.draining && !r.drainTold
		kicked = kicked || r.silent
		r.mu.Unlock()
		switch {
		case !registered:
			wait := r.o.Tick
			if refused != "" {
				wait = 5 * time.Second
			}
			if now.Sub(tried) >= wait {
				r.register(ctx)
			}
		case drain:
			r.tellDrain(ctx)
		case due:
			r.report(ctx)
		case kicked:
			r.sync(ctx)
		}
	}
}

func (r *Runtime) register(ctx context.Context) {
	r.mu.Lock()
	if r.bootID == "" {
		r.bootID = newID("b")
	}
	id := r.bootID
	r.tried = r.o.Now()
	r.session = ""
	r.mu.Unlock()
	var out struct {
		Session string  `json:"session"`
		Desired Desired `json:"desired"`
		Observe int     `json:"observeSeconds"`
		Lease   int     `json:"leaseSeconds"`
		Renew   int     `json:"renewSeconds"`
	}
	err := r.client().Call(ctx, "register", id, nil, map[string]any{"mode": r.o.Mode, "version": r.o.Version, "slots": r.o.Slots}, &out)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		if code := Code(err); code != "" && !transient(err) {
			// A refusal is final for this request. The next try is a new one.
			r.refused, r.bootID = code, ""
			r.notify()
		}
		return
	}
	if out.Session == "" || out.Observe < 1 || out.Lease < 1 || out.Renew < 1 || out.Renew >= out.Lease {
		r.refused, r.bootID = "INVALID_REPLY", ""
		return
	}
	// Claims of the older session are repeated under another request ID.
	clear(r.asked)
	// A new session cannot renew what an older one claimed. The Controller
	// counts nothing of the older session against this one.
	for _, h := range r.holds {
		h.counted = false
		if h.state == running {
			r.lose(h, "lease_lost")
		}
	}
	r.session, r.registered, r.silent, r.refused, r.bootID = out.Session, true, false, "", ""
	r.desired, r.observed = out.Desired, r.o.Now()
	r.observe, r.lease, r.renew = time.Duration(out.Observe)*time.Second, time.Duration(out.Lease)*time.Second, time.Duration(out.Renew)*time.Second
	if r.o.Renew > 0 && r.o.Renew < r.lease {
		r.renew = r.o.Renew
	}
	if r.o.Observe > 0 {
		r.observe = r.o.Observe
	}
	r.notify()
}

// answered applies the Controller's reply to sync, observe or drain.
func (r *Runtime) answered(err error, d Desired) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case err == nil:
		if d != r.desired || r.silent {
			r.desired, r.silent = d, false
			r.notify()
		}
		r.observed = r.o.Now()
	case Code(err) == "SESSION_CLOSED" || Code(err) == "ACCESS_DENIED":
		r.registered = false
		r.notify()
	}
}

func (r *Runtime) sync(ctx context.Context) {
	var out struct{ Desired Desired }
	err := r.client().Call(ctx, "sync", newID("s"), nil, nil, &out)
	r.answered(err, out.Desired)
}

func (r *Runtime) report(ctx context.Context) {
	r.mu.Lock()
	r.sequence++
	now := r.o.Now().UTC()
	state := map[string]string{"active": "READY", "paused": "PAUSED", "disabled": "PAUSED", "draining": "DRAINING"}[r.state()]
	if state == "" {
		state = "READY"
	}
	tasks := []map[string]any{}
	for _, h := range r.holds {
		if h.state != running && h.state != stored {
			continue
		}
		t := map[string]any{"task": h.d.TaskID, "attemptId": h.attempt, "epoch": h.epoch, "claimedAt": h.claimed.UTC()}
		if !h.beat.IsZero() {
			t["heartbeatAt"] = h.beat.UTC()
		}
		tasks = append(tasks, t)
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i]["task"].(string) < tasks[j]["task"].(string) })
	body := map[string]any{"sequence": r.sequence, "state": state, "slots": r.o.Slots, "tasks": tasks, "observedAt": now, "version": r.o.Version}
	if !r.workerBeat.IsZero() {
		body["workerHeartbeatAt"] = r.workerBeat.UTC()
	}
	r.mu.Unlock()
	var out struct{ Desired Desired }
	err := r.client().Call(ctx, "observe", newID("o"), nil, body, &out)
	r.answered(err, out.Desired)
}

func (r *Runtime) tellDrain(ctx context.Context) {
	err := r.client().Call(ctx, "drain", newID("d"), nil, map[string]any{"reason": "shutdown"}, nil)
	r.mu.Lock()
	defer r.mu.Unlock()
	// Any answer ends the telling. Only silence is worth another try.
	if err == nil || !transient(err) {
		r.drainTold = true
	}
}

// Drain stops handing out work and lets work in hand finish. Run returns
// when nothing is left or the drain time is over. It returns that time.
func (r *Runtime) Drain() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.draining {
		r.draining, r.drainUntil = true, r.o.Now().Add(r.o.DrainTime)
		r.notify()
		r.poke()
	}
	return r.drainUntil
}

func (r *Runtime) slots() int {
	if r.desired.Slots > 0 && r.desired.Slots < r.o.Slots {
		return r.desired.Slots
	}
	return r.o.Slots
}

// busy is how many of the session's slots are taken, counted as the
// Controller counts them: a task in hand, a result that the broker has not
// taken yet, and a task that was let go while its lease ran on, until that
// lease ends. A claim beyond the slots would be refused as full, and a
// refusal that lasts spends a delivery of the dispatch.
func (r *Runtime) busy() int {
	n, now := 0, r.o.Now()
	for _, h := range r.holds {
		if h.state == running || h.state == stored || h.counted && now.Before(h.expires) {
			n++
		}
	}
	return n
}

// Next waits up to wait for a task. It claims a dispatch only while a caller
// waits here, and returns only after the Controller granted the claim. With
// no task it returns nil and the state: "active" means none arrived in time.
func (r *Runtime) Next(ctx context.Context, wait time.Duration) (*Task, string) {
	until := r.o.Now().Add(wait)
	first := true
	for {
		r.mu.Lock()
		state, full, changed := r.state(), r.busy() >= r.slots(), r.changed
		r.mu.Unlock()
		left := until.Sub(r.o.Now())
		if state != "active" || ctx.Err() != nil || left <= 0 && !first {
			return nil, state
		}
		if full {
			if left <= 0 || !sleep(ctx, changed, left) {
				return nil, state
			}
			continue
		}
		// One caller pulls at a time. The others wait their turn.
		select {
		case r.pull <- struct{}{}:
		case <-ctx.Done():
			return nil, state
		case <-time.After(max(left, 0)):
			return nil, state
		}
		first = false
		r.mu.Lock()
		r.taking = true
		r.mu.Unlock()
		t, again := r.take(ctx, left)
		// A claim that was granted is in holds before taking is cleared,
		// so a drain never sees neither.
		r.mu.Lock()
		r.taking = false
		r.mu.Unlock()
		<-r.pull
		if t != nil {
			return t, "active"
		}
		if !again {
			return nil, r.State()
		}
	}
}

func sleep(ctx context.Context, changed <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-changed:
	case <-t.C:
	}
	return true
}

// accepts reads a dispatch and says whether it is for this Runtime. The
// Controller decides a claim by the Runtime's subject, whatever the dispatch
// says. This check keeps a message of another scope from being claimed
// under this Runtime's name at all.
func (o Options) accepts(subject, messageID string, data []byte) (d dispatch, ok bool) {
	ok = registry.Decode("message", data, &d) && d.Kind == "dispatch" && d.Tenant == o.Tenant && d.Namespace == o.Namespace && d.Pool == o.Pool &&
		d.ID == d.DispatchID && d.TaskID != "" && subject == "cmd.v1."+o.Tenant+"."+o.Pool+".pure" && messageID == d.ID
	return d, ok
}

// take pulls at most one dispatch and tries to claim it. again is false when
// the caller should stop and report the state.
// spent says whether a refused claim finishes its dispatch: the dispatch is
// no longer current, or was never this pool's to claim. Any other refusal
// leaves the dispatch for another delivery.
func spent(code string) bool {
	return code == "STALE_LEASE" || code == "HIDDEN_RESOURCE" || code == "KEY_REUSED"
}

func (r *Runtime) take(ctx context.Context, left time.Duration) (task *Task, again bool) {
	r.mu.Lock()
	c := r.consumer
	r.mu.Unlock()
	var err error
	if c == nil {
		lookup, cancel := context.WithTimeout(ctx, 5*time.Second)
		c, err = r.o.JS.Consumer(lookup, "WORK", "work-"+r.o.Tenant+"-"+r.o.Pool)
		cancel()
		if err != nil {
			return nil, sleep(ctx, nil, min(max(left, 0), time.Second)) && left > 0
		}
		r.mu.Lock()
		r.consumer = c
		r.mu.Unlock()
	}
	var msg jetstream.Msg
	if left <= 0 {
		var batch jetstream.MessageBatch
		if batch, err = c.FetchNoWait(1); err == nil {
			msg = <-batch.Messages()
			err = batch.Error()
		}
	} else {
		msg, err = c.Next(jetstream.FetchMaxWait(min(max(left, 200*time.Millisecond), 2*time.Second)))
	}
	if msg == nil || err != nil {
		if errors.Is(err, jetstream.ErrConsumerDeleted) || errors.Is(err, jetstream.ErrConsumerNotFound) {
			r.mu.Lock()
			r.consumer = nil
			r.mu.Unlock()
		}
		if err != nil && !errors.Is(err, nats.ErrTimeout) && !errors.Is(err, jetstream.ErrNoMessages) {
			sleep(ctx, nil, r.o.Tick)
		}
		return nil, left > 0
	}
	d, ok := r.o.accepts(msg.Subject(), msg.Headers().Get("Nats-Msg-Id"), msg.Data())
	if !ok || r.o.Accept != nil && !r.o.Accept(d.Capability, d.Input) {
		_ = msg.Term()
		return nil, true
	}
	r.mu.Lock()
	known := false
	for _, h := range r.holds {
		known = known || h.d.DispatchID == d.DispatchID
	}
	r.mu.Unlock()
	if known {
		// The broker delivered it again because an acknowledgement was
		// lost. The task is already with the worker, or finished.
		r.ack(ctx, msg)
		return nil, true
	}
	c1 := r.client()
	// The request ID follows from the dispatch and the session, so a
	// redelivered dispatch repeats the same claim and reads the same lease.
	sum := sha256.Sum256([]byte(d.DispatchID + "/" + c1.Address.Session))
	id := "c" + hex.EncodeToString(sum[:20])
	var out struct {
		Attempt  string    `json:"attemptId"`
		Epoch    int       `json:"epoch"`
		Expires  time.Time `json:"expiresAt"`
		Deadline time.Time `json:"deadline"`
	}
	// A session is full for a moment after each result: the worker has
	// finished, and the kernel has not yet taken the result from the broker.
	// With one slot and work waiting, every claim falls into that moment.
	// The Runtime keeps the dispatch and asks again shortly. Giving it back
	// would cost a redelivery and a wait for every task.
	var sent time.Time
	for wait := fullWait; ; wait *= 2 {
		r.mu.Lock()
		if r.state() != "active" {
			// A drain or a pause began while the pull waited. The
			// Controller holds nothing for this request, so the dispatch
			// goes back as it came.
			r.mu.Unlock()
			_ = msg.Nak()
			return nil, false
		}
		// The lease counts from the first send of this request, also when
		// the grant arrives with a later send or after a redelivery: the
		// Controller answers a repeat with the lease it granted the first
		// time.
		var repeat bool
		if sent, repeat = r.asked[id]; !repeat {
			sent = r.o.Now()
			r.asked[id] = sent
		}
		r.mu.Unlock()
		for try := 0; ; try++ {
			err = c1.Call(ctx, "claim", id, map[string]string{"task": d.TaskID}, map[string]any{"dispatch": d.DispatchID}, &out)
			if err == nil || !transient(err) || try == 2 || ctx.Err() != nil {
				break
			}
		}
		switch Code(err) {
		case "STALE_LEASE", "HIDDEN_RESOURCE", "KEY_REUSED", "RUNTIME_PAUSED", "RUNTIME_UNOBSERVED", "RUNTIME_FULL", "RUNTIME_DISABLED":
			// The Controller decided this request and granted nothing: it
			// answers a repeat of a granted request with the grant,
			// whatever the state is by then. A later grant counts from
			// its own send.
			r.mu.Lock()
			delete(r.asked, id)
			r.mu.Unlock()
		}
		if Code(err) != "RUNTIME_FULL" || wait >= r.o.Tick || !sleep(ctx, nil, wait) {
			break
		}
	}
	switch code := Code(err); {
	case err == nil:
	case spent(code):
		r.ack(ctx, msg)
		return nil, true
	case code == "RUNTIME_FULL":
		// Still full after the short waits: the kernel is slow, or the
		// operator's slot limit is below what this Runtime holds.
		_ = msg.NakWithDelay(r.o.Tick)
		return nil, sleep(ctx, nil, r.o.Tick)
	default:
		// Unknown outcome or a state change. Another delivery repeats it.
		_ = msg.NakWithDelay(time.Second)
		if code == "SESSION_CLOSED" || code == "ACCESS_DENIED" || (code == "" || code == "UNAVAILABLE") && ctx.Err() == nil {
			r.mu.Lock()
			if code == "" || code == "UNAVAILABLE" {
				// No Controller answered, or the one that did cannot
				// decide: a retired host, for example. Pulling on would
				// only delay the dispatch for a Runtime whose Controller
				// does answer, so this one waits for the next good sync.
				r.silent = true
			} else {
				r.registered = false
			}
			r.notify()
			r.mu.Unlock()
		}
		r.poke()
		return nil, code == "RUNTIME_UNOBSERVED" && sleep(ctx, nil, r.o.Tick)
	}
	if r.o.Claimed != nil && !r.o.Claimed(ctx) {
		_ = msg.NakWithDelay(time.Second)
		return nil, false
	}
	// The lease is the authority from here on. A lost lease is dispatched
	// again by the kernel, so the broker's copy is finished.
	r.ack(ctx, msg)
	// The task's time counts from the claim, as the lease does. It is the
	// pool's setting and may be longer than a lease: the Runtime renews
	// until then.
	r.mu.Lock()
	lease := r.lease
	r.mu.Unlock()
	limit := lease - out.Expires.Sub(out.Deadline)
	if out.Attempt == "" || out.Epoch < 1 || limit <= 0 || limit > MaxTaskTime {
		return nil, true
	}
	if now := r.o.Now(); !now.Before(sent.Add(limit)) || !now.Before(sent.Add(lease)) {
		// The grant may be as old as the first send, and by that count
		// the task's time or its lease is over. A pool may set a lease
		// shorter than the task's time, so each is compared. The kernel
		// dispatches the task again.
		return nil, true
	}
	r.mu.Lock()
	delete(r.asked, id)
	r.mu.Unlock()
	h := &hold{id: newID("t"), d: d, trace: msg.Headers().Get("traceparent"), tracing: msg.Headers().Get("tracestate"), attempt: out.Attempt, epoch: out.Epoch,
		claimed: sent, renewed: sent, expires: sent.Add(lease), deadline: sent.Add(limit), sent: make(chan struct{})}
	r.mu.Lock()
	r.holds[h.id] = h
	r.notify()
	r.mu.Unlock()
	if d.Input == nil {
		d.Input = map[string]any{}
	}
	return &Task{ID: h.id, Input: d.Input, Deadline: h.deadline.UTC(),
		Context: TaskContext{ExecutionID: d.ExecutionID, TaskID: d.TaskID, Attempt: h.epoch, Capability: d.Capability, Traceparent: h.trace}}, true
}

// Complete hands over the output of a task. It reports whether the broker
// acknowledged the result. When it did not, the result is stored and the
// Runtime keeps sending it. Either way the worker may go on.
func (r *Runtime) Complete(ctx context.Context, id string, output map[string]any) (bool, error) {
	if output == nil {
		output = map[string]any{}
	}
	return r.finish(ctx, id, "success", output)
}

// Fail reports that the task failed. With retryable the Controller queues
// the task again after a wait, while the task has attempts left. Without it
// the failure is permanent and opens an incident at once.
func (r *Runtime) Fail(ctx context.Context, id string, retryable bool) (bool, error) {
	status := "failure"
	if retryable {
		status = retryableFailure
	}
	return r.finish(ctx, id, status, map[string]any{})
}

// retryableFailure is a failure result that carries "retryable": true. It is
// a status only inside the Runtime: the result on the wire says "failure".
const retryableFailure = "failure+retryable"

func (r *Runtime) finish(ctx context.Context, id, status string, payload map[string]any) (bool, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return false, ErrLimit
	}
	// A repeat of a call must say the same, also about retrying.
	sum := sha256.Sum256(append([]byte(status+"\n"), raw...))
	digest := hex.EncodeToString(sum[:])
	r.mu.Lock()
	h := r.holds[id]
	switch {
	case h == nil || h.state == lost:
		r.mu.Unlock()
		return false, ErrTaskLost
	case h.state != running && h.digest != digest:
		r.mu.Unlock()
		return false, ErrKeyReused
	case h.state == running:
		if !r.o.Now().Before(h.expires) {
			r.lose(h, "lease_lost")
			r.mu.Unlock()
			return false, ErrTaskLost
		}
		d := h.d
		result := map[string]any{"id": h.attempt, "kind": "result", "version": 1, "tenant": d.Tenant, "namespace": d.Namespace, "pool": d.Pool,
			"executionId": d.ExecutionID, "taskId": d.TaskID, "dispatchId": d.DispatchID, "attemptId": h.attempt, "epoch": h.epoch, "status": status, "payload": payload}
		if status == retryableFailure {
			// The field is sent only when it is true, so a permanent
			// failure is the same message as before the field existed.
			result["status"], result["retryable"] = "failure", true
		}
		data, err := json.Marshal(result)
		if err != nil || len(data) > 65536 {
			r.mu.Unlock()
			return false, ErrLimit
		}
		// Stored before it is sent, so that a restart cannot lose it.
		trace, tracing := h.trace, h.tracing
		if r.o.Trace != nil {
			if own, state := r.o.Trace(ctx); own != "" {
				trace, tracing = own, state
			}
		}
		if err = r.o.Spool.Put(Stored{ID: h.attempt, Subject: "evt.v1." + d.Tenant + "." + d.Pool + ".result", Data: data, Trace: trace, State: tracing, Expires: h.expires}); err != nil {
			r.mu.Unlock()
			return false, ErrSpool
		}
		h.state, h.digest, h.sending = stored, digest, true
		r.notify()
		go r.send(context.WithoutCancel(ctx), h)
	}
	sent := h.sent
	r.mu.Unlock()
	t := time.NewTimer(r.o.Deliver)
	defer t.Stop()
	select {
	case <-sent:
		return true, nil
	case <-t.C:
	case <-ctx.Done():
	}
	return false, nil
}

// Held is what an embedded host may know about a task in hand. The local
// interface of a sidecar does not serve it.
type Held struct {
	AttemptID               string
	Epoch                   int
	Traceparent, Tracestate string
}

// Held returns the lease of a task that is still running.
func (r *Runtime) Held(id string) (Held, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.holds[id]
	if h == nil || h.state != running {
		return Held{}, false
	}
	return Held{AttemptID: h.attempt, Epoch: h.epoch, Traceparent: h.trace, Tracestate: h.tracing}, true
}

// Input reads the object that an input port of a running task refers to. The
// task's input holds only the object's descriptor. The Controller resolves
// the port for the attempt that this session holds, so the worker names no
// object and no storage. What is returned has the size and the digest of the
// descriptor in the dispatch, or nothing is returned.
func (r *Runtime) Input(ctx context.Context, id, port string) ([]byte, error) {
	r.mu.Lock()
	h := r.holds[id]
	if h == nil || h.state != running {
		r.mu.Unlock()
		return nil, ErrTaskLost
	}
	meta, _ := h.d.Input[port].(map[string]any)
	want, _ := meta["sha256"].(string)
	length, _ := meta["size"].(float64)
	task, attempt, epoch := h.d.TaskID, h.attempt, h.epoch
	r.mu.Unlock()
	size := int(length)
	if len(want) != 64 || length != float64(size) || size < 1 || size > MaxInput {
		return nil, ErrNoObject
	}
	data := make([]byte, 0, size)
	for len(data) < size {
		var piece struct {
			Size int    `json:"size"`
			Data []byte `json:"data"`
		}
		ask := r.ask
		if ask == nil {
			ask = r.client().Call
		}
		// A read changes nothing, so each send is a request of its own.
		err := ask(ctx, "input", newID("i"), map[string]string{"task": task, "port": port},
			map[string]any{"attemptId": attempt, "epoch": epoch, "offset": len(data)}, &piece)
		if Code(err) == "STALE_LEASE" {
			return nil, ErrTaskLost
		}
		if err != nil || piece.Size != size || len(piece.Data) == 0 || len(piece.Data) > InputPiece || len(data)+len(piece.Data) > size {
			return nil, ErrInput
		}
		data = append(data, piece.Data...)
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != want {
		return nil, ErrInput
	}
	return data, nil
}

// Abandon gives up a running task without a result. The Runtime stops
// renewing it, and the Controller dispatches it again when the lease ends.
// Until then the task keeps its slot, here as at the Controller: the worker
// has no lease to show for it and is handed no task in its place.
func (r *Runtime) Abandon(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if h := r.holds[id]; h != nil && h.state == running {
		h.counted = true
		r.lose(h, "abandoned")
	}
}

// Heartbeat records that the worker is alive on a task. cancelled tells the
// worker to stop: the lease is gone.
func (r *Runtime) Heartbeat(id string) (cancelled bool, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.holds[id]
	if h == nil {
		return true, "lease_lost"
	}
	now := r.o.Now()
	r.workerBeat = now
	switch h.state {
	case lost:
		return true, h.reason
	case running:
		h.beat = now
	}
	return false, ""
}

// Health is the answer to the two questions of ADR 005 decision 14: does the
// Runtime run, and does it reach the broker.
type Health struct {
	Live       bool   `json:"live"`
	Broker     string `json:"broker"`
	Registered bool   `json:"registered"`
	State      string `json:"state"`
}

func (r *Runtime) Health() Health {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := Health{Live: true, Broker: "connected", Registered: r.registered, State: r.state()}
	if !r.o.NC.IsConnected() {
		h.Broker = "disconnected"
	}
	if h.State == "disconnected" {
		// The broker field says so. The state is what the Controller asked.
		h.State = "starting"
		if r.registered {
			h.State = map[string]string{"PAUSED": "paused", "DRAINING": "draining", "DISABLED": "disabled"}[r.desired.State]
			if h.State == "" {
				h.State = "active"
			}
		}
	}
	return h
}

// Ready is the readiness of the sidecar container.
func (r *Runtime) Ready() bool {
	h := r.Health()
	return h.Registered && h.Broker == "connected"
}

// Serving is the readiness of a worker that embeds the Runtime. A Runtime
// whose Controller stopped answering is registered and connected, and yet
// gets no work, so its pod is not ready.
func (r *Runtime) Serving() bool {
	return r.Ready() && r.State() != "unreachable"
}

// Refused is the code of the last refused registration, or empty.
func (r *Runtime) Refused() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.refused
}

type HeldTask struct {
	ID          string     `json:"id"`
	TaskID      string     `json:"taskId"`
	ExecutionID string     `json:"executionId"`
	Attempt     int        `json:"attempt"`
	ClaimedAt   time.Time  `json:"claimedAt"`
	Deadline    time.Time  `json:"deadline"`
	HeartbeatAt *time.Time `json:"heartbeatAt"`
}

type Metadata struct {
	Tenant    string     `json:"tenant"`
	Namespace string     `json:"namespace"`
	Pool      string     `json:"pool"`
	Instance  string     `json:"instance"`
	Session   *string    `json:"session"`
	Mode      string     `json:"mode"`
	Version   string     `json:"version"`
	Desired   Desired    `json:"desired"`
	Tasks     []HeldTask `json:"tasks"`
}

func (r *Runtime) Metadata() Metadata {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := Metadata{Tenant: r.o.Tenant, Namespace: r.o.Namespace, Pool: r.o.Pool, Instance: r.o.Instance, Mode: r.o.Mode, Version: r.o.Version,
		Desired: r.desired, Tasks: []HeldTask{}}
	if r.registered {
		session := r.session
		m.Session = &session
	} else {
		m.Desired = Desired{State: "ACTIVE"}
	}
	m.Desired.Slots = r.slots()
	for _, h := range r.holds {
		if h.state != running && h.state != stored {
			continue
		}
		t := HeldTask{ID: h.id, TaskID: h.d.TaskID, ExecutionID: h.d.ExecutionID, Attempt: h.epoch, ClaimedAt: h.claimed.UTC(), Deadline: h.deadline.UTC()}
		if !h.beat.IsZero() {
			beat := h.beat.UTC()
			t.HeartbeatAt = &beat
		}
		m.Tasks = append(m.Tasks, t)
	}
	sort.Slice(m.Tasks, func(i, j int) bool { return m.Tasks[i].ClaimedAt.Before(m.Tasks[j].ClaimedAt) })
	return m
}
