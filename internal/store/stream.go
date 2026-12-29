package store

import (
	"context"
	"reflect"
	"slices"

	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
)

// Keep incident review (including FAILED), compensation and continuation
// evidence in the formats expected by their existing readers.
func finalRoot(s kernel.State) bool {
	if s.Service != "" {
		return false
	}
	switch s.Status {
	case "COMPLETED", "CANCELLED", "REJECTED":
		return true
	}
	return false
}

type closedPrefix struct {
	livePrefix
	Tenant, Namespace, Root, Run string
	Generation                   int
}

const validClosed = `r.live_epoch IS NULL AND NOT r.snapshot ?| ARRAY['Live','HistoryRef']
 AND r.snapshot->'Events'='null'::jsonb AND r.state IN ('COMPLETED','CANCELLED','REJECTED')
 AND r.snapshot->>'Status'=r.state AND r.snapshot->'Input'=r.input
 AND r.snapshot#>>'{Closed,Tenant}'=r.tenant AND r.snapshot#>>'{Closed,Namespace}'=r.ns
 AND r.snapshot#>>'{Closed,Run}'=r.id
 AND EXISTS(SELECT FROM wf.chain_position x WHERE (x.tenant,x.ns,x.run_id)=(r.tenant,r.ns,r.id)
 AND x.root=r.snapshot#>>'{Closed,Root}' AND x.generation::text=r.snapshot#>>'{Closed,Generation}')
 AND EXISTS(SELECT FROM wf.history h WHERE (h.tenant,h.ns,h.run_id)=(r.tenant,r.ns,r.id)
 AND h.sequence=(SELECT sequence FROM wf.history WHERE tenant=r.tenant AND ns=r.ns AND run_id=r.id ORDER BY sequence DESC LIMIT 1)
 AND h.sequence::text=r.snapshot#>>'{Closed,Count}' AND h.live_prefix=r.snapshot#>>'{Closed,Proof}')`

type historyMode int

const (
	fullHistory historyMode = iota
	singleEvent
	execution
)

// Ordinary execution needs prior successes for loop replay and trace links,
// open waits for resume links, and missing-reader notices for deduplication.
// Their number is bounded by the visit budget. Never project a checkpoint,
// carried barrier or incident review. Sequence numbers on the new suffix
// are assigned from the authoritative count in writeDelta.
func projectEvents(ctx context.Context, tx pgx.Tx, p Principal, id string) ([]kernel.Event, error) {
	rows, err := tx.Query(ctx, `SELECT sequence,id,event_type,
 jsonb_build_object('visit',payload->'visit','taskId',payload->'taskId','outputDigest',payload->'outputDigest')
 FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3
 AND event_type IN ('WAIT_OPENED','TASK_SUCCEEDED','PINNED_READER_REQUIRED')
 ORDER BY sequence LIMIT 4097`, p.Tenant, p.Namespace, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, readEvent)
}

func (r locked) count(s kernel.State) int {
	if r.live == nil {
		return len(s.Events)
	}
	return r.live.Count + len(s.Events) - len(r.state.Events)
}

// Expand only on an actual cut or on a path that needs the original
// evidence shape. Keep the tentative events separate from committed rows.
func (r *locked) expand(ctx context.Context, tx pgx.Tx, p Principal, id string, s *kernel.State) error {
	if r.live == nil {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT sequence,id,event_type,payload FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3 ORDER BY sequence`, p.Tenant, p.Namespace, id)
	if err != nil {
		return err
	}
	events, err := pgx.CollectRows(rows, readEvent)
	if err != nil {
		return err
	}
	if !r.live.matches(events) {
		return ErrEvidence
	}
	if s != nil {
		tail := slices.Clone(s.Events[len(r.state.Events):])
		for i := range tail {
			tail[i].Sequence = len(events) + i + 1
		}
		s.Events = append(slices.Clip(events), tail...)
	}
	r.state.Events = events
	r.live = nil
	return nil
}

func (db Store) persistTransition(ctx context.Context, tx pgx.Tx, p Principal, run string, r locked, s kernel.State) error {
	return db.writeDelta(ctx, tx, p, run, r.state, s, r.live)
}

// A standalone sealed root has no neighbor checkpoint. Verify its entire
// ledger on a cold read without building an unbounded JSON array. Return
// nothing until both the stored fold and any prior cursor have matched.
func (h chainHead) closedRange(ctx context.Context, tx pgx.Tx, p Principal, owner string, v eventView, m *pageMark, stop int) ([]kernel.Event, error) {
	var image liveImage
	err := tx.QueryRow(ctx, `SELECT r.snapshot FROM wf.runs r JOIN wf.releases l
 ON (l.tenant,l.ns,l.id)=(r.tenant,r.ns,r.release_id)
 WHERE r.tenant=$1 AND r.ns=$2 AND r.id=$3 AND r.state=$4 AND r.revision=$5
 AND r.snapshot->>'Digest'=l.digest AND `+validClosed, p.Tenant, p.Namespace, v.Run, h.Status, h.Revision).Scan(&image)
	if err == pgx.ErrNoRows {
		return nil, ErrEvidence
	}
	if err != nil {
		return nil, err
	}
	c := image.Closed
	if c == nil || c.Count != v.Count || c.Root != v.Run || c.Generation != 0 || image.Segment != nil || !finalRoot(image.State) {
		return nil, ErrEvidence
	}
	if m.Seq > v.Count {
		return nil, kernel.ErrConflict
	}
	rows, err := tx.Query(ctx, `SELECT sequence,id,event_type,payload,CASE WHEN sequence=1 THEN actor ELSE '' END
 FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3 ORDER BY sequence`, p.Tenant, p.Namespace, v.Run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var got livePrefix
	prior := eventSeed(v.Run)
	var events []kernel.Event
	for rows.Next() {
		var ev kernel.Event
		var actor string
		if err = rows.Scan(&ev.Sequence, &ev.ID, &ev.Type, &ev.Data, &actor); err != nil {
			return nil, err
		}
		if err = got.extend([]kernel.Event{ev}); err != nil {
			return nil, err
		}
		if ev.Sequence == 1 && (ev.Type != "RUN_STARTED" || actor != owner) || ev.Type == "SEGMENT_STARTED" || ev.Type == "SEGMENT_CLOSED" {
			return nil, ErrEvidence
		}
		if ev.Sequence == v.Count && h.Status == "COMPLETED" && (ev.Type != "RUN_COMPLETED" || ev.Data["outcome"] != "COMPLETED" || !reflect.DeepEqual(ev.Data["output"], image.Summary)) {
			return nil, ErrEvidence
		}
		if ev.Sequence <= m.Seq {
			prior, err = h.foldEvents(prior, []kernel.Event{ev})
			if err != nil {
				return nil, err
			}
		} else if ev.Sequence <= stop {
			events = append(events, ev)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if got != c.livePrefix {
		return nil, ErrEvidence
	}
	if m.Seq > 0 && prior != m.Proof {
		return nil, kernel.ErrConflict
	}
	m.Proof = prior
	return events, nil
}
