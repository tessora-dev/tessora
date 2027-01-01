package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

// WaitReply is an outside system's answer to one waiting visit.
type WaitReply struct {
	Visit, Outcome string
	Output         Object
}

// ReplyWait is the one entry by which an outside system answers a wait that
// a flow declared with `reply` (ADR 008, section 8). The transport verified
// the principal. A request names no actor and no role.
//
// The answer is authorized on its own terms: the flow names the roles that
// may answer this node and the outcomes each may answer with, the visit must
// be the one that waits now, and the data must fit the node's declared
// output. Of an answer, the deadline, a cancellation and a second answer, the
// first to take the run's lock settles the visit and the others get a
// conflict. An answer at or after the deadline loses even when the timer has
// not fired yet. A repeat with the same key and content gets the first
// answer's receipt.
func (db Store) ReplyWait(ctx context.Context, p Principal, key, run string, f WaitReply) (Run, error) {
	if p.Pool != "" || p.Role == "" {
		return Run{}, ErrDenied
	}
	if f.Output == nil {
		f.Output = Object{}
	}
	raw, err := json.Marshal(f.Output)
	if f.Visit == "" || f.Outcome == "" || err != nil {
		return Run{}, kernel.ErrInput
	}
	if len(raw) > 32<<10 {
		return Run{}, ErrLimit
	}
	return command(ctx, db, p, "reply", run, key, f, func(tx pgx.Tx) (Run, error) {
		r, err := lockState(ctx, tx, p, run, execution)
		if err == pgx.ErrNoRows {
			return Run{}, ErrHidden
		}
		if err != nil {
			return Run{}, err
		}
		plan, err := db.loadPlan(ctx, tx, p, r.release)
		if err != nil {
			return Run{}, err
		}
		v, known := r.state.Visits[f.Visit]
		n := compiler.Node(plan.Step(v.Node))
		out, issue := n.AcceptsReply(p.Role, f.Outcome, f.Output)
		switch {
		case !known || issue == "node":
			// Not a wait that anyone answers here. Say no more than that.
			return Run{}, ErrHidden
		case issue == "role":
			return Run{}, ErrDenied
		case !r.state.Waiting(f.Visit) || r.state.Digest != plan.Digest():
			return Run{}, kernel.ErrConflict
		case issue != "":
			return Run{}, kernel.ErrInput
		}
		if err = db.checkWindow(ctx, tx, p, run); err != nil {
			return Run{}, err
		}
		now := db.now()
		var due time.Time
		err = tx.QueryRow(ctx, `SELECT due_at FROM wf.timers WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4
 AND kind='timeout' AND correlation IS NULL AND NOT cancelled AND fired_at IS NULL FOR UPDATE`, p.Tenant, p.Namespace, run, f.Visit).Scan(&due)
		if err == pgx.ErrNoRows || err == nil && !now.Before(due) {
			return Run{}, kernel.ErrConflict
		}
		if err != nil {
			return Run{}, err
		}
		digest, err := registry.Digest(out)
		if err != nil {
			return Run{}, kernel.ErrInput
		}
		if _, err = tx.Exec(ctx, `INSERT INTO wf.wait_reply(tenant,ns,run_id,visit_id,outcome,payload,digest,actor,role,received_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, p.Tenant, p.Namespace, run, f.Visit, f.Outcome, out, digest, p.Actor, p.Role, now); err != nil {
			return Run{}, err
		}
		s := r.state
		s.Pending = f.Visit
		w := db.transition(ctx, tx, p, run, plan)
		w.event(&s, "WAIT_REPLIED", Object{"visit": f.Visit, "outcome": f.Outcome, "role": p.Role, "digest": digest})
		next, err := w.resume(s, f.Outcome, out)
		if err != nil {
			return Run{}, err
		}
		return Run{run, next.Status, r.revision + 1}, db.saveProgress(ctx, tx, p, run, r, plan, next)
	})
}

// openReply opens a wait that an outside system answers. It needs no case:
// the deadline is its only timer, and the visit is its address.
func (w transition) openReply(s kernel.State, n compiler.Node, v kernel.Visit) (kernel.State, error) {
	return s, w.timer(v, "timeout", n.Timeout(), "")
}
