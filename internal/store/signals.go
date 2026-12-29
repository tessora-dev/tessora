package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

type Signal struct {
	EventID, CaseID, Correlation, Reference string
	Revision                                int64
	Payload                                 struct{ Receipt string }
}

func correlationKey(p Principal, source, correlation, id string, rev int64, ref string) (string, error) {
	return registry.Digest([]any{p.Tenant, p.Namespace, source, id, rev, correlation, ref})
}

func correlate(ctx context.Context, tx pgx.Tx, p Principal, source, correlation, id string, rev int64, ref string) (string, error) {
	key, err := correlationKey(p, source, correlation, id, rev, ref)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", key)
	return key, err
}

// Signal accepts only a transport-verified application principal. The event ID
// is also the command key, so different content is quarantined on replay.
func (db Store) Signal(ctx context.Context, p Principal, f Signal) (Object, error) {
	source, correlation, ok := db.Pack.SignalBinding()
	if !ok || p.Pool != "" || p.Actor != source || p.Role != "signal" {
		return nil, ErrDenied
	}
	if f.Correlation != correlation || f.Reference == "" || f.Payload.Receipt == "" || f.Revision < 1 || f.CaseID == "" {
		return nil, kernel.ErrInput
	}
	return command(ctx, db, p, "signal", "", f.EventID, f, func(tx pgx.Tx) (Object, error) {
		key, err := correlate(ctx, tx, p, source, correlation, f.CaseID, f.Revision, f.Reference)
		if err != nil {
			return nil, err
		}
		digest, err := registry.Digest(f)
		if err != nil {
			return nil, err
		}
		now := db.now()
		_, err = tx.Exec(ctx, `INSERT INTO wf.signals VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,NULL)`, p.Tenant, p.Namespace, p.Actor, f.EventID, f.CaseID, f.Revision, key, f.Reference, f.Payload.Receipt, digest, now, now.Add(45*24*time.Hour))
		if err != nil {
			return nil, err
		}
		receipt := Object{"id": f.EventID}
		var run, visit string
		err = tx.QueryRow(ctx, `SELECT run_id,visit_id FROM wf.timers WHERE tenant=$1 AND ns=$2 AND correlation=$3 AND NOT cancelled AND fired_at IS NULL AND due_at>$4`, p.Tenant, p.Namespace, key, now).Scan(&run, &visit)
		if err == pgx.ErrNoRows {
			return receipt, nil
		}
		if err != nil {
			return nil, err
		}
		r, err := lockState(ctx, tx, p, run, execution)
		if err != nil {
			return nil, err
		}
		if !r.state.Waiting(visit) {
			return receipt, nil
		}
		if err = db.checkWindow(ctx, tx, p, run); err == ErrStale {
			return receipt, nil
		} else if err != nil {
			return nil, err
		}
		r.state.Pending = visit
		plan, err := db.loadPlan(ctx, tx, p, r.release)
		if err != nil {
			return nil, err
		}
		w := db.transition(ctx, tx, p, run, plan)
		next, err := w.consume(r.state, key)
		if err != nil {
			return nil, err
		}
		return receipt, db.saveProgress(ctx, tx, p, run, r, plan, next)
	})
}

func (w transition) subscribe(s kernel.State, n compiler.Node, v kernel.Visit, id string, rev int64) (kernel.State, error) {
	source, correlation, ok := w.Pack.SignalBinding()
	ref, _ := v.Input[correlation].(string)
	if !ok || n.Correlate != correlation || ref == "" {
		return w.reducer.Block(s, "INVALID_SCHEMA"), nil
	}
	key, err := correlate(w.ctx, w.tx, w.p, source, correlation, id, rev, ref)
	if err != nil {
		return s, err
	}
	var exists bool
	err = w.tx.QueryRow(w.ctx, "SELECT EXISTS(SELECT 1 FROM wf.timers WHERE tenant=$1 AND ns=$2 AND correlation=$3 AND NOT cancelled AND fired_at IS NULL)", w.p.Tenant, w.p.Namespace, key).Scan(&exists)
	if err != nil {
		return s, err
	}
	if exists {
		return w.reducer.Block(s, "AMBIGUOUS_WAIT"), nil
	}
	if err = w.timer(v, "timeout", n.Timeout(), key); err != nil {
		return s, err
	}
	return w.consume(s, key)
}

// The run lock serializes this scan with Signal. A fact delivered while
// draining is eligible by receipt time even if resume follows the deadline.
func (w transition) resumeSignals(s kernel.State) (kernel.State, error) {
	rows, err := w.tx.Query(w.ctx, `SELECT visit_id,correlation FROM wf.timers WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND correlation IS NOT NULL AND fired_at IS NULL AND NOT cancelled ORDER BY visit_id`, w.p.Tenant, w.p.Namespace, w.run)
	if err != nil {
		return s, err
	}
	type subscription struct{ Visit, Key string }
	slots, err := pgx.CollectRows(rows, pgx.RowToStructByPos[subscription])
	if err != nil {
		return s, err
	}
	for _, slot := range slots {
		if !s.Waiting(slot.Visit) {
			continue
		}
		s.Pending = slot.Visit
		s, err = w.consume(s, slot.Key)
		if err != nil {
			return s, err
		}
	}
	s.Settle()
	return s, nil
}

func (w transition) consume(s kernel.State, key string) (kernel.State, error) {
	source, _, ok := w.Pack.SignalBinding()
	if !ok {
		return s, ErrDenied
	}
	var ref, id string
	err := w.tx.QueryRow(w.ctx, `UPDATE wf.signals SET consumed_by=$4 WHERE tenant=$1 AND ns=$2 AND source=$6 AND message_id=(
 SELECT f.message_id FROM wf.signals f JOIN wf.case_record c ON (f.tenant,f.ns,f.case_id,f.revision)=(c.tenant,c.ns,c.id,c.revision)
 WHERE f.tenant=$1 AND f.ns=$2 AND f.source=$6 AND f.correlation=$3 AND f.consumed_by IS NULL AND f.expires_at>$5 AND c.status='ACTIVE'
 AND EXISTS(SELECT 1 FROM wf.timers t WHERE t.tenant=$1 AND t.ns=$2 AND t.run_id=$7 AND t.visit_id=$4
 AND t.correlation=$3 AND NOT t.cancelled AND t.fired_at IS NULL AND f.received_at<t.due_at)
 ORDER BY f.received_at,f.message_id LIMIT 1 FOR SHARE OF c) RETURNING message_id,payload_ref`, w.p.Tenant, w.p.Namespace, key, s.Pending, w.reducer.Now, source, w.run).Scan(&id, &ref)
	if err == pgx.ErrNoRows {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	w.event(&s, "SIGNAL_CONSUMED", Object{"eventId": id, "visit": s.Pending})
	return w.resume(s, "received", Object{"receipt": ref})
}
