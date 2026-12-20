package shadow

import (
	"context"
	"time"

	"example.com/tessora/internal/native"
	"github.com/nats-io/nats.go/jetstream"
)

// Relay projects the simulation outbox onto the signed deployment's only
// admitted pool. Republish after a lost PubAck uses the same ID and bytes.
func (x *Execution) Relay(ctx context.Context, js jetstream.JetStream, c native.Channel) error {
	var batch []obj
	e := x.transact(ctx, func(t *transaction) error {
		rows, e := t.Query(ctx, `select o.run,d.id,d.task,d.deadline,d.implementation from outbox o join dispatches d on d.id=o.id join tasks a on a.id=d.task and a.run=o.run where o.subject=$1 and o.published is null and o.due<=$2 and d.state='QUEUED' and d.revision=1 and d.deadline>$2 and a.node=$3 and d.implementation=$4 order by o.id limit 2`, c.Filter, x.Now, x.Instance, x.Plan.caps[x.Instance])
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var run, id, task, cap string
			var deadline time.Time
			if e = rows.Scan(&run, &id, &task, &deadline, &cap); e != nil {
				return e
			}
			w := decode(x.Plan.files["examples/work.json"])
			w["run"] = run
			w["dispatch"] = id
			w["task"] = task
			w["messageId"] = id
			w["deadline"] = deadline.UTC()
			w["capability"] = cap
			w["release"] = x.Plan.Release
			batch = append(batch, w)
		}
		return rows.Err()
	})
	if e != nil {
		return e
	}
	for _, w := range batch {
		b, e := native.Canonical(w)
		if e != nil {
			return e
		}
		if e = x.Contracts["work"].Validate(decode(b)); e != nil {
			return e
		}
		id := w["messageId"].(string)
		if e = c.Publish(ctx, js, c.Filter, id, b); e != nil {
			return e
		}
		if e = x.transact(ctx, func(t *transaction) error {
			return t.one("update outbox set published=coalesce(published,$1) where id=$2 and subject=$3", x.Now, id, c.Filter)
		}); e != nil {
			return e
		}
	}
	return nil
}
func (x *Execution) Cancel(ctx context.Context, task string) (obj, error) {
	var command obj
	e := x.transact(ctx, func(t *transaction) error {
		d, e := x.authority(t, false)
		if e != nil {
			return e
		}
		var run string
		if e = t.row("select run from tasks where id=$1 and holder=$2 and state='RUNNING' and epoch=1 and lease_until>$3 for update", task, x.Session, x.Now).Scan(&run); e != nil {
			return e
		}
		if e = t.phase(task, "ACTIVE", "CANCEL_PENDING", nil); e != nil {
			return e
		}
		command = obj{"tenant": x.Tenant, "namespace": x.Namespace, "worker": x.Worker, "instance": x.Instance, "session": x.Session, "command": t.id("cancel", ""), "task": task, "epoch": 1, "deadline": t.Now.Add(time.Minute), "setDigest": d["setDigest"]}
		return t.one("insert into outbox select 'company','demo',$1,run,max(seq),$3,$4,$5,null from history where run=$2 group by run", command["command"], run, x.Runtime()+".cancel", command, t.Now)
	})
	return command, e
}
