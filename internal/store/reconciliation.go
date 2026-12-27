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

// The external reconciler signs these exact JSON bytes after checking its
// independent record. Neither the private key nor any receipt is an API input.
type incidentStatement struct {
	Protocol       string `json:"protocol"`
	Tenant         string `json:"tenant"`
	Namespace      string `json:"namespace"`
	Run            string `json:"run"`
	Release        string `json:"release"`
	Incident       string `json:"incident"`
	Code           string `json:"code"`
	Revision       int    `json:"revision"`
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
	if err := checkIncident(ctx, tx, i.Principal, cmd.Run, r); err != nil {
		return "", err
	}
	return db.statement(i, cmd, s)
}

func (db Store) statement(i identity, cmd IncidentCommand, s kernel.State) (string, error) {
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
	stmt := incidentStatement{Protocol: "tessora.workflow.incident.v1", Tenant: i.Tenant, Namespace: i.Namespace, Run: cmd.Run, Release: s.Digest, Incident: e.ID, Code: code, Revision: cmd.Revision, Snapshot: digest, Action: "close_failed", Target: e.ID, Proposer: i.Actor, MemberRevision: i.revision, Reference: cmd.Reference, Evidence: cmd.Evidence, Expires: cmd.Expires}
	if n := len(s.Undo); n > 0 {
		stmt.Action = "waive_top"
		stmt.Target = s.Undo[n-1].Visit
		if stmt.Target == "" || s.Visits[stmt.Target].State != "SUCCEEDED" {
			return "", ErrEvidence
		}
	}
	raw, err := json.Marshal(stmt)
	return string(raw), err
}

// Compare the persisted snapshot with append-only event rows. Refuse
// active descendants and every native effect, even under a failed parent.
func checkIncident(ctx context.Context, tx pgx.Tx, p Principal, run string, r locked) error {
	var valid bool
	err := tx.QueryRow(ctx, `WITH RECURSIVE tree(id) AS (
 SELECT $3::text UNION SELECT c.child_id FROM wf.children c JOIN tree ON c.run_id=tree.id
 WHERE c.tenant=$1 AND c.ns=$2)
 SELECT EXISTS(SELECT FROM wf.runs r JOIN wf.releases l ON
 (l.tenant,l.ns,l.id)=(r.tenant,r.ns,r.release_id)
 WHERE r.tenant=$1 AND r.ns=$2 AND r.id=$3 AND r.state='INCIDENT' AND l.digest=$4)
 AND NOT EXISTS(SELECT FROM tree JOIN wf.runs x USING(id) WHERE x.tenant=$1 AND x.ns=$2
 AND (x.state NOT IN ('INCIDENT','FAILED','REJECTED','CANCELLED','COMPLETED')
 OR coalesce(x.snapshot->>'Service','')<>'' OR x.snapshot->>'Status' IS DISTINCT FROM x.state))
 AND NOT EXISTS(SELECT FROM tree JOIN wf.tasks t ON tree.id=t.run_id
 WHERE t.tenant=$1 AND t.ns=$2 AND (t.state IN ('QUEUED','RUNNING') OR t.pool='effect'
 OR EXISTS(SELECT FROM wf.effects ef WHERE (ef.tenant,ef.ns,ef.task_id)=(t.tenant,t.ns,t.id))))
 AND (SELECT count(*) FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3)=$5
 AND NOT EXISTS(SELECT FROM jsonb_array_elements($6::jsonb) WITH ORDINALITY e(data,n)
 LEFT JOIN wf.history h ON h.tenant=$1 AND h.ns=$2 AND h.run_id=$3 AND h.sequence=e.n
 WHERE h.id IS DISTINCT FROM e.data->>'id' OR h.sequence IS DISTINCT FROM (e.data->>'sequence')::bigint
 OR h.event_type IS DISTINCT FROM e.data->>'type' OR h.payload IS DISTINCT FROM e.data->'data')`,
		p.Tenant, p.Namespace, run, r.state.Digest, len(r.state.Events), r.state.Events).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return ErrEvidence
	}
	return nil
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
	if err := checkIncident(ctx, tx, i.Principal, cmd.Run, r); err != nil {
		return err
	}
	var actor string
	err := tx.QueryRow(ctx, `SELECT actor FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND sequence=$4`, i.Tenant, i.Namespace, cmd.Run, last.Sequence).Scan(&actor)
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
	expected, err := db.statement(proposer, original, prior)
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
