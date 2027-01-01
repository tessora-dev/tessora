// Package sdk hosts the Go worker. It has no database connection. It embeds
// the Runtime of ADR 005 and reaches the Controller over NATS alone.
package sdk

import (
	"context"
	"crypto/rand"
	"errors"
	"example.com/tessora/sdk/go/pack"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/runtime"
	"example.com/tessora/internal/telemetry"
)

type Resources struct{ CPUMillis, MemoryMiB, Slots int }

// taskResources is what one task in hand reserves of a worker's Capacity.
var taskResources = Resources{50, 32, 1}

// MaxSlots is the most tasks one worker process runs at once.
const MaxSlots = 64

// SlotsFrom reads a worker's slot count from a deployment setting such as
// TESSORA_WORKER_SLOTS. Empty means one.
func SlotsFrom(raw string) (int, error) {
	if raw == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > MaxSlots || strconv.Itoa(n) != raw {
		return 0, errors.New("invalid worker slots")
	}
	return n, nil
}

// CapacityFor is the Capacity of a worker that runs slots tasks at once.
func CapacityFor(slots int) *Capacity {
	n := max(1, slots)
	return &Capacity{Free: Resources{taskResources.CPUMillis * n, taskResources.MemoryMiB * n, n}}
}

type Capacity struct {
	mu   sync.Mutex
	Free Resources
}

func (c *Capacity) Reserve(r Resources) (func(), bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r.CPUMillis <= 0 || r.MemoryMiB <= 0 || r.Slots <= 0 || r.CPUMillis > c.Free.CPUMillis || r.MemoryMiB > c.Free.MemoryMiB || r.Slots > c.Free.Slots {
		return nil, false
	}
	c.Free.CPUMillis -= r.CPUMillis
	c.Free.MemoryMiB -= r.MemoryMiB
	c.Free.Slots -= r.Slots
	return sync.OnceFunc(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.Free.CPUMillis += r.CPUMillis
		c.Free.MemoryMiB += r.MemoryMiB
		c.Free.Slots += r.Slots
	}), true
}

type Object = map[string]any

type execution struct {
	output Object
	ok     bool
	// retry says that the handler returned an error marked with Retryable.
	retry bool
}

type retryable struct{ error }

func (e retryable) Unwrap() error { return e.error }

// Retryable marks a handler's error as one that another attempt may not
// meet: a dependency that timed out, for example. The Controller then
// queues the task again after a wait, while the task has attempts left. Any
// other error, a panic and an output that does not fit the contract are
// permanent and open an incident at once. Never mark an error retryable
// after a write to an outside system whose outcome is not known.
func Retryable(err error) error {
	if err == nil {
		return nil
	}
	return retryable{err}
}

// Send one outcome even on panic or Goexit. Panic values stay local.
func (w Worker) invoke(ctx context.Context, input Object, done chan<- execution) {
	var result execution
	defer func() {
		if recover() != nil {
			result = execution{}
		}
		done <- result
	}()
	output, err := w.execute(ctx, input)
	if err == nil && ctx.Err() == nil && output != nil {
		result = execution{output: output, ok: true}
	} else if err != nil && ctx.Err() == nil {
		result.retry = errors.As(err, new(retryable))
	}
}

func (e execution) payload(cap registry.Capability) (string, Object) {
	if !e.ok || e.output == nil || cap.Outputs.Validate(e.output) != nil {
		return "failure", Object{}
	}
	return "success", e.output
}

func Echo(s string) Object   { return Object{"text": s} }
func Length(s string) Object { return Object{"length": utf8.RuneCountInString(s)} }

// WithTask binds one pure handler to its contract-specific routing identity.
func (w Worker) WithTask(t pack.Task, fn func(context.Context, Object) (Object, error)) (Worker, error) {
	if !t.Valid() || fn == nil || w.Pool != "" && w.Pool != t.Pool() {
		return Worker{}, errors.New("invalid worker binding")
	}
	cat, e := registry.Extend([]pack.Task{t})
	if e != nil {
		return Worker{}, e
	}
	w.catalog = cat
	w.uses = t.Uses
	w.Pool = t.Pool()
	w.execute = fn
	return w, nil
}

// WithReleaseTask uses the same signed task identity as the host.
func (w Worker) WithReleaseTask(v pack.Verified, uses string, fn func(context.Context, Object) (Object, error)) (Worker, error) {
	t, _, digest, err := v.Binding(uses)
	permit := v.Permit()
	if err != nil || permit.Tenant != w.Tenant || permit.Namespace != w.Namespace || w.Pool != "" {
		return Worker{}, errors.New("release scope mismatch")
	}
	w, err = w.WithTask(t, fn)
	if err != nil {
		return Worker{}, err
	}
	cap := w.catalog.Providers[uses]
	cap.Digest = digest
	w.catalog.Providers[uses] = cap
	w.Pool = "dp_" + digest
	return w, nil
}

type Worker struct {
	catalog *registry.Catalog
	uses    string
	execute func(context.Context, Object) (Object, error)

	// The worker reaches the Controller through its Runtime, over this
	// connection alone. It has no address of the control API.
	JS                      jetstream.JetStream
	Tenant, Namespace, Pool string
	// Instance names this worker's Runtime to the Controller, which can
	// pause or drain one instance on its own. A deployed worker uses its
	// pod name. Empty picks a random name for this run.
	Instance string
	// Slots is how many tasks this worker runs at once. Zero means one.
	// Each task in hand reserves one slot of Capacity as well, so Capacity
	// must have room for as many: CapacityFor gives one that has. An
	// operator may hold this worker's Runtime to fewer.
	Slots                int
	Capacity             *Capacity
	DropFirst, Duplicate bool
	// Claimed is fault injection for tests. See runtime.Options.
	Claimed func(context.Context) bool
}

// Version is what the embedded Runtime reports at registration.
const Version = "sdk-go-1"

// binding returns the catalog and the one capability that this worker serves.
func (w Worker) binding() (*registry.Catalog, string, error) {
	development, err := registry.Development()
	if err != nil {
		return nil, "", err
	}
	if w.catalog != nil {
		if w.Pool != "dp_"+w.catalog.Providers[w.uses].Digest {
			return nil, "", errors.New("worker pool mismatch")
		}
		return w.catalog, w.uses, nil
	}
	if w.Pool != "length" && w.Pool != "echo" {
		return nil, "", errors.New("unregistered pool")
	}
	return development, "text." + w.Pool + "@1.0.0", nil
}

// NewRuntime builds the embedded Runtime of ADR 005 for this worker. It is
// the same code as the sidecar and speaks the same protocol to the
// Controller over NATS. RunOn drives it. A host that wants to report the
// Runtime's readiness holds on to it. Everyone else calls Run.
func (w Worker) NewRuntime() (*runtime.Runtime, error) {
	cat, expected, err := w.binding()
	if err != nil {
		return nil, err
	}
	if w.JS == nil {
		return nil, errors.New("worker without a broker")
	}
	cap := cat.Providers[expected]
	instance := w.Instance
	if instance == "" {
		instance = "w" + strings.ToLower(rand.Text())
	}
	return runtime.New(runtime.Options{NC: w.JS.Conn(), JS: w.JS, Tenant: w.Tenant, Namespace: w.Namespace, Pool: w.Pool, Instance: instance,
		Mode: "embedded", Version: Version, Slots: w.slots(), Duplicate: w.Duplicate, Claimed: w.Claimed,
		// As before the Runtime, a dispatch that this worker cannot serve is
		// terminated and never claimed.
		Accept: func(capability string, input map[string]any) bool {
			return capability == expected && cap.Inputs.Validate(input) == nil
		},
		Trace: func(ctx context.Context) (string, string) {
			h := telemetry.Headers(ctx)
			return h.Get("Traceparent"), h.Get("Tracestate")
		}})
}

func (w Worker) Run(ctx context.Context) error {
	return w.RunWhenReady(ctx, nil)
}

// RunWhenReady asks ready before every pull. The embedded Runtime itself
// pulls only while it is registered, connected and active, so ready is for
// what the Controller cannot know, such as the expiry of a host's permit.
func (w Worker) RunWhenReady(ctx context.Context, ready func(context.Context) bool) error {
	rt, err := w.NewRuntime()
	if err != nil {
		return err
	}
	return w.RunOn(ctx, rt, ready)
}

// RunOn serves tasks from rt until ctx ends. A task in hand is finished
// first.
func (w Worker) RunOn(ctx context.Context, rt *runtime.Runtime, ready func(context.Context) bool) error {
	cat, expected, err := w.binding()
	if err != nil {
		return err
	}
	cap := cat.Providers[expected]
	if _, err = w.JS.Consumer(ctx, "WORK", "work-"+w.Tenant+"-"+w.Pool); err != nil {
		return err
	}
	// The Runtime outlives ctx by the task in hand and the word to the
	// Controller that this session is leaving.
	run, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	done := make(chan error, 1)
	go func() { done <- rt.Run(run) }()
	defer func() {
		rt.Drain()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}()
	return w.serve(ctx, done, ready, rt.Next, func(t *runtime.Task) { w.handle(context.WithoutCancel(ctx), rt, t, cap) })
}

// slots is how many tasks the worker runs at once.
func (w Worker) slots() int { return max(1, w.Slots) }

// serve pulls tasks with next and runs each with handle in one of the
// worker's slots. One goroutine pulls, and it waits while every slot is
// busy. The Runtime holds the same count, so it hands out no task beyond
// it. serve returns when ctx ends or the Runtime stops, after every task in
// hand is finished.
func (w Worker) serve(ctx context.Context, done chan error, ready func(context.Context) bool,
	next func(context.Context, time.Duration) (*runtime.Task, string), handle func(*runtime.Task)) error {
	slots := make(chan struct{}, w.slots())
	var running sync.WaitGroup
	// The caller tells the Runtime to drain only after this.
	defer running.Wait()
	for ctx.Err() == nil {
		select {
		case err := <-done:
			done <- err
			return err
		default:
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		// Asked once a slot is free, just before the pull: an answer from
		// before the wait for a slot may be as old as a task.
		if ready != nil {
			probe, stop := context.WithTimeout(ctx, 2*time.Second)
			ok := ready(probe)
			stop()
			if !ok {
				<-slots
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Second):
				}
				continue
			}
		}
		release, ok := w.Capacity.Reserve(taskResources)
		if !ok {
			<-slots
			return errors.New("NO_CAPACITY")
		}
		task, state := next(ctx, time.Second)
		if task == nil {
			release()
			<-slots
			if state != "active" {
				// Paused, draining or not connected. Next answered at once.
				select {
				case <-ctx.Done():
				case <-time.After(200 * time.Millisecond):
				}
			}
			continue
		}
		running.Add(1)
		go func() {
			defer running.Done()
			defer func() { release(); <-slots }()
			handle(task)
		}()
	}
	return ctx.Err()
}

// holdCheck is how often a worker asks its Runtime whether a task in hand is
// still held.
var holdCheck = time.Second

// watchHold stops the work on a task, with cancel, when held says that the
// Runtime holds the task no longer: its lease was lost, and the Controller
// dispatches the task again. It returns when the work ends. finished is set
// before the worker hands the result to the Runtime, which ends the hold as
// well and is no reason to stop.
func watchHold(work context.Context, every time.Duration, held func() bool, finished *atomic.Bool, cancel func()) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-work.Done():
			return
		case <-tick.C:
			if !held() && !finished.Load() {
				cancel()
				return
			}
		}
	}
}

// taskRuntime is what a worker needs of its Runtime for a task in hand.
type taskRuntime interface {
	Held(id string) (runtime.Held, bool)
	Abandon(id string)
	Input(ctx context.Context, id, port string) ([]byte, error)
	Complete(ctx context.Context, id string, output map[string]any) (bool, error)
	Fail(ctx context.Context, id string, retryable bool) (bool, error)
}

func (w Worker) handle(ctx context.Context, rt taskRuntime, t *runtime.Task, cap registry.Capability) {
	held, ok := rt.Held(t.ID)
	if !ok {
		return
	}
	parent := http.Header{}
	if held.Traceparent != "" {
		parent.Set("Traceparent", held.Traceparent)
		parent.Set("Tracestate", held.Tracestate)
	}
	ctx, span := telemetry.Receive(ctx, parent, "worker.task")
	defer span.End()
	if w.DropFirst && held.Epoch == 1 {
		rt.Abandon(t.ID)
		return
	}
	work, compute := telemetry.Start(ctx, "worker.execute")
	defer compute.End()
	// The Runtime renews the lease until this deadline and no longer.
	work, cancel := context.WithDeadline(work, t.Deadline)
	defer cancel()
	// A pool's task time may be far longer than a lease. The handler is
	// stopped as soon as the Runtime no longer holds the task, and not
	// only at the deadline.
	var finished atomic.Bool
	go watchHold(work, holdCheck, func() bool { _, ok := rt.Held(t.ID); return ok }, &finished, cancel)
	done := make(chan execution, 1)
	go func() {
		if w.execute != nil {
			w.invoke(inputContext(work, t.Input, func(c context.Context, port string) ([]byte, error) { return rt.Input(c, t.ID, port) }), t.Input, done)
			return
		}
		text := t.Input["text"].(string)
		if w.Pool == "length" {
			done <- execution{output: Length(text), ok: true}
		} else {
			done <- execution{output: Echo(text), ok: true}
		}
	}()
	select {
	case <-work.Done():
		rt.Abandon(t.ID)
	case result := <-done:
		// From here on the Runtime ends the hold itself, with the result.
		finished.Store(true)
		if work.Err() != nil {
			rt.Abandon(t.ID)
			return
		}
		status, output := result.payload(cap)
		if status == "success" {
			// A result too large to send is a failure, as it was before.
			if _, err := rt.Complete(work, t.ID, output); !errors.Is(err, runtime.ErrLimit) {
				return
			}
		}
		// Only the handler's own word makes a failure retryable. An output
		// that does not fit the contract would not fit on another try.
		_, _ = rt.Fail(work, t.ID, result.retry)
	}
}
