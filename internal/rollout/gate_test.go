package rollout

import (
	"context"
	"errors"
	"testing"

	"example.com/tessora/internal/native"
)

type endpoint struct {
	Frozen
	opens int
}

func (e *endpoint) Inspect(context.Context) (Frozen, error) { return e.Frozen, nil }
func (e *endpoint) Open(_ context.Context, f Frozen, n uint64) error {
	if f != e.Frozen || n <= e.Epoch {
		return ErrClosed
	}
	e.opens++
	e.WritesOff = false
	e.Epoch = n
	return nil
}
func TestRefusal(t *testing.T) {
	w := Witness{t.TempDir()}
	h := native.Digest(1)
	pin := Snapshot{"lab", h, h, h, h, h, h, h, h, 2, 1, 1, 0, 0, 0}
	f := Frozen{pin, 7, true, true, true, true}
	for _, change := range []func(*Frozen){
		func(b *Frozen) { b.Tail = native.Digest("divergence") },
		func(b *Frozen) { b.Grants = native.Digest("drift") },
		func(b *Frozen) { b.Unknown++ },
		func(b *Frozen) { b.Duplicates++ },
		func(b *Frozen) { b.Pending++ },
		func(b *Frozen) { b.WritesOff = false },
		func(b *Frozen) { b.EgressOff = false },
		func(b *Frozen) { b.Ack-- },
		func(b *Frozen) { b.Epoch = ^uint64(0) },
	} {
		a, b := &endpoint{Frozen: f}, &endpoint{Frozen: f}
		change(&b.Frozen)
		for _, reverse := range []bool{false, true} {
			if w.Activate(t.Context(), pin, a, b, reverse) == nil || a.opens+b.opens != 0 {
				t.Fatal("unsafe transition")
			}
		}
	}
	a, b := &endpoint{Frozen: f}, &endpoint{Frozen: f}
	b.Rows++
	if !errors.Is(w.Activate(t.Context(), pin, a, b, true), ErrForward) {
		t.Fatal("stale rollback")
	}
}

func TestExclusiveEpoch(t *testing.T) {
	w := Witness{t.TempDir()}
	var pin Snapshot
	pin.Scope = "trial"
	result := make(chan error, 2)
	for _, reverse := range []bool{true, false} {
		go func() { result <- w.claim(pin, 3, reverse) }()
	}
	e1, e2 := <-result, <-result
	if (e1 == nil) == (e2 == nil) || w.claim(pin, 2, false) == nil || w.claim(pin, 3, false) == nil {
		t.Fatal("overlapping writer generation")
	}
}
