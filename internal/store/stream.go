package store

import (
	"context"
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
	cutHistory
	execution
)

// Ordinary execution needs prior successes for loop replay and trace links,
// open waits for resume links, and missing-reader notices for deduplication.
// Their number is bounded by the visit budget. A checkpoint or carried barrier needs
// the additional receipts in prepareCut. Never project incident review. Sequence numbers on the new suffix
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

// Expand only on a path that needs the original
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

// A continuation needs the initiator and collection receipts in addition
// to the ordinary execution projection. Validate every committed event
// under the run lock. Keep the tentative suffix outside the proof.
func (r *locked) prepareCut(ctx context.Context, tx pgx.Tx, p Principal, run string, next *kernel.State) error {
	if r.live == nil || r.cutVerified {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT sequence,id,event_type,payload FROM wf.history
 WHERE tenant=$1 AND ns=$2 AND run_id=$3 ORDER BY sequence`, p.Tenant, p.Namespace, run)
	if err != nil {
		return err
	}
	defer rows.Close()
	var prefix livePrefix
	var selected []kernel.Event
	for rows.Next() {
		ev, e := readEvent(rows)
		if e != nil {
			return e
		}
		if err = prefix.extend([]kernel.Event{ev}); err != nil {
			return err
		}
		if ev.Sequence == 1 || ev.Type == "CHILDREN_COLLECTED" || ev.Type == "TASK_SUCCEEDED" || ev.Type == "WAIT_OPENED" || ev.Type == "PINNED_READER_REQUIRED" {
			// One opener, then at most one of each receipt type per
			// visit. The extended graph limit alone excludes legacy plans.
			if len(selected) >= 1+4*maxTreeVisits {
				return ErrEvidence
			}
			if ev.Sequence != 1 {
				ev.Data = Object{"visit": ev.Data["visit"], "taskId": ev.Data["taskId"],
					"outputDigest": ev.Data["outputDigest"], "digest": ev.Data["digest"]}
			}
			selected = append(selected, ev)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if prefix != *r.live {
		return ErrEvidence
	}
	if next != nil {
		if len(next.Events) < len(r.state.Events) {
			return ErrEvidence
		}
		next.Events = append(slices.Clip(selected), next.Events[len(r.state.Events):]...)
	}
	r.state.Events = selected
	r.cutVerified = true
	return nil
}
