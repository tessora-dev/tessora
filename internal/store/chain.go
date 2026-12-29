package store

import (
	"context"
	"reflect"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"github.com/jackc/pgx/v5"
)

// A chain summary never includes event payloads, inputs or business keys.
// Bound navigation and the size of one header or payload at a time.
const maxSegments = 4096
const maxSegmentBytes = 64 << 20

type segmentInfo struct {
	ID                string `json:"id"`
	Generation        int    `json:"generation"`
	Release           string `json:"release"`
	Status            string `json:"status"`
	Revision          int    `json:"revision"`
	Events            int    `json:"events"`
	Checkpoint        string `json:"snapshotSHA256"`
	Compacted         bool   `json:"compacted"`
	Action            string `json:"action,omitempty"`
	Carried           int    `json:"carried,omitempty"`
	Children          int    `json:"children"`
	CompletedChildren int    `json:"completedChildren"`
	DueMicros         int64  `json:"dueMicros,omitempty"`
}

type chainFrame struct {
	segmentInfo
	live            bool
	first, last     kernel.Event
	state           kernel.State
	business, owner string
}

// Compare the existing JSONB array in place. The primary key guarantees
// unique positive sequences per scope. A nonempty array of the same size
// with a match at every in-range position therefore admits no holes.
// Guard the bigint cast even when damaged evidence contains a huge sequence.
// OFFSET 0 keeps the array extraction outside the history scan.
const matchesInline = `(SELECT CASE WHEN jsonb_typeof(src.events)='array' THEN
 (SELECT count(*)>0 AND count(*)=jsonb_array_length(src.events)
 AND bool_and(CASE WHEN h.sequence BETWEEN 1 AND jsonb_array_length(src.events)
 THEN src.events->((h.sequence-1)::int) IS NOT DISTINCT FROM
 jsonb_build_object('sequence',h.sequence,'type',h.event_type,'id',h.id,'data',h.payload)
 ELSE false END)
 FROM wf.history h WHERE (h.tenant,h.ns,h.run_id)=(r.tenant,r.ns,r.id))
 ELSE false END FROM (SELECT `
const inlineSource = ` AS events OFFSET 0) src)`
const snapshotMatches = matchesInline + `r.snapshot->'Events'` + inlineSource

// Only an inline write needs a complete duplicate Events array. Build the
// original event objects from the immutable, scoped sequence, including null data.
const eventArray = `(SELECT jsonb_agg(jsonb_build_object('sequence',h.sequence,'type',h.event_type,'id',h.id,'data',h.payload) ORDER BY h.sequence)
 FROM wf.history h WHERE (h.tenant,h.ns,h.run_id)=(r.tenant,r.ns,r.id))`

func (f chainFrame) links(prev chainFrame, owner string, gen int) bool {
	s := f.state
	first, last := f.first, f.last
	if (last.Type == "SEGMENT_CLOSED") != (f.Status == "CONTINUED") {
		return false
	}
	if f.Status == "COMPLETED" && (last.Type != "RUN_COMPLETED" || last.Data["outcome"] != "COMPLETED" || !reflect.DeepEqual(last.Data["output"], s.Summary)) {
		return false
	}
	if gen == 0 {
		return first.Type == "RUN_STARTED" && s.Segment == nil && f.owner == owner
	}
	if s.Segment == nil || f.Generation != gen || s.Segment.Previous != prev.ID || first.Type != "SEGMENT_STARTED" || f.business != prev.business || !reflect.DeepEqual(s.Input, prev.state.Input) {
		return false
	}
	seal := prev.last.Data
	budget, err := registry.Digest(s.Segment)
	return err == nil && seal["budget"] == budget && seal["release"] == s.Digest && seal["next"] == f.ID &&
		f.Action != "" && seal["action"] == f.Action && first.Data["initiator"] == owner && first.Data["previous"] == prev.ID &&
		first.Data["checkpoint"] == prev.Checkpoint && first.Data["release"] == s.Digest && first.Data["generation"] == float64(gen)
}

type workflowChain struct {
	Root              string        `json:"root"`
	Latest            string        `json:"latest"`
	Revision          int           `json:"revision"`
	Status            string        `json:"status"`
	Segments          []segmentInfo `json:"segments"`
	RetentionRevision int           `json:"retentionRevision"`
	Fingerprint       string        `json:"fingerprint"`
}

// Locate the root using only persisted history. Validate both directions
// on the way down and retain only neighboring frame summaries and link evidence.
func traceChain(ctx context.Context, tx pgx.Tx, p Principal, anchor, owner string, lock bool) (workflowChain, error) {
	var c workflowChain
	var depth int
	var firstKind string
	var cycle bool
	err := tx.QueryRow(ctx, `WITH RECURSIVE path(id,depth) AS (
 SELECT $3::text,0 UNION ALL SELECT coalesce(h.payload->>'previous',''),x.depth+1 FROM path x
 JOIN wf.history h ON (h.tenant,h.ns,h.run_id,h.sequence)=($1,$2,x.id,1)
 WHERE h.event_type='SEGMENT_STARTED' AND x.depth+1<$4)
 SELECT x.id,x.depth,coalesce(h.event_type,''),count(*) OVER (PARTITION BY x.id)>1 FROM path x LEFT JOIN wf.history h
 ON (h.tenant,h.ns,h.run_id,h.sequence)=($1,$2,x.id,1)
 ORDER BY x.depth DESC LIMIT 1`, p.Tenant, p.Namespace, anchor, maxSegments).Scan(&c.Root, &depth, &firstKind, &cycle)
	if err == pgx.ErrNoRows {
		return c, ErrEvidence
	}
	if err != nil {
		return c, err
	}
	if cycle {
		return c, ErrEvidence
	}
	if firstKind != "RUN_STARTED" {
		if depth == maxSegments-1 && firstKind == "SEGMENT_STARTED" {
			return c, kernel.ErrConflict
		}
		return c, ErrEvidence
	}
	// Keep the runtime revision unchanged. Each committed retention decision
	// advances a separate revision, even if the original layout is restored.
	err = tx.QueryRow(ctx, `SELECT count(*) FROM wf.audit WHERE tenant=$1 AND ns=$2
 AND action='compactWorkflow' AND subject_ref=$3`, p.Tenant, p.Namespace, hash(c.Root)).Scan(&c.RetentionRevision)
	if err != nil {
		return c, err
	}
	var prev chainFrame
	var ids []string
	seen := map[string]bool{}

	for id := c.Root; ; {
		if len(ids) >= maxSegments {
			return c, kernel.ErrConflict
		}
		if id == "" || seen[id] {
			return c, ErrEvidence
		}
		f, e := readFrame(ctx, tx, p, id, lock)
		if e != nil {
			return c, e
		}
		if !f.links(prev, owner, len(ids)) {
			return c, ErrEvidence
		}

		seen[id] = true
		ids = append(ids, id)
		c.Segments = append(c.Segments, f.segmentInfo)
		if f.Status != "CONTINUED" {
			c.Latest, c.Status, c.Revision = id, f.Status, f.Revision
			break
		}
		prev = f
		id, _ = f.last.Data["next"].(string)
	}
	if !seen[anchor] {
		return c, ErrEvidence
	}
	// Each edge was already seen twice. Reject any further incoming seal
	// or outgoing start, including links to otherwise unrelated runs.
	var stable bool
	var links int
	err = tx.QueryRow(ctx, `SELECT r.revision=$4 AND $6::bigint=(SELECT count(*) FROM wf.audit
 WHERE tenant=$1 AND ns=$2 AND action='compactWorkflow' AND subject_ref=$7),
 (SELECT count(*) FROM wf.history h WHERE h.tenant=$1 AND h.ns=$2 AND
 ((h.event_type='SEGMENT_STARTED' AND h.chain_prev_id=ANY($5::text[])) OR
 (h.event_type='SEGMENT_CLOSED' AND h.chain_next_id=ANY($5::text[]))))
 FROM wf.runs r WHERE r.tenant=$1 AND r.ns=$2 AND r.id=$3`, p.Tenant, p.Namespace, c.Latest, c.Revision, ids, c.RetentionRevision, hash(c.Root)).Scan(&stable, &links)
	if err != nil {
		return c, err
	}
	if !stable {
		return c, kernel.ErrConflict
	}
	if links != 2*(len(ids)-1) {
		return c, ErrEvidence
	}
	c.Fingerprint, err = registry.Digest([]any{p.Tenant, p.Namespace, c.RetentionRevision, c.Segments})
	return c, err
}

// Locking the completed tail serializes retention decisions. Never collect
// source events or business evidence, even from the oldest segment.
func retainChain(ctx context.Context, tx pgx.Tx, p Principal, id, owner string, cmd RecoveryCommand, out Object) error {
	// Even a decision that preserves the current layout advances the audit
	// revision. After taking the tail lock, read the previous holder's commit.
	var isolation string
	if err := tx.QueryRow(ctx, "SHOW transaction_isolation").Scan(&isolation); err != nil {
		return err
	}
	if isolation != "read committed" {
		return ErrDenied
	}
	c, err := traceChain(ctx, tx, p, id, owner, true)
	if err != nil {
		return err
	}
	n := len(c.Segments) - 1
	if n < 1 || c.Latest != id || c.Status != "COMPLETED" || c.Fingerprint != cmd.Target || cmd.Keep == nil {
		return kernel.ErrConflict
	}
	ids := make([]string, len(c.Segments))
	for i, f := range c.Segments {
		ids[i] = f.ID
	}
	if err = eligibleTree(ctx, tx, p, ids); err != nil {
		return err
	}
	changed := 0
	for i, f := range c.Segments[:n] {
		if f.Compacted != (i < n-*cmd.Keep) {
			changed++
		}
	}
	if err = legacyBatch(ctx, tx, p, c.Root, n, changed, cmd); err != nil {
		return err
	}
	compacted, restored := 0, 0
	for i, f := range c.Segments[:n] {
		want := i < n-*cmd.Keep
		if f.Compacted == want {
			continue
		}
		expr := `(r.snapshot-'Events') || jsonb_build_object('HistoryRef',$4::text)`
		if want {
			compacted++
		} else {
			restored++
			expr = `jsonb_set(r.snapshot-'HistoryRef','{Events}',` + eventArray + `)`
		}
		args := []any{p.Tenant, p.Namespace, f.ID}
		if want {
			args = append(args, f.Checkpoint)
		}
		tag, e := tx.Exec(ctx, `UPDATE wf.runs r SET snapshot=`+expr+` WHERE tenant=$1 AND ns=$2 AND id=$3 AND state='CONTINUED'`, args...)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrEvidence
		}
		rebuilt, e := readFrame(ctx, tx, p, f.ID, false)
		if e != nil {
			return e
		}
		if rebuilt.Checkpoint != f.Checkpoint || rebuilt.Compacted != want {
			return ErrEvidence
		}
	}
	out["revision"] = c.Revision
	out["retentionRevision"] = c.RetentionRevision + 1
	out["root"] = c.Root
	out["compacted"] = compacted
	out["restored"] = restored
	out["keep"] = *cmd.Keep
	out["reference"] = cmd.Reference
	out["target"] = cmd.Target
	return nil
}

func eligibleTree(ctx context.Context, tx pgx.Tx, p Principal, ids []string) error {
	var unsafe bool
	err := tx.QueryRow(ctx, `WITH RECURSIVE tree(id) AS (
 SELECT unnest($3::text[]) UNION SELECT c.child_id FROM tree x JOIN wf.children c
 ON (c.tenant,c.ns,c.run_id)=($1,$2,x.id))
 SELECT EXISTS(SELECT FROM tree x LEFT JOIN wf.runs r ON (r.tenant,r.ns,r.id)=($1,$2,x.id)
 WHERE r.id IS NULL OR r.state NOT IN ('COMPLETED','CONTINUED')
 OR r.snapshot->>'Status' IS DISTINCT FROM r.state
 OR (NOT (r.id=ANY($3::text[])) AND r.state<>'COMPLETED')
 OR r.snapshot ?| ARRAY['Service','Undo','AfterUndo']
 OR EXISTS(SELECT FROM wf.timers WHERE tenant=$1 AND ns=$2 AND run_id=x.id AND fired_at IS NULL AND NOT cancelled)
 OR EXISTS(SELECT FROM wf.human_task WHERE tenant=$1 AND ns=$2 AND run_id=x.id)
 OR EXISTS(SELECT FROM wf.reconciliation_record WHERE tenant=$1 AND ns=$2 AND run_id=x.id)
 OR EXISTS(SELECT FROM wf.effect_approval WHERE tenant=$1 AND ns=$2 AND run_id=x.id)
 OR EXISTS(SELECT FROM wf.effect_series WHERE tenant=$1 AND ns=$2 AND run_id=x.id)
 OR EXISTS(SELECT FROM wf.tasks t WHERE t.tenant=$1 AND t.ns=$2 AND t.run_id=x.id AND
 (t.state IN ('QUEUED','RUNNING') OR EXISTS(SELECT FROM wf.attempts a WHERE a.tenant=$1 AND a.ns=$2 AND a.task_id=t.id AND (a.disposition IS NULL OR a.disposition NOT IN ('success','failure','EXPIRED')))
 OR EXISTS(SELECT FROM wf.effects e WHERE e.tenant=$1 AND e.ns=$2 AND e.task_id=t.id))))`, p.Tenant, p.Namespace, ids).Scan(&unsafe)
	if err != nil {
		return err
	}
	if unsafe {
		return kernel.ErrConflict
	}
	return nil
}
