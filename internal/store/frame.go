package store

import (
	"context"
	"encoding/json"

	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
)

// One SQL statement supplies both the header and the ordered ledger,
// including the neighbors of a paged span. Only row one carries a restart
// image. Compare inline JSONB exactly, including order, nulls and extra
// keys, without reconstructing a second event array.
const frameSQL = `SELECT r.id, ledger.sequence, ledger.id, ledger.event_type, ledger.payload,
 CASE WHEN ledger.sequence=1 THEN (SELECT jsonb_build_object(
 'business',r.business_key,'release',r.release_id,'revision',r.revision,'status',r.state,'owner',ledger.actor,
 'children',progress.total,'done',progress.done,'packed',parts.image ? 'HistoryRef','ref',parts.image->>'HistoryRef',
 'count',tail.sequence,'image',parts.image,
 'valid',r.input=parts.image->'Input' AND l.digest=parts.image->>'Digest'
 AND NOT EXISTS(SELECT FROM wf.children c WHERE (c.tenant,c.ns,c.child_id)=(r.tenant,r.ns,r.id))
 AND CASE WHEN parts.image ? 'Closed' THEN ` + validClosed + ` WHEN parts.image ? 'Live' THEN r.live_epoch IS NOT NULL AND NOT (parts.image ? 'HistoryRef')
 AND parts.events='null'::jsonb AND jsonb_typeof(parts.image->'Live')='object'
 WHEN parts.image ? 'HistoryRef' THEN r.state='CONTINUED' AND parts.events IS NULL
 WHEN jsonb_typeof(parts.events)='array' THEN
 jsonb_array_length(parts.events)=tail.sequence AND NOT EXISTS(
 SELECT FROM jsonb_array_elements(parts.events) WITH ORDINALITY a(ev,seq)
 LEFT JOIN wf.history e ON (e.tenant,e.ns,e.run_id,e.sequence)=(r.tenant,r.ns,r.id,a.seq)
 WHERE e.id IS NULL OR a.ev IS DISTINCT FROM jsonb_build_object('sequence',e.sequence,'id',e.id,'type',e.event_type,'data',e.payload))
 ELSE false END) FROM (SELECT r.snapshot-'Events' AS image,r.snapshot->'Events' AS events OFFSET 0) parts) END
 FROM wf.runs r JOIN wf.releases l ON (l.tenant,l.ns,l.id)=(r.tenant,r.ns,r.release_id)
 CROSS JOIN LATERAL (SELECT count(*) AS total,count(*) FILTER(WHERE child.state='COMPLETED') AS done
 FROM wf.children c JOIN wf.runs child ON (child.tenant,child.ns,child.id)=(c.tenant,c.ns,c.child_id)
 WHERE (c.tenant,c.ns,c.run_id)=(r.tenant,r.ns,r.id) AND ` + latestChild + `) progress
 CROSS JOIN LATERAL (SELECT sequence FROM wf.history WHERE tenant=r.tenant AND ns=r.ns AND run_id=r.id ORDER BY sequence DESC LIMIT 1) tail
 JOIN wf.history ledger ON (ledger.tenant,ledger.ns,ledger.run_id)=(r.tenant,r.ns,r.id)
`

func readFrame(ctx context.Context, tx pgx.Tx, p Principal, id string, lock bool) (chainFrame, error) {
	q := frameSQL + ` WHERE r.tenant=$1 AND r.ns=$2 AND r.id=$3 ORDER BY ledger.sequence`
	if lock {
		q += " FOR UPDATE OF r"
	}
	rows, err := tx.Query(ctx, q, p.Tenant, p.Namespace, id)
	if err != nil {
		return chainFrame{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		return chainFrame{}, frameError(rows)
	}
	f, err := scanFrame(rows, nil)
	if err == nil && rows.Next() {
		return chainFrame{}, ErrEvidence
	}
	if err == nil {
		err = rows.Err()
	}
	return f, err
}

func frameError(rows pgx.Rows) error {
	if err := rows.Err(); err != nil {
		return err
	}
	return ErrEvidence
}

type frameHeader struct {
	Business, Release, Status, Owner, Ref string
	Revision, Children, Done, Count       int
	Packed, Valid                         bool
	Image                                 liveImage
}

// Consume exactly one generation. Keep only the link endpoints, the
// checkpoint accumulator and the requested page. Any error discards it.
func scanFrame(rows pgx.Rows, w *eventWindow) (chainFrame, error) {
	var f chainFrame
	var meta frameHeader
	var d *arrayHash
	var proof livePrefix
	for i := 1; ; i++ {
		var run string
		var ev kernel.Event
		var header []byte
		var payload []byte
		if err := rows.Scan(&run, &ev.Sequence, &ev.ID, &ev.Type, &payload, &header); err != nil {
			return f, err
		}
		if len(header) > maxSegmentBytes || len(payload) > maxSegmentBytes {
			return f, kernel.ErrConflict
		}
		if ev.Sequence != i || i > 1 && (run != f.ID || ev.Type == "SEGMENT_STARTED") || json.Unmarshal(payload, &ev.Data) != nil {
			return f, ErrEvidence
		}
		if i == 1 {
			if json.Unmarshal(header, &meta) != nil || !meta.Valid || meta.Count < 1 {
				return f, ErrEvidence
			}
			f.ID, f.business, f.Release, f.Revision, f.Status, f.owner = run, meta.Business, meta.Release, meta.Revision, meta.Status, meta.Owner
			f.Children, f.CompletedChildren, f.Compacted, f.Events = meta.Children, meta.Done, meta.Packed, meta.Count
			f.live = meta.Image.Live != nil
			f.state = meta.Image.State
			f.first = ev
			s := &f.state
			if s.Status != f.Status || s.Service != "" || meta.Image.Closed != nil && !finalRoot(*s) || meta.Image.Live != nil && !active(*s) {
				return f, ErrEvidence
			}
			if s.Segment != nil {
				f.Generation = s.Segment.Number
				f.Action, _ = ev.Data["action"].(string)
				if b := s.Segment.Barrier; b != nil {
					f.Carried = len(b.Results)
					f.DueMicros = b.DueMicros
				}
			}
			var err error
			d, err = checkpointHash(*s)
			if err != nil {
				return f, err
			}
		}
		if ev.Type == "SEGMENT_CLOSED" && i != f.Events {
			return f, ErrEvidence
		}
		if err := d.add(ev); err != nil {
			return f, err
		}
		if meta.Image.Closed != nil || meta.Image.Live != nil {
			if err := proof.extend([]kernel.Event{ev}); err != nil {
				return f, err
			}
		}
		if w != nil {
			if err := w.observe(f.Generation, run, ev); err != nil {
				return f, err
			}
		}
		if i == f.Events {
			f.last = ev
			break
		}
		if !rows.Next() {
			return f, frameError(rows)
		}
	}
	f.Checkpoint = d.finish()
	if f.Compacted && meta.Ref != f.Checkpoint || meta.Image.Closed != nil && meta.Image.Closed.livePrefix != proof || meta.Image.Live != nil && *meta.Image.Live != proof {
		return f, ErrEvidence
	}
	return f, nil
}
