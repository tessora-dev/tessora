package shadow

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"unicode/utf8"
)

// Apply consumes synthetic actions at the reducer boundary, not worker RPCs.
// The harness supplies the authenticated session separately from the proposal.
func (s *Simulation) Apply(ctx context.Context, run, session, op string, p obj) (obj, error) {
	if op != "claim" && op != "submit" {
		return nil, errors.New("unsupported_action")
	}
	task, _ := p["task"].(string)
	key, _ := p["message"].(string)
	if op == "claim" {
		key, _ = p["dispatch"].(string)
		if p["session"] != session {
			return nil, errors.New("session_mismatch")
		}
	}
	if key == "" || task == "" || p["epoch"] != float64(1) {
		return nil, errors.New("stale_epoch")
	}
	var result obj
	e := s.transact(ctx, func(t *transaction) error {
		var node string
		err := t.row(`select node from tasks join worker_sessions w on w.instance=tasks.node
 where tasks.id=$1 and tasks.run=$2 and w.id=$3 and w.state='ACTIVE' and w.expires>$4 for share of w`, task, run, session, s.Now).Scan(&node)
		if err != nil {
			return errors.New("session_mismatch")
		}
		var e error
		operation := op
		if op == "submit" {
			operation = "complete"
		}
		result, e = t.command(session, operation, run+"/"+task, key, p, func() (obj, error) {
			j, e := t.openRun(run, op == "submit")
			if e != nil {
				return nil, e
			}
			if op == "claim" {
				e = j.claim(node, task, key, session, p)
			} else {
				e = j.submitFixture(node, task, session, p)
			}
			if e != nil {
				return nil, e
			}
			if e = t.one("update runs set version=version+1 where id=$1", run); e != nil {
				return nil, e
			}
			return obj{"run": run, "task": task, "through": j.seq}, nil
		})
		return e
	})
	if e != nil {
		return nil, e
	}
	return result, nil
}

func (j *journal) claim(node, task, d, session string, p obj) error {
	lease, deadline := j.Now.Add(time.Minute), j.Now.Add(10*time.Minute)
	if e := j.one("update dispatches set state='CLAIMED' where task=$1 and id=$2 and state='QUEUED' and deadline>$3 and implementation=$4", task, d, j.Now, j.Plan.caps[node]); e != nil {
		return e
	}
	if e := j.one("update tasks set state='RUNNING',epoch=1,holder=$2,lease_until=$3,due_at=$4 where id=$1 and state='QUEUED' and epoch=0 and overall_at>=$4", task, session, lease, deadline); e != nil {
		return e
	}
	if e := j.one("update holds set released=$1 where owner_id=$2 and kind='dispatch' and released is null", j.Now, d); e != nil {
		return e
	}
	if e := j.one("insert into holds values('company','demo',$1,'execution',$2,'slots',1,$3,null,null)", task, node, j.Now); e != nil {
		return e
	}
	if e := j.one("insert into attempts values('company','demo',$1,1,$2,$3,$4,$5,$6,$7,null)", task, d, session, lease, deadline, j.Now, hash(p)); e != nil {
		return e
	}
	return j.emit("AttemptClaimed", obj{"task": task, "dispatch": d, "epoch": 1, "session": session, "leaseUntil": lease, "deadline": deadline})
}

// Only Simulation.Apply consumes synthetic schedule commitments. The
// JetStream consumer independently verifies a signed envelope and compares
// its output digest in the same transaction as submit.
func (j *journal) submitFixture(node, task, session string, p obj) error {
	results, err := j.Plan.forkResults(j.run)
	if err != nil {
		return err
	}
	if want, ok := results[task]; !ok || p["message"] != want.Message || p["content"] != want.Content {
		return ErrInvalidResult
	}
	return j.submit(node, task, session, p)
}

func (j *journal) submit(node, task, session string, p obj) error {
	if p["outcome"] != "success" {
		return errors.New("unsupported_outcome")
	}
	if e := j.one("update tasks set state='RESULT_PENDING' where id=$1 and holder=$2 and state='RUNNING' and epoch=1 and lease_until>$3", task, session, j.Now); e != nil {
		return e
	}
	if e := j.one("update attempts set closed_at=$1 where task=$2 and epoch=1 and session_id=$3 and closed_at is null and deadline>$1", j.Now, task, session); e != nil {
		return e
	}
	if e := j.one("update dispatches set state='CLOSED' where task=$1 and state='CLAIMED'", task); e != nil {
		return e
	}
	if e := j.one("insert into inbox values('company','demo',$1,$2,$3,1,$4,$5,$6,'APPLIED')", session, p["message"], task, p, p["content"], j.Now); e != nil {
		return e
	}
	if e := j.one("update holds set released=$1 where owner_id=$2 and kind='execution' and released is null", j.Now, task); e != nil {
		return e
	}
	if e := j.one("update capacity set used=used-1 where bucket=$1 and dimension='slots'", node); e != nil {
		return e
	}
	if e := j.emit("ResultAccepted", obj{"task": task, "epoch": 1, "message": p["message"], "content": p["content"]}); e != nil {
		return e
	}
	// Recompute the deterministic pure handler result from the pinned input.
	var inputs struct {
		Fork struct {
			Text string `json:"text"`
		}
	}
	if e := json.Unmarshal(j.Plan.files["examples/inputs.json"], &inputs); e != nil {
		return e
	}
	var input string
	if e := j.row("select content from run_values where run=$1 and name='input'", j.run).Scan(&input); e != nil {
		return e
	}
	if input != hash(inputs.Fork) {
		return errors.New("input_drift")
	}
	value := obj{"text": inputs.Fork.Text}
	if node == "count" {
		value = obj{"count": utf8.RuneCountInString(inputs.Fork.Text)}
	}
	output := hash(value)
	if e := j.one("insert into outputs values('company','demo',$1,$2,$3)", task, output, string(jsonBytes(value))); e != nil {
		return e
	}
	if e := j.one("update tasks set state='SUCCEEDED',holder=null,lease_until=null,due_at=null where id=$1 and state='RESULT_PENDING'", task); e != nil {
		return e
	}
	if e := j.emit("TaskSucceeded", obj{"task": task, "epoch": 1, "output": output}); e != nil {
		return e
	}
	// The attempt can drain, but only resume may advance the graph.
	var draining bool
	if e := j.row("select state='SUSPENDING' from runs where id=$1", j.run).Scan(&draining); e != nil || draining {
		return e
	}
	if e := j.edge(node, "join", output); e != nil {
		return e
	}
	return j.join()
}

func (j *journal) join() error {
	var outputs map[string]obj
	if e := j.row(`select coalesce(jsonb_object_agg(t.node,jsonb_build_object('value',o.ref::jsonb,'digest',o.content)),'{}')
 from tasks t join outputs o on o.task=t.id join tokens k on k.run=t.run and k.edge=t.node and k.generation=t.generation and k.item=t.item
 where t.run=$1 and t.state='SUCCEEDED' and k.target='join' and k.generation=1 and k.item='' and k.consumed_at is null`, j.run).Scan(&outputs); e != nil {
		return e
	}
	if len(outputs) < 2 {
		return nil
	}
	joined := obj{}
	for _, n := range []string{"count", "echo"} {
		v := outputs[n]
		if hash(v["value"]) != v["digest"] {
			return errors.New("output_drift")
		}
		joined[n] = v["value"]
		if e := j.one("update tokens set consumed_at=$1 where run=$2 and target='join' and edge=$3 and generation=1 and item='' and consumed_at is null", j.Now, j.run, n); e != nil {
			return e
		}
	}
	if e := j.one(`update joins set emitted=true where run=$1 and node='join' and generation=1 and item='' and expected='["count","echo"]' and not emitted`, j.run); e != nil {
		return e
	}
	output := hash(joined)
	if e := j.emit("JoinFired", obj{"node": "join", "generation": 1, "output": output}); e != nil {
		return e
	}
	if e := j.edge("join", "exit", output); e != nil {
		return e
	}
	if e := j.one("update tokens set consumed_at=$1 where run=$2 and target='exit' and consumed_at is null", j.Now, j.run); e != nil {
		return e
	}
	if e := j.one("insert into run_values values('company','demo',$1,'output',1,$2)", j.run, output); e != nil {
		return e
	}
	if e := j.one("update runs set state='COMPLETED',outcome='SUCCEEDED' where id=$1 and state='ACTIVE'", j.run); e != nil {
		return e
	}
	return j.emit("RunCompleted", obj{"output": output, "outcome": "SUCCEEDED"})
}
