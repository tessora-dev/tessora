package transport

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"example.com/tessora/examples/erp"
	"example.com/tessora/examples/procurement/storage"
	"example.com/tessora/internal/runtime"
	"example.com/tessora/internal/store"
)

type agentLab struct {
	*lab
	broker Broker
	// url is the HTTP route. No worker uses it any more.
	url string
	// relays has the local address of each agent worker's sidecar, and
	// token is the file with their bearer token.
	relays  map[string]string
	token   string
	service RuntimeService
	nats    string
}

func agents(t *testing.T) *agentLab {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires tests/integration.sh")
	}
	return agentsAt(t, localNATS(t))
}

// agentsAt builds the lab on a broker that the test started. url carries
// the Controller's own credentials when the broker asks for them.
func agentsAt(t *testing.T, url string) *agentLab {
	l := evidenceLab(t)
	l.db.Agents = true
	l.db.Application = storage.Adapter{Provider: &erp.Fixture{Dir: t.TempDir()}}
	l.api = AccessHandler(l.db, l.scope, nil)
	b := testBroker(t, l.scope.Tenant, url)
	b.DB = l.db
	b.Service = l.scope
	_, err := b.Setup(t.Context())
	check(t, err)
	desk, err := b.AgentDesk(t.Context())
	check(t, err)
	server := httptest.NewServer(desk.Handler(map[string]string{"worker-one": "one", "worker-two": "two"}))
	t.Cleanup(server.Close)
	// The Controller answers the two agents' relays, and each agent has a
	// sidecar of its own.
	nc, err := nats.Connect(url)
	check(t, err)
	t.Cleanup(nc.Close)
	out := &agentLab{lab: l, broker: b, url: server.URL, relays: map[string]string{}, token: filepath.Join(t.TempDir(), "token"), nats: url,
		service: RuntimeService{NC: nc, DB: l.db, Service: l.scope, Workers: map[string]store.Principal{}, Agents: []string{"one", "two"}, Desk: desk}}
	_, err = out.service.Start(t.Context())
	check(t, err)
	check(t, os.WriteFile(out.token, []byte("local-token\n"), 0o600))
	for _, name := range out.service.Agents {
		out.relays[name] = out.relay(name).URL
	}
	return out
}

// relay starts the sidecar of one agent worker on its own connection.
func (l *agentLab) relay(name string) *httptest.Server {
	l.t.Helper()
	nc, err := nats.Connect(l.nats)
	check(l.t, err)
	l.t.Cleanup(nc.Close)
	relay := runtime.AgentRelay{NC: nc, Tenant: l.scope.Tenant, Namespace: l.scope.Namespace, Agent: name, Instance: "pod-" + name,
		Token: func() string { return "local-token" }}
	server := httptest.NewServer(relay.Handler())
	l.t.Cleanup(server.Close)
	return server
}

func (l *agentLab) worker(name string, once bool) *exec.Cmd {
	l.t.Helper()
	for range 4 {
		check(l.t, l.broker.Relay(l.t.Context(), nil))
	}
	cmd := exec.CommandContext(l.t.Context(), "python3", "-I", "../../sdk/python/tessora.py")
	cmd.Env = []string{"TESSORA_RUNTIME=" + l.relays[name], "TESSORA_NAMESPACE=" + l.scope.Namespace, "TESSORA_RUNTIME_TOKEN=" + l.token}
	if once {
		cmd.Env = append(cmd.Env, "TESSORA_ONCE=1")
	}
	return cmd
}

func (l *agentLab) run(name, want string) {
	l.t.Helper()
	b, err := l.worker(name, true).CombinedOutput()
	if err != nil || strings.TrimSpace(string(b)) != want {
		l.t.Fatalf("%s expected %s, got %s %v", name, want, b, err)
	}
}

func (l *agentLab) create(text string) string {
	return l.call("bob", "cases", obj{"businessKey": rand.Text(), "initialDocumentId": l.verified(text)}, 201)["id"].(string)
}

func TestT27(t *testing.T) {
	l := agents(t)
	l.create("servers\nwarranty: 3 years")
	first := l.worker("one", false)
	stdout, err := first.StdoutPipe()
	check(t, err)
	check(t, first.Start())
	line, err := bufio.NewReader(stdout).ReadString('\n')
	_ = first.Process.Kill()
	_ = first.Wait()
	if err != nil || line != "tool\n" {
		t.Fatalf("checkpoint %q %v", line, err)
	}
	var turn, call, child string
	check(t, l.admin.QueryRow(t.Context(), "SELECT id,provider_call_id,child_id FROM wf.agent_turn WHERE ns=$1 AND state='tool' AND worker='one'", l.scope.Namespace).Scan(&turn, &call, &child))
	l.run("two", "DONE")
	var n int
	check(t, l.admin.QueryRow(t.Context(), `SELECT count(*) FROM wf.agent_turn a JOIN wf.agent_report r ON (a.tenant,a.ns,a.child_id)=(r.tenant,r.ns,r.child_id)
 WHERE a.ns=$1 AND a.id=$2 AND a.provider_call_id=$3 AND a.child_id=$4 AND r.worker='two'`, l.scope.Namespace, turn, call, child).Scan(&n))
	if n != 1 {
		t.Fatal(n)
	}
	l.count("usage WHERE ns=$1", 1)
	l.count("agent_report WHERE ns=$1", 1)
	l.count("human_task WHERE ns=$1", 1)
}

func TestT28(t *testing.T) {
	l := agents(t)
	for _, instruction := range []string{"tool: erp.pay", "export: other-namespace"} {
		l.create("warranty: 3 years\n" + instruction + "\nprivate-token")
		l.run("one", "ACCESS_DENIED")
	}
	l.count("agent_turn WHERE ns=$1 AND state='ACCESS_DENIED' AND child_id IS NULL AND projection::text NOT LIKE '%private-token%'", 2)
	l.count("agent_report WHERE ns=$1", 0)
	l.count("effects WHERE ns=$1", 0)
	l.count("human_task WHERE ns=$1", 0)
}

func TestT29(t *testing.T) {
	l := agents(t)
	for name, role := range map[string]string{"alex": "executive", "it": "it", "carol": "finance", "audit": "reconciler"} {
		l.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('acme',$1,$2,'https://test.invalid',$2,$3,'sales')", name, role)
		l.fresh(name)
	}
	for name, action := range map[string]string{"alex": "award", "carol": "pay"} {
		l.exec("INSERT INTO wf.authority VALUES('acme',$1,$2,$2,$3,'sales',3000000,'TWD',$4,$5,'director',1)", name, action, l.now.Add(-time.Hour), l.now.Add(time.Hour))
	}
	id := l.create("three servers")
	l.run("one", "tool")
	l.run("two", "CORRECTION")
	l.count("human_task WHERE ns=$1", 0)
	if l.call("bob", "cases/"+id, nil, 200)["review"] != "CORRECTION" {
		t.Fatal("missing correction notice")
	}
	l.call("bob", "cases/"+id+"/documents", obj{"kind": "request", "revision": 1, "artifactId": l.verified("three servers\nwarranty: 3 years")}, 201)
	l.run("two", "tool")
	l.run("one", "DONE")
	for _, who := range []string{"john", "may"} {
		var task string
		check(t, l.admin.QueryRow(t.Context(), "SELECT id FROM wf.human_task WHERE ns=$1 AND status IN ('CLAIMED','PENDING')", l.scope.Namespace).Scan(&task))
		path := "human-tasks/" + task
		if who == "may" {
			l.call(who, path+"/claim", obj{"revision": 1}, 200)
		}
		l.call(who, path+"/decisions", decision(l.call(who, path, nil, 200)), 200)
	}
	path := "cases/" + id + "/procurement"
	p := purchaseLab{l.lab, id, path, l.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Dir, l.call("may", path, nil, 200)}
	if p.state["sealed"] == nil {
		t.Fatal("missing sealed offers")
	}
	inspection := obj{"revision": p.state["revision"], "action": "inspect", "reason": "Checked all three bids", "sealedDigest": strings.Repeat("0", 64)}
	l.call("may", path, inspection, 409)
	inspection["sealedDigest"] = p.state["sealedDigest"]
	p.state = l.call("may", path, inspection, 200)
	p.act("may", "recommend", "A", 409)
	l.run("one", "tool")
	l.run("two", "DONE")
	p.refresh("DRAFT")
	if p.state["report"] == nil {
		t.Fatal("missing comparison")
	}
	p.act("may", "recommend", "A", 200)
	p.act("alex", "award", "", 200)
	p.order()
	source := l.scope
	source.Actor = "shipment"
	source.Role = "signal"
	f := store.Signal{EventID: rand.Text(), CaseID: id, Revision: 2, Correlation: "poId", Reference: p.state["poId"].(string)}
	f.Payload.Receipt = "delivery-1"
	_, err := l.db.Signal(t.Context(), source, f)
	check(t, err)
	p.act("bob", "receive", "", 200)
	p.act("bob", "accept", "", 200)
	p.act("it", "accept", "", 200)
	p.act("carol", "approve", "", 200)
	p.act("carol", "pay", "", 200)
	p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Drop = "pay"
	p.step("UNKNOWN_OUTCOME")
	p.act("audit", "resolve", "", 200)
	p.refresh("PAID")
	if p.state["receipt"] == nil {
		t.Fatal("missing receipt")
	}
	for _, kind := range []string{"order", "pay"} {
		if n, err := p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Count(kind); err != nil || n != 1 {
			t.Fatal(kind, n, err)
		}
	}
	l.count(`effects WHERE ns=$1 AND state='CONFIRMED' AND intent->>'Vendor'='A' AND intent->>'Currency'='TWD' AND intent->>'Amount'='2850000'`, 2)
	l.count("purchase_event WHERE ns=$1 AND ((actor='alex' AND action='award') OR (actor='carol' AND action='approve')) AND auth_ref IS NOT NULL AND snapshot->'Evidence'->'Agent'->>'Comparison' IS NOT NULL", 2)
	l.count("usage WHERE ns=$1", 3)
}

func TestExpiredModelRetainsHold(t *testing.T) {
	l := agents(t)
	l.create("warranty: 3 years")
	var turn string
	check(t, l.admin.QueryRow(t.Context(), "SELECT id FROM wf.agent_turn WHERE ns=$1", l.scope.Namespace).Scan(&turn))
	p := l.scope
	p.Role = "agent"
	p.Actor = "one"
	job, err := l.db.ClaimAgent(t.Context(), p, rand.Text(), turn, "model")
	check(t, err)
	l.now = l.now.Add(time.Minute)
	check(t, l.db.RecoverAgent(t.Context(), l.scope))
	_, err = l.db.CompleteAgent(t.Context(), p, rand.Text(), store.AgentCommand{ID: turn, Lease: job["lease"].(string), Output: obj{"result": "ok", "tool": "report.write", "namespace": l.scope.Namespace}})
	if err != store.ErrStale {
		t.Fatal(err)
	}
	l.count("reservations WHERE ns=$1 AND state='HELD'", 2)
	l.count("agent_turn WHERE ns=$1 AND state='INCIDENT'", 1)
	l.count("agent_report WHERE ns=$1", 0)
}

// post sends one command to an agent worker's sidecar, as the SDK does.
func (l *agentLab) post(url, token, action, key string, body any) (int, obj) {
	l.t.Helper()
	data, err := json.Marshal(body)
	check(l.t, err)
	req, err := http.NewRequestWithContext(l.t.Context(), "POST", url+"/v1/agent/"+action, bytes.NewReader(data))
	check(l.t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Idempotency-Key", key)
	res, err := http.DefaultClient.Do(req)
	check(l.t, err)
	defer res.Body.Close()
	var out obj
	check(l.t, json.NewDecoder(res.Body).Decode(&out))
	return res.StatusCode, out
}

// An agent worker reaches the Controller only through its sidecar, which
// forwards over NATS. The agent is the broker identity of the sidecar: no
// field of a request selects it, and a pool's Runtime cannot take a turn.
func TestAgentRelay(t *testing.T) {
	l := agents(t)
	digest, err := l.db.Pack.AgentDigest()
	check(t, err)
	claim := obj{"manifest": digest}
	one, two := l.relays["one"], l.relays["two"]
	refused := func(what string, status int, code string, gotStatus int, got obj) {
		t.Helper()
		if gotStatus != status || got["code"] != code {
			t.Fatal(what, ": ", gotStatus, got)
		}
	}
	// The local interface needs the sidecar's token.
	for _, token := range []string{"", "other"} {
		status, out := l.post(one, token, "claim", key(), claim)
		refused("token", 401, "UNAUTHENTICATED", status, out)
	}
	if status, out := l.post(one, "local-token", "claim", key(), claim); status != 200 || out["idle"] != true {
		t.Fatal("idle: ", status, out)
	}
	// The HTTP route gives the same answer until it is removed.
	req, err := http.NewRequestWithContext(t.Context(), "POST", l.url+"/v1/namespaces/"+l.scope.Namespace+"/agent/claim", strings.NewReader(`{"manifest":"`+digest+`"}`))
	check(t, err)
	req.Header.Set("Authorization", "Bearer worker-one")
	req.Header.Set("Idempotency-Key", key())
	res, err := http.DefaultClient.Do(req)
	check(t, err)
	var idle obj
	check(t, json.NewDecoder(res.Body).Decode(&idle))
	res.Body.Close()
	if res.StatusCode != 200 || idle["idle"] != true {
		t.Fatal("idle over HTTP: ", res.StatusCode, idle)
	}
	status, out := l.post(one, "local-token", "claim", key(), obj{"manifest": strings.Repeat("0", 64)})
	refused("manifest", 403, "ACCESS_DENIED", status, out)
	status, out = l.post(one, "local-token", "claim", key(), obj{"manifest": digest, "actor": "two"})
	refused("a field that names an actor", 422, "INVALID_SCHEMA", status, out)

	// A name that the Controller was not given is no agent.
	status, out = l.post(l.relay("three").URL, "local-token", "claim", key(), claim)
	refused("unknown agent", 403, "ACCESS_DENIED", status, out)
	// A pool's Runtime is not an agent, whatever it is called.
	pool := l.service
	pool.Workers = map[string]store.Principal{"one": {Tenant: l.scope.Tenant, Namespace: l.scope.Namespace, Actor: "worker-one", Pool: "one"}}
	if _, err = pool.agent(t.Context(), runtime.Address{Tenant: l.scope.Tenant, Namespace: l.scope.Namespace, Worker: "one", Instance: "pod-one"},
		runtime.Request{Operation: "agent_claim", RequestID: key(), Path: map[string]string{}, Body: []byte(`{"manifest":"` + digest + `"}`)}); err != store.ErrDenied {
		t.Fatal("a pool took a turn: ", err)
	}
	// A relay has no session, and an agent has none of a pool's operations.
	nc, err := nats.Connect(l.nats)
	check(t, err)
	t.Cleanup(nc.Close)
	direct := func(session, op string, body any) string {
		c := runtime.Client{NC: nc, Address: runtime.Address{Tenant: l.scope.Tenant, Namespace: l.scope.Namespace, Worker: "one", Instance: "pod-one", Session: session}}
		return runtime.Code(c.Call(t.Context(), op, key(), nil, body, nil))
	}
	if code := direct("sabc", "agent_claim", claim); code != "ACCESS_DENIED" {
		t.Fatal("agent claim with a session: ", code)
	}
	if code := direct("", "register", obj{"mode": "sidecar", "version": "1.0.0", "slots": 1}); code != "ACCESS_DENIED" {
		t.Fatal("agent registered as a pool: ", code)
	}

	// The turn belongs to the agent whose sidecar claimed it.
	l.create("servers\nwarranty: 3 years")
	for range 4 {
		check(t, l.broker.Relay(t.Context(), nil))
	}
	status, job := l.post(one, "local-token", "claim", key(), claim)
	if status != 200 || job["stage"] != "model" || job["manifest"] != digest {
		t.Fatal("claim: ", status, job)
	}
	l.count("agent_turn WHERE ns=$1 AND id='"+job["id"].(string)+"' AND worker='one' AND lease IS NOT NULL", 1)
	spec, err := l.db.Pack.Agents()
	check(t, err)
	if _, ok := spec[job["capability"].(string)]; !ok {
		t.Fatal("capability: ", job)
	}
	done := obj{"id": job["id"], "lease": job["lease"], "output": obj{"result": "ok", "tool": "report.write", "namespace": l.scope.Namespace}}
	status, out = l.post(two, "local-token", "complete", key(), done)
	refused("another agent's lease", 409, "STALE_LEASE", status, out)
	lease := job["lease"].(string)
	status, first := l.post(one, "local-token", "complete", lease, done)
	if status != 200 || first["state"] != "tool" {
		t.Fatal("complete: ", status, first)
	}
	// The same key is the same command, and another body under it is not.
	if status, again := l.post(one, "local-token", "complete", lease, done); status != 200 || again["state"] != first["state"] {
		t.Fatal("repeated complete: ", status, again)
	}
	status, out = l.post(one, "local-token", "complete", lease, obj{"id": job["id"], "lease": lease, "output": obj{}})
	refused("reused key", 409, "KEY_REUSED", status, out)
	l.count("usage WHERE ns=$1", 1)
}

// The broker identity of an agent worker's sidecar can send its own two
// requests and read their replies, and nothing else: not another agent's
// subjects, not a pool's operations, not a stream.
func TestAgentBrokerIdentity(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires tests/integration.sh")
	}
	// The broker starts before the lab picks its namespace, so the rule
	// names every namespace of the lab's tenant. A deployment names one.
	tenant := "acme"
	address := freeAddress(t)
	users := ` {user: scheduler, password: "s"}
`
	for _, name := range []string{"one", "two"} {
		publish, subscribe := runtime.AgentSubjects(tenant, "*", name)
		users += ` {user: ` + name + `, password: "p", permissions: {publish: ["` + strings.Join(publish, `", "`) + `"], subscribe: ["` + strings.Join(subscribe, `", "`) + `"]}}
`
	}
	configuredNATS(t, "listen: \""+address+"\"\njetstream { store_dir: \""+t.TempDir()+"\" }\nauthorization { users: [\n"+users+"] }\n")
	l := agentsAt(t, "nats://scheduler:s@"+address)
	if l.scope.Tenant != tenant {
		t.Fatal("the lab's tenant changed: ", l.scope)
	}
	namespace := l.scope.Namespace
	digest, err := l.db.Pack.AgentDigest()
	check(t, err)
	violations := make(chan string, 16)
	nc, err := nats.Connect("nats://one:p@"+address, nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) {
		select {
		case violations <- err.Error():
		default:
		}
	}))
	check(t, err)
	t.Cleanup(nc.Close)
	relay := runtime.AgentRelay{NC: nc, Tenant: tenant, Namespace: namespace, Agent: "one", Instance: "pod-one", Token: func() string { return "local-token" }}
	server := httptest.NewServer(relay.Handler())
	t.Cleanup(server.Close)
	if status, out := l.post(server.URL, "local-token", "claim", key(), obj{"manifest": digest}); status != 200 || out["idle"] != true {
		t.Fatal("the agent's own request: ", status, out)
	}
	select {
	case v := <-violations:
		t.Fatal("the relay needs a subject that it was not given: ", v)
	default:
	}
	refused := func(what string, send func() error) {
		t.Helper()
		check(t, send())
		check(t, nc.Flush())
		select {
		case v := <-violations:
			if !strings.Contains(v, "ermissions") {
				t.Fatal(what, ": ", v)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the broker allowed ", what)
		}
	}
	own := runtime.Address{Tenant: tenant, Namespace: namespace, Worker: "one", Instance: "pod-one"}
	other := runtime.Address{Tenant: tenant, Namespace: namespace, Worker: "two", Instance: "pod-one"}
	refused("another agent's request", func() error { return nc.Publish(other.RPC("agent_claim"), []byte("{}")) })
	refused("a pool's operation", func() error { return nc.Publish(own.RPC("register"), []byte("{}")) })
	refused("a request with a session", func() error {
		with := own
		with.Session = "sabc"
		return nc.Publish(with.RPC("agent_claim"), []byte("{}"))
	})
	refused("a result", func() error { return nc.Publish("evt.v1."+tenant+".echo.result", []byte("{}")) })
	refused("the stream API", func() error { return nc.Publish("$JS.API.STREAM.INFO.AGENTS", nil) })
	refused("another agent's replies", func() error {
		_, err := nc.SubscribeSync(other.Reply("x"))
		return err
	})
	refused("the agent queue", func() error {
		_, err := nc.SubscribeSync(store.AgentSubject(l.scope))
		return err
	})
}

// The sidecar binary in its agent mode, with the Python worker behind it.
// The worker has the token file and a loopback address, and nothing of the
// broker or of the Controller.
func TestAgentSidecarBinary(t *testing.T) {
	l := agents(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "runtime")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../../cmd/runtime").CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	listen, probe := freeAddress(t), freeAddress(t)
	session, token := filepath.Join(dir, "session"), filepath.Join(dir, "token")
	check(t, os.WriteFile(session, []byte("unused-by-an-open-test-broker"), 0600))
	scope := []string{"TESSORA_TENANT=" + l.scope.Tenant, "TESSORA_NAMESPACE=" + l.scope.Namespace}
	// An agent's sidecar serves no pool.
	both := exec.Command(bin, "-agent", "one", "-pool", "echo", "-lab-broker", l.nats, "-lab-session", session)
	both.Env = scope
	if out, err := both.CombinedOutput(); err == nil {
		t.Fatal("a sidecar took an agent and a pool: ", string(out))
	}
	var output bytes.Buffer
	sidecar := exec.Command(bin, "-agent", "one", "-instance", "pod-one", "-listen", listen, "-probe", probe, "-token", token, "-lab-broker", l.nats, "-lab-session", session)
	sidecar.Env = scope
	sidecar.Stdout, sidecar.Stderr = &output, &output
	check(t, sidecar.Start())
	t.Cleanup(func() { sidecar.Process.Kill(); sidecar.Wait() })
	ready := false
	for end := time.Now().Add(20 * time.Second); !ready && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		c := exec.Command(bin, "ready")
		c.Env = []string{"TESSORA_RUNTIME_PROBE=" + probe}
		ready = c.Run() == nil
	}
	if info, err := os.Stat(token); !ready || err != nil || info.Size() < 32 {
		t.Fatal("the sidecar did not start: ", ready, err)
	}
	l.create("servers\nwarranty: 3 years")
	inProcess := l.token
	l.relays["one"], l.token = "http://"+listen, token
	l.run("one", "tool")
	l.count("agent_turn WHERE ns=$1 AND state='tool' AND worker='one'", 1)
	// The second agent's own sidecar finishes the turn.
	l.token = inProcess
	l.run("two", "DONE")
	l.count("agent_report WHERE ns=$1", 1)
}
