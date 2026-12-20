package shadow

import (
	"context"
	"errors"
	"time"

	"example.com/tessora/internal/native"
	"github.com/jackc/pgx/v5"
)

// renew runs under the locked attempt and authenticated session. Neither
// the run version nor the event sequence changes for an operational pulse.
func (x *Execution) renew(t *transaction, task, id string, body, grant obj) (obj, error) {
	if x.Contracts["renew-request"].Validate(body) != nil || body["epoch"] != float64(1) {
		return nil, native.Denied
	}
	stream := task + "/1"
	var last int64
	var digest string
	var prior obj
	e := t.row("select seq,last_hash,last_response from pulse_heads where session_id=$1 and operation='renew' and stream_key=$2 for update", x.Session, stream).Scan(&last, &digest, &prior)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		return nil, e
	}
	seq := int64(body["sequence"].(float64))
	if seq == last {
		if digest != hash(body) || prior["requestId"] != id {
			return nil, errors.New("key_reuse")
		}
		reply, ok := prior["body"].(obj)
		if !ok {
			return nil, native.Denied
		}
		return reply, nil
	}
	if seq != last+1 {
		return nil, errors.New("sequence_conflict")
	}
	var before, deadline time.Time
	if e = t.row(`select a.lease_until,a.deadline from attempts a join tasks t on t.id=a.task and t.epoch=a.epoch and t.lease_until=a.lease_until
 where a.task=$1 and a.session_id=$2 and t.holder=$2 and t.state='RUNNING' and a.closed_at is null and a.lease_until>$3`, task, x.Session, x.Now).Scan(&before, &deadline); e != nil {
		return nil, e
	}
	until := x.Now.Add(time.Minute)
	if deadline.Before(until) {
		until = deadline.UTC()
	}
	cap, e := time.Parse(time.RFC3339Nano, grant["expires"].(string))
	if e != nil {
		return nil, e
	}
	if cap.Before(until) {
		until = cap
	}
	if until.Before(before) {
		return nil, native.Denied
	}
	if e = t.one("update tasks set lease_until=$2 where id=$1 and epoch=1", task, until); e != nil {
		return nil, e
	}
	if e = t.one("update attempts set lease_until=$2 where task=$1 and epoch=1", task, until); e != nil {
		return nil, e
	}
	out := obj{"epoch": 1, "leaseUntil": until}
	if e = t.one(`insert into pulse_heads values('company','demo',$1,'renew',$2,$3,$4,$5)
 on conflict(tenant,ns,session_id,operation,stream_key) do update set seq=excluded.seq,last_hash=excluded.last_hash,last_response=excluded.last_response`, x.Session, stream, seq, hash(body), obj{"requestId": id, "body": out}); e != nil {
		return nil, e
	}
	return out, t.one(`insert into pulses(tenant,ns,session_id,operation,stream_key,seq,received,request_id,body_hash,response,task,epoch,previous_until,lease_until)
 values('company','demo',$1,'renew',$2,$3,$4,$5,$6,$7,$8,1,$9,$10)`, x.Session, stream, seq, x.Now, id, hash(body), out, task, before, until)
}

// Scale is a replica-only controller operation. No manifest change or
// admission relaxation is possible through this path.
func (x *Execution) Scale(ctx context.Context, expected, replicas int) error {
	return x.transact(ctx, func(t *transaction) error {
		if _, e := t.Exec(ctx, "select lock_marker from scopes for update"); e != nil {
			return e
		}
		var d obj
		var current int
		if e := t.row("select generation,desired from runtime_generations where worker=$1 order by generation desc limit 1 for update", x.Worker).Scan(&current, &d); e != nil {
			return e
		}
		if current != expected {
			return errors.New("stale_version")
		}
		d["generation"] = current + 1
		d["replicas"] = replicas
		if x.Contracts["runtime-desired"].Validate(decode(jsonBytes(d))) != nil || d["manifest"] != x.Manifest {
			return native.Denied
		}
		return t.one(`insert into runtime_generations(tenant,ns,worker,generation,manifest,desired,actor,issued,set_digest,replicas)
 values('company','demo',$1,$2,$3,$4,'controller',$5,$6,$7)`, x.Worker, current+1, x.Manifest, d, x.Now, d["setDigest"], replicas)
	})
}
