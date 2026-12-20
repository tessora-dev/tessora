package shadow

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
	"github.com/jackc/pgx/v5"
)

// Execution is the isolated, pre-enrolled pure fork listener. Its database,
// clock and fixture trust roots must never be shared with live routing.
type Execution struct {
	*Simulation
	native.Binding
	native.Contracts
	RuntimeKey native.Public
	ResultKey  native.Public
	Service    native.Signer
	Grant      native.Signer
}

func (s *Simulation) Deployment() error {
	var keys struct {
		Bindings []struct {
			Purpose string
			JWK     obj
		}
	}
	if json.Unmarshal(s.Plan.files["examples/fixture-keys.json"], &keys) != nil {
		return native.Denied
	}
	for _, name := range []string{"runtime-manifest", "worker-set"} {
		var key obj
		for _, k := range keys.Bindings {
			if k.Purpose == name {
				key = k.JWK
				key["typ"] = name
			}
		}
		p, ok := verify.SignedFixture(s.Plan.files["examples/signed-"+name+".json"], jsonBytes(key), name, s.Now)
		if !ok || hash(p) != hash(decode(s.Plan.files["examples/"+name+".json"])) {
			return native.Denied
		}
	}
	return nil
}
func decode(raw []byte) obj { var v obj; _ = json.Unmarshal(raw, &v); return v }
func (x *Execution) authority(t *transaction, claim bool) (obj, error) {
	var desired, reg, report obj
	var received time.Time
	var available []string
	e := t.row(`select g.desired,w.registration,p.report,p.received,w.available from worker_sessions w
 join instance_bindings b on b.session_id=w.id and b.instance=w.instance and b.worker=w.worker
 join runtime_generations g on g.worker=w.worker and g.set_digest=b.set_digest
 join broker_sessions s on s.session_id=w.id and s.phase='READY'
 join pulses p on p.session_id=w.id and p.operation='observe'
 where w.id=$1 and w.worker=$2 and w.instance=$3 and w.state='ACTIVE' and w.expires>$4
 and g.generation=(select max(generation) from runtime_generations where worker=w.worker)
 and g.manifest=$5 and g.generation>=b.admitted_generation
 order by p.seq desc limit 1 for update of w`, x.Session, x.Worker, x.Instance, x.Now, x.Manifest).Scan(&desired, &reg, &report, &received, &available)
	if e != nil {
		return nil, e
	}
	expected := decode(x.Plan.files["examples/worker-register.json"])
	expected["instance"] = x.Instance
	if hash(reg) != hash(expected) || desired["setDigest"] != reg["setDigest"] || reg["instance"] != x.Instance || reg["worker"] != x.Worker || desired["state"] != "ACTIVE" || desired["manifest"] != x.Manifest {
		return nil, native.Denied
	}
	if x.Contracts["runtime-desired"].Validate(desired) != nil {
		return nil, native.Denied
	}
	observed, ok := report["generation"].(float64)
	if claim && (!ok || len(available) != 1 || available[0] != x.Plan.caps[x.Instance] || !x.Match(report) || report["state"] != "READY" || report["manifest"] != x.Manifest || observed < desired["admissionGeneration"].(float64) || observed > desired["generation"].(float64) || report["setDigest"] != desired["setDigest"] || received.After(x.Now) || !x.Now.Before(received.Add(45*time.Second))) {
		return nil, native.Denied
	}
	return desired, nil
}
func (x *Execution) RPC(ctx context.Context, subject, reply string, raw []byte) ([]byte, error) {
	p, e := x.Verify(x.RuntimeKey, "runtime-rpc", raw)
	if e != nil {
		return nil, e
	}
	req, dest, e := x.Route(p)
	if e != nil || req != subject || dest != reply || x.Tenant != "company" || x.Namespace != "demo" {
		return nil, native.Denied
	}
	op := p["operation"].(string)
	path := p["path"].(obj)
	body := p["body"].(obj)
	task, _ := path["task"].(string)
	var result obj
	e = x.transact(ctx, func(t *transaction) error {
		desired, e := x.authority(t, op == "claim")
		if e != nil {
			return e
		}
		if !native.Fresh(p, t.Now) {
			return native.Denied
		}
		if op == "sync" {
			result = desired
			return nil
		}
		if op == "cancel_ack" {
			if x.Contracts["runtime-cancel"].Validate(body) != nil {
				return native.Denied
			}
			task = body["task"].(string)
		}
		var run, node, dispatch, capability string
		if e = t.row(`select t.run,t.node,d.id,d.implementation from tasks t join dispatches d on d.task=t.id join runs r on r.id=t.run
 where t.id=$1 and r.state='ACTIVE' and r.release=$2 and d.state in ('QUEUED','CLAIMED') and d.revision=1 for update of t`, task, t.Plan.Release).Scan(&run, &node, &dispatch, &capability); e != nil {
			return e
		}
		if node != x.Instance || node != "count" || capability != t.Plan.caps[node] {
			return native.Denied
		}
		if op == "claim" {
			if body["dispatch"] != dispatch || body["capability"] != capability || desired["slots"] != float64(2) || len(desired["disabled"].([]any)) != 0 {
				return native.Denied
			}
		} else {
			var grantHash, inv, phase string
			var version int
			if e = t.row(`select a.grant_hash,c.invocation,c.phase,c.version from attempts a join adapter_calls c on c.task=a.task and c.epoch=a.epoch and c.session_id=a.session_id
 where a.task=$1 and a.session_id=$2 and a.epoch=1 and a.closed_at is null and a.lease_until>$3 and a.deadline>$3 for update of a,c`, task, x.Session, x.Now).Scan(&grantHash, &inv, &phase, &version); e != nil {
				return e
			}
			if op == "cancel_ack" {
				var stored obj
				if e = t.row("select body from outbox where id=$1 and subject=$2", body["command"], x.Runtime()+".cancel").Scan(&stored); e != nil {
					return e
				}
				if phase != "CANCEL_PENDING" || hash(stored) != hash(body) || body["epoch"] != float64(1) || !future(body["deadline"], x.Now) {
					return native.Denied
				}
			} else {
				g, e := x.Verify(x.Grant.Public(), "task-grant", jsonBytesCanonical(p["grant"]))
				if e != nil || !x.Match(g) || hash(p["grant"]) != grantHash || g["task"] != task || g["dispatch"] != dispatch || !future(g["expires"], x.Now) {
					return native.Denied
				}
				if op == "renew" {
					if phase != "ACTIVE" {
						return native.Denied
					}
					result, e = x.renew(t, task, p["requestId"].(string), body, g)
					return e
				}
				if op == "call_read" {
					result = call(task, inv, phase, version)
					return nil
				}
				if x.Contracts["adapter-call-update"].Validate(body) != nil || body["invocation"] != inv || body["epoch"] != float64(1) || body["phase"] != "ACTIVE" || body["remoteRef"] != nil || body["remoteRun"] != nil {
					return native.Denied
				}
			}
		}
		pairs := []any{}
		if len(path) > 0 {
			pairs = append(pairs, []string{"task", task})
		}
		target := string(jsonBytesCanonical([]any{op, pairs, []any{}}))
		result, e = t.command(x.Session, op, target, p["requestId"].(string), native.Stable(p), func() (obj, error) {
			switch op {
			case "claim":
				return x.claim(t, run, task, dispatch, node)
			case "cancel_ack":
				return obj{}, nil
			case "call_update":
				if body["expectedVersion"] != float64(1) {
					return nil, native.Denied
				}
				if e := t.phase(task, "RESERVED", "ACTIVE", nil); e != nil {
					return nil, e
				}
				return call(task, body["invocation"].(string), "ACTIVE", 2), nil
			}
			return nil, native.Denied
		})
		return e
	})
	if e != nil {
		return nil, e
	}
	return x.Service.Sign("runtime-reply", obj{"requestId": p["requestId"], "requestDigest": hash(p), "body": result, "status": 200, "serverTime": x.Now})
}
func jsonBytesCanonical(v any) []byte { b, _ := native.Canonical(v); return b }
func future(v any, now time.Time) bool {
	s, _ := v.(string)
	end, e := time.Parse(time.RFC3339Nano, s)
	return e == nil && end.After(now)
}
func call(task, inv, phase string, v int) obj {
	return obj{"task": task, "epoch": 1, "invocation": inv, "version": v, "phase": phase, "remoteRef": nil, "remoteRun": nil, "disposition": nil}
}
func (t *transaction) phase(task, old, next string, digest any) error {
	return t.one(`with changed as (update adapter_calls set phase=$3,version=version+1,disposition=$4 where task=$1 and epoch=1 and phase=$2 returning tenant,ns,task,epoch,version,phase)
 insert into adapter_events select *,$5 from changed`, task, old, next, digest, t.Now)
}
func (x *Execution) claim(t *transaction, run, task, d, node string) (obj, error) {
	var n int
	if e := t.row("select count(*) from attempts where session_id=$1 and closed_at is null", x.Session).Scan(&n); e != nil {
		return nil, e
	}
	if n >= 2 {
		return nil, native.Denied
	}
	deadline := x.Now.Add(10 * time.Minute)
	raw, e := x.Grant.Sign("task-grant", obj{"tenant": x.Tenant, "namespace": x.Namespace, "worker": x.Worker, "instance": x.Instance, "session": x.Session, "task": task, "epoch": 1, "dispatch": d, "pool": node, "capability": x.Plan.caps[node], "release": x.Plan.Release, "issuer": "kernel", "expires": deadline, "artifacts": []any{}})
	if e != nil {
		return nil, e
	}
	g, e := x.Decode("signed-task-grant", raw)
	if e != nil {
		return nil, e
	}
	j, e := t.open(run)
	if e != nil {
		return nil, e
	}
	if e = j.claim(node, task, d, x.Session, g); e != nil {
		return nil, e
	}
	if e = t.one("update runs set version=version+1 where id=$1", run); e != nil {
		return nil, e
	}
	inv := t.id("inv", "")
	input := decode(t.Plan.files["examples/inputs.json"])["fork"]
	v := obj{"invocation": inv, "epoch": 1, "handler": node, "deadline": deadline, "input": input, "traceparent": decode(t.Plan.files["examples/work.json"])["traceparent"]}
	if e = t.one(`insert into adapter_calls(tenant,ns,task,epoch,session_id,invocation,profile,request_hash,version,phase) values('company','demo',$1,1,$2,$3,'http_v1',$4,1,'RESERVED')`, task, x.Session, inv, hash(v)); e != nil {
		return nil, e
	}
	if e = t.one("insert into adapter_events values('company','demo',$1,1,1,'RESERVED',$2)", task, t.Now); e != nil {
		return nil, e
	}
	return obj{"grant": g, "inputs": input, "epoch": 1, "deadline": deadline, "leaseUntil": x.Now.Add(time.Minute), "operation": hash([]string{run, task})}, nil
}

// Result commits evidence before allowing the consumer to ACK. A redelivery
// after a lost ACK can only recover the exact previously accepted envelope.
func (x *Execution) AcceptResult(ctx context.Context, subject string, raw []byte) (string, error) {
	p, e := x.Verify(x.ResultKey, "result", raw)
	if e != nil || !x.Match(p) || subject != x.Result() || x.Tenant != "company" || x.Namespace != "demo" || p["epoch"] != float64(1) || p["outcome"] != "SUCCEEDED" {
		return "", native.Denied
	}
	task := p["task"].(string)
	digest := hash(decode(raw))
	status := ""
	e = x.transact(ctx, func(t *transaction) error {
		if e := t.lock("result", x.Session, p["messageId"]); e != nil {
			return e
		}
		var old string
		e := t.row("select content,status from inbox where producer=$1 and message=$2", x.Session, p["messageId"]).Scan(&old, &status)
		if e == nil {
			if old != digest {
				return native.Denied
			}
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		_, auth := x.authority(t, false)
		if auth != nil && !errors.Is(auth, pgx.ErrNoRows) && !errors.Is(auth, native.Denied) {
			return auth
		}
		var run, node, phase, inv string
		var until time.Time
		if e = t.row(`select t.run,t.node,c.phase,c.invocation,a.lease_until from tasks t join attempts a on a.task=t.id join adapter_calls c on c.task=a.task and c.epoch=a.epoch and c.session_id=a.session_id
 where t.id=$1 and a.epoch=1 and a.session_id=$2 and a.dispatch=$3 for update of t,a,c`, task, x.Session, p["dispatch"]).Scan(&run, &node, &phase, &inv, &until); e != nil {
			return e
		}
		if p["capability"] != x.Plan.caps[node] || p["outputRef"] != inv {
			return native.Denied
		}
		if auth != nil || phase != "ACTIVE" || !x.Now.Before(until) || !future(p["expires"], x.Now) {
			status = "STALE"
			return t.one("insert into inbox values('company','demo',$1,$2,$3,1,$4,$5,$6,'STALE')", x.Session, p["messageId"], task, decode(raw), digest, x.Now)
		}
		j, e := t.openRun(run, true)
		if e != nil {
			return e
		}
		if e = j.submit(node, task, x.Session, obj{"message": p["messageId"], "content": digest, "outcome": "success", "signed": decode(raw)}); e != nil {
			return e
		}
		var output string
		if e = t.row("select content from outputs where task=$1", task).Scan(&output); e != nil {
			return e
		}
		if output != p["outputDigest"] {
			return native.Denied
		}
		if e = t.phase(task, "ACTIVE", "CLOSED", digest); e != nil {
			return e
		}
		status = "APPLIED"
		return t.one("update runs set version=version+1 where id=$1 and state in ('ACTIVE','SUSPENDING','COMPLETED')", run)
	})
	if e != nil {
		return "", e
	}
	return status, nil
}
