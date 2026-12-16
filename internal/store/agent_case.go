package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

// Use the same durable review reducer, timers, authority checks and claim
// rules as other human work. Only a committed complete intake can start it.
func (db Store) reviewFlow(ctx context.Context, tx pgx.Tx, p Principal, id string, version int64) error {
	graph := Object{"apiVersion": "wf/v1", "kind": "Workflow", "namespace": p.Namespace, "name": "intake", "version": "1.0.0", "start": "manager", "nodes": []Object{
		{"id": "manager", "kind": "human", "assign": "managerOfRequester", "edges": Object{"approve": "buyer", "reject": "rejected"}, "bind": Object{"amount": "3000000", "currency": "TWD"}},
		{"id": "buyer", "kind": "human", "assign": "procurementGroup", "edges": Object{"approve": "done", "reject": "rejected"}, "bind": Object{"amount": "3000000", "currency": "TWD"}},
		{"id": "done", "kind": "end", "edges": Object{}, "outcome": "COMPLETED"},
		{"id": "rejected", "kind": "end", "edges": Object{}, "outcome": "REJECTED"},
	}}
	raw, err := json.Marshal(graph)
	if err != nil {
		return err
	}
	plan, err := compiler.Compile(raw)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO wf.releases VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING", p.Tenant, p.Namespace, db.ID(), plan.Digest(), plan.Graph(), plan.Lock())
	if err != nil {
		return err
	}
	var release string
	if err = tx.QueryRow(ctx, "SELECT id FROM wf.releases WHERE tenant=$1 AND ns=$2 AND digest=$3", p.Tenant, p.Namespace, plan.Digest()).Scan(&release); err != nil {
		return err
	}
	if err = activeRelease(ctx, tx, p, release); err != nil {
		return err
	}
	run := db.ID()
	w := db.transition(ctx, tx, p, run, plan)
	s, err := w.reducer.Start(Object{"caseId": id, "revision": float64(version)})
	if err != nil {
		return err
	}
	s, err = w.enter(s)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wf.runs(tenant,ns,id,release_id,business_key,input,state,snapshot)
 SELECT tenant,ns,$4,id,$5,$6,$7,$8 FROM wf.releases WHERE tenant=$1 AND ns=$2 AND digest=$3`, p.Tenant, p.Namespace, plan.Digest(), run, id, s.Input, s.Status, s)
	if err != nil {
		return err
	}
	return db.persist(ctx, tx, p, run, kernel.State{}, s)
}

type agentEvidence struct {
	Intake, Comparison, ReportDigest, SealedDigest, NotesDigest string
}

func (w *purchaseTx) inspect(i identity, notes, sealed string) error {
	if !w.Agents || i.Role != "buyer" || w.State != "DRAFT" {
		return ErrDenied
	}
	tag, err := w.tx.Exec(w.ctx, `INSERT INTO wf.assessment SELECT tenant,ns,id,$5,$6,projection_ref,$7,$8 FROM wf.agent_turn
 WHERE tenant=$1 AND ns=$2 AND case_id=$3 AND version=$4 AND assigned_buyer=$5 AND capability=$9 AND manifest=$10 AND projection_ref=$11 AND state IN ('model','tool','DONE')
 ON CONFLICT DO NOTHING`, i.Tenant, i.Namespace, w.id, w.head, i.Actor, i.ref, notes, w.now(), compare, registry.AgentDigest, sealed)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return kernel.ErrConflict
	}
	return nil
}

// Both branches must cover the very same frozen offer list. Never take
// the model's selection as approval, price or payee authority.
func (w *purchaseTx) agentProof(bids any) (*agentEvidence, error) {
	if !w.Agents && w.purchase.Evidence.Agent == nil {
		var required bool
		err := w.tx.QueryRow(w.ctx, "SELECT EXISTS(SELECT FROM wf.agent_turn WHERE tenant=$1 AND ns=$2 AND case_id=$3)", w.p.Tenant, w.p.Namespace, w.id).Scan(&required)
		if err != nil {
			return nil, err
		}
		if required {
			return nil, ErrDenied
		}
		return nil, nil
	}
	var a agentEvidence
	var notes, child string
	err := w.tx.QueryRow(w.ctx, `SELECT r.id,c.id,b.digest,c.projection_ref,m.notes,b.child_id FROM wf.agent_turn r
 JOIN wf.agent_turn c USING(tenant,ns,case_id,version)
 JOIN wf.agent_report b ON (c.tenant,c.ns,c.id,c.child_id)=(b.tenant,b.ns,b.turn_id,b.child_id)
 JOIN wf.assessment m ON (c.tenant,c.ns,c.id,c.projection_ref,c.assigned_buyer)=(m.tenant,m.ns,m.turn_id,m.digest,m.actor)
 WHERE r.tenant=$1 AND r.ns=$2 AND r.case_id=$3 AND r.version=$4 AND r.capability=$5 AND c.capability=$6 AND c.assigned_buyer=$7
 AND r.manifest=$8 AND c.manifest=$8 AND r.state='DONE' AND c.state='DONE'`, w.p.Tenant, w.p.Namespace, w.id, w.head, review, compare, w.purchase.Evidence.Buyer, registry.AgentDigest).Scan(&a.Intake, &a.Comparison, &a.ReportDigest, &a.SealedDigest, &notes, &child)
	if err == pgx.ErrNoRows {
		return nil, kernel.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if w.Objects == nil {
		return nil, ErrStorage
	}
	raw, err := w.Objects.Read(w.ctx, reportKey(w.p, child))
	if err != nil || hash(string(raw)) != a.ReportDigest {
		return nil, ErrEvidence
	}
	if bids != nil {
		digest, err := registry.Digest(Object{"bids": bids})
		if err != nil || digest != a.SealedDigest {
			return nil, ErrEvidence
		}
	}
	a.NotesDigest = hash(notes)
	return &a, nil
}
