package store

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"github.com/jackc/pgx/v5"
)

func indexRoot(ctx context.Context, tx pgx.Tx, p Principal, id string) error {
	_, err := tx.Exec(ctx, `INSERT INTO wf.chain_position(tenant,ns,root,generation,run_id,cursor_key)
 VALUES($1,$2,$3,0,$3,gen_random_uuid()) ON CONFLICT (tenant,ns,run_id) DO NOTHING`, p.Tenant, p.Namespace, id)
	return err
}

type batchProgress struct {
	Epoch   int    `json:"epoch"`
	Phase   string `json:"phase"`
	Next    int    `json:"nextGeneration"`
	Keep    int    `json:"keep"`
	Ticket  string `json:"reference,omitempty"`
	Changed int    `json:"changed"`
}

func (b batchProgress) active() bool { return b.Phase == "check" || b.Phase == "apply" }

type chainHead struct {
	Root     string        `json:"root"`
	Latest   string        `json:"latest"`
	Last     int           `json:"lastGeneration"`
	Revision int           `json:"revision"`
	Status   string        `json:"status"`
	Batch    batchProgress `json:"batch"`
	Target   string        `json:"target"`
	key      string
	anchor   int
}

func (h chainHead) target(p Principal) string {
	d, _ := registry.Digest([]any{"chain-batch/v1", p.Tenant, p.Namespace, h.Root, h.Latest, h.Last, h.Revision, h.Status, h.Batch})
	return d
}

// The positional index is a locator only. Check the owner at the root and
// compare the anchor and last position with the authoritative start events.
func headFor(ctx context.Context, tx pgx.Tx, p Principal, id, owner string) (chainHead, error) {
	var h chainHead
	b := &h.Batch
	err := tx.QueryRow(ctx, `SELECT a.root,a.generation,z.cursor_key::text,t.run_id,t.generation,r.revision,r.state,
 coalesce(b.epoch,0),coalesce(b.phase,'idle'),coalesce(b.next_gen,0),coalesce(b.keep_count,0),coalesce(b.ticket,''),coalesce(b.changed,0)
 FROM wf.chain_position a JOIN wf.chain_position z ON (z.tenant,z.ns,z.root,z.generation)=(a.tenant,a.ns,a.root,0)
 JOIN wf.history first ON (first.tenant,first.ns,first.run_id,first.sequence)=(a.tenant,a.ns,a.root,1)
 CROSS JOIN LATERAL (SELECT run_id,generation FROM wf.chain_position WHERE tenant=$1 AND ns=$2 AND root=a.root ORDER BY generation DESC LIMIT 1) t
 JOIN wf.runs r ON (r.tenant,r.ns,r.id)=($1,$2,t.run_id)
 LEFT JOIN LATERAL (SELECT * FROM wf.chain_batch WHERE tenant=$1 AND ns=$2 AND root=a.root ORDER BY epoch DESC LIMIT 1) b ON true
 WHERE a.tenant=$1 AND a.ns=$2 AND a.run_id=$3 AND first.actor=$4 AND first.event_type='RUN_STARTED'
 AND NOT EXISTS(SELECT FROM wf.children WHERE tenant=$1 AND ns=$2 AND child_id=a.root)
 AND NOT EXISTS(SELECT FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=t.run_id AND event_type='SEGMENT_CLOSED')
 AND NOT EXISTS(SELECT FROM wf.chain_position x LEFT JOIN wf.history s
 ON (s.tenant,s.ns,s.run_id,s.sequence)=(x.tenant,x.ns,x.run_id,1)
 WHERE x.tenant=$1 AND x.ns=$2 AND x.run_id IN (a.run_id,t.run_id) AND x.generation>0 AND
 (s.event_type IS DISTINCT FROM 'SEGMENT_STARTED' OR s.payload->>'previous' IS DISTINCT FROM x.previous
 OR s.payload->>'generation' IS DISTINCT FROM x.generation::text OR s.payload->>'initiator' IS DISTINCT FROM $4))`,
		p.Tenant, p.Namespace, id, owner).Scan(&h.Root, &h.anchor, &h.key, &h.Latest, &h.Last, &h.Revision, &h.Status, &b.Epoch, &b.Phase, &b.Next, &b.Keep, &b.Ticket, &b.Changed)
	if err == pgx.ErrNoRows || err == nil && h.Status == "CONTINUED" {
		return h, ErrEvidence
	}
	if err != nil {
		return h, err
	}
	h.Target = h.target(p)
	return h, nil
}

// Read one adjoining seal on each side. Stream rows so that only consecutive
// decoded frames need to be retained. Check for extra edges outside the page.
func (h chainHead) span(ctx context.Context, tx pgx.Tx, p Principal, owner string, lo, hi int, lock bool, visit func(chainFrame)) error {
	start, end := max(0, lo-1), min(h.Last, hi+1)
	q := frameSQL + ` JOIN wf.chain_position pos ON (pos.tenant,pos.ns,pos.run_id)=(r.tenant,r.ns,r.id)
 WHERE pos.tenant=$1 AND pos.ns=$2 AND pos.root=$3 AND pos.generation BETWEEN $4 AND $5
 AND (pos.generation=0 OR pos.previous=r.snapshot#>>'{Segment,Previous}')
 AND (SELECT count(*) FROM wf.history e WHERE e.tenant=$1 AND e.ns=$2 AND e.event_type='SEGMENT_STARTED'
 AND e.chain_prev_id=pos.run_id)=CASE WHEN pos.generation<$6 THEN 1 ELSE 0 END
 AND (SELECT count(*) FROM wf.history e WHERE e.tenant=$1 AND e.ns=$2 AND e.event_type='SEGMENT_CLOSED'
 AND e.chain_next_id=pos.run_id)=CASE WHEN pos.generation>0 THEN 1 ELSE 0 END
 ORDER BY pos.generation`
	if lock {
		q += " FOR UPDATE OF r"
	}
	rows, err := tx.Query(ctx, q, p.Tenant, p.Namespace, h.Root, start, end, h.Last)
	if err != nil {
		return err
	}
	defer rows.Close()
	var prev chainFrame
	g := start
	for rows.Next() {
		f, e := scanFrame(rows)
		if e != nil {
			return e
		}
		if f.Generation != g || (g == 0 && f.ID != h.Root) || (g < h.Last) != (f.Status == "CONTINUED") ||
			(g == h.Last && (f.ID != h.Latest || f.Status != h.Status || f.Revision != h.Revision)) ||
			((g == 0 || g > start) && !f.links(prev, owner, g)) {
			return ErrEvidence
		}
		if g >= lo && g <= hi {
			visit(f)
		}
		prev = f
		g++
	}
	if rows.Err() != nil {
		return rows.Err()
	}
	if g != end+1 {
		return ErrEvidence
	}
	return nil
}

type pageMark struct {
	Gen, Seq, End int
	Proof         string
	Stamp         string `json:",omitempty"`
}

func (h chainHead) sign(p Principal, action string, m pageMark) string {
	mac := hmac.New(sha256.New, []byte(h.key))
	data, _ := json.Marshal([]any{"chain-page/v1", p.Tenant, p.Namespace, p.Actor, h.Root, action, m})
	mac.Write(data)
	raw, _ := json.Marshal(m)
	return base64.RawURLEncoding.EncodeToString(append(raw, mac.Sum(nil)...))
}

func eventSeed(run string) string { return hash("dense-events/v1/" + run) }
func (m pageMark) matches(h chainHead, run string, events []kernel.Event) bool {
	var proof string
	var err error
	if m.Stamp == "" {
		proof, err = registry.Digest([]any{run, events})
	} else {
		proof, err = h.foldEvents(eventSeed(run), events)
	}
	return err == nil && proof == m.Proof
}

type eventInfo struct {
	Generation int    `json:"generation"`
	Run        string `json:"run"`
	Sequence   int    `json:"sequence"`
	Type       string `json:"type"`
}
type chainPage struct {
	follow bool
	chainHead
	Segments []segmentInfo `json:"segments,omitempty"`
	Events   []eventInfo   `json:"events,omitempty"`
	Cursor   string        `json:"cursor,omitempty"`
	More     bool          `json:"more"`
}

func readPage(ctx context.Context, tx pgx.Tx, p Principal, id, owner string, cmd RecoveryCommand) (chainPage, error) {
	var out chainPage
	h, err := headFor(ctx, tx, p, id, owner)
	if err != nil {
		return out, err
	}
	out.chainHead = h
	m := pageMark{End: -1}
	if cmd.From != nil {
		m.Gen = *cmd.From
	}
	if cmd.Through != nil {
		m.End = *cmd.Through
	}
	if cmd.Cursor != "" {
		raw, e := base64.RawURLEncoding.DecodeString(cmd.Cursor)
		if e != nil || len(raw) <= sha256.Size || json.Unmarshal(raw[:len(raw)-sha256.Size], &m) != nil ||
			!hmac.Equal([]byte(cmd.Cursor), []byte(h.sign(p, cmd.Action, m))) {
			return out, kernel.ErrConflict
		}
	}
	// Segment lists have a fixed upper generation. The unbounded event cursor
	// remains at the last emitted sequence, including when the tail later closes.
	if cmd.Action == "segments" && m.End < 0 {
		m.End = h.Last
	}
	end := m.End
	if end < 0 {
		end = h.Last
	}
	if m.Gen > end || end > h.Last {
		return out, kernel.ErrConflict
	}
	lo := m.Gen
	hi := min(end, lo+cmd.Limit-1)
	if cmd.Action == "events" {
		// Fetch just enough generations for the next limit+1 identities. Avoid
		// decoding a whole range of snapshots for a page within one generation.
		err = tx.QueryRow(ctx, `SELECT coalesce(max(generation),$4) FROM (
  SELECT x.generation FROM wf.chain_position x CROSS JOIN LATERAL (
    SELECT sequence FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=x.run_id
    AND sequence>CASE WHEN x.generation=$4 THEN $6::bigint ELSE 0 END ORDER BY sequence LIMIT $7
  ) e WHERE x.tenant=$1 AND x.ns=$2 AND x.root=$3 AND x.generation BETWEEN $4 AND $5
  ORDER BY x.generation,e.sequence LIMIT $7) q`, p.Tenant, p.Namespace, h.Root, lo, min(end, lo+cmd.Limit+1), m.Seq, cmd.Limit+1).Scan(&hi)
		if err != nil {
			return out, err
		}
	}
	if cmd.Action == "events" && hi == lo {
		// A normal append or cut between the two reads can make a frame
		// temporarily disagree with the original header. Resolve that race
		// before classifying a durable evidence fault.
		err = h.densePage(ctx, tx, p, owner, cmd, &out, m)
		if err != nil && err != ErrEvidence {
			return out, err
		}
		now, e := headFor(ctx, tx, p, id, owner)
		if e != nil {
			return out, e
		}
		// A successful warm page was sampled at a committed tail revision.
		// Only a newer revision of that same active tail may be ignored.
		if err == nil && out.follow && now.Revision >= out.Revision && now.key == h.key &&
			(now.Status == "RUNNING" || now.Status == "WAITING" || now.Status == "PAUSING" || now.Status == "PAUSED") {
			now.Revision, now.Status = h.Revision, h.Status
			now.Target = now.target(p)
		}
		if now.Target != h.Target {
			return out, kernel.ErrConflict
		}
		if err != nil {
			return out, err
		}
		if hi < end && !out.More {
			return out, ErrEvidence
		}
		return out, nil
	}
	invalid := false
	stale := false
	var emitted []kernel.Event
	err = h.span(ctx, tx, p, owner, lo, hi, false, func(f chainFrame) {
		if cmd.Action == "segments" {
			if f.Generation == lo && cmd.Cursor != "" {
				proof, _ := registry.Digest([]any{h.Target, f.state.Events[0].Data["checkpoint"]})
				if m.Proof != proof {
					stale = true
				}
			}
			m.Proof, _ = registry.Digest([]any{h.Target, f.Checkpoint})
			out.Segments = append(out.Segments, f.segmentInfo)
			m.Gen = f.Generation + 1
			out.More = m.Gen <= end
			return
		}
		if f.Generation == lo && m.Seq > 0 {
			if m.Seq > f.Events {
				invalid = true
				return
			}
			if !m.matches(h, f.ID, f.state.Events[:m.Seq]) {
				stale = true
				return
			}
		}
		for _, ev := range f.state.Events {
			if f.Generation == m.Gen && ev.Sequence <= m.Seq {
				continue
			}
			if len(out.Events) == cmd.Limit {
				out.More = true
				break
			}
			out.Events = append(out.Events, eventInfo{f.Generation, f.ID, ev.Sequence, ev.Type})
			m.Gen, m.Seq = f.Generation, ev.Sequence
			emitted = f.state.Events[:ev.Sequence]
		}
	})
	// A writer may have advanced the tail or completed a retention batch
	// between the header and the range read. A retry keeps the original cursor.
	now, e := headFor(ctx, tx, p, id, owner)
	if e != nil {
		return out, e
	}
	if stale || now.Target != h.Target {
		return out, kernel.ErrConflict
	}
	if err != nil {
		return out, err
	}
	if invalid || cmd.Action == "events" && hi < end && !out.More {
		return out, ErrEvidence
	}
	if len(out.Events) > 0 {
		m.Stamp = "span"
		m.Proof, err = h.foldEvents(eventSeed(out.Events[len(out.Events)-1].Run), emitted)
		if err != nil {
			return out, ErrEvidence
		}
	}
	if out.More || cmd.Action == "events" {
		out.Cursor = h.sign(p, cmd.Action, m)
	}
	return out, nil
}
