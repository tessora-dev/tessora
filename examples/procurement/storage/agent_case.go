package storage

import (
	"crypto/sha256"
	"example.com/tessora/examples/procurement"
	"example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"fmt"
	"github.com/jackc/pgx/v5"
)

type agentEvidence = procurement.AgentEvidence

func (w *purchaseTx) inspect(i store.Subject, notes, sealed string) error {
	if !w.AgentsEnabled() || i.Role != "buyer" || w.State != "DRAFT" {
		return store.ErrDenied
	}
	digest, err := w.Pack().AgentDigest()
	if err != nil || digest != pack.AgentDigest {
		return store.ErrDenied
	}
	tag, err := w.tx.Exec(w.ctx, `INSERT INTO wf.assessment SELECT tenant,ns,id,$5,$6,projection_ref,$7,$8 FROM wf.agent_turn
 WHERE tenant=$1 AND ns=$2 AND case_id=$3 AND version=$4 AND assigned_buyer=$5 AND capability=$9 AND manifest=$10 AND projection_ref=$11 AND state IN ('model','tool','DONE')
 ON CONFLICT DO NOTHING`, i.Tenant, i.Namespace, w.id, w.head, i.Actor, i.SessionRef, notes, w.Now(), procurement.Compare, digest, sealed)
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
	if !w.AgentsEnabled() && w.purchase.Evidence.Agent == nil {
		var required bool
		err := w.tx.QueryRow(w.ctx, "SELECT EXISTS(SELECT FROM wf.agent_turn WHERE tenant=$1 AND ns=$2 AND case_id=$3)", w.p.Tenant, w.p.Namespace, w.id).Scan(&required)
		if err != nil {
			return nil, err
		}
		if required {
			return nil, store.ErrDenied
		}
		return nil, nil
	}
	digest, err := w.Pack().AgentDigest()
	if err != nil || digest != pack.AgentDigest {
		return nil, store.ErrDenied
	}
	var a agentEvidence
	var notes, child string
	err = w.tx.QueryRow(w.ctx, `SELECT r.id,c.id,b.digest,c.projection_ref,m.notes,b.child_id FROM wf.agent_turn r
 JOIN wf.agent_turn c USING(tenant,ns,case_id,version)
 JOIN wf.agent_report b ON (c.tenant,c.ns,c.id,c.child_id)=(b.tenant,b.ns,b.turn_id,b.child_id)
 JOIN wf.assessment m ON (c.tenant,c.ns,c.id,c.projection_ref,c.assigned_buyer)=(m.tenant,m.ns,m.turn_id,m.digest,m.actor)
 WHERE r.tenant=$1 AND r.ns=$2 AND r.case_id=$3 AND r.version=$4 AND r.capability=$5 AND c.capability=$6 AND c.assigned_buyer=$7
 AND r.manifest=$8 AND c.manifest=$8 AND r.state='DONE' AND c.state='DONE'`, w.p.Tenant, w.p.Namespace, w.id, w.head, procurement.Review, procurement.Compare, w.purchase.Evidence.Buyer, digest).Scan(&a.Intake, &a.Comparison, &a.ReportDigest, &a.SealedDigest, &notes, &child)
	if err == pgx.ErrNoRows {
		return nil, kernel.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if err = w.CheckReport(w.ctx, child, a.ReportDigest); err != nil {
		return nil, err
	}
	if bids != nil {
		digest, err := registry.Digest(store.Object{"bids": bids})
		if err != nil || digest != a.SealedDigest {
			return nil, store.ErrEvidence
		}
	}
	a.NotesDigest = fmt.Sprintf("%x", sha256.Sum256([]byte(notes)))
	return &a, nil
}
