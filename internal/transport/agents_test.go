package transport

import (
	"bufio"
	"crypto/rand"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"example.com/tessora/examples/erp"
	"example.com/tessora/examples/procurement/storage"
	"example.com/tessora/internal/store"
)

type agentLab struct {
	*lab
	broker Broker
	url    string
}

func agents(t *testing.T) *agentLab {
	l := evidenceLab(t)
	l.db.Agents = true
	l.db.Application = storage.Adapter{Provider: &erp.Fixture{Dir: t.TempDir()}}
	l.api = AccessHandler(l.db, l.scope, nil)
	b := testBroker(t, l.scope.Tenant, localNATS(t))
	b.DB = l.db
	b.Service = l.scope
	_, err := b.Setup(t.Context())
	check(t, err)
	handler, err := b.AgentHandler(t.Context(), map[string]string{"worker-one": "one", "worker-two": "two"})
	check(t, err)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &agentLab{l, b, server.URL}
}

func (l *agentLab) worker(name string, once bool) *exec.Cmd {
	l.t.Helper()
	for range 4 {
		check(l.t, l.broker.Relay(l.t.Context(), nil))
	}
	cmd := exec.CommandContext(l.t.Context(), "python3", "-I", "../../sdk/python/tessora.py")
	cmd.Env = []string{"TESSORA_API=" + l.url, "TESSORA_NAMESPACE=" + l.scope.Namespace, "TESSORA_AGENT_SESSION=worker-" + name}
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
