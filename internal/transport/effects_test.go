package transport

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/tessora/examples/erp"
	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/examples/procurement/storage"
	"example.com/tessora/internal/blob"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
)

type purchaseLab struct {
	*lab
	id, path, dir string
	state         obj
}

func newPurchase(t *testing.T) *purchaseLab {
	l := evidenceLab(t)
	dir := t.TempDir()
	l.db.Application = storage.Adapter{Provider: &erp.Fixture{Dir: dir}}
	l.api = AccessHandler(l.db, l.scope, nil)
	for actor, role := range map[string]string{"alex": "executive", "carol": "finance", "it": "it", "ops": "operator", "audit": "reconciler"} {
		l.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('acme',$1,$2,'https://test.invalid',$2,$3,'sales')", actor, role)
		l.fresh(actor)
	}
	for actor, action := range map[string]string{"alex": "award", "carol": "pay"} {
		l.exec("INSERT INTO wf.authority VALUES('acme',$1,$2,$2,$3,'sales',3000000,'TWD',$4,$5,'director',1)", actor, action, l.now.Add(-time.Hour), l.now.Add(time.Hour))
	}
	id := l.caseInput()["caseId"].(string)
	for _, kind := range []string{"manager", "buyer"} {
		task, err := bpm.OpenHuman(t.Context(), l.db, l.scope, bpm.Assignment{Run: rand.Text(), Visit: rand.Text(), Kind: kind, Unit: "sales", Amount: "3000000", Currency: "TWD", CaseID: id})
		check(t, err)
		path := "human-tasks/" + task
		who := "john"
		if kind == "buyer" {
			who = "may"
			l.call(who, path+"/claim", obj{"revision": 1}, 200)
		}
		l.call(who, path+"/decisions", decision(l.call(who, path, nil, 200)), 200)
	}
	p := &purchaseLab{l, id, "cases/" + id + "/procurement", dir, obj{"revision": 1}}
	p.act("may", "recommend", "A", 200)
	p.act("alex", "award", "", 200)
	return p
}
func (p *purchaseLab) act(actor, action, vendor string, status int) {
	p.t.Helper()
	body := obj{"revision": p.state["revision"], "action": action, "reason": "checked fixture"}
	if vendor != "" {
		body["vendor"] = vendor
	}
	if d := p.state["digest"]; d != nil {
		body["digest"] = d
	}
	result := p.call(actor, p.path, body, status)
	if status == 200 {
		p.state = result
	}
}
func (p *purchaseLab) refresh(want string) {
	p.t.Helper()
	p.state = p.call("may", p.path, nil, 200)
	if p.state["state"] != want {
		p.t.Fatal(p.state["state"], want)
	}
}
func (p *purchaseLab) step(want string) {
	p.t.Helper()
	check(p.t, p.db.ProcessEffect(p.t.Context(), p.scope))
	p.refresh(want)
}
func (p *purchaseLab) order() {
	p.act("may", "order", "", 200)
	p.step("ORDERED")
}

func TestT24(t *testing.T) {
	p := newPurchase(t)
	old := p.state["digest"]
	p.act("may", "recommend", "B", 422)
	p.act("may", "recommend", "C", 200)
	if old == p.state["digest"] {
		t.Fatal("unchanged award")
	}
	p.act("may", "order", "", 409)
	p.count("effects WHERE ns=$1", 0)
	p.call("alex", p.path, obj{"action": "award", "digest": old, "revision": p.state["revision"], "reason": "stale"}, 409)
	p.act("alex", "award", "", 200)
	p.order()
	p.count("effects WHERE ns=$1 AND state='CONFIRMED'", 1)
}
func TestT25(t *testing.T) {
	p := newPurchase(t)
	p.order()
	p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Refuse = "cancel"
	p.act("bob", "withdraw", "", 200)
	p.step("INCIDENT")
	p.count("incident WHERE ns=$1 AND state='OPEN' AND owner='operator'", 1)
	if p.state["budget"] != "HELD" {
		t.Fatal(p.state)
	}
	p.act("may", "resolve", "", 403)
	p.act("ops", "resolve", "", 200)
	p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Refuse = ""
	p.step("CANCELLED")
	if p.state["budget"] != "RELEASED" {
		t.Fatal(p.state)
	}
	p.count("effects WHERE ns=$1 AND state='CONFIRMED'", 3)
}

func TestEffectProcess(t *testing.T) {
	if os.Getenv("TESSORA_ERP_CHILD") != "1" {
		t.Skip("subprocess only")
	}
	pool, err := pgxpool.New(t.Context(), os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, err)
	defer pool.Close()
	objects, err := blob.Open(t.Context(), os.Getenv("TESSORA_TEST_S3"), "tessora", os.Getenv("TESSORA_TEST_S3_SECRET"), false)
	check(t, err)
	app, err := procurementpack.New()
	check(t, err)
	db := bpm.Install(store.Store{Pack: app, Objects: objects, Pool: pool, ID: rand.Text, Application: storage.Adapter{Provider: &erp.Fixture{Dir: os.Getenv("ERP_DIR"), Drop: "pay"}}})
	if os.Getenv("ERP_CRASH") == "1" {
		db.Application.(storage.Adapter).Provider.(*erp.Fixture).AfterCommit = func() { os.Exit(75) }
	}
	check(t, db.ProcessEffect(t.Context(), store.Principal{Tenant: "acme", Namespace: os.Getenv("ERP_NS"), Actor: "adapter"}))
}
func TestT23(t *testing.T) {
	p := newPurchase(t)
	p.order()
	source := p.scope
	source.Actor = "shipment"
	source.Role = "signal"
	f := store.Signal{EventID: rand.Text(), CaseID: p.id, Revision: 1, Correlation: "poId", Reference: p.state["poId"].(string)}
	f.Payload.Receipt = "delivered"
	_, err := p.db.Signal(t.Context(), source, f)
	check(t, err)
	p.act("bob", "receive", "", 200)
	p.act("bob", "accept", "", 200)
	p.act("it", "accept", "", 200)
	p.act("carol", "approve", "", 200)
	key := rand.Text()
	command := store.PurchaseCommand{Action: "pay", Reason: "checked", Digest: p.state["digest"].(string), Revision: int64(p.state["revision"].(float64))}
	replay := func() {
		_, err := p.db.Purchase(t.Context(), p.scope, store.Credentials{Token: p.sessions["carol"].Token}, "changePurchase", p.id, key, command)
		check(t, err)
	}
	replay()
	for range 2 {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestEffectProcess$")
		cmd.Env = append(os.Environ(), "TESSORA_ERP_CHILD=1", "ERP_DIR="+p.dir, "ERP_NS="+p.scope.Namespace)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
		replay()
		p.refresh("UNKNOWN_OUTCOME")
	}
	p.act("carol", "pay", "", 409)
	p.act("may", "recommend", "C", 409)
	p.act("carol", "resolve", "", 403)
	// An unrelated type of receipt cannot settle the original payment.
	files, err := filepath.Glob(filepath.Join(p.dir, "pay-*"))
	check(t, err)
	if len(files) != 1 {
		t.Fatal("expected one provider write")
	}
	original, err := os.ReadFile(files[0])
	check(t, err)
	var record erp.Record
	check(t, json.Unmarshal(original, &record))
	for _, invalid := range []string{"order-" + rand.Text(), "pay-wrong"} {
		record.Receipt = invalid
		damaged, err := json.Marshal(record)
		check(t, err)
		check(t, os.WriteFile(files[0], damaged, 0600))
		p.act("audit", "resolve", "", 200)
		p.refresh("UNKNOWN_OUTCOME")
		p.count("effects WHERE ns=$1 AND state='CONFIRMED' AND kind='pay'", 0)
	}
	check(t, os.WriteFile(files[0], original, 0600))
	p.act("audit", "resolve", "", 200)
	p.refresh("PAID")
	p.act("bob", "withdraw", "", 409)
	p.count("effects WHERE ns=$1 AND state='CONFIRMED' AND kind='pay'", 1)
	p.count("incident WHERE ns=$1 AND state='RESOLVED'", 1)
	p.count("purchase_event WHERE ns=$1 AND action='pay' AND actor='carol'", 1)
	p.count("history WHERE ns=$1 AND event_type='RUN_COMPLETED'", 2)
	p.count("tasks WHERE ns=$1 AND pool='effect' AND state='SUCCEEDED'", 2)
	if n, err := p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Count("pay"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	// Work item 19. The service runs that carried the two effects have a
	// hash chain from their first event.
	p.count("runs WHERE ns=$1 AND service_run", 2)
	if runs, _ := p.chained(); runs < 2 {
		t.Fatal("runs: ", runs)
	}
}

func TestRevokeBeforeSubmit(t *testing.T) {
	p := newPurchase(t)
	p.act("may", "order", "", 200)
	p.exec("UPDATE wf.authority SET revision=revision+1,limit_minor=0 WHERE ns=$1 AND principal='alex'")
	p.step("INCIDENT")
	p.act("ops", "resolve", "", 403)
	if n, err := p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Count("order"); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}
func TestWithdrawalBeforeSubmit(t *testing.T) {
	p := newPurchase(t)
	p.act("may", "order", "", 200)
	p.act("bob", "withdraw", "", 200)
	p.step("CANCELLED")
	p.count("effects WHERE ns=$1 AND state='CANCELLED'", 1)
	if n, err := p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Count("order"); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}
func TestConcurrentAdapters(t *testing.T) {
	p := newPurchase(t)
	p.act("may", "order", "", 200)
	ch := make(chan error, 2)
	for range 2 {
		go func() { ch <- p.db.ProcessEffect(t.Context(), p.scope) }()
	}
	for range 2 {
		check(t, <-ch)
	}
	p.refresh("ORDERED")
	p.count("history WHERE ns=$1 AND event_type='RUN_COMPLETED'", 1)
	if n, err := p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Count("order"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

// The process exits after the filesystem commit, before the SQL transaction
// can record a receipt or open its incident.
func TestProviderCommitCrash(t *testing.T) {
	p := newPurchase(t)
	p.act("may", "order", "", 200)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestEffectProcess$")
	cmd.Env = append(os.Environ(), "TESSORA_ERP_CHILD=1", "ERP_CRASH=1", "ERP_DIR="+p.dir, "ERP_NS="+p.scope.Namespace)
	b, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 75 {
		t.Fatalf("%v %s", err, b)
	}
	p.refresh("UNKNOWN_OUTCOME")
	p.count("incident WHERE ns=$1", 0)
	p.now = p.now.Add(2 * time.Minute)
	p.step("UNKNOWN_OUTCOME")
	p.count("incident WHERE ns=$1 AND state='OPEN'", 1)
	p.act("ops", "resolve", "", 200)
	p.refresh("ORDERED")
	if n, err := p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Count("order"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

// A missing fixture record is not evidence that a send never occurred.
type uncertainOrder struct {
	*erp.Fixture
	sends, lookups int
}

func (u *uncertainOrder) Submit(erp.Intent) (string, error) { u.sends++; return "", erp.Unknown }
func (u *uncertainOrder) Lookup(in erp.Intent) (string, error) {
	u.lookups++
	return u.Fixture.Lookup(in)
}

func TestUnknownOrderNoResend(t *testing.T) {
	p := newPurchase(t)
	u := &uncertainOrder{Fixture: &erp.Fixture{Dir: p.dir}}
	p.db.Application = storage.Adapter{Provider: u}
	p.api = AccessHandler(p.db, p.scope, nil)
	p.act("may", "order", "", 200)
	p.step("UNKNOWN_OUTCOME")
	p.act("ops", "resolve", "", 200)
	p.step("UNKNOWN_OUTCOME")
	p.step("UNKNOWN_OUTCOME")
	if u.sends != 1 || u.lookups != 1 {
		t.Fatalf("sends=%d lookups=%d", u.sends, u.lookups)
	}
	p.count("incident WHERE ns=$1 AND state='OPEN'", 1)
	p.count("effects WHERE ns=$1 AND state='CONFIRMED'", 0)
}
