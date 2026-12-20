package native

import (
	"context"
	"sync"
	"time"

	wire "example.com/tessora/internal/native"
)

type Resources struct{ Slots, CPU, MemoryMiB, GPU int64 }
type Lease struct {
	Task, Session, Invocation string
	Epoch                     uint64
	Until                     time.Time
	Cost                      Resources
}
type Runtime struct {
	mu      sync.Mutex
	free    Resources
	session string
	live    map[string]Lease
}

func New(session string, capacity Resources) *Runtime {
	return &Runtime{free: capacity, session: session, live: map[string]Lease{}}
}
func (r *Runtime) Reserve(l Lease, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, f := l.Cost, r.free
	if l.Session == "" || l.Session != r.session || l.Task == "" || l.Invocation == "" || l.Epoch == 0 || !now.Before(l.Until) || r.live[l.Task].Epoch != 0 || c.Slots < 1 || c.CPU < 1 || c.MemoryMiB < 1 || c.GPU < 0 || c.Slots > f.Slots || c.CPU > f.CPU || c.MemoryMiB > f.MemoryMiB || c.GPU > f.GPU {
		return wire.Denied
	}
	r.free = Resources{f.Slots - c.Slots, f.CPU - c.CPU, f.MemoryMiB - c.MemoryMiB, f.GPU - c.GPU}
	r.live[l.Task] = l
	return nil
}
func (r *Runtime) Release(l Lease) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.live[l.Task]; !ok || old != l {
		return wire.Denied
	}
	delete(r.live, l.Task)
	c, f := l.Cost, r.free
	r.free = Resources{f.Slots + c.Slots, f.CPU + c.CPU, f.MemoryMiB + c.MemoryMiB, f.GPU + c.GPU}
	return nil
}

// Run holds capacity until a terminal disposition or a verified fence. Loss
// of a local reply does not authorize another launch.
func (r *Runtime) Run(ctx context.Context, local *Local, l Lease, v Object, now func() time.Time, cancel <-chan struct{}) (Object, error) {
	r.mu.Lock()
	held := r.live[l.Task] == l
	r.mu.Unlock()
	if !held || v["invocation"] != l.Invocation || l.Epoch == 0 || v["epoch"] != float64(l.Epoch) {
		return nil, wire.Denied
	}
	op := "invoke"
	var progress float64
	for now().Before(l.Until) {
		out, e := local.Execute(ctx, op, v)
		if e != nil {
			return nil, e
		}
		if !now().Before(l.Until) {
			return nil, wire.Denied
		}
		if out["state"] != "RUNNING" {
			return out, nil
		}
		n := out["progress"].(float64)
		if n < progress {
			return nil, wire.Denied
		}
		progress = n
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-cancel:
			op = "cancel"
			cancel = nil
		case <-time.After(20 * time.Millisecond):
			op = "inspect"
		}
	}
	return nil, wire.Denied
}
