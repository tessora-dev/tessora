package store

import (
	"example.com/tessora/internal/erp"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

// Native effect tasks have no worker dispatch. The case service alone owns
// submission, reconciliation and compensation. History contains references.
func (w *purchaseTx) newEffectTask(in erp.Intent) (string, error) {
	t, n := w.p.Tenant, w.p.Namespace
	uses := map[string]string{"order": "erp.order@1.0.0", "pay": "erp.pay@1.0.0", "cancel": "procurement.compensate@1.0.0", "release": "budget.release@1.0.0"}[in.Kind]
	graph := Object{"kind": "NativeService", "namespace": n, "uses": uses, "provider": "fixture"}
	digest, err := registry.Digest(graph)
	if err != nil {
		return "", err
	}
	_, err = w.tx.Exec(w.ctx, "INSERT INTO wf.releases VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING", t, n, w.ID(), digest, graph, Object{uses: digest})
	if err != nil {
		return "", err
	}
	run, visit, task := w.ID(), w.ID(), w.ID()
	input := Object{"caseId": w.id, "operationKey": in.Key, "digest": in.Digest}
	state := kernel.State{Service: uses, Digest: digest, Status: "WAITING", Input: input, Pending: visit,
		Visits: map[string]kernel.Visit{visit: {ID: visit, Node: in.Kind, Ordinal: 1, State: "PREPARED", Input: input}},
		Tasks:  map[string]kernel.Task{task: {Node: in.Kind, Visit: visit, Uses: uses, State: "PREPARED"}}}
	w.event(&state, "RUN_STARTED", Object{"service": uses})
	w.event(&state, "EFFECT_PREPARED", Object{"taskId": task, "digest": in.Digest})
	_, err = w.tx.Exec(w.ctx, `INSERT INTO wf.runs(tenant,ns,id,release_id,business_key,input,state,snapshot)
 SELECT tenant,ns,$4,id,$5,$6,'WAITING',$7 FROM wf.releases WHERE tenant=$1 AND ns=$2 AND digest=$3`, t, n, digest, run, in.Key, input, state)
	if err != nil {
		return "", err
	}
	return task, w.persist(w.ctx, w.tx, w.p, run, kernel.State{}, state)
}

func (w *purchaseTx) track(key, status, receipt string) error {
	var run, task string
	err := w.tx.QueryRow(w.ctx, `SELECT t.run_id,t.id FROM wf.effects e JOIN wf.tasks t ON
 (t.tenant,t.ns,t.id)=(e.tenant,e.ns,e.task_id) WHERE e.tenant=$1 AND e.ns=$2 AND e.operation_key=$3 AND e.case_id=$4`, w.p.Tenant, w.p.Namespace, key, w.id).Scan(&run, &task)
	if err != nil {
		return err
	}
	r, err := lockRun(w.ctx, w.tx, w.p, run)
	if err != nil {
		return err
	}
	s := r.state
	t := s.Tasks[task]
	v := s.Visits[t.Visit]
	if s.Service == "" || s.Pending != v.ID || t.State == "SUCCEEDED" {
		return kernel.ErrConflict
	}
	w.event(&s, "EFFECT_"+status, Object{"taskId": task})
	s.Status = "INCIDENT"
	switch status {
	case "CONFIRMED":
		s.Status = "COMPLETED"
		s.Pending = ""
		status = "SUCCEEDED"
		s.Summary = Object{}
		if receipt != "" {
			port := "receipt"
			if t.Node == "order" {
				port = "poId"
			}
			s.Summary[port] = receipt
		}
		w.event(&s, "RUN_COMPLETED", Object{"output": s.Summary, "outcome": s.Status})
	case "CANCELLED":
		s.Status = status
		s.Pending = ""
		w.event(&s, "RUN_CANCELLED", kernel.Object{})
	case "PREPARED":
		s.Status = "WAITING"
	}
	t.State = status
	v.State = status
	s.Tasks = map[string]kernel.Task{task: t}
	s.Visits = map[string]kernel.Visit{v.ID: v}
	return w.persist(w.ctx, w.tx, w.p, run, r.state, s)
}
