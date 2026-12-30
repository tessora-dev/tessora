package store

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"

	"filippo.io/edwards25519"
	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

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

func (db Store) verifyStatement(statement, signature string) bool {
	key, err := hex.DecodeString(db.ReconciliationKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return false
	}
	sig, err := hex.DecodeString(signature)
	return err == nil && hex.EncodeToString(sig) == signature && ed25519.Verify(key, []byte(statement), sig)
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

func recordMatches(ctx context.Context, tx pgx.Tx, p Principal, run, ref, sha string) error {
	var match bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.reconciliation_record
 WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND reference=$4 AND evidence_sha256=$5
 AND revoked_at IS NULL FOR SHARE)`, p.Tenant, p.Namespace, run, ref, sha).Scan(&match)
	if err != nil {
		return err
	}
	if !match {
		return ErrDenied
	}
	return nil
}

// The external reconciler signs these exact JSON bytes after checking its
// independent record. Neither the private key nor any receipt is an API input.
type incidentStatement struct {
	KeyID          string `json:"keyId"`
	Protocol       string `json:"protocol"`
	Tenant         string `json:"tenant"`
	Namespace      string `json:"namespace"`
	Run            string `json:"run"`
	Release        string `json:"release"`
	Incident       string `json:"incident"`
	Code           string `json:"code"`
	Revision       int    `json:"revision"`
	Ledger         string `json:"ledgerSHA256"`
	Snapshot       string `json:"snapshotSHA256"`
	Action         string `json:"action"`
	Target         string `json:"target"`
	Proposer       string `json:"proposer"`
	MemberRevision int64  `json:"memberRevision"`
	Reference      string `json:"reference"`
	Evidence       string `json:"evidenceSHA256"`
	Expires        int64  `json:"expires"`
}

func (db Store) prepareIncident(ctx context.Context, tx pgx.Tx, i identity, cmd IncidentCommand, r locked) (string, error) {
	s := r.state
	if s.Status != "INCIDENT" || len(s.Events) == 0 || s.Events[len(s.Events)-1].Type == incidentProposed {
		return "", kernel.ErrConflict
	}
	ledger, err := db.checkIncident(ctx, tx, i.Principal, cmd.Run, r)
	if err != nil {
		return "", err
	}
	if err = recordMatches(ctx, tx, i.Principal, cmd.Run, cmd.Reference, cmd.Evidence); err != nil {
		return "", err
	}
	return db.statement(i, cmd, s, ledger)
}

func (db Store) statement(i identity, cmd IncidentCommand, s kernel.State, ledger string) (string, error) {
	// A waiver consumes its reconciliation reference for that layer.
	// Final closure still requires its own signed statement under 0.13.
	if len(s.Undo) > 0 {
		for _, event := range s.Events {
			if event.Type == "COMPENSATION_WAIVED" && event.Data["reference"] == cmd.Reference {
				return "", ErrDenied
			}
		}
	}
	e, err := opening(s)
	if err != nil {
		return "", err
	}
	code, _ := e.Data["code"].(string)
	if code == "" || e.ID == "" || s.Pending != "" || s.Digest == "" {
		return "", ErrEvidence
	}
	now := db.now().Unix()
	if cmd.Expires <= now || cmd.Expires > now+86400 {
		return "", kernel.ErrConflict
	}
	digest, err := registry.Digest(s)
	if err != nil {
		return "", ErrEvidence
	}
	stmt := incidentStatement{
		Protocol:       "tessora.workflow.incident.v1",
		KeyID:          hash(db.ReconciliationKey),
		Tenant:         i.Tenant,
		Namespace:      i.Namespace,
		Run:            cmd.Run,
		Release:        s.Digest,
		Incident:       e.ID,
		Code:           code,
		Revision:       cmd.Revision,
		Snapshot:       digest,
		Ledger:         ledger,
		Action:         "close_failed",
		Target:         e.ID,
		Proposer:       i.Actor,
		MemberRevision: i.revision,
		Reference:      cmd.Reference,
		Evidence:       cmd.Evidence,
		Expires:        cmd.Expires,
	}
	if n := len(s.Undo); n > 0 {
		stmt.Action = "waive_top"
		stmt.Target = s.Undo[n-1].Visit
		if stmt.Target == "" || forwardVisit(s, s.Undo[n-1]).State != "SUCCEEDED" {
			return "", ErrEvidence
		}
	}
	raw, err := json.Marshal(stmt)
	return string(raw), err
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

func (db Store) decideIncident(ctx context.Context, tx pgx.Tx, i identity, cmd IncidentCommand, r locked, s *kernel.State) error {
	if len(s.Events) < 2 {
		return kernel.ErrConflict
	}
	last := s.Events[len(s.Events)-1]
	if last.Type != incidentProposed || last.Data["proposal"] != cmd.Proposal {
		return kernel.ErrConflict
	}
	proof, _ := last.Data["statement"].(string)
	signature, _ := last.Data["signature"].(string)
	var stmt incidentStatement
	if hash(proof) != cmd.Proposal || json.Unmarshal([]byte(proof), &stmt) != nil {
		return ErrEvidence
	}
	if stmt.Proposer == i.Actor {
		return ErrDenied
	}
	var actor string
	err := tx.QueryRow(ctx, `SELECT actor FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND sequence=$4
 AND id=$5 AND event_type=$6 AND payload=$7`, i.Tenant, i.Namespace, cmd.Run, last.Sequence, last.ID, incidentProposed, last.Data).Scan(&actor)
	if err != nil {
		return err
	}
	if actor != stmt.Proposer {
		return ErrEvidence
	}
	data := Object{"proposal": cmd.Proposal, "reference": stmt.Reference, "target": stmt.Target, "revision": cmd.Revision}
	// An expired assertion or a revoked proposer can still be rejected, so
	// operators can start a fresh review without changing the original facts.
	if cmd.Action == "reject" {
		db.event(s, "INCIDENT_REVIEW_REJECTED", data)
		return nil
	}
	ledger, err := db.checkIncident(ctx, tx, i.Principal, cmd.Run, r)
	if err != nil {
		return err
	}
	if err = recordMatches(ctx, tx, i.Principal, cmd.Run, stmt.Reference, stmt.Evidence); err != nil {
		return err
	}
	var authorized bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.member WHERE tenant=$1 AND ns=$2 AND actor=$3
 AND active AND role='workflow-operator' AND revision=$4 FOR SHARE)`, i.Tenant, i.Namespace, actor, stmt.MemberRevision).Scan(&authorized)
	if err != nil {
		return err
	}
	if !authorized {
		return ErrDenied
	}
	prior := *s
	prior.Events = prior.Events[:len(prior.Events)-1]
	proposer := i
	proposer.Actor = actor
	proposer.revision = stmt.MemberRevision
	original := IncidentCommand{Run: cmd.Run, Revision: cmd.Revision - 1, Reference: stmt.Reference, Evidence: stmt.Evidence, Expires: stmt.Expires}
	expected, err := db.statement(proposer, original, prior, ledger)
	if err != nil {
		return err
	}
	if expected != proof || !db.verifyStatement(proof, signature) {
		return ErrDenied
	}
	if len(s.Undo) > 0 {
		s.Undo = s.Undo[:len(s.Undo)-1]
		db.event(s, "COMPENSATION_WAIVED", data)
	} else {
		s.Status = "FAILED"
		s.AfterUndo = ""
		db.event(s, "INCIDENT_CLOSED_FAILED", data)
	}
	return nil
}
