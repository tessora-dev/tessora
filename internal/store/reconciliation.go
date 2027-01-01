package store

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"

	"filippo.io/edwards25519"
	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
)

// What the core itself needs to know about an incident and about the scope's
// review policy. The review by two people is a module, internal/bpm.

// reviewProposed is the event of a pending review by two people. The core
// refuses a waiver by one operator on a run that has one.
const reviewProposed = "INCIDENT_REVIEW_PROPOSED"

func ValidReconciliationKey(s string) bool {
	if len(s) != 2*ed25519.PublicKeySize {
		return false
	}
	b, err := hex.DecodeString(s)
	if err != nil || hex.EncodeToString(b) != s {
		return false
	}
	point, err := new(edwards25519.Point).SetBytes(b)
	return err == nil && bytes.Equal(point.Bytes(), b) && new(edwards25519.Point).MultByCofactor(point).Equal(edwards25519.NewIdentityPoint()) == 0
}

// Use the database as the scope-wide opt-in, including on a host with
// missing configuration. Hold the row against rotation until commit.
func (db Store) reviewPolicy(ctx context.Context, tx pgx.Tx, p Principal) error {
	var key string
	err := tx.QueryRow(ctx, "SELECT public_key FROM wf.incident_policy WHERE tenant=$1 AND ns=$2 FOR SHARE", p.Tenant, p.Namespace).Scan(&key)
	if err != nil && err != pgx.ErrNoRows {
		return err
	}
	if key != db.ReconciliationKey {
		return ErrDenied
	}
	return nil
}

func (db Store) CheckReviewPolicy(ctx context.Context, p Principal) error {
	// This check runs before first pack adoption. It reads only the scoped
	// deployment policy and must not require a previously active reader.
	if !p.Valid() || p.Pool != "" {
		return ErrDenied
	}
	return pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('wf.tenant',$1,true),set_config('wf.ns',$2,true)", p.Tenant, p.Namespace); err != nil {
			return err
		}
		return db.reviewPolicy(ctx, tx, p)
	})
}

func opening(s kernel.State) (kernel.Event, error) {
	for j := len(s.Events) - 1; j >= 0; j-- {
		if s.Events[j].Type == "INCIDENT_OPENED" {
			return s.Events[j], nil
		}
	}
	return kernel.Event{}, ErrEvidence
}

// Compare the persisted snapshot with append-only event rows. Refuse
// active descendants and every native effect, even under a failed parent.
func (db Store) checkIncident(ctx context.Context, tx pgx.Tx, p Principal, run string, r locked) (string, error) {
	event, e := opening(r.state)
	if e != nil {
		return "", e
	}
	var valid bool
	var ledger string
	err := tx.QueryRow(ctx, `WITH RECURSIVE tree(id) AS (
 SELECT $3::text UNION SELECT c.child_id FROM wf.children c JOIN tree ON c.run_id=tree.id
 WHERE c.tenant=$1 AND c.ns=$2),
 work AS (
 SELECT t.*,a.disposition FROM tree JOIN wf.tasks t ON tree.id=t.run_id
 LEFT JOIN wf.attempts a ON (a.tenant,a.ns,a.task_id,a.epoch)=(t.tenant,t.ns,t.id,t.epoch)
 WHERE t.tenant=$1 AND t.ns=$2),
 facts AS (
 SELECT jsonb_build_array('child',c.run_id,c.visit_id,c.ordinal,c.generation,c.child_id,x.release_id,x.revision,x.state,
 encode(sha256(convert_to(x.snapshot::text,'UTF8')),'hex')) AS fact
 FROM tree JOIN wf.children c ON c.run_id=tree.id JOIN wf.runs x
 ON (x.tenant,x.ns,x.id)=(c.tenant,c.ns,c.child_id) WHERE c.tenant=$1 AND c.ns=$2
 UNION ALL
 SELECT jsonb_build_array('task',w.run_id,w.id,w.visit_id,w.pool,w.state,w.epoch,
 a.epoch,a.id,a.disposition,o.digest)
 FROM work w LEFT JOIN wf.attempts a ON (a.tenant,a.ns,a.task_id)=(w.tenant,w.ns,w.id)
 LEFT JOIN wf.outputs o ON (o.tenant,o.ns,o.task_id,o.epoch)=(a.tenant,a.ns,a.task_id,a.epoch))
 SELECT EXISTS(SELECT FROM wf.runs r JOIN wf.releases l ON
 (l.tenant,l.ns,l.id)=(r.tenant,r.ns,r.release_id)
 WHERE r.tenant=$1 AND r.ns=$2 AND r.id=$3 AND r.state='INCIDENT' AND l.digest=$4)
 AND NOT EXISTS(SELECT FROM tree JOIN wf.runs x USING(id) WHERE x.tenant=$1 AND x.ns=$2
 AND (x.state NOT IN ('INCIDENT','FAILED','REJECTED','CANCELLED','COMPLETED')
 OR coalesce(x.snapshot->>'Service','')<>'' OR x.snapshot->>'Status' IS DISTINCT FROM x.state))
 AND NOT EXISTS(SELECT FROM tree JOIN wf.timers t ON t.run_id=tree.id WHERE t.tenant=$1 AND t.ns=$2 AND NOT t.cancelled AND t.fired_at IS NULL)
 AND NOT EXISTS(SELECT FROM tree JOIN wf.human_task h ON h.run_id=tree.id WHERE h.tenant=$1 AND h.ns=$2 AND h.status IN ('PENDING','CLAIMED'))
 AND NOT EXISTS(SELECT FROM work t WHERE t.state NOT IN ('SUCCEEDED','FAILED','CANCELLED')
 OR NOT (t.pool=ANY($9::text[])) OR (t.epoch>0 AND t.disposition IS NULL)
 OR EXISTS(SELECT FROM wf.effects ef WHERE (ef.tenant,ef.ns,ef.task_id)=(t.tenant,t.ns,t.id)))
 AND ($7::text NOT IN ('TASK_FAILED','UNKNOWN_OUTCOME') OR EXISTS(
 SELECT FROM work w WHERE w.run_id=$3 AND w.id=$8 AND w.state='FAILED'
 AND w.disposition=CASE $7 WHEN 'TASK_FAILED' THEN 'failure' ELSE 'unknown' END))
 AND NOT EXISTS(SELECT FROM tree JOIN wf.runs x USING(id) WHERE x.tenant=$1 AND x.ns=$2 AND tree.id<>$3 AND
 (x.snapshot->'Events' IS DISTINCT FROM (SELECT jsonb_agg(jsonb_build_object('sequence',h.sequence,'type',h.event_type,'id',h.id,'data',h.payload) ORDER BY h.sequence)
 FROM wf.history h WHERE (h.tenant,h.ns,h.run_id)=(x.tenant,x.ns,x.id))))
 AND (SELECT count(*) FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3)=$5
 AND NOT EXISTS(SELECT FROM jsonb_array_elements($6::jsonb) WITH ORDINALITY e(data,n)
 LEFT JOIN wf.history h ON h.tenant=$1 AND h.ns=$2 AND h.run_id=$3 AND h.sequence=e.n
 WHERE h.id IS DISTINCT FROM e.data->>'id' OR h.sequence IS DISTINCT FROM (e.data->>'sequence')::bigint
 OR h.event_type IS DISTINCT FROM e.data->>'type' OR h.payload IS DISTINCT FROM e.data->'data'),
 (SELECT encode(sha256(convert_to(coalesce(jsonb_agg(fact ORDER BY fact)::text,'[]'),'UTF8')),'hex') FROM facts)`,
		p.Tenant, p.Namespace, run, r.state.Digest, len(r.state.Events), r.state.Events, event.Data["code"], event.Data["taskId"], db.Pack.Pools()).Scan(&valid, &ledger)
	if err != nil {
		return "", err
	}
	if !valid {
		return "", ErrEvidence
	}
	// Carried entries refer to visits on earlier segments. Bind each
	// pending waiver to the original settled receipt again on approval.
	if r.state.Segment != nil && len(r.state.Undo) > 0 {
		plan, e := db.readPlan(ctx, tx, p, r.release, r.state.Digest)
		if e != nil {
			return "", e
		}
		if _, e = db.transition(ctx, tx, p, run, plan).checkedStack(r.state); e != nil {
			return "", e
		}
	}
	return ledger, nil
}
