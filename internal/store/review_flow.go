package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
)

// Use the same durable review reducer, timers, authority checks and claim
// rules as other human work. Only a committed complete intake can start it.
func (db Store) reviewFlow(ctx context.Context, tx pgx.Tx, p Principal, id string, version int64, graph Object) error {
	raw, err := json.Marshal(graph)
	if err != nil {
		return err
	}
	plan, err := db.Pack.Compile(raw)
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
	if err = indexRoot(ctx, tx, p, run); err != nil {
		return err
	}
	return db.persist(ctx, tx, p, run, kernel.State{}, s)
}
