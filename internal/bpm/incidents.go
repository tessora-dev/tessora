package bpm

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

const incidentProposed = store.ReviewProposed

type IncidentCommand struct {
	Action    string `json:"action"`
	Run       string `json:"run,omitempty"`
	After     string `json:"after,omitempty"`
	Revision  int    `json:"revision,omitempty"`
	Reference string `json:"reference,omitempty"`
	Evidence  string `json:"evidence,omitempty"`
	Expires   int64  `json:"expires,omitempty"`
	Signature string `json:"signature,omitempty"`
	Proposal  string `json:"proposal,omitempty"`
}

// ReviewIncidents exposes only root workflow failures. Native effects have
// their own provider ledger and never enter the generic recovery protocol.
func ReviewIncidents(ctx context.Context, db store.Store, scope store.Principal, c store.Credentials, key string, cmd IncidentCommand) (any, error) {
	if !db.WorkflowRecovery || !store.ValidReconciliationKey(db.ReconciliationKey) {
		return nil, store.ErrHidden
	}
	raw, err := json.Marshal(cmd)
	if err != nil || len(key) == 0 || len(key) > 128 || !registry.Decode("reviewIncidents", raw, &IncidentCommand{}) {
		return nil, kernel.ErrInput
	}
	return db.Access(ctx, scope, c, "reviewIncidents", cmd.Run, func(tx pgx.Tx, i store.Identity) (any, error) {
		p := i.Principal
		if scope.Pool != "" || i.Role != "workflow-operator" {
			return nil, store.ErrDenied
		}
		if err := db.ReviewPolicy(ctx, tx, i.Principal); err != nil {
			return nil, err
		}
		if cmd.Action == "list" {
			return incidentList(ctx, tx, p, cmd.After)
		}
		r, e := store.LockRun(ctx, tx, p, cmd.Run)
		if e != nil {
			return nil, e
		}
		var owner string
		var child bool
		e = tx.QueryRow(ctx, `SELECT `+store.InitiatorSQL+`,EXISTS(SELECT FROM wf.children WHERE tenant=$1 AND ns=$2 AND child_id=$3)
 FROM wf.history h WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND sequence=1`, p.Tenant, p.Namespace, cmd.Run).Scan(&owner, &child)
		if e != nil {
			return nil, e
		}
		if owner == p.Actor || child || r.State().Service != "" || !db.Clock().Before(i.Expiry()) {
			return nil, store.ErrDenied
		}
		if cmd.Action == "inspect" {
			return incidentView(r)
		}
		if cmd.Action == "prepare" {
			if cmd.Revision != r.Revision() {
				return nil, kernel.ErrConflict
			}
			proof, err := prepareIncident(ctx, db, tx, i, cmd, r)
			if err != nil {
				return nil, err
			}
			return store.Object{"statement": proof, "proposal": store.Hash(proof)}, nil
		}
		// Serialize receipt lookup with both the revision check and the event append.
		src, _ := registry.Digest([]string{"reviewIncidents", p.Actor, cmd.Run})
		digest, err := registry.Digest(cmd)
		if err != nil {
			return nil, kernel.ErrInput
		}
		var previous string
		var result json.RawMessage
		e = tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", p.Tenant, p.Namespace, src, key).Scan(&previous, &result)
		if e == nil {
			if digest != previous {
				return nil, store.ErrReused
			}
			return result, nil
		}
		if e != pgx.ErrNoRows {
			return nil, e
		}
		if cmd.Revision != r.Revision() || r.State().Status != "INCIDENT" {
			return nil, kernel.ErrConflict
		}
		s := r.State()
		var proposal string
		switch cmd.Action {
		case "escalate":
			if e = refer(ctx, db, tx, p, cmd.Run, int64(r.Revision()), cmd.Reference, "WORKFLOW_REVIEW"); e != nil {
				return nil, e
			}
			out := store.Object{"action": cmd.Action, "revision": r.Revision(), "status": r.State().Status, "reference": cmd.Reference}
			_, e = tx.Exec(ctx, "INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,$6)", p.Tenant, p.Namespace, src, key, digest, out)
			return out, e
		case "propose":
			proof, err := prepareIncident(ctx, db, tx, i, cmd, r)
			if err != nil {
				return nil, err
			}
			if !verifyStatement(db, proof, cmd.Signature) {
				return nil, store.ErrDenied
			}
			proposal = store.Hash(proof)
			db.Event(&s, incidentProposed, store.Object{"statement": proof, "signature": cmd.Signature, "proposal": proposal})
		case "approve", "reject":
			if err := decideIncident(ctx, db, tx, i, cmd, r, &s); err != nil {
				return nil, err
			}
			proposal = cmd.Proposal
		default:
			return nil, kernel.ErrInput
		}
		if !db.Clock().Before(i.Expiry()) {
			return nil, store.ErrUnauthenticated
		}
		if e = db.Persist(ctx, tx, p, cmd.Run, r.State(), s); e != nil {
			return nil, e
		}
		out := store.Object{"action": cmd.Action, "revision": r.Revision() + 1, "status": s.Status, "proposal": proposal, "remaining": len(s.Undo)}
		_, e = tx.Exec(ctx, "INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,$6)", p.Tenant, p.Namespace, src, key, digest, out)
		return out, e
	})
}

func incidentList(ctx context.Context, tx pgx.Tx, p store.Principal, after string) (store.Object, error) {
	rows, err := tx.Query(ctx, `SELECT r.id,r.revision,coalesce(r.snapshot->'Events'->-1->>'type'=$5,false)
 FROM wf.runs r JOIN wf.history h ON (h.tenant,h.ns,h.run_id)=(r.tenant,r.ns,r.id)
 WHERE r.tenant=$1 AND r.ns=$2 AND r.id>$3 AND h.sequence=1 AND `+store.InitiatorSQL+`<>$4
 AND r.state='INCIDENT' AND r.snapshot->>'Status'='INCIDENT' AND coalesce(r.snapshot->>'Service','')=''
 AND NOT EXISTS(SELECT FROM wf.children c WHERE (c.tenant,c.ns,c.child_id)=(r.tenant,r.ns,r.id))
 ORDER BY r.id LIMIT 51`, p.Tenant, p.Namespace, after, p.Actor, incidentProposed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []store.Object{}
	out := store.Object{}
	for rows.Next() {
		var id string
		var revision int
		var pending bool
		if err = rows.Scan(&id, &revision, &pending); err != nil {
			return nil, err
		}
		if len(items) == 50 {
			out["after"] = items[49]["run"]
			break
		}
		items = append(items, store.Object{"run": id, "revision": revision, "reviewPending": pending})
	}
	out["items"] = items
	return out, rows.Err()
}

func incidentView(r store.Locked) (store.Object, error) {
	s := r.State()
	if s.Status != "INCIDENT" && (len(s.Events) == 0 || s.Events[len(s.Events)-1].Type != "INCIDENT_CLOSED_FAILED") {
		return nil, store.ErrHidden
	}
	event, err := store.Opening(s)
	if err != nil {
		return nil, err
	}
	out := store.Object{"incident": event.ID, "code": event.Data["code"], "revision": r.Revision(), "status": s.Status, "remaining": len(s.Undo)}
	last := s.Events[len(s.Events)-1]
	if last.Type == incidentProposed {
		out["statement"] = last.Data["statement"]
		out["proposal"] = last.Data["proposal"]
	}
	if last.Type == "INCIDENT_CLOSED_FAILED" {
		out["closedByProposal"] = last.Data["proposal"]
	}
	return out, nil
}
