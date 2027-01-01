package store

import (
	"context"

	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
)

// HistoryChain is what VerifyHistory found for one run.
type HistoryChain struct {
	// Events is the number of events in the run's history.
	Events int
	// Unproven is the number of events that carry no proof. It is zero
	// for every run that began after work item 19, and such a run fails
	// the check if one of its events has none. A run from before it has
	// some. Events with a proof that follow them are still bound to them,
	// because a proof covers every event before its own.
	Unproven int
	// Head is the proof of the last event, or empty if none carries one.
	Head string
}

// VerifyHistory reads the whole history of one run of any kind, a root, a
// child or a service run, and checks its hash chain: work item 19. The
// proof of each event is the hash of the proof before it and of the event,
// from the first event on. ErrEvidence means that a proof does not match its
// events, that an event has no proof in a run whose first event has one,
// that the run's restart image names another head, that the events which
// the image holds inline are not the ones in the history, or that the
// history does not end with the closing of a segment exactly when the run is
// continued. The image of a continued run whose events were moved to an
// archive names no head, so its last event is held only by that rule and by
// the archive's own checks.
//
// A proof covers an event's id, type, sequence and data. It does not cover
// the actor, the time or the trace of the row.
func (db Store) VerifyHistory(ctx context.Context, p Principal, run string) (HistoryChain, error) {
	var out HistoryChain
	err := db.transaction(ctx, p, func(tx pgx.Tx) error {
		out = HistoryChain{}
		var head, state string
		var count int
		var inline bool
		// One statement reads the image's head. The events come after it
		// in the same transaction, so a writer in between shows as a
		// mismatch and not as a pass.
		err := tx.QueryRow(ctx, `SELECT coalesce(r.snapshot#>>'{Live,Proof}',r.snapshot#>>'{Closed,Proof}',''),
 coalesce((coalesce(r.snapshot#>>'{Live,Count}',r.snapshot#>>'{Closed,Count}'))::int,0),
 CASE WHEN jsonb_typeof(r.snapshot->'Events')='array' THEN `+snapshotMatches+` ELSE true END IS TRUE,r.state
 FROM wf.runs r WHERE r.tenant=$1 AND r.ns=$2 AND r.id=$3 FOR SHARE`, p.Tenant, p.Namespace, run).Scan(&head, &count, &inline, &state)
		if err == pgx.ErrNoRows {
			return ErrHidden
		}
		if err != nil {
			return err
		}
		if !inline {
			return ErrEvidence
		}
		rows, err := tx.Query(ctx, `SELECT sequence,id,event_type,payload,live_prefix FROM wf.history
 WHERE tenant=$1 AND ns=$2 AND run_id=$3 ORDER BY sequence`, p.Tenant, p.Namespace, run)
		if err != nil {
			return err
		}
		defer rows.Close()
		var chain livePrefix
		var rule chainRule
		var last string
		for rows.Next() {
			var ev kernel.Event
			var stored *string
			if err = rows.Scan(&ev.Sequence, &ev.ID, &ev.Type, &ev.Data, &stored); err != nil {
				return err
			}
			if err = chain.extend([]kernel.Event{ev}); err != nil {
				return err
			}
			if err = rule.check(chain.Count, stored, chain.Proof); err != nil {
				return err
			}
			last = ev.Type
		}
		if err = rows.Err(); err != nil {
			return err
		}
		out.Events, out.Unproven, out.Head = chain.Count, rule.unproven, rule.head
		if out.Events == 0 || head != "" && (head != out.Head || count != out.Events) || (last == "SEGMENT_CLOSED") != (state == "CONTINUED") {
			return ErrEvidence
		}
		return nil
	})
	return out, err
}
