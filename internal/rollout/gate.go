// Package rollout coordinates a single synthetic ownership domain. The
// coordinator must hold an exclusive external deployment lease. An endpoint
// persists its fence and compares the epoch on every write, including open
// sessions. Losing contact is never evidence that an old writer stopped.
package rollout

import (
	"context"
	"errors"
	"regexp"
)

type Snapshot struct {
	Scope, Keys, Tail, Tasks, Timers, Grants, Holds, Effects, Stream string
	Rows, Last, Ack                                                  uint64
	Unknown, Duplicates, Pending                                     uint64
}
type Frozen struct {
	Snapshot
	Epoch                                               uint64
	PublicationOff, AdmissionsOff, WritesOff, EgressOff bool
}

var (
	ErrClosed  = errors.New("cutover evidence incomplete")
	ErrForward = errors.New("forward reconciliation required")
	digest     = regexp.MustCompile("^sha256:[a-f0-9]{64}$")
)

func (f Frozen) safe() bool {
	if f.Epoch == 0 || f.Scope == "" || !f.PublicationOff || !f.AdmissionsOff || !f.WritesOff || !f.EgressOff ||
		f.Unknown != 0 || f.Duplicates != 0 || f.Pending != 0 || f.Last != f.Ack || f.Last == 0 || f.Rows == 0 {
		return false
	}
	for _, v := range []string{f.Keys, f.Tail, f.Tasks, f.Timers, f.Grants, f.Holds, f.Effects, f.Stream} {
		if !digest.MatchString(v) {
			return false
		}
	}
	return true
}

type Endpoint interface {
	// Inspect must take a consistent checkpoint after drain and fencing.
	Inspect(context.Context) (Frozen, error)
	// Open must compare the original epoch and checkpoint inside the
	// transaction that installs the new writer generation.
	Open(context.Context, Frozen, uint64) error
}

// Activate compares both independently read checkpoints against a retained,
// operator-approved fence. Repeating the comparison after a canary write
// cannot authorize routing back to the stale store.
func (w Witness) Activate(ctx context.Context, pin Snapshot, old, next Endpoint, reverse bool) error {
	if old == nil || next == nil {
		return ErrClosed
	}
	a, err := old.Inspect(ctx)
	if err != nil {
		return err
	}
	b, err := next.Inspect(ctx)
	if err != nil {
		return err
	}
	if !a.safe() || !b.safe() || a.Snapshot != pin {
		return ErrClosed
	}
	if b.Snapshot != pin {
		if reverse {
			return ErrForward
		}
		return ErrClosed
	}
	epoch := max(a.Epoch, b.Epoch) + 1
	if epoch == 0 {
		return ErrClosed
	}
	if err := w.claim(pin, epoch, reverse); err != nil {
		return err
	}
	if reverse {
		return old.Open(ctx, a, epoch)
	}
	return next.Open(ctx, b, epoch)
}
