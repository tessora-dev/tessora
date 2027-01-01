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
// A verified active append preserves the epoch and prior position proof.
// A layout change, history edit or different adjacency forces revalidation.
// Capture the view on both sides of each READ COMMITTED read.
type eventView struct {
	Run, Stamp string
	Count      int
	Edge       string
	Revision   int
	Status     string
	Active     bool
}

func (h chainHead) eventView(ctx context.Context, tx pgx.Tx, p Principal, g, seq int) (eventView, error) {
	var v eventView
	lo, hi := max(0, g-1), min(h.Last, g+1)
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*),coalesce(max(x.run_id) FILTER(WHERE x.generation=$6),''),
 coalesce(max((SELECT live_prefix FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=x.run_id AND sequence=$8)) FILTER(WHERE x.generation=$6 AND r.live_epoch IS NOT NULL),''),
 coalesce(max(last.sequence) FILTER(WHERE x.generation=$6),0),
 coalesce(max(r.revision) FILTER(WHERE x.generation=$6),0),
 coalesce(max(r.state) FILTER(WHERE x.generation=$6),''),
 coalesce(bool_or(r.live_epoch IS NOT NULL) FILTER(WHERE x.generation=$6),false),
 coalesce(encode(sha256(convert_to(jsonb_agg(jsonb_build_array(x.generation,x.run_id,x.previous,
 CASE WHEN x.generation=$6 AND r.live_epoch IS NOT NULL THEN r.live_epoch ELSE r.event_stamp END,l.digest,
 CASE WHEN x.generation=$6 AND r.live_epoch IS NOT NULL THEN 0 ELSE last.sequence END) ORDER BY x.generation)::text,'UTF8')),'hex'),'')
 FROM wf.chain_position x JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(x.tenant,x.ns,x.run_id)
 JOIN wf.releases l ON (l.tenant,l.ns,l.id)=(r.tenant,r.ns,r.release_id)
 CROSS JOIN LATERAL (SELECT sequence,live_prefix FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=x.run_id
 ORDER BY sequence DESC LIMIT 1) last
 WHERE x.tenant=$1 AND x.ns=$2 AND x.root=$3 AND x.generation BETWEEN $4 AND $5
 AND CASE WHEN r.live_epoch IS NOT NULL THEN
   r.snapshot#>>'{Live,Count}'=last.sequence::text AND r.snapshot#>>'{Live,Proof}'=last.live_prefix AND r.state=r.snapshot->>'Status'
   AND r.snapshot->>'Digest'=l.digest AND r.snapshot->'Input'=r.input ELSE true END
 AND NOT r.service_run AND NOT EXISTS(SELECT FROM wf.children WHERE tenant=$1 AND ns=$2 AND child_id=x.run_id)
 AND (SELECT count(*) FROM wf.history e WHERE e.tenant=$1 AND e.ns=$2 AND e.event_type='SEGMENT_STARTED'
 AND e.chain_prev_id=x.run_id)=CASE WHEN x.generation<$7 THEN 1 ELSE 0 END
 AND (SELECT count(*) FROM wf.history e WHERE e.tenant=$1 AND e.ns=$2 AND e.event_type='SEGMENT_CLOSED'
 AND e.chain_next_id=x.run_id)=CASE WHEN x.generation>0 THEN 1 ELSE 0 END`, p.Tenant, p.Namespace, h.Root, lo, hi, g, h.Last, seq).Scan(&n, &v.Run, &v.Edge, &v.Count, &v.Revision, &v.Status, &v.Active, &v.Stamp)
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
	v, err := h.eventView(ctx, tx, p, m.Gen, m.Seq)
	if err != nil {
		return err
	}

	// A verified cursor may read a stable prefix as of this first view.
	// Keep its header and lookahead at the same revision, even on an empty page.
	warm := m.Seq <= v.Count && m.Stamp == h.positionStamp(v)
	follow := (warm || cmd.Cursor == "") && v.Active && m.Gen == h.Last && v.Run == h.Latest && v.Revision >= h.Revision
	stop := min(v.Count, m.Seq+cmd.Limit)
	if !warm {
		w := &eventWindow{head: h, start: m, end: m.Gen, limit: cmd.Limit}
		if follow {
			w.coldTail = &v
		}
		count := 0
		err = h.readSpan(ctx, tx, p, owner, m.Gen, m.Gen, false, w, func(f chainFrame) {
			if f.ID == v.Run {
				count = f.Events
			}
		})
		if err != nil {
			return err
		}
		stop = min(v.Count, m.Seq+cmd.Limit)
		if count != v.Count {
			return kernel.ErrConflict
		}
		if err = w.apply(out, &m); err != nil {
			return err
		}
		if m.Seq != stop {
			return ErrEvidence
		}
	} else {
		var events []kernel.Event
		// The page continues the run's hash chain from the stored proof of
		// the event before it: work item 19.
		rows, e := tx.Query(ctx, `SELECT sequence,id,event_type,payload,live_prefix,
   (SELECT f.live_prefix FROM wf.history f WHERE f.tenant=$1 AND f.ns=$2 AND f.run_id=$3 AND f.sequence=$4),
   (SELECT f.live_prefix IS NOT NULL FROM wf.history f WHERE f.tenant=$1 AND f.ns=$2 AND f.run_id=$3 AND f.sequence=1)
   FROM wf.history
   WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND sequence>$4 AND sequence<=$5
   ORDER BY sequence LIMIT $6`, p.Tenant, p.Namespace, v.Run, m.Seq, stop, cmd.Limit)
		if e != nil {
			return e
		}
		var page proofPage
		events, e = pgx.CollectRows(rows, page.read)
		if e != nil {
			return e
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
	}
	after, err := h.eventView(ctx, tx, p, m.Gen, stop)
	if err != nil {
		return err
	}
	if after.Run != v.Run || after.Stamp != v.Stamp || after.Count < v.Count ||
		(after.Count != v.Count && (!follow || !after.Active || after.Revision <= v.Revision)) {
		return kernel.ErrConflict
	}
	if follow && after.Active {
		out.follow = true
		out.Revision, out.Status = v.Revision, v.Status
		out.Target = out.chainHead.target(p)
	}
	m.Stamp, m.Seq = h.positionStamp(after), stop
	out.More = stop < v.Count
	out.Cursor = h.sign(p, "events", m)
	return nil
}

func readEvent(row pgx.CollectableRow) (kernel.Event, error) {
	var ev kernel.Event
	err := row.Scan(&ev.Sequence, &ev.ID, &ev.Type, &ev.Data)
	return ev, err
}

// An epoch survives a physical backup. Match the prefix at the cursor
// position too, so distinct branches with equal lengths cannot alias.
func (h chainHead) positionStamp(v eventView) string {
	if v.Edge == "" {
		return v.Stamp
	}
	mac := hmac.New(sha256.New, []byte(h.key))
	mac.Write([]byte("active-position/v1/" + v.Stamp + v.Edge))
	return hex.EncodeToString(mac.Sum(nil))
}
