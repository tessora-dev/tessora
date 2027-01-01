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
	// Unproven is the number of events at the start of the history that
	// carry no proof. It is zero for every run that began after work item
	// 19. Events that follow them are still bound to them, because a proof
	// covers every event before its own.
	Unproven int
	// Head is the proof of the last event, or empty if none carries one.
	Head string
}

// VerifyHistory reads the whole history of one run of any kind, a root, a
// child or a service run, and checks its hash chain: work item 19. The
// proof of each event is the hash of the proof before it and of the event,
// from the first event on. ErrEvidence means that a proof does not match its
// events, that an event without a proof follows one that has a proof, that
// the run's restart image names another head, or that the events which the
// image holds inline are not the ones in the history.
func (db Store) VerifyHistory(ctx context.Context, p Principal, run string) (HistoryChain, error) {
	var out HistoryChain
	err := db.transaction(ctx, p, func(tx pgx.Tx) error {
		out = HistoryChain{}
		var head string
		var count int
		var inline bool
		// One statement reads the image's head. The events come after it
		// in the same transaction, so a writer in between shows as a
		// mismatch and not as a pass.
		err := tx.QueryRow(ctx, `SELECT coalesce(r.snapshot#>>'{Live,Proof}',r.snapshot#>>'{Closed,Proof}',''),
 coalesce((coalesce(r.snapshot#>>'{Live,Count}',r.snapshot#>>'{Closed,Count}'))::int,0),
 CASE WHEN jsonb_typeof(r.snapshot->'Events')='array' THEN `+snapshotMatches+` ELSE true END IS TRUE
 FROM wf.runs r WHERE r.tenant=$1 AND r.ns=$2 AND r.id=$3 FOR SHARE`, p.Tenant, p.Namespace, run).Scan(&head, &count, &inline)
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
		for rows.Next() {
			var ev kernel.Event
			var stored *string
			if err = rows.Scan(&ev.Sequence, &ev.ID, &ev.Type, &ev.Data, &stored); err != nil {
				return err
			}
			if err = chain.extend([]kernel.Event{ev}); err != nil {
				return err
			}
			switch {
			case stored == nil && out.Head != "":
				return ErrEvidence
			case stored == nil:
				out.Unproven++
			case *stored != chain.Proof:
				return ErrEvidence
			default:
				out.Head = *stored
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		out.Events = chain.Count
		if out.Events == 0 || head != "" && (head != out.Head || count != out.Events) {
			return ErrEvidence
		}
		return nil
	})
	return out, err
}
