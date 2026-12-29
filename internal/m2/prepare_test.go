package m2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestSweepRetriesOnlyTransientFailures(t *testing.T) {
	for _, code := range []string{"55P03", "40001", "40P01"} {
		if !retryableSweep(fmt.Errorf("cancel: %w", &pgconn.PgError{Code: code})) {
			t.Fatal(code)
		}
	}
	if retryableSweep(denied) || retryableSweep(&pgconn.PgError{Code: "42501"}) {
		t.Fatal("permission error retried")
	}
}

type failCancellation struct {
	provisioner
	activation string
}

func (f failCancellation) cancel(ctx context.Context, a preparation) error {
	if a.Activation == f.activation {
		return &pgconn.PgError{Code: "23505"}
	}
	return f.provisioner.cancel(ctx, a)
}

// One case denies cancellation. The planner must not retry it as contention.
type refusedCancellation struct {
	provisioner
	first string
	seen  []string
}

func (f *refusedCancellation) cancel(ctx context.Context, a preparation) error {
	f.seen = append(f.seen, a.Activation)
	if a.Activation == f.first {
		return denied
	}
	return f.provisioner.cancel(ctx, a)
}

type loseFunding struct{ provisioner }

func (f loseFunding) fund(ctx context.Context, a preparation) error {
	if e := f.provisioner.fund(ctx, a); e != nil {
		return e
	}
	return context.DeadlineExceeded
}
func (l *lab) waveE() {
	t := l.t
	ctx := l.ctx
	f := l.f
	hostBytes := f["engineering/fixtures/signed-host.json"]
	host, ok := verify.SignedFixture(hostBytes, f["engineering/fixtures/host-key.json"], "tessora-host-v1", time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC))
	if !ok || host["tenant"] != "company" || host["namespace"] != "demo" || host["author"] == host["publisher"] {
		t.Fatal("host")
	}
	hostID := native.Digest(host)
	check(t, l.sql("registry", `insert into releases values('company','demo',$1,'dynamic',$2,$3,$4,'PUBLISHED')`, hostID, host["author"], host["publisher"], hostBytes))
	check(t, l.sql("registry", `insert into deployments values('company','demo','pilot',1,$1,'operator','activate')`, hostID))
	check(t, l.sql("registry", `insert into policy_heads values('company','demo',$1,1,true,'operator','initial')`, host["policy"]))
	var now time.Time
	check(t, l.admin.QueryRow(ctx, "select clock_timestamp()").Scan(&now))
	end := now.UTC().Add(time.Hour)
	base := intent{Owner: "bob", Plan: h("plan"), Host: hostID, Profile: host["budgetProfile"].(string), ParentProfile: h("profilenamespace"), Upstream: "namespace", Boundary: h("bound"), Policy: host["policy"].(string), Environment: "pilot", MandateEnd: end, BoundaryEnd: end, PeriodEnd: end, PublisherEnd: end, Nominal: amount{5000, 12000, 50}, Parent: amount{10000, 24000, 100}, Bound: amount{300, 600, 5}}
	// The signed parent and the preparation fixture share an activation.
	// Each scenario must start with its own empty set of case business keys.
	switch os.Getenv("TESSORA_RESEARCH") {
	case "approved", "revoked", "recovery":
		l.research(base)
		return
	case "":
	default:
		t.Fatal("unknown research schedule")
	}
	makePlanner := func() planner {
		return planner{l.client("planner"), hostCases{l.client("case"), l.client("funding")}, func(i intent, _ time.Time) bool {
			return i.Owner == base.Owner && i.Host == hostID && i.Policy == base.Policy
		}, func(preparation) bool { return true }}
	}
	p := makePlanner()
	// A failure after funding commit recovers through a new planner connection.
	i := base
	i.Run = "recovered"
	fixture := f["engineering/fixtures/preparation.json"]
	schema := f["engineering/contracts/preparation.schema.json"]
	var sample struct{ Activation, Owner, Host, State string }
	check(t, json.Unmarshal(fixture, &sample))
	if !verify.FixtureShape(fixture, schema) || sample.Owner != i.Owner || sample.Host != i.Host || sample.State != "PREPARED" {
		t.Fatal("preparation scope")
	}
	i.Activation = sample.Activation
	lost := makePlanner()
	lost.cases = loseFunding{lost.cases}
	if _, e := lost.prepare(ctx, i); e != context.DeadlineExceeded {
		t.Fatal("timeout", e)
	}
	if e := p.admit(ctx, i, func(preparation, time.Time) (string, error) {
		t.Fatal("unconfirmed funding reached admission")
		return "", denied
	}); e != denied {
		t.Fatal("partial preparation", e)
	}
	a, e := p.prepare(ctx, i)
	check(t, e)
	same, e := p.prepare(ctx, i)
	check(t, e)
	view, e := same.preparedView()
	check(t, e)
	if !verify.FixtureShape(view, schema) {
		t.Fatal("preparation view")
	}
	if same != a || a.Expires.Sub(a.Created) != 15*time.Minute {
		t.Fatal("renewed")
	}
	changed := i
	changed.Run = "other"
	if _, e = p.prepare(ctx, changed); e != conflict {
		t.Fatal("activation reused", e)
	}
	disabled := p
	disabled.current = func(intent, time.Time) bool { return false }
	if _, e = disabled.prepare(ctx, i); e != denied {
		t.Fatal("owner deletion")
	}
	// Synthetic admission decision from the test planner. No provider is enabled.
	admit := func(a preparation, _ time.Time) (string, error) { return native.Digest(a), nil }
	check(t, p.admit(ctx, i, admit))
	check(t, p.admit(ctx, i, admit))
	count := func(role, query string, want int) {
		t.Helper()
		var n int
		check(t, l.run(role, func(tx *transaction) error { return tx.row(query).Scan(&n) }))
		if n != want {
			t.Fatalf("%s got %d want %d", query, n, want)
		}
	}
	count("case", "select count(*) from cases where business_key like 'dyn-%'", 1)
	count("funding", "select count(*) from budgets where id like 'b%'", 1)
	// Exercise the same order as the sweep query. Neither an active effect
	// nor a non-OPEN case may prevent the third preparation from expiring.
	var deadline time.Time
	check(t, l.admin.QueryRow(ctx, "select clock_timestamp()+interval '2 seconds'").Scan(&deadline))
	var batch []preparation
	for _, name := range []string{"short", "short2", "short3"} {
		short := base
		short.Run, short.Activation, short.MandateEnd = name, h(name), deadline
		v, e := p.prepare(ctx, short)
		check(t, e)
		batch = append(batch, v)
	}
	slices.SortFunc(batch, func(a, b preparation) int { return strings.Compare(a.Activation, b.Activation) })
	busy, blocked, ready := batch[0], batch[1], batch[2]
	check(t, l.sql("case", "update cases set state='BLOCKED',version=version+1 where id=$1", blocked.Case))
	_, e = l.admin.Exec(ctx, "select pg_sleep(greatest(0,extract(epoch from $1::timestamptz-clock_timestamp())))", deadline)
	check(t, e)
	if e = p.admit(ctx, ready.intent, admit); e != expired {
		t.Fatal(e)
	}
	unauthorized := p
	unauthorized.cases = hostCases{cases: store{}}
	if e = unauthorized.sweep(ctx); e != denied {
		t.Fatal("cancellation authority failure suppressed", e)
	}

	refused := p
	probe := &refusedCancellation{provisioner: refused.cases, first: busy.Activation}
	refused.cases = probe
	if err := refused.sweepPages(ctx, 1); err != denied {
		t.Fatal("first denial ignored", err)
	}
	count("planner", "select count(*) from tessora_dynamic.receipts where operation='expire'", 0)
	// ready is sorted after busy and is already expired. The subsequent
	// sweep must retire this exact activation without changing its inputs.
	if !slices.Equal(probe.seen, []string{busy.Activation}) || busy.Activation >= ready.Activation {
		t.Fatal("unexpected cancellation order", probe.seen)
	}
	t.Log("F5 a denied cancellation stopped this pass before later pages")
	sweeper := makePlanner()
	locker, err := l.client("case").begin(ctx)
	check(t, err)
	defer locker.Rollback(ctx)
	check(t, locker.lock(false, "m2.case", busy.Case))
	// Put the eligible third activation on the next page.
	poison := sweeper
	poison.cases = failCancellation{sweeper.cases, blocked.Activation}
	for range 2 {
		var incident *expiryIncident
		if e := poison.sweepPages(ctx, 2); !errors.As(e, &incident) || incident.activation != blocked.Activation {
			t.Fatal("missing expiry incident", e)
		}
		// Only the injected cancellation may fail, including on the duplicate insert.
		causes, ok := incident.Unwrap().(interface{ Unwrap() []error })
		var pg *pgconn.PgError
		if !ok || len(causes.Unwrap()) != 1 || !errors.As(incident, &pg) || pg.Code != "23505" {
			t.Fatal("unexpected expiry causes", incident.Unwrap())
		}
		var target, response string
		check(t, l.run("planner", func(tx *transaction) error {
			return tx.row("select target, response from tessora_dynamic.receipts where operation='expiry_failed'").Scan(&target, &response)
		}))
		if target != blocked.Activation || response != blocked.Activation {
			t.Fatal("wrong expiry diagnostic", target, response)
		}
		count("planner", "select count(*) from tessora_dynamic.receipts where operation='expire'", 1)
	}
	count("planner", "select count(*) from tessora_dynamic.receipts where operation='expiry_failed'", 1)
	check(t, sweeper.sweepPages(ctx, 2))
	count("planner", "select count(*) from tessora_dynamic.receipts where operation='expire'", 1)
	check(t, locker.Rollback(ctx))
	sweeper.idle = func(a preparation) bool { return a.Activation != busy.Activation }
	check(t, sweeper.sweep(ctx))
	count("case", "select count(*) from cases where state='CANCELLED' and business_key like 'dyn-%'", 1)
	var target string
	check(t, l.run("planner", func(tx *transaction) error {
		return tx.row("select (select target from tessora_dynamic.receipts where operation='expire')").Scan(&target)
	}))
	if target != ready.Activation {
		t.Fatal("sweep retired a busy preparation")
	}
	if _, e = p.prepare(ctx, ready.intent); e != expired {
		t.Fatal("expired business key")
	}
	// Revoke actual INSERT only in this test's throwaway isolated database.
	// Cancel commits on the case connection before the planner writes its receipt.
	cfg := l.cfg.Copy()
	cfg.Database = "isolated"
	testAdmin, connErr := pgx.ConnectConfig(ctx, cfg)
	check(t, connErr)
	defer testAdmin.Close(ctx)
	_, errDeny := testAdmin.Exec(ctx, "REVOKE INSERT ON tessora_dynamic.receipts FROM m2_planner")
	check(t, errDeny)
	defer testAdmin.Exec(context.Background(), "GRANT INSERT ON tessora_dynamic.receipts TO m2_planner")
	fault := sweeper
	fault.idle = func(a preparation) bool { return a.Activation == busy.Activation }
	bounded, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	expect(t, fault.runSweeper(bounded), "42501")
	count("planner", "select count(*) from tessora_dynamic.receipts where operation='expire'", 1)
	checkOnce := func(receipts int) {
		var confirmed bool
		var actual int
		check(t, l.run("planner", func(tx *transaction) error {
			return tx.row("select count(*) from tessora_dynamic.receipts where operation='expire' and target=$1", busy.Activation).Scan(&actual)
		}))
		if actual != receipts {
			t.Fatal("expiry receipt count", actual, receipts)
		}
		check(t, testAdmin.QueryRow(ctx, `select
          (select count(*) from tessora_m2.cases where id=$1 and state='CANCELLED')=1
          and (select count(*) from tessora_m2.journal where case_id=$1 and kind='CaseClosed')=1
          and (select count(*) from tessora_m2.outbox where case_id=$1 and body->>'state'='CANCELLED')=1`, busy.Case).Scan(&confirmed))
		if !confirmed {
			t.Fatal("cancel not committed exactly once")
		}
	}
	checkOnce(0)
	_, grantErr := testAdmin.Exec(ctx, "GRANT INSERT ON tessora_dynamic.receipts TO m2_planner")
	check(t, grantErr)
	t.Log("F5 real grant loss 42501 stopped sweeper after cancellation without its expiry receipt")

	check(t, l.sql("case", "update cases set state='OPEN',version=version+1 where id=$1", blocked.Case))
	restarted := makePlanner()
	defer restarted.db.Close(ctx)
	hostClients := restarted.cases.(hostCases)
	defer hostClients.cases.db.Close(ctx)
	defer hostClients.funding.db.Close(ctx)
	check(t, restarted.sweep(ctx))
	check(t, restarted.sweep(ctx))
	count("case", "select count(*) from cases where state='CANCELLED' and business_key like 'dyn-%'", 3)
	count("planner", "select count(*) from tessora_dynamic.receipts where operation='expire'", 3)
	count("planner", "select count(distinct target) from tessora_dynamic.receipts where operation='expire'", 3)

	checkOnce(1)
	t.Log("F5 restored planner rights and fresh session recovered unique receipt with one closure and one outbox entry")

	t.Log("F5 locked, busy and blocked preparations deferred across pages, later expiry cleaned, retry expired all three once")
	count("planner", "select count(*) from tessora_dynamic.queue where topic='admitted'", 1)
	start := make(chan struct{})
	type answer struct {
		a preparation
		e error
	}
	results := make(chan answer, 5)
	for n := range 5 {
		worker := makePlanner()
		req := base
		req.Run = fmt.Sprintf("concurrent%d", n)
		req.Activation = h(req.Run)
		go func() { <-start; v, e := worker.prepare(ctx, req); results <- answer{v, e} }()
	}
	close(start)
	var retry preparation
	var rejected int
	for range 5 {
		r := <-results
		if r.e == quota {
			rejected++
			continue
		}
		check(t, r.e)
		retry = r.a
	}
	if rejected != 1 {
		t.Fatal("quota", rejected)
	}
	_, e = p.prepare(ctx, retry.intent)
	check(t, e)
	count("case", "select count(*) from cases where business_key like 'dyn-%'", 8)
	count("planner", "select count(*) from tessora_dynamic.records where category='intent'", 8)
	t.Log("C410–412 one case and envelope after timeout, expired activation tombstoned, 4/5 simultaneous preparations with one 429 and no extra case")
	check(t, p.admit(ctx, retry.intent, admit))
	l.typed(base, p)
	l.modelSession(a, retry, p)
}
