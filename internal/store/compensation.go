package store

import (
	"context"
	"maps"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
)

// Only explicit negative outcomes, user cancellation and known failures of
// the pure task catalog can trigger automatic cleanup. An ambiguous incident
// retains its stack for reconciliation. Never infer a receipt from a timeout.
func needsUndo(s kernel.State) bool {
	if len(s.Undo) == 0 || s.AfterUndo != "" {
		return false
	}
	switch s.Status {
	case "FAILED", "CANCELLED", "REJECTED":
		return true
	case "INCIDENT":
		if len(s.Events) == 0 {
			return false
		}
		e := s.Events[len(s.Events)-1]
		return e.Type == "INCIDENT_OPENED" && (e.Data["code"] == "TASK_FAILED" || e.Data["code"] == "CHILD_REJECTED")
	}
	return false
}

// Persist one durable operation key at a time, in reverse completion order.
// Queueing is in the same transaction as the failure or previous completion.
func (db Store) armUndo(ctx context.Context, tx pgx.Tx, p Principal, run string, s *kernel.State) error {
	if needsUndo(*s) {
		s.AfterUndo = s.Status
		s.Status = "COMPENSATING"
	}
	if s.Status != "COMPENSATING" || s.Pending != "" {
		return nil
	}
	if len(s.Undo) == 0 {
		return kernel.ErrConflict
	}
	top := s.Undo[len(s.Undo)-1]
	forward := s.Visits[top.Visit]
	if forward.State != "SUCCEEDED" {
		return kernel.ErrConflict
	}
	v := kernel.Visit{ID: db.ID(), Ordinal: forward.Ordinal, Node: "$undo/" + forward.Node, State: "WAITING", Input: Object{"input": top.Input}}
	s.Visits = maps.Clone(s.Visits)
	s.Visits[v.ID] = v
	s.Pending = v.ID
	db.event(s, "COMPENSATION_QUEUED", Object{"operation": v.ID, "forward": forward.ID, "target": s.AfterUndo})
	return db.transition(ctx, tx, p, run, nil).timer(v, "undo", 0, "")
}

func (w transition) startUndo(s kernel.State, queued time.Time) (kernel.State, error) {
	if s.Status != "COMPENSATING" || len(s.Undo) == 0 {
		return w.reducer.Block(s, "COMPENSATION_INVALID"), nil
	}
	top := s.Undo[len(s.Undo)-1]
	forward := s.Visits[top.Visit]
	n := compiler.Node(w.reducer.Plan.Step(forward.Node))
	v := s.Visits[s.Pending]
	if n.Kind != "call" || n.Compensate == "" || n.Compensate != top.Handler || forward.State != "SUCCEEDED" || v.Node != "$undo/"+forward.Node || v.Ordinal != forward.Ordinal {
		return w.reducer.Block(s, "COMPENSATION_INVALID"), nil
	}
	deadline := queued.Add(n.Timeout())
	if !w.reducer.Now.Before(deadline) {
		return w.reducer.Block(s, "COMPENSATION_EXPIRED"), nil
	}
	n.Uses = top.Handler
	n.Deadline = deadline.Sub(w.reducer.Now).String()
	w.event(&s, "COMPENSATION_STARTED", Object{"operation": v.ID, "forward": forward.ID, "deadline": deadline.UTC()})
	return w.spawn(s, n, v)
}

func (w transition) undoComplete(s kernel.State, child string) (kernel.State, error) {
	if len(s.Undo) == 0 || s.AfterUndo == "" {
		return s, kernel.ErrConflict
	}
	top := s.Undo[len(s.Undo)-1]
	v := s.Visits[s.Pending]
	v.State = "SUCCEEDED"
	s.Visits = maps.Clone(s.Visits)
	s.Visits[v.ID] = v
	s.Pending = ""
	w.event(&s, "COMPENSATION_COMPLETED", Object{"operation": v.ID, "forward": top.Visit, "child": child})
	s.Undo = s.Undo[:len(s.Undo)-1]
	if len(s.Undo) == 0 {
		s.Status = s.AfterUndo
		s.AfterUndo = ""
		w.event(&s, "COMPENSATION_FINISHED", Object{"outcome": s.Status})
		if s.Status != "INCIDENT" {
			w.event(&s, "RUN_COMPLETED", Object{"outcome": s.Status, "output": s.Summary})
		}
	}
	return s, nil
}
