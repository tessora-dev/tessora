package shadow

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/verify"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func check(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func connect(t *testing.T, role, db string) *pgx.Conn {
	t.Helper()
	url := os.Getenv("SHADOW_" + role)
	if url == "" {
		t.Skip("run tests/shadow.sh")
	}
	c, e := pgx.Connect(t.Context(), url+"/"+db+"?sslmode=disable")
	check(t, e)
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}
func object(raw []byte) obj {
	var m obj
	if e := json.Unmarshal(raw, &m); e != nil {
		panic(e)
	}
	return m
}
func setup(t *testing.T, db string) *Simulation {
	t.Helper()
	ctx := t.Context()
	owner := connect(t, "OWNER", db)
	r := root(t)
	src, e := os.ReadFile(r + "/examples/fork.yaml")
	check(t, e)
	plan, d := Compile(src, r)
	if d != nil {
		t.Fatal(d)
	}
	f, e := verify.FrozenFiles(r)
	check(t, e)
	install := func(tx pgx.Tx) error {
		for _, name := range []string{"docs/001-reference.sql", "docs/002-runtime.sql", "docs/003-execution.sql", "docs/004-closure.sql", "docs/005-scaling.sql", "docs/006-operations.sql", "docs/007-recovery.sql", "bridge/008-bridge.sql"} {
			if _, e := tx.Exec(ctx, string(f[name])); e != nil {
				t.Fatalf("%s: %v", name, e)
			}
		}
		return nil
	}
	tx, e := owner.Begin(ctx)
	check(t, e)
	check(t, install(tx))
	check(t, tx.Rollback(ctx))
	check(t, pgx.BeginFunc(ctx, owner, install))
	s := &Simulation{DB: connect(t, "PUBLISHER", db), Plan: plan, Now: time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)}
	// Pulse partitions are provisioned relative to database UTC.
	if db == "execution" {
		check(t, s.DB.QueryRow(ctx, "select date_trunc('second',clock_timestamp())").Scan(&s.Now))
		s.Now = s.Now.UTC()
	}
	desired := object(f["examples/runtime-desired.json"])
	manifest, set := desired["manifest"], desired["setDigest"]
	check(t, s.transact(ctx, func(x *transaction) error {
		check(t, x.one("insert into scopes(tenant,ns) values('company','demo')"))
		for _, n := range []string{"count", "echo"} {
			check(t, x.one("insert into deployments values('company','demo',$1,1,$2)", plan.caps[n], object(f["examples/catalog.json"])[n+"@1.0.0"]))
			check(t, x.one("insert into scheduling(tenant,ns,bucket,weight)values('company','demo',$1,1)", n))
			check(t, x.one("insert into capacity(tenant,ns,bucket,dimension,ceiling)values('company','demo',$1,'slots',1)", n))
		}
		check(t, x.one("insert into runtime_manifests values('company','demo','worker',$1,$2)", manifest, f["examples/signed-runtime-manifest.json"]))
		return x.one("insert into worker_sets values('company','demo','worker',$1,1,$2,$3,0,3,2,4,1,0)", set, manifest, f["examples/signed-worker-set.json"])
	}))
	check(t, s.Publish(ctx))
	check(t, s.Publish(ctx))
	_, e = s.DB.Exec(ctx, "update tessora.tasks set state='SUCCEEDED'")
	expectSQL(t, e, "42501")
	if db == "bridge" {
		roleProbes(t, s, db)
	}
	s.DB = connect(t, "KERNEL", db)
	check(t, s.transact(ctx, func(x *transaction) error {
		check(t, x.one("insert into runtime_generations(tenant,ns,worker,generation,manifest,desired,actor,issued,set_digest,replicas) values('company','demo','worker',1,$1,$2,'controller',$3,$4,3)", manifest, desired, s.Now, set))
		for _, n := range []string{"count", "echo"} {
			reg := object(f["examples/worker-register.json"])
			reg["instance"] = n
			var available any = reg["capacity"]
			if db == "execution" {
				available = []string{plan.caps[n]}
			}
			check(t, x.one("insert into worker_sessions values('company','demo',$1,'worker',$2,$3,$4,1,'ACTIVE',$5)", "s"+n, n, reg, available, s.Now.Add(45*time.Second)))
			check(t, x.one("insert into instance_bindings values('company','demo','worker',$1,$2,1,$3,$4)", n, "s"+n, set, hash(reg)))
		}
		return nil
	}))
	for _, c := range []*pgx.Conn{s.DB, owner} {
		var count int
		check(t, c.QueryRow(ctx, "select count(*) from tessora.releases").Scan(&count))
		if count != 0 {
			t.Fatal("unscoped release visible")
		}
	}
	return s
}
func TestBridge(t *testing.T) {
	s := setup(t, "bridge")
	ctx := t.Context()
	f, err := verify.FrozenFiles(root(t))
	check(t, err)
	s.ID = func(kind, name string) string {
		switch kind {
		case "task":
			return name
		case "dispatch":
			return "d" + name
		case "case":
			return "kc1"
		case "run":
			return "kr1"
		default:
			return (&transaction{Simulation: &Simulation{}}).id(kind, name)
		}
	}
	requests := object(f["bridge/requests.json"])
	responses := object(f["bridge/responses.json"])
	retries := object(f["bridge/retries.json"])
	assignment := func(op string) Assignment {
		p := requests[op].(obj)["payload"].(obj)
		perm := "tessora.bridge.case.create"
		if op == "start" {
			perm = "tessora.bridge.run.start"
		}
		return Assignment{"bridge1", "bridge1", perm, hash(p["origin"]), s.Plan.Release, false, false}
	}
	admit := func(op string, v any, a Assignment, want string) {
		t.Helper()
		key := responses[op].(obj)["key"].(string)
		reply, e := s.Admit(ctx, op, strings.TrimPrefix(key, "sha256:"), jsonBytes(v), func() Assignment { return a })
		if want != "" {
			if e == nil || e.Error() != want || reply != nil {
				t.Fatalf("expected %s, got %v", want, e)
			}
			return
		}
		check(t, e)
		if hash(reply) != hash(responses[op]) {
			t.Fatal("wrong receipt")
		}
	}
	admit("create", requests["create"], assignment("create"), "")
	a := assignment("start")
	s.Now = s.Now.Add(3 * time.Second)
	wrong := a
	wrong.Peer = "worker"
	admit("start", requests["start"], wrong, "denied")
	wrong = a
	wrong.Permission = "tessora.bridge.case.create"
	admit("start", requests["start"], wrong, "denied")
	wrong = a
	wrong.Origin = hash("different")
	admit("start", requests["start"], wrong, "denied")
	broken := maps.Clone(requests["start"].(obj))
	broken["jws"] = strings.Replace(broken["jws"].(string), "..o", "..x", 1)
	admit("start", broken, a, "invalid_identity")
	// Force the second dispatch reservation to fail after the first dispatch.
	// No case version increment, nonce or partial run may survive.
	brokenDB := *s
	brokenDB.ID = func(kind, name string) string {
		if kind == "dispatch" {
			return "duplicate"
		}
		return s.ID(kind, name)
	}
	_, err = brokenDB.Admit(ctx, "start", strings.TrimPrefix(responses["start"].(obj)["key"].(string), "sha256:"), jsonBytes(requests["start"]), func() Assignment { return a })
	expectSQL(t, err, "23505")
	check(t, s.transact(ctx, func(x *transaction) error {
		var clean bool
		check(t, x.row("select version=1 and not exists(select from runs) and not exists(select from outbox) and not exists(select from bridge_nonces where nonce='n1') and not exists(select from capacity where used>0) from cases").Scan(&clean))
		if !clean {
			t.Fatal("partial start committed")
		}
		return nil
	}))
	// Concurrent delivery on independent kernel connections. Discard both
	// successful responses and resolve only through the renewed signed retry.
	other := *s
	other.DB = connect(t, "KERNEL", "bridge")
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, client := range []*Simulation{s, &other} {
		go func() {
			<-start
			_, e := client.Admit(ctx, "start", strings.TrimPrefix(responses["start"].(obj)["key"].(string), "sha256:"), jsonBytes(requests["start"]), func() Assignment { return a })
			done <- e
		}()
	}
	close(start)
	check(t, <-done)
	check(t, <-done)
	check(t, other.DB.Close(ctx))
	check(t, s.DB.Close(ctx))
	s.DB = connect(t, "KERNEL", "bridge")
	s.Now = s.Now.Add(32 * time.Second)
	revoked := a
	revoked.Revoked = true
	admit("start", requests["start"], a, "expired")
	admit("start", retries["fresh"], revoked, "revoked")
	// Independent retry connections have no local reply cache.
	other.DB = connect(t, "KERNEL", "bridge")
	other.Now = s.Now
	for _, client := range []*Simulation{s, &other} {
		go func() {
			_, e := client.Admit(ctx, "start", strings.TrimPrefix(responses["start"].(obj)["key"].(string), "sha256:"), jsonBytes(retries["fresh"]), func() Assignment { return a })
			done <- e
		}()
	}
	check(t, <-done)
	check(t, <-done)
	admit("start", retries["fresh"], a, "")
	admit("start", retries["conflicting"], a, "key_reuse")
	check(t, s.transact(ctx, func(x *transaction) error {
		for table, want := range map[string]int{"runs": 1, "bridge_runs": 1, "bridge_cases": 1, "bridge_commands": 2, "dispatches": 2, "history": 7, "outbox": 2} {
			var n int
			check(t, x.row("select count(*) from "+table).Scan(&n))
			if n != want {
				t.Fatalf("%s=%d", table, n)
			}
		}
		return nil
	}))
	// The supplied schedules swap claims only. Exercise count-first completion
	// separately on the recovered Bridge run.
	payloads := object(f["acceptance/schedules/fork-history.json"])["payloads"].(obj)
	for _, k := range []string{"p2", "p3", "p5", "p5", "p4", "p4"} {
		p := payloads[k].(obj)
		op := "submit"
		if p["session"] != nil {
			op = "claim"
		}
		_, e := s.Apply(ctx, "kr1", "s"+p["task"].(string), op, p)
		check(t, e)
	}
	admit("start", retries["fresh"], a, "")
	check(t, s.transact(ctx, func(x *transaction) error {
		var result string
		check(t, x.row("select content from run_values where name='output' and run='kr1'").Scan(&result))
		if result != hash(obj{"count": obj{"count": 7}, "echo": obj{"text": "Tessora"}}) {
			t.Fatal("terminal digest")
		}
		var joins, ends int
		check(t, x.row("select count(*) filter(where kind='JoinFired'),count(*) filter(where kind='RunCompleted') from history").Scan(&joins, &ends))
		if joins != 1 || ends != 1 {
			t.Fatal("duplicate continuation")
		}
		return nil
	}))

}

func TestForkCommitments(t *testing.T) {
	const name = "acceptance/schedules/fork-history-reversed.json"
	p := &Plan{files: map[string][]byte{
		name: []byte(`{"payloads":{"one":{"task":"echo","message":"msg","content":"reversed"}}}`),
	}}
	results, err := p.forkResults("forkreverse")
	check(t, err)
	if results["echo"].Content != "reversed" {
		t.Fatal("wrong schedule")
	}
	doc := object(p.files[name])
	doc["payloads"].(obj)["two"] = obj{"task": "echo", "message": "other", "content": "ambiguous"}
	p.files[name] = jsonBytes(doc)
	if _, err := p.forkResults("forkreverse"); !errors.Is(err, ErrInvalidResult) {
		t.Fatal("ambiguous schedule", err)
	}
}

func TestForkSchedules(t *testing.T) {
	for _, c := range []struct{ db, name string }{{"forward", "fork-history"}, {"reversed", "fork-history-reversed"}} {
		t.Run(c.db, func(t *testing.T) {
			s := setup(t, c.db)
			ctx := t.Context()
			schedule := object(s.Plan.files["acceptance/schedules/"+c.name+".json"])
			ids := schedule["eventIds"].([]any)
			s.ID = func(kind, name string) string {
				switch kind {
				case "task":
					return name
				case "dispatch":
					return "d" + name
				case "event":
					i, e := strconv.Atoi(name)
					check(t, e)
					return ids[i-1].(string)
				}
				panic(kind)
			}
			data := schedule["payloads"].(obj)
			run := data["p1"].(obj)["run"].(string)
			for i, step := range schedule["steps"].([]any) {
				m := step.(obj)
				if m["order"] != float64(i+1) || m["atMs"] != float64(0) {
					t.Fatal("schedule")
				}
				p := data[strings.TrimPrefix(m["payloadRef"].(string), "#/payloads/")].(obj)
				op := m["action"].(string)
				if op == "start" {
					check(t, s.transact(ctx, func(x *transaction) error {
						if e := x.one("insert into cases(tenant,ns,id,business_key) values('company','demo','case1','fork')"); e != nil {
							return e
						}
						if e := x.one("insert into case_events values('company','demo','case1',1,'case_created',$1)", obj{"caseId": "case1"}); e != nil {
							return e
						}
						_, e := x.command("tester", "start", "case1", "start", p, func() (obj, error) {
							return obj{"run": run}, x.start("case1", run, object(s.Plan.files["examples/inputs.json"])["fork"].(obj))
						})
						return e
					}))
					continue
				}
				session := "s" + p["task"].(string)
				if op == "submit" {
					for _, change := range []struct{ field, value string }{{"content", hash("wrong")}, {"message", "other"}} {
						bad := maps.Clone(p)
						bad[change.field] = change.value
						bad["signed"] = obj{} // A caller field cannot select the verified worker path.
						if got, e := s.Apply(ctx, run, session, op, bad); !errors.Is(e, ErrInvalidResult) || got != nil {
							t.Fatalf("first submit with wrong %s: reply=%v error=%v", change.field, got, e)
						}
					}
					check(t, s.transact(ctx, func(x *transaction) error {
						var unchanged bool
						check(t, x.row(`select state='RUNNING' and not exists(select from inbox where task=$1)
 and not exists(select from receipts where operation='complete' and target=$2)
 and not exists(select from history where kind='ResultAccepted' and body->>'task'=$1)
 from tasks where id=$1`, p["task"], run+"/"+p["task"].(string)).Scan(&unchanged))
						if !unchanged {
							t.Fatal("rejected result changed task or evidence")
						}
						return nil
					}))
				}
				var reply obj
				if i == 4 {
					child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestJoinProcess$")
					child.Env = []string{"SHADOW_CHILD=" + c.db, "TESSORA_VERIFY_ROOT=" + os.Getenv("TESSORA_VERIFY_ROOT"), "SHADOW_KERNEL=" + os.Getenv("SHADOW_KERNEL")}
					b, err := child.CombinedOutput()
					if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 75 {
						t.Fatalf("join crash %v %s", err, b)
					}
					reply = obj{"run": run, "task": p["task"], "through": 18}
				} else {
					var e error
					reply, e = s.Apply(ctx, run, session, op, p)
					check(t, e)
				}
				if op == "submit" {
					if i == 4 {
						check(t, s.DB.Close(ctx))
						s.DB = connect(t, "KERNEL", c.db)
					}
					got, e := s.Apply(ctx, run, session, op, p)
					check(t, e)
					if hash(got) != hash(reply) {
						t.Fatal("receipt drift")
					}
					altered := maps.Clone(p)
					altered["content"] = hash("wrong")
					if _, e := s.Apply(ctx, run, session, op, altered); e == nil || e.Error() != "key_reuse" {
						t.Fatal("altered retry", e)
					}
				}
			}
			check(t, s.transact(ctx, func(x *transaction) error {
				var rows []obj
				check(t, x.row(`select jsonb_agg(jsonb_build_object('tenant',tenant,'namespace',ns,'run',run,'seq',seq,'revision',revision,'eventId',event_id,
 'at',to_char(at_time at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'),'event',jsonb_build_object('kind',kind,'body',body)) order by seq) from history where run=$1`, run).Scan(&rows))
				var want []obj
				expected, e := verify.FrozenFiles(root(t))
				check(t, e)
				check(t, json.Unmarshal(expected["examples/"+c.name+".json"], &want))
				if len(rows) != 18 || len(rows) != len(ids) {
					t.Fatalf("got %d events", len(rows))
				}
				for i, r := range rows {
					if hash(r) != hash(want[i]) {
						t.Fatalf("event %d %v differs: %s vs %s", i+1, r["event"], hash(r), hash(want[i]))
					}
				}
				state, e := s.Plan.ReplayFork(run, rows)
				check(t, e)
				if state.Joins != 1 || state.Through != 18 || state.Output != hash(obj{"count": obj{"count": 7}, "echo": obj{"text": "Tessora"}}) {
					t.Fatal(state)
				}
				rows[7]["revision"] = float64(4)
				state, e = s.Plan.ReplayFork(run, rows)
				if e == nil || state.Through != 7 || state.Offending != rows[7]["eventId"] {
					t.Fatal("unknown revision", state)
				}
				rows[7]["revision"] = float64(3)
				rows[2]["event"], rows[7]["event"] = rows[7]["event"], rows[2]["event"]
				state, e = s.Plan.ReplayFork(run, rows)
				if e == nil || state.Through != 2 {
					t.Fatal("late edge", state)
				}
				rows[2]["event"], rows[7]["event"] = rows[7]["event"], rows[2]["event"]
				for _, stamp := range []string{"2026-00-01T00:00:00Z", "2026-04-31T00:00:00Z", "2026-02-29T00:00:00Z", "0000-01-01T00:00:00Z", "2028-02-29T00:00:00Z"} {
					first := maps.Clone(rows[0])
					first["at"] = stamp
					st, _ := s.Plan.ReplayFork(run, []obj{first})
					if (st.Through == 1) != (stamp == "2028-02-29T00:00:00Z") {
						t.Fatal(stamp, st)
					}
				}
				t.Logf("events=%d history=%s", len(rows), hash(rows))
				var ok bool
				check(t, x.row(`select (select count(*) from outputs)=2 and (select count(*) from joins where emitted)=1
 and (select count(*) from inbox where status='APPLIED')=2 and not exists(select from holds where released is null)
 and not exists(select from capacity where used<>0) and not exists(select from tokens where consumed_at is null)
 and exists(select from runs where state='COMPLETED' and version=5)`).Scan(&ok))
				if !ok {
					t.Fatal("projection drift")
				}
				return nil
			}))
			checkIsolation(t, s, run, ids[0].(string))
			check(t, s.transact(ctx, func(x *transaction) error {
				_, e := x.Exec(ctx, "set local app.ns='other'")
				check(t, e)
				var hidden bool
				check(t, x.row("select not exists(select from runs) and not exists(select from history) and not exists(select from receipts) and not exists(select from outputs)").Scan(&hidden))
				if !hidden {
					t.Fatal("scope leak")
				}
				return nil
			}))
		})
	}
}

func expectSQL(t *testing.T, e error, want string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(e, &pg) || pg.Code != want {
		t.Fatalf("wanted SQLSTATE %s, got %v", want, e)
	}
}
func checkIsolation(t *testing.T, s *Simulation, run, id string) {
	expired := *s
	expired.Now = s.Now.Add(24 * time.Hour)
	check(t, expired.transact(t.Context(), func(x *transaction) error {
		_, e := x.command("scount", "claim", run+"/count", "dcount", obj{}, func() (obj, error) { t.Fatal("expired command ran"); return nil, nil })
		if e == nil || e.Error() != "expired" {
			t.Fatal("cutoff", e)
		}
		return nil
	}))
	ctx := t.Context()
	check(t, s.transact(ctx, func(x *transaction) error {
		return x.one("insert into runs(tenant,ns,id,case_id,release,state) values('company','demo','second','case1',$1,'ACTIVE')", s.Plan.Release)
	}))
	e := s.transact(ctx, func(x *transaction) error {
		return x.one("insert into history select tenant,ns,'second',1,kind,revision,body,at_time,event_id from history where event_id=$1", id)
	})
	expectSQL(t, e, "23505")
	e = s.transact(ctx, func(x *transaction) error { return x.one("update tasks set state='UNRECOGNIZED' where id='count'") })
	expectSQL(t, e, "23514")
	e = s.transact(ctx, func(x *transaction) error { return x.one("update releases set lock_doc='{}'") })
	expectSQL(t, e, "42501")
	for _, target := range []string{run, "second", run} {
		check(t, s.transact(ctx, func(x *transaction) error {
			reply, e := x.command("tester", "inspect", target, "same", obj{"v": 1}, func() (obj, error) { return obj{"run": target}, nil })
			if e != nil || reply["run"] != target {
				t.Fatal("wrong target", e)
			}
			return nil
		}))
	}
	check(t, s.transact(ctx, func(x *transaction) error {
		_, e := x.command("tester", "inspect", run, "same", obj{"v": 2}, func() (obj, error) { t.Fatal("unexpected execution"); return nil, nil })
		if e == nil || e.Error() != "key_reuse" {
			t.Fatal(e)
		}
		var n int
		check(t, x.row("select count(*) from receipts where request_key='same'").Scan(&n))
		if n != 2 {
			t.Fatal("wrong receipt count")
		}
		return nil
	}))
}

// Exit after the commit without conveying any result to the parent.
func TestJoinProcess(t *testing.T) {
	db := os.Getenv("SHADOW_CHILD")
	if db == "" {
		t.Skip("spawned by TestForkSchedules")
	}
	name := map[string]string{"forward": "fork-history", "reversed": "fork-history-reversed"}[db]
	r := root(t)
	src, e := os.ReadFile(r + "/examples/fork.yaml")
	check(t, e)
	plan, d := Compile(src, r)
	if d != nil {
		t.Fatal(d)
	}
	schedule := object(plan.files["acceptance/schedules/"+name+".json"])
	data := schedule["payloads"].(obj)
	s := Simulation{Plan: plan, DB: connect(t, "KERNEL", db), Now: time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)}
	s.ID = func(kind, name string) string {
		i, e := strconv.Atoi(name)
		check(t, e)
		return schedule["eventIds"].([]any)[i-1].(string)
	}
	_, e = s.Apply(t.Context(), data["p1"].(obj)["run"].(string), "scount", "submit", data["p5"].(obj))
	check(t, e)
	os.Exit(75)
}

func roleProbes(t *testing.T, s *Simulation, db string) {
	ctx := t.Context()
	check(t, s.transact(ctx, func(x *transaction) error {
		for _, reader := range []string{"shadow_directory", "shadow_retention"} {
			check(t, x.one("insert into scope_directory values('company','demo',$1,1,true)", reader))
		}
		return nil
	}))
	for _, role := range []string{"DIRECTORY", "RETENTION", "ISSUER", "EFFECT", "RECONCILE"} {
		c := connect(t, role, db)
		probe := &Simulation{DB: c, Plan: s.Plan, Now: s.Now}
		check(t, probe.transact(ctx, func(x *transaction) error {
			switch role {
			case "DIRECTORY", "RETENTION":
				var n int
				check(t, x.row("select count(*) from scope_directory").Scan(&n))
				if n != 1 {
					t.Fatalf("%s sees %d assignments", role, n)
				}
				return x.one("insert into directory_audit(tenant,ns,reader,revision,scan) values ('company','demo',session_user,1,'scan')")
			case "ISSUER":
				check(t, x.one("insert into subject_authority(tenant,authority,subject_id,owning_ns,provenance) values('company','fixture','subject','demo',$1) on conflict(tenant,authority,subject_id) do nothing", hash("scope")))
				var n int
				check(t, x.row("select count(*) from subject_authority").Scan(&n))
				if n != 1 {
					t.Fatal("missing authority")
				}
				_, e := x.Exec(ctx, "set local app.ns='other'")
				check(t, e)
				check(t, x.row("select count(*) from subject_authority").Scan(&n))
				if n != 0 {
					t.Fatal("issuer scope leak")
				}
			case "EFFECT", "RECONCILE":
				_, e := x.Exec(ctx, "select * from effect_history")
				return e
			}
			return nil
		}))
		denied := map[string]string{"ISSUER": "delete from subject_authority", "RETENTION": "delete from receipts", "EFFECT": "update tasks set epoch=2", "RECONCILE": "update effects set state='UNKNOWN'", "DIRECTORY": "update scope_directory set enabled=false"}
		_, e := c.Exec(ctx, "set search_path=tessora,pg_catalog")
		check(t, e)
		_, e = c.Exec(ctx, denied[role])
		expectSQL(t, e, "42501")
	}
}
