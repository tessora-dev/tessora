package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	procurementpack "example.com/tessora/examples/procurement/pack"
	shipment "example.com/tessora/examples/shipment"
	"example.com/tessora/internal/blob"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
	sdk "example.com/tessora/sdk/go"
)

// Pilot identities and business fields belong to this fixture only. The admin
// connection is used exclusively for provisioning and independent observations.
type pilot044 struct {
	*lab
	broker                                     Broker
	consumer                                   jetstream.Consumer
	endpoint, owner, worker, signal, job, path string
	signing                                    ed25519.PrivateKey
	src, dst, review                           store.Release
	split                                      int
	rows                                       []*row044
}
type row044 struct {
	Root       string  `json:"root"`
	Current    string  `json:"current"`
	Kind       string  `json:"kind"`
	Status     string  `json:"status"`
	Attempts   int     `json:"attempts"`
	Results    int     `json:"results"`
	Receipts   int     `json:"receipts"`
	Latency    float64 `json:"latency_ms"`
	Migrated   bool    `json:"migrated"`
	key, route string
	body       obj
	started    time.Time
}

func setup044(t *testing.T, tenant string, split int) *pilot044 {
	return setupWorker044(t, tenant, split, launch044)
}

func setupWorker044(t *testing.T, tenant string, split int, launch func(*testing.T, access044)) *pilot044 {
	ctx := t.Context()
	admin, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, e)
	t.Cleanup(admin.Close)
	login := "pilot_" + tenant
	pool, e := pgxpool.New(ctx, os.Getenv("TESSORA_PILOT_"+strings.ToUpper(tenant)))
	check(t, e)
	t.Cleanup(pool.Close)
	pack, e := procurementpack.New()
	check(t, e)
	bucket, e := blob.Open(ctx, os.Getenv("TESSORA_TEST_S3"), "tessora", os.Getenv("TESSORA_TEST_S3_SECRET"), false)
	check(t, e)
	l := &lab{t: t, admin: admin, scope: store.Principal{Tenant: tenant, Namespace: "lab", Actor: "kernel"}, now: time.Now().UTC(), sessions: map[string]store.Session{}, db: bpm.Install(store.Store{Pack: pack, Pool: pool, Objects: bucket, WorkflowRecovery: true, ID: rand.Text, Now: time.Now})}
	check(t, l.db.CheckBinding(ctx, l.scope, login))
	for name, role := range map[string]string{"ops": "workflow-operator", "bob": "manager", "john": "manager", "peter": "buyer"} {
		l.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,manager,unit) VALUES($2,$1,$3,'https://test.invalid',$3,$4,'john','sales')", tenant, name, role)
		l.fresh(name)
	}
	l.exec("INSERT INTO wf.authority VALUES($2,$1,'mandate','john','approve','sales',3000000,'TWD',$3,$4,'director',1)", tenant, l.now.Add(-time.Hour), l.now.Add(time.Hour))
	l.api = AccessHandler(l.db, l.scope, nil)
	b, c, server := broker044(t, l)
	p := &pilot044{lab: l, broker: b, consumer: c, owner: rand.Text(), signal: rand.Text(), split: split}
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	check(t, e)
	p.signing = priv
	token := rand.Text()
	p.worker = token
	owner := l.scope
	owner.Actor = "bob"
	sessions := map[string]store.Principal{p.owner: owner, token: b.Workers["echo"]}
	mux := http.NewServeMux()
	mux.Handle("POST /v1/namespaces/{namespace}/signals", SignalHandler(l.db, l.scope, p.signal, pub, "shipment", shipment.Handler))
	mux.Handle("/v1/namespaces/{namespace}/human-tasks/", l.api)
	mux.Handle("/v1/namespaces/{namespace}/registry/", l.api)
	mux.Handle("/", Traffic(l.db, sessions, Handler(l.db, sessions)))
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)
	p.endpoint = api.URL + "/v1/namespaces/lab/"
	_, err := RuntimeService{NC: b.JS.Conn(), DB: l.db, Service: b.Service, Workers: b.Workers}.Start(t.Context())
	check(t, err)
	launch(t, access044{tenant, api.URL, token, server.url, server.worker})
	_, leaf := l.nested039()
	p.src, p.dst = l.upgradePair(map040(leaf))
	p.review = l.mixedRelease("apiVersion: wf/v1\nkind: Workflow\nname: review\nversion: 1.0.0\nnamespace: lab\nstart: first\nnodes:\n" + strings.Replace(parallelReview, "quorum:2", "all", 1))
	return p
}

func (p *pilot044) request(path, token, key string, body obj, status int) obj {
	p.t.Helper()
	data, e := json.Marshal(body)
	check(p.t, e)
	method := "POST"
	if body == nil {
		method = "GET"
		data = nil
	}
	r, e := http.NewRequestWithContext(p.t.Context(), method, p.endpoint+path, bytes.NewReader(data))
	check(p.t, e)
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Idempotency-Key", key)
	r.Header.Set("Content-Type", "application/json")
	if path == "signals" {
		signed := append([]byte(p.scope.Tenant+"\nlab\n"), data...)
		r.Header.Set("Signal-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(p.signing, signed)))
	}
	resp, e := (&http.Client{Timeout: 10 * time.Second}).Do(r)
	check(p.t, e)
	defer resp.Body.Close()
	var result obj
	check(p.t, json.NewDecoder(resp.Body).Decode(&result))
	if resp.StatusCode != status {
		p.t.Fatalf("%s %s got %d want %d code %v", p.scope.Tenant, path, resp.StatusCode, status, result["code"])
	}
	return result
}

func (p *pilot044) admit(kind, path string, body obj) *row044 {
	p.t.Helper()
	row := &row044{key: rand.Text(), Kind: kind, body: body, route: path, started: time.Now()}
	out := p.request(path, p.owner, row.key, body, 202)
	row.Root = out["id"].(string)
	row.Current = row.Root
	p.rows = append(p.rows, row)
	return row
}
func (p *pilot044) op(action string, body obj) obj {
	body["action"] = action
	if p.job != "" {
		body["job"] = p.job
	}
	return p.request(p.path, p.sessions["ops"].Token, rand.Text(), body, 200)
}
func items044(i int) obj { return obj{"items": []any{fmt.Sprintf("batch-%d", i), "middle", "last"}} }
func (p *pilot044) plan() {
	seed := p.admit("map", "executions", obj{"businessKey": "seed", "input": items044(0), "releaseId": p.src.ID})
	p.path = "registry/runs/" + seed.Root + "/recovery"
	p.job = p.op("planUpgrade", obj{"reference": "OPS-44", "release": p.dst.ID})["job"].(string)
	p.op("setTraffic", obj{"revision": 0, "percent": p.split})
}
func (p *pilot044) route(i int, full bool) {
	var key string
	var bucket uint64
	for salt := 0; salt < 1024; salt++ {
		key = fmt.Sprintf("batch-%d-%d", i, salt)
		raw, _ := json.Marshal([]string{p.scope.Tenant, "lab", p.job, key})
		sum := sha256.Sum256(raw)
		bucket = binary.BigEndian.Uint64(sum[:8]) % 100
		if i > 2 || full || (int(bucket) < p.split) == (i == 1) {
			break
		}
	}
	row := p.admit("map", "traffic/"+p.job+"/executions", obj{"businessKey": key, "input": items044(i)})
	var correct bool
	check(p.t, p.admin.QueryRow(p.t.Context(), `SELECT a.bucket=$4 AND a.destination=$5 AND r.release_id=CASE WHEN $5 THEN $6 ELSE $7 END
 FROM wf.traffic_start a JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(a.tenant,a.ns,a.run_id)
 WHERE a.tenant=$1 AND a.ns='lab' AND a.job=$2 AND a.run_id=$3`, p.scope.Tenant, p.job, row.Root, int(bucket), full || int(bucket) < p.split, p.dst.ID, p.src.ID).Scan(&correct))
	if !correct {
		p.t.Fatal("routing mismatch")
	}
}

// Use an all-of barrier: neither the signed signal nor the worker alone can
// substitute for the assigned human decision.
func (p *pilot044) reviewOne(i int) {
	in := p.caseInput()
	row := p.admit("review", "executions", obj{"businessKey": fmt.Sprintf("review-%d", i), "releaseId": p.review.ID, "input": in})
	var id string
	check(p.t, p.admin.QueryRow(p.t.Context(), "SELECT id FROM wf.human_task WHERE tenant=$1 AND ns='lab' AND run_id=$2 AND status='CLAIMED'", p.scope.Tenant, row.Root).Scan(&id))
	path := "human-tasks/" + id
	token := p.sessions["john"].Token
	task := p.request(path, token, "", nil, 200)
	ev := rand.Text()
	signal := obj{"eventId": ev, "caseId": in["caseId"], "revision": 1, "correlation": "poId", "reference": "order", "payload": obj{"receipt": "sealed"}}
	for range 2 {
		p.request("signals", p.signal, ev, signal, 202)
	}
	p.until("worker before approval", func() bool {
		var done bool
		check(p.t, p.admin.QueryRow(p.t.Context(), `SELECT EXISTS(SELECT FROM wf.outputs o JOIN wf.tasks t ON (t.tenant,t.ns,t.id)=(o.tenant,o.ns,o.task_id) WHERE t.tenant=$1 AND t.ns='lab' AND t.run_id=$2)`, p.scope.Tenant, row.Root).Scan(&done))
		return done
	})
	if p.request("executions/"+row.Root, p.owner, "", nil, 200)["status"] == "COMPLETED" {
		p.t.Fatal("review skipped")
	}
	p.request(path+"/decisions", token, rand.Text(), decision(task), 200)
}

func (p *pilot044) pump(gate *FairGate) {
	// Keep manual sweep checkpoints for upgrade assertions. Only the
	// publication path changes when running the 0.45 variant.
	publish := func(ctx context.Context) (bool, error) {
		sent := false
		err := p.broker.Relay(ctx, func() { sent = true })
		return sent, err
	}
	if gate != nil {
		lane, err := NewFairLane(p.broker, gate, 4)
		check(p.t, err)
		publish = func(ctx context.Context) (bool, error) {
			dispatch, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			d, err := lane.lanes[0].dispatcher.Dispatch(dispatch)
			return d.ID != "", err
		}
	}
	ctx, cancel := context.WithCancel(p.t.Context())
	done := make(chan error, 2)
	go func() {
		var failure error
		p.broker.RunResults(ctx, p.consumer, func(_ jetstream.Msg, e error) {
			if e != nil {
				failure = e
				cancel()
			}
		})
		done <- failure
	}()
	go func() {
		for ctx.Err() == nil {
			sent, e := publish(ctx)
			if e != nil && ctx.Err() == nil {
				done <- e
				cancel()
				return
			}
			if !sent {
				time.Sleep(5 * time.Millisecond)
			}
		}
		done <- nil
	}()
	p.t.Cleanup(func() {
		cancel()
		for range 2 {
			if e := <-done; e != nil {
				p.t.Error(e)
			}
		}
	})
}
func (p *pilot044) until(stage string, f func() bool) {
	p.t.Helper()
	for start := time.Now(); time.Since(start) < 60*time.Second; time.Sleep(10 * time.Millisecond) {
		if f() {
			return
		}
	}
	p.t.Fatalf("%s timed out during %s", p.scope.Tenant, stage)
}

func (p *pilot044) count044(query string) int {
	p.t.Helper()
	var n int
	check(p.t, p.admin.QueryRow(p.t.Context(), "SELECT count(*) FROM wf."+query, p.scope.Tenant).Scan(&n))
	return n
}

func (p *pilot044) run(n, rounds int, settled chan struct{}, peer <-chan struct{}) {
	p.t.Helper()
	ctx := p.t.Context()
	// Exercise a scoped pre-drain rollback, then resume partial routing.
	p.op("setTraffic", obj{"revision": 1, "percent": 0})
	token := p.sessions["ops"].Token
	rival := p.request(p.path, token, rand.Text(), obj{"action": "planUpgrade", "reference": "OPS-45", "release": p.dst.ID}, 200)["job"]
	p.request(p.path, token, rand.Text(), obj{"action": "setTraffic", "job": rival, "revision": 0, "percent": 100}, 409)
	p.request(p.path, token, rand.Text(), obj{"action": "autoUpgrade", "job": rival}, 409)
	p.request(p.path, token, rand.Text(), obj{"action": "abortUpgrade", "job": rival}, 200)
	p.op("setTraffic", obj{"revision": 2, "percent": p.split})
	for i := 1; i <= n; i++ {
		p.route(i, false)
	}
	p.reviewOne(0)
	// Hold the timer lane at the first settled window to make the upgrade
	// boundary deterministic. Results and dispatch remain live throughout.
	p.until("first window", func() bool { return p.count044("outputs WHERE tenant=$1 AND ns='lab'") == 2*(n+1)+1 })
	// Neither tenant may cut over until both have completed the first window.
	close(settled)
	select {
	case <-peer:
	case <-time.After(60 * time.Second):
		p.t.Fatal("peer did not reach first window")
	}
	p.op("setTraffic", obj{"revision": 3, "percent": 100})
	p.op("autoUpgrade", obj{})
	p.route(n+1, true)
	p.until("migration", func() bool {
		_, e := p.db.StepUpgrade(ctx, p.scope, 8)
		check(p.t, e)
		return p.count044("upgrade_job WHERE tenant=$1 AND ns='lab' AND phase='finished'") == 1
	})
	for _, row := range p.rows {
		if row.Kind == "map" {
			var state, release string
			check(p.t, p.admin.QueryRow(ctx, `SELECT r.state,coalesce(u.successor,r.id),coalesce(s.release_id,r.release_id)
 FROM wf.runs r LEFT JOIN wf.upgrade_item u ON (r.tenant,r.ns,r.id)=(u.tenant,u.ns,u.run_id) AND u.job=$3
 LEFT JOIN wf.runs s ON (s.tenant,s.ns,s.id)=(u.tenant,u.ns,u.successor)
 WHERE r.tenant=$1 AND r.ns='lab' AND r.id=$2`, p.scope.Tenant, row.Root, p.job).Scan(&state, &row.Current, &release))
			row.Migrated = row.Root != row.Current
			if release != p.dst.ID || row.Migrated != (state == "CONTINUED") {
				p.t.Fatal("wrong successor")
			}
		}
	}
	if !p.rows[0].Migrated || p.rows[1].Migrated || !p.rows[2].Migrated {
		p.t.Fatal("missing source or destination cohort")
	}
	p.settle()
	for i := 1; i < rounds; i++ {
		for k := 0; k < n; k++ {
			p.route(n*i+2+k, true)
		}
		p.reviewOne(i)
		p.settle()
	}
	p.op("stopTraffic", obj{})
	for _, row := range p.rows {
		if p.request(row.route, p.owner, row.key, row.body, 202)["id"] != row.Root {
			p.t.Fatal("replay lost original receipt")
		}
	}
	p.request("traffic/"+p.job+"/executions", p.owner, rand.Text(), p.rows[1].body, 409)
}

// Observe completed roots once per pass. Report elapsed time from first
// admission to observation, including controlled pauses and migration.
func (p *pilot044) settle() {
	p.until("completion", func() bool {
		_, e := p.db.Drain(p.t.Context(), p.scope, 16)
		check(p.t, e)
		finished := true
		for _, r := range p.rows {
			if r.Status == "COMPLETED" {
				continue
			}
			run, e := p.db.Get(p.t.Context(), p.scope, r.Current)
			check(p.t, e)
			r.Status = run.Status
			switch r.Status {
			case "COMPLETED":
				r.Latency = float64(time.Since(r.started).Microseconds()) / 1000
			case "RUNNING", "WAITING":
				finished = false
			default:
				p.t.Fatalf("unexpected %s state %s", r.Kind, r.Status)
			}
		}
		return finished
	})
}

func (p *pilot044) reconcile(n, rounds int) {
	expectedRoots, total := len(p.rows), 0
	for _, r := range p.rows {
		expected := 1
		if r.Kind == "map" {
			expected = 3
		}
		total += expected
		check(p.t, p.admin.QueryRow(p.t.Context(), `WITH family AS (
 SELECT id FROM wf.runs WHERE tenant=$1 AND ns='lab' AND id IN ($2,$3)
 UNION SELECT child_id FROM wf.children WHERE tenant=$1 AND ns='lab' AND run_id IN ($2,$3))
 SELECT count(a.id),count(o.task_id),
 (SELECT count(*) FROM wf.inbox WHERE tenant=$1 AND ns='lab' AND id=$4 AND disposition->'Value'->>'id'=$2)
 FROM wf.tasks t JOIN family f ON f.id=t.run_id
 LEFT JOIN wf.attempts a ON (a.tenant,a.ns,a.task_id)=(t.tenant,t.ns,t.id)
 LEFT JOIN wf.outputs o ON (o.tenant,o.ns,o.task_id,o.epoch)=(a.tenant,a.ns,a.task_id,a.epoch)
 WHERE t.tenant=$1 AND t.ns='lab'`, p.scope.Tenant, r.Root, r.Current, r.key).Scan(&r.Attempts, &r.Results, &r.Receipts))
		if r.Attempts != expected || r.Results != expected || r.Receipts != 1 {
			p.t.Fatalf("%s counts attempts=%d results=%d receipts=%d", r.Kind, r.Attempts, r.Results, r.Receipts)
		}
		if r.Migrated {
			expectedRoots++
		}
		if r.Kind == "map" {
			var ordered bool
			check(p.t, p.admin.QueryRow(p.t.Context(), `SELECT coalesce(snapshot->'Summary'->'upgraded'=(SELECT jsonb_agg(jsonb_build_object('text',value) ORDER BY ordinal) FROM jsonb_array_elements($3::jsonb) WITH ORDINALITY AS x(value,ordinal)),false) FROM wf.runs WHERE tenant=$1 AND ns='lab' AND id=$2`, p.scope.Tenant, r.Current, r.body["input"].(obj)["items"]).Scan(&ordered))
			if !ordered {
				p.t.Fatal("wrong ordered Map summary")
			}
		}
	}
	roots := p.count044("runs r WHERE r.tenant=$1 AND r.ns='lab' AND NOT EXISTS(SELECT FROM wf.children c WHERE (c.tenant,c.ns,c.child_id)=(r.tenant,r.ns,r.id))")
	if len(p.rows) != rounds*(n+1)+2 || p.count044("human_task WHERE tenant=$1 AND ns='lab' AND assignee='john' AND status='DECIDED'") != rounds || p.count044("traffic_start WHERE tenant=$1 AND ns='lab'") != n*rounds+1 || roots != expectedRoots || p.count044("runs WHERE tenant=$1 AND ns='lab' AND state NOT IN ('COMPLETED','CONTINUED')") != 0 || p.count044("outputs WHERE tenant=$1 AND ns='lab'") != total || p.count044("signals WHERE tenant=$1 AND ns='lab' AND consumed_by IS NOT NULL") != rounds {
		p.t.Fatal("ledger totals disagree")
	}
	p.t.Logf("%s roots=%d migrated=%d results=%d", p.scope.Tenant, len(p.rows), expectedRoots-len(p.rows), total)
}

func TestPilot044(t *testing.T) {
	if os.Getenv("TESSORA_LOAD") != "pilot044" {
		t.Skip("requires tests/pilot044/run.sh")
	}
	exe, e := os.Executable()
	check(t, e)
	fexe, e := os.Open(exe)
	check(t, e)
	digest := sha256.New()
	_, e = io.Copy(digest, fexe)
	check(t, e)
	check(t, fexe.Close())
	t.Logf("pilot binary sha256=%x", digest.Sum(nil))
	n, e := strconv.Atoi(os.Getenv("TESSORA_PILOT_BATCH"))
	check(t, e)
	if n < 2 || n > 10 {
		t.Fatal("batch must be 2..10")
	}
	rounds, e := strconv.Atoi(os.Getenv("TESSORA_PILOT_ROUNDS"))
	check(t, e)
	if rounds < 1 || rounds > 100 {
		t.Fatal("rounds must be 1..100")
	}
	launch := launch044
	var restart access044
	if os.Getenv("TESSORA_RECOVERY_046") == "1" {
		launch = func(_ *testing.T, access access044) { restart = access }
	}
	a, b := setupWorker044(t, "acme", 30, launch), setup044(t, "beta", 70)
	a.plan()
	b.plan()
	for _, pair := range [][2]*pilot044{{a, b}, {b, a}} {
		p, other := pair[0], pair[1]
		// Probe real queued work before either relay is allowed to dispatch.
		var id, dispatch string
		check(t, p.admin.QueryRow(t.Context(), "SELECT id,dispatch_id FROM wf.tasks WHERE tenant=$1 AND ns='lab' AND state='QUEUED' LIMIT 1", p.scope.Tenant).Scan(&id, &dispatch))
		// ADR 007 retired the claim over HTTP, and TestRouteParity proves
		// that nobody finds a handler. The store still refuses a member
		// and the pool of another tenant.
		if _, e := p.db.Claim(t.Context(), p.scope, rand.Text(), id, dispatch); !errors.Is(e, store.ErrDenied) {
			t.Fatal("a member claimed a task", e)
		}
		if _, e := other.db.Claim(t.Context(), other.broker.Workers["echo"], rand.Text(), id, dispatch); !errors.Is(e, store.ErrHidden) {
			t.Fatal("cross-scope claim", e)
		}
		if testSQL(t, p.broker, "SELECT count(*) FROM wf.tasks WHERE tenant=$1 AND id=$2 AND state='QUEUED' AND epoch=0", p.scope.Tenant, id) != 1 {
			t.Fatal("a refused claim changed the task")
		}
		p.request("executions", p.worker, rand.Text(), p.rows[0].body, 403)
		p.request("traffic/"+p.job+"/executions", p.worker, rand.Text(), obj{"businessKey": "worker", "input": items044(1)}, 403)
		for _, token := range []string{p.worker, other.sessions["ops"].Token} {
			p.request(p.path, token, rand.Text(), obj{"action": "abortUpgrade", "job": p.job}, 401)
		}
		path := "traffic/" + other.job + "/executions"
		p.request(path, other.owner, rand.Text(), obj{"businessKey": "foreign", "input": items044(1)}, 401)
		p.request(path, p.owner, rand.Text(), obj{"businessKey": "cross", "input": items044(1)}, 404)
		if _, e := p.db.Get(t.Context(), other.scope, other.rows[0].Root); e != store.ErrHidden {
			t.Fatal("cross-scope access", e)
		}
		if _, e := p.db.Start(t.Context(), other.scope, rand.Text(), other.src.ID, "foreign", items044(1)); e == nil {
			t.Fatal("cross-scope start accepted")
		}
	}
	var gate *FairGate
	if os.Getenv("TESSORA_PILOT_FAIR") == "1" {
		gate, e = NewFairGate(32, map[string]Share{"acme": {Weight: 1, Rate: 8}, "beta": {Weight: 1, Rate: 28}})
		check(t, e)
		t.Log("shared dispatch gate enabled, total=32 acme=8 beta=28 pending=4")
	}
	if restart.Tenant != "" {
		recover046(t, a, b, gate, restart)
	}
	t.Run("concurrent", func(t *testing.T) {
		settled := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
		for i, p := range []*pilot044{a, b} {
			t.Run(p.scope.Tenant, func(t *testing.T) {
				t.Parallel()
				fork := *p.lab
				fork.t = t
				p.lab = &fork
				p.pump(gate)
				p.run(n, rounds, settled[i], settled[1-i])
				p.reconcile(n, rounds)
			})
		}
	})
	if t.Failed() {
		return
	}
	data, e := json.Marshal(map[string][]*row044{"acme": a.rows, "beta": b.rows})
	check(t, e)
	f, e := os.OpenFile(os.Getenv("TESSORA_PILOT_REPORT"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	check(t, e)
	_, e = f.Write(data)
	check(t, e)
	check(t, f.Close())
}

// Keep database and object credentials out of the worker process. Closing
// the pipe also stops the worker if its parent exits.
type access044 struct{ Tenant, API, Token, Broker, Password string }

func TestWorker044(t *testing.T) {
	if os.Getenv("TESSORA_PILOT_WORKER") != "1" {
		t.Skip("pilot subprocess")
	}

	for _, v := range os.Environ() {
		if strings.HasPrefix(v, "TESSORA_") && !strings.HasPrefix(v, "TESSORA_PILOT_WORKER=") {
			t.Fatal("unexpected credentials")
		}
	}
	var a access044
	d := json.NewDecoder(os.Stdin)
	check(t, d.Decode(&a))
	nc, e := nats.Connect(a.Broker, nats.UserInfo("echo", a.Password), nats.CustomInboxPrefix("_INBOX.echo"), nats.NoReconnect())
	check(t, e)
	defer nc.Close()
	js, e := jetstream.New(nc)
	check(t, e)
	// The instance name is the pod's, and a process that restarts in the
	// pod keeps it. That lets the replacement take over the crashed
	// worker's claim.
	w := sdk.Worker{JS: js, Tenant: a.Tenant, Namespace: "lab", Pool: "echo", Instance: "pilot-worker", Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 50, MemoryMiB: 32, Slots: 1}}}
	if os.Getenv("EXIT_AFTER_CLAIM_046") == "1" {
		w.Claimed = exitOnClaim046
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go func() { var end bool; _ = d.Decode(&end); stop() }()
	if e = w.Run(ctx); ctx.Err() == nil || e != nil && !errors.Is(e, context.Canceled) {
		t.Fatal("worker exited unexpectedly", e)
	}
}

func launch044(t *testing.T, a access044) {
	timeout := "6m"
	if os.Getenv("TESSORA_LOAD") == "fair045" && os.Getenv("TESSORA_FAIR_SUSTAINED") == "1" {
		timeout = "140m"
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestWorker044$", "-test.timeout="+timeout)
	cmd.Env = []string{"TESSORA_PILOT_WORKER=1"}
	cmd.Dir = t.TempDir()
	pipe, e := cmd.StdinPipe()
	check(t, e)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	check(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		pipe.Close()
		select {
		case e := <-done:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(10 * time.Second):
			cmd.Process.Kill()
			<-done
			t.Error("worker failed to exit")
		}
	})
	check(t, json.NewEncoder(pipe).Encode(a))
}
