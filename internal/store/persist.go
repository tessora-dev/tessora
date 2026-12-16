package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/telemetry"
)

// The run snapshot is the reducer's restart image. Append only the delta
// to constrained relational tables in the same transaction.
func (db Store) persist(ctx context.Context, tx pgx.Tx, p Principal, run string, old, s kernel.State) error {
	b := &pgx.Batch{}
	tenant, ns := p.Tenant, p.Namespace
	if old.Digest != "" {
		b.Queue("UPDATE wf.runs SET snapshot=$4,state=$5,revision=revision+1 WHERE tenant=$1 AND ns=$2 AND id=$3", tenant, ns, run, s, s.Status)
	}
	for id, v := range s.Visits {
		prev, exists := old.Visits[id]
		if !exists {
			b.Queue("INSERT INTO wf.visits VALUES($1,$2,$3,$4,'root',$5,$8,$6,$7)", tenant, ns, run, id, v.Node, v.State, v, max(v.Ordinal, 1))
		} else if prev.State != v.State {
			b.Queue("UPDATE wf.visits SET state=$5 WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND id=$4", tenant, ns, run, id, v.State)
		}
	}
	for _, t := range s.Tokens[len(old.Tokens):] {
		b.Queue("INSERT INTO wf.tokens VALUES($1,$2,$3,$4,NULLIF($5,''),$6,$7,$8)", tenant, ns, run, t.ID, t.Source, t.Edge, t.Target, t.Consumed)
	}
	for _, a := range s.Arrivals[len(old.Arrivals):] {
		b.Queue("INSERT INTO wf.arrivals VALUES($1,$2,$3,$4,$5)", tenant, ns, run, a.ForkVisit, a.Label)
	}
	for id, t := range s.Tasks {
		prev, exists := old.Tasks[id]
		if !exists {
			pool := "echo"
			if t.Uses == "text.length@1.0.0" {
				pool = "length"
			}
			if s.Service != "" {
				b.Queue("INSERT INTO wf.tasks(tenant,ns,id,run_id,visit_id,state,pool) VALUES($1,$2,$3,$4,$5,$6,'effect')", tenant, ns, id, run, t.Visit, t.State)
				continue
			}
			dispatch := db.ID()
			b.Queue("INSERT INTO wf.tasks(tenant,ns,id,run_id,visit_id,state,dispatch_id,pool) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", tenant, ns, id, run, t.Visit, t.State, dispatch, pool)
			if t.State == "QUEUED" {
				if err := queue(ctx, b, p, run, id, dispatch, pool, t.Uses, s.Visits[t.Visit].Input); err != nil {
					return err
				}
			}
		} else if prev.State != t.State {
			b.Queue("UPDATE wf.tasks SET state=$4 WHERE tenant=$1 AND ns=$2 AND id=$3", tenant, ns, id, t.State)
		}
	}
	for _, e := range s.Events[len(old.Events):] {
		b.Queue("INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", tenant, ns, run, e.Sequence, e.ID, e.Type, p.Actor, e.Data)
	}
	return tx.SendBatch(ctx, b).Close()
}

func queue(ctx context.Context, b *pgx.Batch, p Principal, run, id, dispatch, pool, uses string, input Object) error {
	envelope := Object{"id": dispatch, "version": 1, "kind": "dispatch", "tenant": p.Tenant, "namespace": p.Namespace, "taskId": id, "executionId": run, "dispatchId": dispatch, "pool": pool, "capability": uses, "input": input}
	raw, err := json.Marshal(envelope)
	if err != nil || len(raw) > 64<<10 {
		return ErrLimit
	}
	h := telemetry.Headers(ctx)
	b.Queue("INSERT INTO wf.outbox(tenant,ns,id,subject,envelope,traceparent,tracestate) VALUES($1,$2,$3,$4,$5,$6,$7)", p.Tenant, p.Namespace, dispatch, "cmd.v1."+p.Tenant+"."+pool+".pure", raw, h.Get("traceparent"), h.Get("tracestate"))
	return nil
}

type locked struct {
	state    kernel.State
	release  string
	revision int
	now      time.Time
}

func lockRun(ctx context.Context, tx pgx.Tx, p Principal, id string) (locked, error) {
	var r locked
	err := tx.QueryRow(ctx, "SELECT snapshot,release_id,revision FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3 FOR UPDATE", p.Tenant, p.Namespace, id).Scan(&r.state, &r.release, &r.revision)
	if err == nil {
		err = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&r.now)
	}
	return r, err
}
func (db Store) event(s *kernel.State, kind string, data Object) {
	s.Events = append(s.Events, kernel.Event{ID: db.ID(), Sequence: len(s.Events) + 1, Type: kind, Data: data})
}
