package store

import (
	"context"
	"maps"
	"slices"
	"time"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/control"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"github.com/jackc/pgx/v5"
)

// The actual actor stays on the event. The originator is inherited for
// separation of duties, including after automatic worker transitions.
const initiatorSQL = `CASE WHEN h.event_type='SEGMENT_STARTED' THEN h.payload->>'initiator' ELSE h.actor END`

type cut struct {
	live                                          *livePrefix
	barrier                                       bool
	run, owner, release, action, reference, visit string
	plan                                          *compiler.Plan
}

func (c cut) isolated(ctx context.Context, tx pgx.Tx, p Principal) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT
 NOT EXISTS(SELECT FROM wf.children WHERE tenant=$1 AND ns=$2 AND (child_id=$3 OR (run_id=$3 AND NOT $4)))
 AND NOT EXISTS(SELECT FROM wf.trigger_firing WHERE tenant=$1 AND ns=$2 AND run_id=$3)
 AND NOT EXISTS(SELECT FROM wf.agent_turn WHERE tenant=$1 AND ns=$2 AND child_id=$3)
 AND NOT EXISTS(SELECT FROM wf.human_task WHERE tenant=$1 AND ns=$2 AND run_id=$3)
 AND NOT EXISTS(SELECT FROM wf.effect_series WHERE tenant=$1 AND ns=$2 AND run_id=$3)
 AND NOT EXISTS(SELECT FROM wf.workflow_referral WHERE tenant=$1 AND ns=$2 AND run_id=$3)
 AND NOT EXISTS(SELECT FROM wf.effect_approval WHERE tenant=$1 AND ns=$2 AND run_id=$3)
 AND NOT EXISTS(SELECT FROM wf.tasks t JOIN wf.effects e ON (t.tenant,t.ns,t.id)=(e.tenant,e.ns,e.task_id)
 WHERE t.tenant=$1 AND t.ns=$2 AND t.run_id=$3)`, p.Tenant, p.Namespace, c.run, c.barrier).Scan(&ok)
	return ok, err
}

// The caller holds the root lock. Compare immutable facts before using
// the snapshot as a checkpoint. No replacement input comes from the request.
func (db Store) checkpointRun(ctx context.Context, tx pgx.Tx, p Principal, run, owner string, r locked, cmd RecoveryCommand) (string, error) {
	return db.checkpointWithPairs(ctx, tx, p, run, owner, r, nil, cmd)
}

func (db Store) checkpointWithPairs(ctx context.Context, tx pgx.Tx, p Principal, run, owner string, r locked, pairs map[string]string, cmd RecoveryCommand) (string, error) {
	s := r.state
	c := cut{live: r.live, run: run, owner: owner, action: cmd.Action, reference: cmd.Reference, release: r.release, visit: s.Pending}
	if r.live != nil && !r.cutVerified {
		return "", ErrEvidence
	}
	if len(s.Events) == 0 || !db.WorkflowRecovery {
		return "", kernel.ErrConflict
	}
	old, err := db.loadPlan(ctx, tx, p, r.release)
	if err != nil {
		return "", err
	}
	node := old.Node(s.Visits[s.Pending].Node)
	c.barrier = node.Control && (node.Kind == "call" || node.Kind == "map") && (cmd.Action == "continue" || cmd.Action == "automatic" || cmd.Action == "migrate")
	// A fork can have several valid waits. It must finish locally, never
	// enter the single-checkpoint evidence checks below.
	if c.barrier && (old.MixedComposition() && cmd.Action == "automatic" && !db.AutoMixed || s.Visits[s.Pending].Scope.ForkVisit != "") {
		return "", kernel.ErrConflict
	}
	if (!old.Segmentable() && !c.barrier) || old.Digest() != s.Digest {
		return "", kernel.ErrConflict
	}
	c.plan = old
	if ok, e := c.isolated(ctx, tx, p); e != nil {
		return "", e
	} else if !ok {
		return "", kernel.ErrConflict
	}
	if cmd.Action == "retry" {
		last := s.Events[len(s.Events)-1]
		if s.Status != "INCIDENT" || last.Type != "INCIDENT_OPENED" || last.Data["code"] != "TASK_FAILED" || last.Data["taskId"] != cmd.Target || s.Tasks[cmd.Target].State != "FAILED" {
			return "", kernel.ErrConflict
		}
		if _, err = db.checkIncident(ctx, tx, p, run, r); err != nil {
			return "", err
		}
		c.visit = s.Tasks[cmd.Target].Visit
	} else {
		if s.Status != "WAITING" || cmd.Target != s.Pending || !s.Waiting(cmd.Target) {
			return "", kernel.ErrConflict
		}
		if cmd.Action == "migrate" {
			c.release = cmd.Release
			c.plan, err = db.loadPlan(ctx, tx, p, c.release)
			if err != nil {
				return "", err
			}
			if len(old.CoordinatedIssues(c.plan, s.Visits[c.visit].Node, s.Counts(), pairs)) != 0 {
				return "", kernel.ErrConflict
			}
		}
	}
	if c.action == "automatic" {
		if stop, e := draining(ctx, tx, p, r.release); e != nil {
			return "", e
		} else if stop {
			return "", kernel.ErrConflict
		}
	} else {
		if err = activeRelease(ctx, tx, p, c.release); err != nil {
			return "", err
		}
		if err = db.admitTree(ctx, tx, p, c.plan); err != nil {
			return "", err
		}
	}
	if id, ok := s.Input["caseId"]; ok && old.Extended() {
		var revision int64
		if err = tx.QueryRow(ctx, `SELECT revision FROM wf.case_record WHERE tenant=$1 AND ns=$2 AND id=$3 AND owner_id=$4 AND status='ACTIVE' FOR SHARE`, p.Tenant, p.Namespace, id, owner).Scan(&revision); err != nil {
			if err == pgx.ErrNoRows && c.barrier {
				return "", kernel.ErrConflict
			}
			return "", err
		}
		if s.Input["revision"] != float64(revision) {
			return "", kernel.ErrConflict
		}
	}
	var valid bool
	var evidence any = s.Events
	if r.live != nil {
		evidence = r.live
	}
	err = tx.QueryRow(ctx, `SELECT r.input=$4::jsonb AND r.state=$5 AND
 CASE WHEN $10::boolean THEN r.snapshot->'Live'=$9::jsonb ELSE `+matchesInline+
		`CASE WHEN r.snapshot ? 'Live' THEN $9::jsonb ELSE r.snapshot->'Events' END`+inlineSource+` END
 AND (SELECT count(*) FROM wf.timers WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND NOT cancelled AND fired_at IS NULL)=CASE WHEN r.state='WAITING' THEN 1 ELSE 0 END
 AND (SELECT count(*) FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND run_id=$3)=$6
 AND (SELECT count(*) FROM wf.visits WHERE tenant=$1 AND ns=$2 AND run_id=$3)=$7
 AND (SELECT count(*) FROM wf.arrivals WHERE tenant=$1 AND ns=$2 AND run_id=$3)=$8
 AND NOT EXISTS(SELECT FROM wf.arrivals a WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND NOT
 (r.snapshot->'Arrivals' @> jsonb_build_array(jsonb_build_object('ForkVisit',a.fork_visit,'Label',a.branch))))
 AND NOT EXISTS(SELECT FROM wf.tasks t LEFT JOIN wf.attempts a ON (t.tenant,t.ns,t.id,t.epoch)=(a.tenant,a.ns,a.task_id,a.epoch)
 LEFT JOIN wf.outputs o ON (t.tenant,t.ns,t.id,t.epoch)=(o.tenant,o.ns,o.task_id,o.epoch)
 WHERE t.tenant=$1 AND t.ns=$2 AND t.run_id=$3 AND (t.state IS DISTINCT FROM r.snapshot->'Tasks'->t.id->>'State'
 OR t.visit_id IS DISTINCT FROM r.snapshot->'Tasks'->t.id->>'Visit'
 OR CASE WHEN t.state='FAILED' THEN a.disposition IS DISTINCT FROM 'failure'
 ELSE t.state<>'SUCCEEDED' OR a.disposition IS DISTINCT FROM 'success' OR o.task_id IS NULL END))
 AND NOT EXISTS(SELECT FROM wf.visits v WHERE v.tenant=$1 AND v.ns=$2 AND v.run_id=$3 AND
 (v.state IS DISTINCT FROM r.snapshot->'Visits'->v.id->>'State' OR v.node IS DISTINCT FROM r.snapshot->'Visits'->v.id->>'Node'
 OR v.binding->'Scope' IS DISTINCT FROM r.snapshot->'Visits'->v.id->'Scope'
 OR v.binding->'Ordinal' IS DISTINCT FROM r.snapshot->'Visits'->v.id->'Ordinal'
 OR v.binding->'Input' IS DISTINCT FROM r.snapshot->'Visits'->v.id->'Input'))
 FROM wf.runs r WHERE tenant=$1 AND ns=$2 AND id=$3`, p.Tenant, p.Namespace, run, s.Input, s.Status, len(s.Tasks), len(s.Visits), len(s.Arrivals), evidence, r.live != nil).Scan(&valid)
	if err != nil {
		return "", err
	}
	if !valid {
		return "", ErrEvidence
	}
	resume := s
	var carried []kernel.Undo
	if c.barrier && old.MixedComposition() {
		carried, err = db.transition(ctx, tx, p, run, old).checkedStack(s)
		if err != nil {
			return "", err
		}
		resume.Undo = nil // the store verified every receipt and transfers them atomically below
	}
	// Build the frame under its pinned reader. Only a checked, compatible
	// suffix can replace the digest. Never reinterpret an active loop.
	reader, action := c.plan, cmd.Action
	if cmd.Action == "migrate" && s.Control != nil {
		frame, ok := s.Control.Frames[":"]
		if !ok || len(s.Control.Frames) != 1 || len(frame.Stack) != 0 || !c.plan.AcceptsStart(s.Input) {
			return "", kernel.ErrConflict
		}
		reader, action = old, "continue"
	}
	next, err := (kernel.Reducer{Plan: reader, ID: db.ID}).ContinueAt(resume, run, c.visit, action)
	next.Digest = c.plan.Digest()
	next.Undo = carried
	if err != nil {
		return "", err
	}
	if c.barrier {
		w := db.transition(ctx, tx, p, run, old)
		next.Segment.Barrier, err = w.captureBarrier(s, node, next.Pending)
		if err != nil {
			return "", err
		}
	}
	// A successful compensated call may be cut just before collection.
	// Its child stays on this segment. Register the receipt here exactly
	// once so even cancellation before the successor's first Tick reverses it.
	if c.barrier && node.Compensate != "" {
		v := s.Visits[c.visit]
		var child string
		if node.Kind != "call" || len(next.Segment.Barrier.Results) != 1 {
			return "", ErrEvidence
		}
		if err = tx.QueryRow(ctx, "SELECT child_id FROM wf.children WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 AND ordinal=0 AND generation=0", p.Tenant, p.Namespace, run, c.visit).Scan(&child); err != nil {
			return "", err
		}
		u := kernel.Undo{Visit: v.ID, Handler: node.Compensate, Input: next.Segment.Barrier.Results[0]}
		s.Events = slices.Clip(s.Events)
		s.Undo = append(slices.Clip(s.Undo), u)
		db.event(&s, "COMPENSATION_REGISTERED", Object{"visit": v.ID, "child": child, "handler": u.Handler})
		u.Origin, u.Node, u.Ordinal = run, v.Node, v.Ordinal
		next.Undo = append(next.Undo, u)
	}
	return db.commitCut(ctx, tx, p, c, r.state, s, next)
}

// Split only at a newly opened, solitary checkpoint. No publish or claim
// exists for the next task. Unsupported workflows progress as before.
func (db Store) saveProgress(ctx context.Context, tx pgx.Tx, p Principal, run string, r locked, plan *compiler.Plan, s kernel.State) error {
	normal := func() error { return db.persistTransition(ctx, tx, p, run, r, s) }
	if !db.WorkflowRecovery || db.ContinueAfter < 4 || r.count(s) < db.ContinueAfter || len(s.Events) == 0 || !plan.Segmentable() || s.Digest != plan.Digest() {
		return normal()
	}
	c := cut{run: run, release: r.release, action: "automatic", plan: plan}
	last := s.Events[len(s.Events)-1]
	var task string
	switch {
	case s.Status == "WAITING" && last.Type == "WAIT_OPENED":
		c.visit = s.Pending
	case s.Status == "RUNNING" && last.Type == "TASK_QUEUED":
		task, _ = last.Data["taskId"].(string)
		c.visit = s.Tasks[task].Visit
	default:
		return normal()
	}
	if _, exists := r.state.Visits[c.visit]; exists {
		return normal()
	}
	next, err := (kernel.Reducer{Plan: plan, ID: db.ID}).ContinueAt(s, run, c.visit, c.action)
	if err != nil {
		return normal()
	}
	if ok, e := c.isolated(ctx, tx, p); e != nil {
		return e
	} else if !ok {
		return normal()
	}
	if stop, e := draining(ctx, tx, p, r.release); e != nil {
		return e
	} else if stop {
		return normal()
	}
	// ContinueAt and isolation depend on visits and scoped rows. Only
	// an eligible checkpoint needs the entire ordered ledger for its seal.
	if err := r.prepareCut(ctx, tx, p, run, &s); err != nil {
		return err
	}
	c.live = r.live
	// A missing or inconsistent first event is checkpoint evidence failure.
	// Keep database errors distinct so a transient outage remains retryable.
	first := s.Events[0]
	if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT `+initiatorSQL+` FROM wf.history h
 WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND sequence=1 AND id=$4 AND event_type=$5
 AND event_type IN ('RUN_STARTED','SEGMENT_STARTED') AND payload=$6::jsonb),'')`,
		p.Tenant, p.Namespace, run, first.ID, first.Type, first.Data).Scan(&c.owner); err != nil {
		return err
	}
	if task != "" {
		// The new queue event and dispatch belong exclusively to the successor.
		s.Tasks = maps.Clone(s.Tasks)
		delete(s.Tasks, task)
		s.Events = s.Events[:len(s.Events)-1]
	}
	// A corrupt checkpoint must not cause repeated result delivery. Undo
	// only the tentative transfer, retaining the accepted fact and its fence.
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	defer sp.Rollback(ctx)
	_, err = db.commitCut(ctx, sp, p, c, r.state, s, next)
	if err == ErrEvidence {
		if e := sp.Rollback(ctx); e != nil {
			return e
		}
		s.Pending = c.visit
		blocked := (kernel.Reducer{Plan: plan, ID: db.ID}).Block(s, "MISSING_EVIDENCE")
		return db.persistTransition(ctx, tx, p, run, r, blocked)
	}
	if err != nil {
		return err
	}
	return sp.Commit(ctx)
}

func (db Store) commitCut(ctx context.Context, tx pgx.Tx, p Principal, c cut, old, s, next kernel.State) (string, error) {
	if c.owner == "" {
		return "", ErrEvidence
	}
	id := db.ID()
	var due time.Time
	var correlation string
	if next.Pending != "" && !c.barrier {
		// Signal takes the correlation lock before the run lock. Never wait in
		// the reverse order. A conflicting transfer rolls back in full.
		held := true
		v := s.Visits[c.visit]
		if c.plan.Step(v.Node).Reply != nil {
			// A wait that an outside system answers has no correlation and no
			// case. Its deadline moves to the successor unchanged.
			err := tx.QueryRow(ctx, `SELECT due_at FROM wf.timers WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 AND kind='timeout' AND correlation IS NULL AND NOT cancelled AND fired_at IS NULL FOR UPDATE`, p.Tenant, p.Namespace, c.run, c.visit).Scan(&due)
			if err == pgx.ErrNoRows {
				return "", ErrEvidence
			}
			if err != nil {
				return "", err
			}
		} else if err := db.signalCut(ctx, tx, p, c, s, &due, &correlation, &held); err != nil {
			return "", err
		}
		if !held || !db.now().Before(due) {
			if c.action == "automatic" {
				return "", db.writeDelta(ctx, tx, p, c.run, old, s, c.live)
			}
			return "", kernel.ErrConflict
		}
	}
	closed := s
	closed.Status = "CONTINUED"
	closed.Pending = ""
	closed.Visits = maps.Clone(s.Visits)
	v := closed.Visits[c.visit]
	if v.State != "FAILED" {
		v.State = "CONTINUED"
		closed.Visits[c.visit] = v
	}
	closed.Events = slices.Clip(s.Events)
	budget, err := registry.Digest(next.Segment)
	if err != nil {
		return "", err
	}
	db.event(&closed, "SEGMENT_CLOSED", Object{"budget": budget, "action": c.action, "visit": c.visit, "next": id, "release": next.Digest, "reference": c.reference})
	if err := db.writeDelta(ctx, tx, p, c.run, old, closed, c.live); err != nil {
		return "", err
	}
	if err = verifyCarry(ctx, tx, p, c.run, closed, c.plan); err != nil {
		return "", err
	}
	var digest string
	if c.live != nil {
		f, e := readFrame(ctx, tx, p, c.run, false)
		if e != nil {
			return "", e
		}
		if f.Events != c.live.Count+len(closed.Events)-len(old.Events) || f.last.Type != "SEGMENT_CLOSED" || f.last.Data["next"] != id {
			return "", ErrEvidence
		}
		digest = f.Checkpoint
	} else {
		digest, err = registry.Digest(closed)
	}
	if err != nil {
		return "", err
	}
	if next.Control != nil {
		d, e := registry.Digest(next.Control)
		if e != nil {
			return "", ErrEvidence
		}
		db.event(&next, "SEGMENT_STARTED", Object{"control": d, "previous": c.run, "checkpoint": digest, "initiator": c.owner, "action": c.action, "release": next.Digest, "generation": next.Segment.Number})
	} else {
		db.event(&next, "SEGMENT_STARTED", Object{"previous": c.run, "checkpoint": digest, "initiator": c.owner, "action": c.action, "release": next.Digest, "generation": next.Segment.Number})
	}
	for _, u := range next.Undo {
		db.event(&next, "COMPENSATION_CARRIED", Object{"origin": u.Origin, "visit": u.Visit, "handler": u.Handler})
	}
	if c.barrier {
		if err := db.moveBarrier(ctx, tx, p, c, id, v, &next); err != nil {
			return "", err
		}
	} else if next.Pending != "" {
		tag, e := tx.Exec(ctx, `UPDATE wf.timers SET cancelled=true WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 AND kind='timeout' AND NOT cancelled AND fired_at IS NULL`, p.Tenant, p.Namespace, c.run, c.visit)
		if e != nil {
			return "", e
		}
		if tag.RowsAffected() != 1 {
			return "", ErrEvidence
		}
		_, err = tx.Exec(ctx, `INSERT INTO wf.timers(tenant,ns,id,run_id,visit_id,kind,generation,due_at,correlation) VALUES($1,$2,$3,$4,$5,'timeout',$8,$6,NULLIF($7,''))`, p.Tenant, p.Namespace, db.ID(), id, next.Pending, due, correlation, next.Visits[next.Pending].Ordinal)
		if err != nil {
			return "", err
		}
		db.event(&next, "WAIT_OPENED", Object{"visit": next.Pending, "node": v.Node, "kind": "wait"})
	} else {
		for task, t := range next.Tasks {
			db.event(&next, "TASK_QUEUED", Object{"taskId": task, "node": t.Node})
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO wf.runs(tenant,ns,id,release_id,business_key,input,state,snapshot)
 SELECT tenant,ns,$4,$5,business_key,input,$6,$7 FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3`, p.Tenant, p.Namespace, c.run, id, c.release, next.Status, next)
	if err != nil {
		return "", err
	}
	if err = pinInputs(ctx, tx, p, c.plan, id, c.run, c.owner, next.Input); err != nil {
		return "", err
	}
	if next.Segment.Number == 1 {
		if err = indexRoot(ctx, tx, p, c.run); err != nil {
			return "", err
		}
	}
	tag, err := tx.Exec(ctx, `INSERT INTO wf.chain_position(tenant,ns,root,generation,run_id,previous)
 SELECT tenant,ns,root,generation+1,$4,run_id FROM wf.chain_position
 WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND generation=$5`, p.Tenant, p.Namespace, c.run, id, next.Segment.Number-1)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() != 1 {
		return "", ErrEvidence
	}
	return id, db.persist(ctx, tx, p, id, kernel.State{}, next)
}

// signalCut checks the subscription of a wait on a correlation before its
// run is cut: the timer, the Pack's binding and the case it is matched by.
func (db Store) signalCut(ctx context.Context, tx pgx.Tx, p Principal, c cut, s kernel.State, due *time.Time, correlation *string, held *bool) error {
	err := tx.QueryRow(ctx, `SELECT due_at,correlation,pg_try_advisory_xact_lock(hashtextextended(correlation,0))
 FROM wf.timers WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 AND kind='timeout' AND correlation IS NOT NULL AND NOT cancelled AND fired_at IS NULL FOR UPDATE`, p.Tenant, p.Namespace, c.run, c.visit).Scan(due, correlation, held)
	if err == pgx.ErrNoRows {
		return ErrEvidence
	}
	if err != nil {
		return err
	}
	source, name, ok := db.Pack.SignalBinding()
	v := s.Visits[c.visit]
	caseID, _ := s.Input["caseId"].(string)
	revision, numeric := s.Input["revision"].(float64)
	if !numeric || revision < 1 || revision >= 1<<53 || float64(int64(revision)) != revision {
		return ErrEvidence
	}
	ref, _ := v.Input[name].(string)
	expected, e := correlationKey(p, source, name, caseID, int64(revision), ref)
	if !ok || name != c.plan.Step(v.Node).Correlate || ref == "" || caseID == "" || e != nil || *correlation != expected {
		return ErrEvidence
	}
	return nil
}

// Rebuild carried variables from the previous seal and the last successful
// visit of each node. Ledger rows are authoritative, even on manual retries.
func verifyCarry(ctx context.Context, tx pgx.Tx, p Principal, run string, s kernel.State, plan *compiler.Plan) error {
	outputs := map[string]kernel.Object{}
	if s.Segment != nil {
		prev, e := readFrame(ctx, tx, p, s.Segment.Previous, false)
		if e != nil {
			return e
		}
		if prev.Status != "CONTINUED" || len(s.Events) == 0 || s.Events[0].Type != "SEGMENT_STARTED" || s.Events[0].Data["checkpoint"] != prev.Checkpoint {
			return ErrEvidence
		}
		link := prev.last
		budget, e := registry.Digest(s.Segment)
		if e != nil || link.Type != "SEGMENT_CLOSED" || link.Data["next"] != run || link.Data["budget"] != budget || link.Data["release"] != s.Digest {
			return ErrEvidence
		}
		maps.Copy(outputs, prev.state.Outputs)
	} else if s.Events[0].Type != "RUN_STARTED" {
		return ErrEvidence
	}
	// The caller compared the entire event stream with wf.history.
	// Each collection event commits the output envelope for that visit.
	collected := map[string]string{}
	for _, e := range s.Events {
		if e.Type == "CHILDREN_COLLECTED" {
			visit, _ := e.Data["visit"].(string)
			digest, _ := e.Data["digest"].(string)
			if visit == "" || digest == "" || collected[visit] != "" {
				return ErrEvidence
			}
			collected[visit] = digest
		}
	}
	latest := map[string]int{}
	remaining := make(map[string]kernel.Visit)
	for id, v := range s.Visits {
		if v.State == "SUCCEEDED" {
			remaining[id] = v
			latest[v.Node] = max(latest[v.Node], v.Ordinal)
		}
	}
	rows, err := tx.Query(ctx, `SELECT v.id,v.node,v.ordinal,o.payload,o.digest,f.payload_ref,m.fired_at IS NOT NULL,a.payload,a.digest
 FROM wf.visits v
 LEFT JOIN wf.wait_reply a ON (a.tenant,a.ns,a.run_id,a.visit_id)=(v.tenant,v.ns,v.run_id,v.id)
 LEFT JOIN wf.tasks t ON (t.tenant,t.ns,t.run_id,t.visit_id)=(v.tenant,v.ns,v.run_id,v.id)
 LEFT JOIN wf.outputs o ON (o.tenant,o.ns,o.task_id,o.epoch)=(t.tenant,t.ns,t.id,t.epoch)
 LEFT JOIN wf.signals f ON (f.tenant,f.ns,f.consumed_by)=(v.tenant,v.ns,v.id)
 LEFT JOIN wf.timers m ON (m.tenant,m.ns,m.run_id,m.visit_id)=(v.tenant,v.ns,v.run_id,v.id) AND m.kind='timeout'
 WHERE v.tenant=$1 AND v.ns=$2 AND v.run_id=$3 AND v.state='SUCCEEDED' ORDER BY v.node,v.ordinal,v.id`, p.Tenant, p.Namespace, run)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, node string
		var ordinal int
		var payload, reply Object
		var digest, ref, answer *string
		var timedOut bool
		if err = rows.Scan(&id, &node, &ordinal, &payload, &digest, &ref, &timedOut, &reply, &answer); err != nil {
			return err
		}
		v, ok := remaining[id]
		if !ok || v.Node != node || v.Ordinal != ordinal {
			return ErrEvidence
		}
		delete(remaining, id)
		kind := plan.Step(node).Kind
		switch {
		case answer != nil:
			// The answer of an outside system, as its row recorded it.
			d, e := registry.Digest(reply)
			if kind != "wait" || plan.Step(node).Reply == nil || digest != nil || ref != nil || timedOut || e != nil || *answer != d {
				return ErrEvidence
			}
			outputs[node] = reply
		case kind == "task" && digest != nil && ref == nil && !timedOut:
			d, e := registry.Digest(payload)
			if e != nil || *digest != d {
				return ErrEvidence
			}
			outputs[node] = payload
		case kind == "wait" && ref != nil && !timedOut && digest == nil:
			outputs[node] = Object{"receipt": *ref}
		case kind == "wait" && timedOut && ref == nil && digest == nil:
			outputs[node] = Object{}
		case (kind == "call" || kind == "map") && plan.Step(node).Control && digest == nil && ref == nil && !timedOut:
			if collected[id] == "" {
				return ErrEvidence
			}
			if latest[node] == ordinal {
				d, e := registry.Digest(s.Outputs[node])
				if e != nil || d != collected[id] {
					return ErrEvidence
				}
				outputs[node] = s.Outputs[node]
			}
		case (kind == "join" || control.IsStep(kind)) && digest == nil && ref == nil && !timedOut:
			// Joins release a barrier without producing a variable.
		default:
			return ErrEvidence
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(remaining) != 0 {
		return ErrEvidence
	}
	expected, e := registry.Digest(outputs)
	actual, err := registry.Digest(s.Outputs)
	if e != nil || err != nil || expected != actual {
		return ErrEvidence
	}
	return nil
}
