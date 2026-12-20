package shadow

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"os/exec"
	"testing"
	"time"

	"example.com/tessora/internal/native"
	sdk "example.com/tessora/sdk/go/native"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func signer(t *testing.T, name string) native.Signer {
	_, k, e := ed25519.GenerateKey(nil)
	check(t, e)
	return native.Signer{ID: name, Key: k}
}
func newExecution(t *testing.T, s *Simulation) *Execution {
	check(t, s.Deployment())
	m, e := native.Load(s.Plan.files)
	check(t, e)
	b := native.Binding{Tenant: "company", Namespace: "demo", Worker: "worker", Instance: "count", Session: "scount", Manifest: decode(s.Plan.files["examples/runtime-desired.json"])["manifest"].(string)}
	return &Execution{Simulation: s, Binding: b, Contracts: m}
}
func TestExecution(t *testing.T) {
	s := setup(t, "execution")
	x := newExecution(t, s)
	x.Service = signer(t, "kernel")
	x.Grant = signer(t, "grant")
	rpc, result := signer(t, "runtime"), signer(t, "result")
	x.RuntimeKey = rpc.Public()
	x.ResultKey = result.Public()
	nc, worker, url, channels, consumers := cluster(t, x)
	ctx := t.Context()
	ctrl := *s
	ctrl.DB = connect(t, "PUBLISHER", "execution")
	check(t, ctrl.transact(ctx, func(tx *transaction) error {
		_, e := tx.Exec(ctx, "update capacity set ceiling=2")
		return e
	}))
	check(t, s.transact(ctx, func(tx *transaction) error {
		report := decode(s.Plan.files["examples/runtime-observed.json"])
		report["instance"] = x.Instance
		report["session"] = x.Session
		report["observedAt"] = x.Now
		desired := decode(s.Plan.files["examples/runtime-desired.json"])
		if e := tx.one("insert into pulse_heads values('company','demo',$1,'observe','session',1,$2,$3)", x.Session, hash(report), obj{"requestId": "ready", "body": desired}); e != nil {
			return e
		}
		if e := tx.one("insert into pulses(tenant,ns,session_id,operation,stream_key,seq,received,request_id,body_hash,response,report) values('company','demo',$1,'observe','session',1,$2,'ready',$3,$4,$5)", x.Session, x.Now, hash(report), desired, report); e != nil {
			return e
		}
		for _, run := range []string{"one", "two"} {
			if e := tx.one("insert into cases(tenant,ns,id,business_key) values('company','demo',$1::text,$1::text)", run); e != nil {
				return e
			}
			if e := tx.start(run, run, obj{"text": "Tessora"}); e != nil {
				return e
			}
		}
		return nil
	}))
	js, e := jetstream.New(nc)
	check(t, e)
	sub, e := nc.QueueSubscribe(x.Runtime()+".rpc.*", "kernel", func(msg *nats.Msg) {
		data, e := x.RPC(ctx, msg.Subject, msg.Reply, msg.Data)
		if e != nil {
			t.Errorf("RPC %s: %v", msg.Subject, e)
			return
		}
		if e = msg.Respond(data); e != nil {
			t.Error(e)
		}
	})
	check(t, e)
	defer sub.Unsubscribe()
	check(t, nc.Flush())
	trace := decode(s.Plan.files["examples/work.json"])["traceparent"]
	request := func(op, task string, body obj, grant any) obj {
		path := obj{}
		if task != "" {
			path["task"] = task
		}
		return obj{"tenant": x.Tenant, "namespace": x.Namespace, "worker": x.Worker, "instance": x.Instance, "session": x.Session, "manifest": x.Manifest, "operation": op, "requestId": "q" + secret(), "traceparent": trace, "issuedAt": x.Now, "expires": x.Now.Add(10 * time.Second), "path": path, "body": body, "grant": grant}
	}
	invoke := func(p obj) obj {
		t.Helper()
		r, e := x.Call(ctx, worker, x.Binding, rpc, x.Service.Public(), x.Grant.Public(), p)
		check(t, e)
		return r
	}
	sync := request("sync", "", obj{}, nil)
	data, e := rpc.Sign("runtime-rpc", sync)
	check(t, e)
	subject, _, e := x.Route(sync)
	check(t, e)
	if _, e = x.RPC(ctx, subject, "_INBOX.other", data); e == nil {
		t.Fatal("reply hijack")
	}
	if invoke(sync)["slots"] != float64(2) {
		t.Fatal("sync")
	}
	race := make(chan error, 2)
	for range 2 {
		other := *x
		other.Simulation = &Simulation{DB: connect(t, "KERNEL", "execution"), Now: x.Now, Plan: s.Plan}
		go func() { race <- other.Scale(ctx, 1, 2) }()
	}
	wins := 0
	for range 2 {
		if e := <-race; e == nil {
			wins++
		} else if e.Error() != "stale_version" {
			t.Fatal(e)
		}
	}
	if wins != 1 {
		t.Fatal("generation race")
	}
	check(t, x.Scale(ctx, 2, 3))
	if invoke(request("sync", "", obj{}, nil))["generation"] != float64(3) {
		t.Fatal("lost hint")
	}
	t.Log("generation 2 single winner, sync recovered 3 without hint")
	check(t, x.Relay(ctx, js, channels[0]))
	type job struct {
		msg               *nats.Msg
		w, claim, v, read obj
	}
	jobs := make([]job, 2)
	for i := range jobs {
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		msg, e := channels[0].Pull(c, worker, "private.scount.p"+secret())
		cancel()
		check(t, e)
		w, e := x.Decode("work", msg.Data)
		check(t, e)
		task := w["task"].(string)
		p := request("claim", task, obj{"session": x.Session, "dispatch": w["dispatch"], "capability": w["capability"]}, nil)
		claim := invoke(p)
		p["issuedAt"] = x.Now.Add(time.Second)
		if hash(invoke(p)) != hash(claim) {
			t.Fatal("grant changed on replay")
		}
		read := request("call_read", task, obj{}, claim["grant"])
		call := invoke(read)
		v := obj{"invocation": call["invocation"], "epoch": claim["epoch"], "handler": w["pool"], "traceparent": w["traceparent"], "deadline": claim["deadline"], "input": claim["inputs"]}
		update := request("call_update", task, obj{"task": task, "epoch": 1, "invocation": v["invocation"], "expectedVersion": 1, "phase": "ACTIVE", "remoteRef": nil, "remoteRun": nil}, claim["grant"])
		if invoke(update)["phase"] != "ACTIVE" {
			t.Fatal("reservation")
		}
		jobs[i] = job{msg, w, claim, v, read}
	}
	for _, j := range jobs {
		pulse := request("renew", j.w["task"].(string), obj{"epoch": 1, "progress": 1, "sequence": 1}, j.claim["grant"])
		first := invoke(pulse)
		pulse["issuedAt"] = x.Now.Add(time.Second)
		if hash(first) != hash(invoke(pulse)) {
			t.Fatal("renewal replay")
		}
	}
	check(t, s.transact(ctx, func(tx *transaction) error {
		var count int
		if e := tx.row("select count(distinct stream_key) from pulses where operation='renew'").Scan(&count); e != nil {
			return e
		}
		if count != 2 {
			t.Fatal("missing renewal")
		}
		return nil
	}))
	outputs := handlers(t, x, []obj{jobs[0].v, jobs[1].v}, []obj{jobs[0].w, jobs[1].w})
	wjs, e := jetstream.New(worker)
	check(t, e)
	spool := sdk.Spool{Dir: t.TempDir(), Binding: x.Binding, Contracts: x.Contracts, Key: x.ResultKey, Channel: channels[1]}
	check(t, os.Chmod(spool.Dir, 0700))
	publish := func(i int) []byte {
		j := jobs[i]
		id := "m" + secret()
		raw, e := spool.Success(result, j.w, j.claim, j.v, outputs[i], id)
		check(t, e)
		check(t, spool.Publish(ctx, wjs, j.msg, raw))
		saved, e := os.ReadFile(spool.Dir + "/" + id)
		check(t, e)
		if string(saved) != string(raw) {
			t.Fatal("result not spooled")
		}
		check(t, channels[1].Publish(ctx, wjs, x.Result(), id, saved))
		return raw
	}
	first := publish(0)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestResultProcess$")
	cmd.Env = []string{"EXECUTION_TIME=" + x.Now.Format(time.RFC3339), "TESSORA_VERIFY_ROOT=" + os.Getenv("TESSORA_VERIFY_ROOT"), "SHADOW_KERNEL=" + os.Getenv("SHADOW_KERNEL"), "BROKER_TEST_URL=" + url, "RESULT_PUBLIC=" + hex.EncodeToString(x.ResultKey.Key)}
	b, e := cmd.CombinedOutput()
	if exit, ok := e.(*exec.ExitError); !ok || exit.ExitCode() != 75 {
		t.Fatalf("child %v %s", e, b)
	}
	info, e := consumers[1].Info(ctx)
	check(t, e)
	if info.NumAckPending != 1 {
		t.Fatal("no pending result")
	}
	t.Log("C424 child exited after commit with one outstanding ACK")
	task := jobs[1].w["task"].(string)
	command, e := x.Cancel(ctx, task)
	check(t, e)
	check(t, channels[3].Publish(ctx, js, channels[3].Filter, command["command"].(string), jsonBytesCanonical(command)))
	c, cancel := context.WithTimeout(ctx, 4*time.Second)
	cancelMsg, e := channels[3].Pull(c, worker, "private.scount.cancel")
	cancel()
	check(t, e)
	body, e := x.Decode("runtime-cancel", cancelMsg.Data)
	check(t, e)
	if len(invoke(request("cancel_ack", "", body, nil))) != 0 {
		t.Fatal("ack")
	}
	check(t, cancelMsg.Respond([]byte("+ACK")))
	check(t, s.transact(ctx, func(tx *transaction) error {
		if e := tx.one("update worker_sessions set state='EXPIRED' where id=$1", x.Session); e != nil {
			return e
		}
		if e := tx.one("update adapter_calls set phase='FENCED',version=version+1,fenced_at=$2 where task=$1 and phase='CANCEL_PENDING'", task, x.Now); e != nil {
			return e
		}
		if e := tx.one("insert into adapter_events select tenant,ns,task,epoch,version,phase,$2 from adapter_calls where task=$1", task, x.Now); e != nil {
			return e
		}
		if e := tx.one("insert into worker_sessions select tenant,ns,'replacement',worker,instance,registration,'[]',0,'ACTIVE',expires from worker_sessions where id=$1", x.Session); e != nil {
			return e
		}
		return tx.one("insert into instance_bindings select tenant,ns,worker,instance,'replacement',1,set_digest,$2 from instance_bindings where session_id=$1", x.Session, hash("replacement"))
	}))
	for _, p := range []obj{jobs[1].read, request("claim", task, obj{"session": x.Session, "dispatch": jobs[1].w["dispatch"], "capability": jobs[1].w["capability"]}, nil)} {
		subject, dest, e := x.Route(p)
		check(t, e)
		data, e := rpc.Sign("runtime-rpc", p)
		check(t, e)
		if _, e = x.RPC(ctx, subject, dest, data); e == nil {
			t.Fatal("old session authorized")
		}
	}
	publish(1)
	msg, e := consumers[1].Next(jetstream.FetchMaxWait(5 * time.Second))
	check(t, e)
	status, e := x.AcceptResult(ctx, msg.Subject(), msg.Data())
	check(t, e)
	if status != "STALE" {
		t.Fatal("stale promoted")
	}
	check(t, msg.DoubleAck(ctx))
	t.Log("C423 replacement denied old grant and claim, late result retained as STALE")
	// Fresh controller and connection, same durable. No NAK or forced redelivery.
	replacement, e := nats.Connect(url)
	check(t, e)
	defer replacement.Close()
	rjs, e := jetstream.New(replacement)
	check(t, e)
	durable, e := rjs.Consumer(ctx, channels[1].Stream.Name, channels[1].Consumer.Name)
	check(t, e)
	msg, e = durable.Next(jetstream.FetchMaxWait(100 * time.Second))
	check(t, e)
	meta, e := msg.Metadata()
	check(t, e)
	if meta.NumDelivered != 2 || string(msg.Data()) != string(first) {
		t.Fatal("wrong redelivery")
	}
	x.DB = connect(t, "KERNEL", "execution")
	status, e = x.AcceptResult(ctx, msg.Subject(), msg.Data())
	check(t, e)
	if status != "APPLIED" {
		t.Fatal("lost commit")
	}
	check(t, msg.DoubleAck(ctx))
	check(t, s.transact(ctx, func(tx *transaction) error {
		var ok bool
		e := tx.row(`select (select count(*) from outputs)=1 and (select count(*) from inbox where status='STALE')=1 and (select count(*) from inbox where status='APPLIED')=1 and (select count(*) from history where kind='TaskSucceeded')=1 and (select count(*) from adapter_calls where phase='CLOSED')=1`).Scan(&ok)
		if e == nil && !ok {
			t.Fatal("result multiplicity")
		}
		return e
	}))
	t.Log("C424 second delivery recovered one output and one success")
}
func TestResultProcess(t *testing.T) {
	url := os.Getenv("BROKER_TEST_URL")
	if url == "" {
		t.Skip("child only")
	}
	root := root(t)
	src, e := os.ReadFile(root + "/examples/fork.yaml")
	check(t, e)
	plan, d := Compile(src, root)
	if d != nil {
		t.Fatal(d)
	}
	instant, e := time.Parse(time.RFC3339, os.Getenv("EXECUTION_TIME"))
	check(t, e)
	x := newExecution(t, &Simulation{DB: connect(t, "KERNEL", "execution"), Plan: plan, Now: instant})
	key, e := hex.DecodeString(os.Getenv("RESULT_PUBLIC"))
	check(t, e)
	x.ResultKey = native.Public{ID: "result", Key: key}
	nc, e := nats.Connect(url)
	check(t, e)
	js, e := jetstream.New(nc)
	check(t, e)
	channels, e := x.Channels("count", "cpu")
	check(t, e)
	consumer, e := js.Consumer(t.Context(), channels[1].Stream.Name, channels[1].Consumer.Name)
	check(t, e)
	m, e := consumer.Next(jetstream.FetchMaxWait(3 * time.Second))
	check(t, e)
	status, e := x.AcceptResult(t.Context(), m.Subject(), m.Data())
	check(t, e)
	if status != "APPLIED" {
		t.Fatal(status)
	}
	os.Exit(75)
}
