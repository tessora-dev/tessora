package store

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
)

// The signed page mark caches a successful span check, not application data.
// Each layout change (including restore), administrative mutation of an old
// event, append, change of adjacency or new reverse edge invalidates that
// check. Capture it on both sides of each READ COMMITTED read.
type eventView struct {
	Run, Stamp string
	Count      int
}

func (h chainHead) eventView(ctx context.Context, tx pgx.Tx, p Principal, g int) (eventView, error) {
	var v eventView
	lo, hi := max(0, g-1), min(h.Last, g+1)
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*),coalesce(max(x.run_id) FILTER(WHERE x.generation=$6),''),
 coalesce(max(last.sequence) FILTER(WHERE x.generation=$6),0),
 coalesce(encode(sha256(convert_to(jsonb_agg(jsonb_build_array(x.generation,x.run_id,x.previous,
 r.event_stamp,l.digest,last.sequence) ORDER BY x.generation)::text,'UTF8')),'hex'),'')
 FROM wf.chain_position x JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(x.tenant,x.ns,x.run_id)
 JOIN wf.releases l ON (l.tenant,l.ns,l.id)=(r.tenant,r.ns,r.release_id)
 CROSS JOIN LATERAL (SELECT sequence FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=x.run_id
 ORDER BY sequence DESC LIMIT 1) last
 WHERE x.tenant=$1 AND x.ns=$2 AND x.root=$3 AND x.generation BETWEEN $4 AND $5
 AND NOT r.service_run AND NOT EXISTS(SELECT FROM wf.children WHERE tenant=$1 AND ns=$2 AND child_id=x.run_id)
 AND (SELECT count(*) FROM wf.history e WHERE e.tenant=$1 AND e.ns=$2 AND e.event_type='SEGMENT_STARTED'
 AND e.chain_prev_id=x.run_id)=CASE WHEN x.generation<$7 THEN 1 ELSE 0 END
 AND (SELECT count(*) FROM wf.history e WHERE e.tenant=$1 AND e.ns=$2 AND e.event_type='SEGMENT_CLOSED'
 AND e.chain_next_id=x.run_id)=CASE WHEN x.generation>0 THEN 1 ELSE 0 END`, p.Tenant, p.Namespace, h.Root, lo, hi, g, h.Last).Scan(&n, &v.Run, &v.Count, &v.Stamp)
	if err == nil && (n != hi-lo+1 || v.Count < 1) {
		return v, ErrEvidence
	}
	return v, err
}

// A per-event fold lets any page size resume the same prefix. A changed
// layout must rederive the prefix from the fully verified frame first.
func (h chainHead) foldEvents(proof string, events []kernel.Event) (string, error) {
	mac := hmac.New(sha256.New, []byte(h.key))
	for _, ev := range events {
		b, err := json.Marshal(ev)
		if err != nil {
			return "", ErrEvidence
		}
		mac.Reset()
		mac.Write([]byte("dense-event/v1/"))
		mac.Write([]byte(proof))
		mac.Write(b)
		proof = hex.EncodeToString(mac.Sum(nil))
	}
	return proof, nil
}

func (h chainHead) densePage(ctx context.Context, tx pgx.Tx, p Principal, owner string, cmd RecoveryCommand, out *chainPage, m pageMark) error {
	v, err := h.eventView(ctx, tx, p, m.Gen)
	if err != nil {
		return err
	}

	stop := min(v.Count, m.Seq+cmd.Limit)
	var events []kernel.Event
	if m.Stamp != v.Stamp {
		// A cold read, a pre-030 cursor or a writer changed the verified span.
		err = h.span(ctx, tx, p, owner, m.Gen, m.Gen, false, func(f chainFrame) {
			if f.ID == v.Run && f.Events == v.Count {
				events = f.state.Events
			}
		})
		if err != nil {
			return err
		}
		if events == nil {
			return kernel.ErrConflict
		}
		if m.Seq > v.Count || m.Seq > 0 && !m.matches(h, v.Run, events[:m.Seq]) {
			return kernel.ErrConflict
		}
		if m.Stamp == "" {
			m.Proof, err = h.foldEvents(eventSeed(v.Run), events[:m.Seq])
			if err != nil {
				return err
			}
		}
		events = events[m.Seq:stop]
	} else {
		rows, e := tx.Query(ctx, `SELECT sequence,id,event_type,payload FROM wf.history
   WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND sequence>$4 AND sequence<=$5
   ORDER BY sequence LIMIT $6`, p.Tenant, p.Namespace, v.Run, m.Seq, stop, cmd.Limit)
		if e != nil {
			return e
		}
		events, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (kernel.Event, error) {
			var ev kernel.Event
			err := row.Scan(&ev.Sequence, &ev.ID, &ev.Type, &ev.Data)
			return ev, err
		})
		if e != nil {
			return e
		}
	}
	if len(events) != stop-m.Seq {
		return ErrEvidence
	}
	for i, ev := range events {
		if ev.Sequence != m.Seq+i+1 {
			return ErrEvidence
		}
		out.Events = append(out.Events, eventInfo{m.Gen, v.Run, ev.Sequence, ev.Type})
	}
	m.Proof, err = h.foldEvents(m.Proof, events)
	if err != nil {
		return err
	}
	m.Stamp, m.Seq = v.Stamp, stop
	after, err := h.eventView(ctx, tx, p, m.Gen)
	if err != nil {
		return err
	}
	if after != v {
		return kernel.ErrConflict
	}
	out.More = stop < v.Count
	out.Cursor = h.sign(p, "events", m)
	return nil
}
