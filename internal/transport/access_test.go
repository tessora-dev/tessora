package transport

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/tessora/examples/newchat"
	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/store"
)

type lab struct {
	t        *testing.T
	db       store.Store
	admin    *pgxpool.Pool
	scope    store.Principal
	now      time.Time
	api      http.Handler
	sessions map[string]store.Session
}

func accessLab(t *testing.T) *lab {
	t.Helper()
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires tests/integration.sh")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, err)
	t.Cleanup(pool.Close)
	admin, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, err)
	t.Cleanup(admin.Close)
	l := &lab{t: t, admin: admin, scope: store.Principal{Tenant: "acme", Namespace: "n" + strings.ToLower(rand.Text()), Actor: "kernel"}, now: time.Now().UTC().Truncate(time.Second), sessions: map[string]store.Session{}}
	pack, err := procurementpack.New()
	check(t, err)
	l.db = bpm.Install(store.Store{Pack: pack, Pool: pool, ID: rand.Text, Now: func() time.Time { return l.now }})
	l.api = AccessWithAdapter(l.db, l.scope, nil, newchat.Card)
	for name, role := range map[string]string{"bob": "manager", "john": "manager", "may": "buyer", "peter": "buyer", "david": "delegate", "a": "vendor", "b": "vendor"} {
		l.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,manager,unit) VALUES('acme',$1,$2,'https://test.invalid',$2,$3,'john','sales')", name, role)
		s, err := l.db.NewSession(ctx, l.scope, "https://test.invalid", name, l.now.Add(time.Hour))
		check(t, err)
		l.sessions[name] = s
	}
	l.exec("INSERT INTO wf.authority VALUES('acme',$1,'mandate','john','approve','sales',3000000,'TWD',$2,$3,'director',1)", l.now.Add(-time.Hour), l.now.Add(time.Hour))
	l.exec("INSERT INTO wf.delegation VALUES('acme',$1,'delegated','john','david','approve','sales',3000000,'TWD',$2,$3,1)", l.now, l.now.Add(time.Minute))
	return l
}
func (l *lab) exec(sql string, args ...any) {
	l.t.Helper()
	_, err := l.admin.Exec(l.t.Context(), sql, append([]any{l.scope.Namespace}, args...)...)
	check(l.t, err)
}
func (l *lab) count(query string, want int) {
	l.t.Helper()
	var n int
	check(l.t, l.admin.QueryRow(l.t.Context(), "SELECT count(*) FROM wf."+query, l.scope.Namespace).Scan(&n))
	if n != want {
		l.t.Fatalf("%s got %d want %d", query, n, want)
	}
}
func (l *lab) task(kind string) string {
	l.t.Helper()
	id, err := bpm.OpenHuman(l.t.Context(), l.db, l.scope, bpm.Assignment{Run: rand.Text(), Visit: rand.Text(), Kind: kind, Requester: "bob", Unit: "sales", Amount: "3000000", Currency: "TWD", Document: "revision-2"})
	check(l.t, err)
	return "human-tasks/" + id
}

type obj = map[string]any

func (l *lab) call(user, path string, body obj, status int, action ...string) obj {
	l.t.Helper()
	method := "GET"
	if body != nil {
		method = "POST"
	}
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "/v1/namespaces/"+l.scope.Namespace+"/"+path, bytes.NewReader(b))
	s := l.sessions[user]
	r.Header.Set("Authorization", "Bearer "+s.Token)
	r.Header.Set("Idempotency-Key", rand.Text())
	if len(action) > 0 {
		r.Header.Set("NewChat-Session", action[0])
	}
	w := httptest.NewRecorder()
	l.api.ServeHTTP(w, r)
	if w.Code != status {
		l.t.Fatalf("%s %s got %d want %d %s", user, path, w.Code, status, w.Body)
	}
	if status >= 400 && (bytes.Contains(w.Body.Bytes(), []byte("handle")) || bytes.Contains(w.Body.Bytes(), []byte("private"))) {
		l.t.Fatal("denial leaked data")
	}
	if path == "human-tasks" {
		var tasks []obj
		check(l.t, json.Unmarshal(w.Body.Bytes(), &tasks))
		return obj{"count": len(tasks)}
	}
	var out obj
	check(l.t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}
func decision(task obj) obj {
	return obj{"revision": task["revision"], "action": "approve", "evidenceDigest": task["evidenceDigest"], "comment": "reviewed", "fields": obj{}}
}

func TestT13(t *testing.T) {
	l := accessLab(t)
	path := l.task("manager")
	l.call("bob", path+"/claim", obj{"revision": 1}, 403)
	l.call("bob", path+"/claim", obj{"revision": 1, "actor": "john"}, 422)
	body := decision(l.call("john", path, nil, 200))
	l.call("bob", path+"/decisions", body, 403)
	body["actor"] = "john"
	l.call("bob", path+"/decisions", body, 422)
	l.count("decision WHERE ns=$1", 0)
	l.count("audit WHERE ns=$1 AND action='decide' AND outcome='allow'", 0)
}
func TestT14(t *testing.T) {
	l := accessLab(t)
	path := l.task("buyer")
	if l.call("may", "human-tasks", nil, 200)["count"] != 1 {
		t.Fatal("missing task")
	}
	l.call("may", path+"/claim", obj{"revision": 1}, 200)
	if l.call("peter", "human-tasks", nil, 200)["count"] != 0 {
		t.Fatal("owner isolation")
	}
	task := l.call("may", path, nil, 200)
	body := decision(task)
	l.call("peter", path+"/decisions", body, 403)
	body["revision"] = 1
	l.call("may", path+"/decisions", body, 409)
	body = decision(task)
	card := l.call("may", path+"/action-sessions", obj{"revision": 2, "action": "approve", "evidenceDigest": task["evidenceDigest"]}, 201)
	token := card["sessionId"].(string)
	l.call("peter", path+"/decisions", body, 403, token)
	l.call("may", path+"/decisions", body, 200, token)
	l.call("may", path+"/decisions", body, 409)
	l.count("decision WHERE ns=$1 AND actor='may' AND represented='may'", 1)
}
func TestT15(t *testing.T) {
	l := accessLab(t)
	first, second := l.task("manager"), l.task("manager")
	l.call("david", first+"/decisions", decision(l.call("david", first, nil, 200)), 200)
	body := decision(l.call("david", second, nil, 200))
	l.now = l.now.Add(time.Minute)
	l.call("david", second+"/decisions", body, 403)
	l.count("decision WHERE ns=$1 AND actor='david' AND represented='john' AND delegation_id='delegated' AND mandate_id='mandate'", 1)
	l.count("decision WHERE ns=$1", 1)
}
func TestT16(t *testing.T) {
	l := accessLab(t)
	for _, v := range []string{"a", "b"} {
		l.exec("INSERT INTO wf.invitation VALUES('acme',$1,'rfq',$2,$2,$3,1)", v, l.now.Add(time.Hour))
		l.exec("INSERT INTO wf.bid_access VALUES('acme',$1,$2,'rfq',$2,$3,$4)", v, "artifact-"+v, obj{"private": v})
	}
	l.call("a", "rfqs/rfq/bids/b", nil, 404)
	l.call("a", "artifacts/artifact-b", nil, 404)
	handle := l.call("b", "artifacts/artifact-b", nil, 200)["handle"].(string)
	l.call("a", "read-handles/"+handle, nil, 404)
	l.count("audit WHERE ns=$1 AND actor='a' AND outcome='deny'", 3)
	// Keep the invitation and permission rows intact while removing the runtime binding.
	original := l.api
	unbound := l.db
	unbound.Pack = unbound.Pack.WithRuntime(domainpack.Runtime{})
	l.api = AccessWithAdapter(unbound, l.scope, nil, newchat.Card)
	l.call("b", "read-handles/"+handle, nil, 404)
	l.call("b", "artifacts/artifact-b", nil, 404)
	l.api = original
	l.call("b", "read-handles/"+handle, nil, 200)
	l.call("a", "rfqs/rfq/bids/a", nil, 200)
	l.now = l.now.Add(90 * time.Second)
	l.call("b", "read-handles/"+handle, nil, 404)
	// A session ends at its own expiry.
	l.call("a", "rfqs/rfq/bids/a", nil, 200)
	l.now = l.now.Add(time.Hour)
	l.call("a", "rfqs/rfq/bids/a", nil, 401)
}

func TestLivePolicyAndCards(t *testing.T) {
	l := accessLab(t)
	path := l.task("manager")
	task := l.call("john", path, nil, 200)
	card := l.call("john", path+"/action-sessions", obj{"revision": 1, "action": "approve", "evidenceDigest": task["evidenceDigest"]}, 201)["sessionId"].(string)
	body := decision(task)
	l.call("david", path+"/decisions", body, 403, card)
	l.now = l.now.Add(2 * time.Minute)
	l.call("john", path+"/decisions", body, 403, card)
	body["evidenceDigest"] = "other"
	l.call("john", path+"/decisions", body, 409)
	l.exec("UPDATE wf.authority SET limit_minor=2999999 WHERE ns=$1")
	l.call("john", path+"/decisions", decision(task), 403)
	l.exec("UPDATE wf.member SET active=false WHERE ns=$1 AND actor='john'")
	l.call("john", path, nil, 401)
	l.count("decision WHERE ns=$1", 0)
}

func TestClaimRace(t *testing.T) {
	l := accessLab(t)
	path := l.task("buyer")
	gate := make(chan struct{})
	statuses := make(chan int, 2)
	for _, user := range []string{"may", "peter"} {
		go func() {
			req := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/"+path+"/claim", bytes.NewBufferString(`{"revision":1}`))
			req.Header.Set("Authorization", "Bearer "+l.sessions[user].Token)
			req.Header.Set("Idempotency-Key", rand.Text())
			w := httptest.NewRecorder()
			<-gate
			l.api.ServeHTTP(w, req)
			statuses <- w.Code
		}()
	}
	close(gate)
	a, b := <-statuses, <-statuses
	if !(a == 200 && b == 403 || a == 403 && b == 200) {
		t.Fatal(a, b)
	}
	l.count("human_task WHERE ns=$1 AND status='CLAIMED' AND revision=2", 1)
}

func TestDirectoryChange(t *testing.T) {
	l := accessLab(t)
	path := l.task("manager")
	old := l.call("john", path, nil, 200)
	l.exec("UPDATE wf.member SET manager=NULL,revision=revision+1 WHERE ns=$1 AND actor='bob'")
	l.call("john", path+"/decisions", decision(old), 403)
	l.count("human_task WHERE ns=$1 AND status='INCIDENT' AND assignee IS NULL", 1)
	l.exec("UPDATE wf.member SET manager='john',revision=revision+1 WHERE ns=$1 AND actor='bob'")
	l.call("john", path+"/decisions", decision(old), 409)
	fresh := l.call("john", path, nil, 200)
	l.call("john", path+"/decisions", decision(fresh), 200)
	l.count("decision WHERE ns=$1 AND revision=3", 1)
}
func TestWorkerGrantRevocation(t *testing.T) {
	l := accessLab(t)
	ctx := t.Context()
	p := l.scope
	p.Namespace = "lab"
	src, err := os.ReadFile("../../examples/fork.yaml")
	check(t, err)
	plan, err := l.db.Pack.Compile(src)
	check(t, err)
	rel, err := l.db.Publish(ctx, p, rand.Text(), src, plan.LockDigest())
	check(t, err)
	run, err := l.db.Start(ctx, p, rand.Text(), rel.ID, "grant-test", obj{"text": "hello"})
	check(t, err)
	var id, dispatch string
	check(t, l.admin.QueryRow(ctx, "SELECT id,dispatch_id FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND pool='echo'", p.Tenant, p.Namespace, run.ID).Scan(&id, &dispatch))
	p.Actor, p.Pool = "worker-echo", "echo"
	lease, err := l.db.Claim(ctx, p, rand.Text(), id, dispatch)
	check(t, err)
	_, err = l.admin.Exec(ctx, "UPDATE wf.grants SET revoked_at=now() WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, lease.Grant)
	check(t, err)
	if _, err = l.db.Renew(ctx, p, rand.Text(), id, lease.Attempt, lease.Epoch); err != store.ErrStale {
		t.Fatal(err)
	}
	result := store.Result{Run: run.ID, Task: id, Dispatch: dispatch, Attempt: lease.Attempt, Epoch: lease.Epoch, Payload: obj{"text": "hello"}, Status: "success"}
	if err = l.db.Apply(ctx, p, rand.Text(), result); err != store.ErrStale {
		t.Fatal(err)
	}
}

func TestCardPolicyRevisionAndReplay(t *testing.T) {
	l := accessLab(t)
	path := l.task("manager")
	task := l.call("john", path, nil, 200)
	old := l.call("john", path+"/action-sessions", obj{"revision": 1, "action": "approve", "evidenceDigest": task["evidenceDigest"]}, 201)
	l.exec("UPDATE wf.authority SET revision=revision+1 WHERE ns=$1")
	l.call("john", path+"/decisions", decision(task), 403, old["sessionId"].(string))
	card := l.call("john", path+"/action-sessions", obj{"revision": 1, "action": "approve", "evidenceDigest": task["evidenceDigest"]}, 201)
	key := rand.Text()
	for _, want := range []int{200, 200, 409} {
		body := decision(task)
		if want == 409 {
			body["comment"] = "changed"
		}
		data, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/"+path+"/decisions", bytes.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+l.sessions["john"].Token)
		r.Header.Set("NewChat-Session", card["sessionId"].(string))
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		l.api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	l.count("decision WHERE ns=$1 AND mandate_revision=2", 1)
}
