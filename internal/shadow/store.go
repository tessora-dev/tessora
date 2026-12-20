package shadow

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Simulation runs only against an isolated, empty frozen store. IDs and the
// clock come from the intervention schedule, never from expected history.
type Simulation struct {
	provider fixtureProvider
	DB       *pgx.Conn
	Plan     *Plan
	Now      time.Time
	ID       func(kind, name string) string
}

type transaction struct {
	ctx context.Context
	pgx.Tx
	*Simulation
}

func (s *Simulation) transact(ctx context.Context, fn func(*transaction) error) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "set local search_path=tessora,pg_catalog; set local app.tenant='company'; set local app.ns='demo'")
		if err != nil {
			return err
		}
		return fn(&transaction{ctx, tx, s})
	})
}
func (t *transaction) one(q string, a ...any) error {
	tag, e := t.Exec(t.ctx, q, a...)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return errors.New("transition fenced")
	}
	return nil
}
func (t *transaction) row(q string, a ...any) pgx.Row { return t.QueryRow(t.ctx, q, a...) }
func (t *transaction) lock(domain string, fields ...any) error {
	_, err := t.Exec(t.ctx, "select pg_advisory_xact_lock(hashtext($1),hashtext($2))", domain, hash(fields))
	return err
}
func (t *transaction) id(kind, name string) string {
	if t.ID != nil {
		return t.ID(kind, name)
	}
	var b [16]byte
	rand.Read(b[:])
	return kind + hex.EncodeToString(b[:])
}

// Publish requires the controller role. Reusing a digest never replaces a lock.
func (s *Simulation) Publish(ctx context.Context) error {
	return s.transact(ctx, func(t *transaction) error {
		raw := s.Plan.files["examples/fork-release.json"]
		var doc struct{ Payload obj }
		if json.Unmarshal(raw, &doc) != nil || hash(doc.Payload) != s.Plan.Release {
			return errors.New("invalid_release")
		}
		_, e := t.Exec(ctx, "insert into releases values('company','demo',$1,$2) on conflict do nothing", s.Plan.Release, raw)
		if e != nil {
			return e
		}
		return t.release()
	})
}
func (t *transaction) release() error {
	var ok bool
	e := t.row("select lock_doc=$2::jsonb from releases where hash=$1", t.Plan.Release, t.Plan.files["examples/fork-release.json"]).Scan(&ok)
	if e != nil || !ok {
		return errors.New("invalid_release")
	}
	return nil
}

// command serializes the full scoped identity. Authorization must precede
// replay. No retry or partial receipt survives an aborted transaction.
func (t *transaction) command(actor, op, target, key string, body any, apply func() (obj, error)) (obj, error) {
	if e := t.lock("receipt", "company", "demo", actor, op, target, key); e != nil {
		return nil, e
	}
	var prior string
	var reply obj
	var gone bool
	e := t.row("select body_hash,response,tombstone or coalesce(expires<=$5,false) from receipts where actor=$1 and operation=$2 and target=$3 and request_key=$4", actor, op, target, key, t.Now).Scan(&prior, &reply, &gone)
	if e == nil {
		if gone {
			return nil, errors.New("expired")
		}
		if prior != hash(body) {
			return nil, errors.New("key_reuse")
		}
		return reply, nil
	}
	if !errors.Is(e, pgx.ErrNoRows) {
		return nil, e
	}
	reply, e = apply()
	if e != nil {
		return nil, e
	}
	class, seconds := "command", 2592000
	switch op {
	case "start":
		class, seconds = "business", 220752000
	case "claim", "complete":
		seconds = 86400
	}
	return reply, t.one(`insert into receipts(tenant,ns,actor,operation,target,request_key,body_hash,response,recorded_at,expires,retention_class)
 values ('company','demo',$1,$2,$3,$4,$5,$6,$7,$8,$9)`, actor, op, target, key, hash(body), reply, t.Now, t.Now.Add(time.Duration(seconds)*time.Second), class)
}

type journal struct {
	*transaction
	run string
	seq int
}

func (t *transaction) open(run string) (*journal, error) { return t.openRun(run, false) }
func (t *transaction) openRun(run string, result bool) (*journal, error) {
	var state string
	if e := t.row("select state from runs where id=$1 and release=$2 for update", run, t.Plan.Release).Scan(&state); e != nil {
		return nil, e
	}
	if state != "ACTIVE" && !(result && state == "SUSPENDING") {
		return nil, errors.New("inactive")
	}
	j := &journal{t, run, 0}
	return j, t.row("select count(*) from history where run=$1", run).Scan(&j.seq)
}
func (j *journal) emit(kind string, body obj) error {
	j.seq++
	return j.one("insert into history(tenant,ns,run,seq,kind,revision,body,at_time,event_id) values('company','demo',$1,$2,$3,3,$4,$5,$6)", j.run, j.seq, kind, body, j.Now, j.id("event", fmt.Sprint(j.seq)))
}
func (j *journal) edge(from, to, content string) error {
	if e := j.one("insert into tokens values('company','demo',$1,$2,$3,1,'',null)", j.run, to, from); e != nil {
		return e
	}
	return j.emit("TokenEmitted", obj{"source": from, "target": to, "generation": 1, "content": content})
}
func (t *transaction) start(caseID, run string, input obj) error {
	if e := t.release(); e != nil {
		return e
	}
	if hash(input) != hash(obj{"text": "Tessora"}) {
		return errors.New("profile")
	}
	if e := t.one("insert into runs(tenant,ns,id,case_id,release,state) values('company','demo',$1,$2,$3,'ACTIVE')", run, caseID, t.Plan.Release); e != nil {
		return e
	}
	var version int
	if e := t.row("update cases set version=version+1 where id=$1 returning version", caseID).Scan(&version); e != nil {
		return e
	}
	if e := t.one("insert into case_events values('company','demo',$1,$2,'run_attached',$3)", caseID, version, obj{"caseId": caseID, "run": run}); e != nil {
		return e
	}
	j := &journal{t, run, 0}
	if e := j.one("insert into run_values values('company','demo',$1,'input',1,$2)", run, hash(input)); e != nil {
		return e
	}
	if e := j.emit("RunStarted", obj{"release": t.Plan.Release, "input": hash(input)}); e != nil {
		return e
	}
	nodes := []string{"count", "echo"}
	if e := j.one("insert into joins values('company','demo',$1,'join',1,'',$2,false)", run, jsonBytes(nodes)); e != nil {
		return e
	}
	tasks := map[string]string{}
	for _, n := range nodes {
		tasks[n] = t.id("task", n)
		if e := j.one("insert into tasks(tenant,ns,id,run,node,state) values('company','demo',$1,$2,$3,'BLOCKED')", tasks[n], run, n); e != nil {
			return e
		}
	}
	for _, n := range nodes {
		if e := j.edge("entry", n, hash(input)); e != nil {
			return e
		}
	}
	for _, n := range nodes {
		task := tasks[n]
		if e := j.one("update tokens set consumed_at=$1 where run=$2 and target=$3 and consumed_at is null", t.Now, run, n); e != nil {
			return e
		}
		if e := j.one("update tasks set state='READY',first_ready=$4,overall_at=$5 where id=$1 and run=$2 and node=$3 and state='BLOCKED'", task, run, n, t.Now, t.Now.Add(30*time.Minute)); e != nil {
			return e
		}
		if e := j.emit("TaskReady", obj{"task": task, "node": n, "generation": 1}); e != nil {
			return e
		}
	}
	for i, n := range nodes {
		task, d := tasks[n], t.id("dispatch", n)
		deadline := t.Now.Add(5 * time.Minute)
		if e := j.one("update capacity set used=used+1 where bucket=$1 and dimension='slots' and used<ceiling", n); e != nil {
			return e
		}
		if e := j.one("update scheduling set last_round=last_round+1 where bucket=$1", n); e != nil {
			return e
		}
		if e := j.one("insert into holds values('company','demo',$1,'dispatch',$2,'slots',1,$3,null,null)", d, n, t.Now); e != nil {
			return e
		}
		if e := j.one("insert into dispatches values('company','demo',$1,$2,$3,1,$4,'QUEUED',1,1,$5,0,$6)", d, task, t.Plan.caps[n], deadline, t.Now, i+1); e != nil {
			return e
		}
		if e := j.one("update tasks set state='QUEUED',due_at=$2 where id=$1 and state='READY'", task, deadline); e != nil {
			return e
		}
		body := obj{"task": task, "dispatch": d, "deadline": deadline}
		if e := j.emit("TaskQueued", body); e != nil {
			return e
		}
		// This outbox is shadow-only. No relay consumes unsigned simulation work.
		if e := j.one("insert into outbox values('company','demo',$1,$2,$3,$4,$5,$6,null)", d, run, j.seq, "ts.v1.company.demo.work."+n+".cpu", body, t.Now); e != nil {
			return e
		}
	}
	return nil
}
