package store

import (
	"context"
	"encoding/json"

	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// A live snapshot refers only to the authority in wf.history. Keep the
// reducer and its event numbering unchanged on every full-state path.
const liveThreshold = 256

type livePrefix struct {
	Count int
	Proof string
}
type liveImage struct {
	kernel.State
	Live   *livePrefix   `json:",omitempty"`
	Closed *closedPrefix `json:",omitempty"`
}

func (v *livePrefix) extend(events []kernel.Event) error {
	if v.Count == 0 {
		v.Proof = hash("tessora/active-history/v1")
	}
	for _, ev := range events {
		if ev.Sequence != v.Count+1 {
			return ErrEvidence
		}
		b, err := json.Marshal(ev)
		if err != nil {
			return ErrEvidence
		}
		v.Proof = hash(v.Proof + string(b))
		v.Count++
	}
	return nil
}

// Normalize typed reducer payloads to the same JSON representation as
// the event reader. Only new events need normalization on an append.
func normalized(events []kernel.Event) ([]kernel.Event, error) {
	b, e := json.Marshal(events)
	var out []kernel.Event
	if e != nil || json.Unmarshal(b, &out) != nil {
		return nil, ErrEvidence
	}
	for i := range out {
		canonicalZeros(out[i].Data)
	}
	return out, nil
}

// PostgreSQL jsonb stores numeric negative zero as zero. Work only on
// the normalized copy so the reducer input and strings are untouched.
func canonicalZeros(value any) {
	switch x := value.(type) {
	case Object:
		for k, v := range x {
			if n, ok := v.(float64); ok && n == 0 {
				x[k] = float64(0)
			} else {
				canonicalZeros(v)
			}
		}
	case []any:
		for i, v := range x {
			if n, ok := v.(float64); ok && n == 0 {
				x[i] = float64(0)
			} else {
				canonicalZeros(v)
			}
		}
	}
}

// chainDelta gives every new event of a run its place in the run's hash
// chain: work item 19. Each proof covers every event of the run up to its
// own. queueSnapshot has filled proofs for a run that is live. For every
// other run, of any length and kind, the chain continues from the events in
// the restart image, or from the live prefix of a run that is continued.
// The first result is the proof of the event before the first new one,
// which is empty before the first event of a run.
func chainDelta(old, s kernel.State, base *livePrefix, proofs []any) (string, error) {
	var head livePrefix
	if base != nil {
		head = *base
	} else if err := head.extend(old.Events); err != nil {
		return "", err
	}
	previous := ""
	if head.Count > 0 {
		previous = head.Proof
	}
	if len(proofs) == 0 || proofs[0] != nil {
		return previous, nil
	}
	delta, err := normalized(s.Events[len(old.Events):])
	if err != nil {
		return "", err
	}
	for i := range delta {
		if err = head.extend(delta[i : i+1]); err != nil {
			return "", err
		}
		proofs[i] = head.Proof
	}
	return previous, nil
}

// proofPage checks the events of a page that a reader takes from the middle
// of a run, without the events before it. The proof of each event is the
// hash of the stored proof of the event before it and of the event, so a
// page is held to the page before it by the stored proof between them. In
// a run whose first event carries a proof, every event of the page and the
// event before the page must carry one. In a run from before work item 19,
// see chainRule, an event with no proof passes, and so does the event that
// follows it, which only a reader of the whole run can check.
type proofPage struct {
	began, strict bool
	previous      *string
}

func (c *proofPage) read(row pgx.CollectableRow) (kernel.Event, error) {
	var ev kernel.Event
	var stored, before *string
	var strict *bool
	if err := row.Scan(&ev.Sequence, &ev.ID, &ev.Type, &ev.Data, &stored, &before, &strict); err != nil {
		return ev, err
	}
	if !c.began {
		c.began, c.strict, c.previous = true, strict != nil && *strict, before
	}
	known := ev.Sequence == 1 || c.previous != nil
	switch {
	case c.strict && (stored == nil || !known):
		return ev, ErrEvidence
	case stored != nil && known:
		link := livePrefix{Count: ev.Sequence - 1}
		if c.previous != nil {
			link.Proof = *c.previous
		}
		if err := link.extend([]kernel.Event{ev}); err != nil {
			return ev, err
		}
		if link.Proof != *stored {
			return ev, ErrEvidence
		}
	}
	c.previous = stored
	return ev, nil
}

// chainRule checks the stored proof of one event against the chain that a
// reader computed up to it. A run whose first event carries a proof was
// begun after work item 19, and every event of it must carry one. A run
// whose first event carries none is from before it: the mainline gave such
// a run proofs only from its 257th event on, and none to the events that
// closed a segment as continued. Its stored proofs are compared and its
// other events are counted as unproven.
type chainRule struct {
	strict   bool
	unproven int
	head     string
}

func (c *chainRule) check(sequence int, stored *string, proof string) error {
	if sequence == 1 {
		c.strict = stored != nil
	}
	switch {
	case stored == nil && c.strict:
		return ErrEvidence
	case stored == nil:
		c.unproven++
	case *stored != proof:
		return ErrEvidence
	default:
		c.head = *stored
	}
	return nil
}

func (v livePrefix) matches(events []kernel.Event) bool {
	var got livePrefix
	return got.extend(events) == nil && got == v
}

func active(s kernel.State) bool {
	return s.Service == "" && (s.Status == "RUNNING" || s.Status == "PAUSED" || s.Status == "PAUSING" || s.Status == "WAITING")
}

func queueSnapshot(ctx context.Context, tx pgx.Tx, b *pgx.Batch, p Principal, run string, old, s kernel.State, base *livePrefix, proofs []any) error {
	if base == nil && (active(s) || finalRoot(s)) && len(old.Events) >= liveThreshold && len(s.Events) > len(old.Events) {
		// Convert an inline root only after proving equality. Full reducer
		// transitions on a live run already rehydrated and checked its prefix.
		var root, valid bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.chain_position WHERE tenant=$1 AND ns=$2 AND run_id=$3),
  CASE WHEN snapshot ? 'Live' THEN live_epoch IS NOT NULL
   ELSE `+snapshotMatches+` END
  FROM wf.runs r WHERE tenant=$1 AND ns=$2 AND id=$3`, p.Tenant, p.Namespace, run).Scan(&root, &valid)
		if err != nil {
			return err
		}
		if root {
			if !valid {
				return ErrEvidence
			}
			base = &livePrefix{}
			if err = base.extend(old.Events); err != nil {
				return err
			}
		}
	}
	if base == nil {
		b.Queue("UPDATE wf.runs SET snapshot=$4,state=$5,revision=revision+1 WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, run, s, s.Status)
		return nil
	}
	// A continued image remains inline until an authorized retention
	// decision. Build the old wire shape in PostgreSQL, with the new
	// suffix in the same transaction. Only the suffix crosses the wire.
	if s.Status == "CONTINUED" {
		delta := s.Events[len(old.Events):]
		s.Events = nil
		b.Queue(`UPDATE wf.runs r SET state='CONTINUED',revision=revision+1,
 snapshot=jsonb_set($4::jsonb,'{Events}',`+eventArray+` || $5::jsonb)
 WHERE tenant=$1 AND ns=$2 AND id=$3 AND live_epoch IS NOT NULL
 AND snapshot->'Live'=$6::jsonb`, p.Tenant, p.Namespace, run, s, delta, base).Exec(func(tag pgconn.CommandTag) error {
			if tag.RowsAffected() != 1 {
				return ErrEvidence
			}
			return nil
		})
		return nil
	}
	next := *base
	delta, err := normalized(s.Events[len(old.Events):])
	if err != nil {
		return err
	}
	for i := range delta {
		if err = next.extend(delta[i : i+1]); err != nil {
			return err
		}
		proofs[i] = next.Proof
	}
	s.Events = nil
	image := liveImage{State: s, Live: &next}
	if finalRoot(s) {
		c := &closedPrefix{livePrefix: next, Tenant: p.Tenant, Namespace: p.Namespace, Run: run}
		err = tx.QueryRow(ctx, "SELECT root,generation FROM wf.chain_position WHERE tenant=$1 AND ns=$2 AND run_id=$3", p.Tenant, p.Namespace, run).Scan(&c.Root, &c.Generation)
		if err == pgx.ErrNoRows {
			return ErrEvidence
		}
		if err != nil {
			return err
		}
		image.Live = nil
		image.Closed = c
	}
	// The run lock serializes writers. Check the previous watermark before
	// any new row goes in. A failed insert rolls back the stamp and snapshot.
	b.Queue(`UPDATE wf.runs SET snapshot=$4,state=$5,revision=revision+1,live_epoch=event_stamp
 WHERE tenant=$1 AND ns=$2 AND id=$3 AND
 (SELECT sequence FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3 ORDER BY sequence DESC LIMIT 1)=$6`,
		p.Tenant, p.Namespace, run, image, s.Status, base.Count).Exec(func(tag pgconn.CommandTag) error {
		if tag.RowsAffected() != 1 {
			return ErrEvidence
		}
		return nil
	})
	return nil
}
