package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
)

// Only ephemeral scheduler credentials go down this private pipe. The
// subprocess has neither the admin URL nor access to the test observer.
type hostInput048 struct {
	Primary, Host, Broker, Pass, Tenant, NS, SecondaryDB, SecondaryBroker string
}

func TestProcessHost048(t *testing.T) {
	if os.Getenv("TESSORA_CHILD048") != "1" {
		t.Skip("scheduler subprocess")
	}
	var in hostInput048
	if json.NewDecoder(os.Stdin).Decode(&in) != nil {
		t.Fatal("missing test fixture")
	}
	c := hostCell{t: t, ctx: t.Context(), primaryPass: in.Pass, brokerURL: in.Broker}
	config, e := pgxpool.ParseConfig(in.Primary)
	c.must(e)
	config.ConnConfig.RuntimeParams["application_name"] = fmt.Sprint(os.Getpid())
	pool, e := pgxpool.NewWithConfig(c.ctx, config)
	c.must(e)
	defer pool.Close()
	b := transport.Broker{DB: bpm.Install(store.Store{Pool: pool, ID: rand.Text}), JS: c.connect(), Service: store.Principal{Tenant: "acme", Namespace: in.NS, Actor: "kernel"}}
	h := schedulerHost{postgres: in.Host, broker: in.Broker, database: "scheduler_cell", health: new(schedulerHealth), credential: func(name string) string {
		switch name {
		case "scheduler_" + in.Tenant + ".db":
			return in.SecondaryDB
		case "scheduler_" + in.Tenant + ".broker":
			return in.SecondaryBroker
		}
		return ""
	}}
	c.must(startScheduling(c.ctx, b, h))
	for !h.health.slots[0].healthy(time.Now()) || (in.SecondaryDB != "" && !h.health.slots[1].healthy(time.Now())) {
		time.Sleep(10 * time.Millisecond)
	}
	fmt.Fprintln(os.Stdout, "ready")
	select {
	case <-time.After(60 * time.Second):
		t.Fatal("parent left test host running")
	case <-c.ctx.Done():
	}
}

func (c *hostCell) process048(secondary bool) *exec.Cmd {
	path, e := os.Executable()
	c.must(e)
	cmd := exec.CommandContext(c.ctx, path, "-test.run=^TestProcessHost048$", "-test.timeout=70s")
	cmd.Env = []string{"TESSORA_CHILD048=1", "TESSORA_SCHEDULER_DISTRIBUTED=1", "TESSORA_SCHEDULER_TENANTS=" + c.tenant,
		"TESSORA_SCHEDULER_FAIR=16,32,acme:1:8," + c.tenant + ":3:16"}
	pipe, e := cmd.StdinPipe()
	c.must(e)
	cmd.Stderr = os.Stderr
	output, e := cmd.StdoutPipe()
	c.must(e)
	c.must(cmd.Start())
	c.t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	in := hostInput048{Primary: c.primaryURL, Host: c.postgres, Broker: c.brokerURL, Pass: c.primaryPass, Tenant: c.tenant, NS: c.ns}
	if secondary {
		in.SecondaryDB = c.dbPass
		in.SecondaryBroker = c.brokerPass
	}
	c.must(json.NewEncoder(pipe).Encode(in))
	c.must(pipe.Close())
	var ack string
	_, e = fmt.Fscanln(output, &ack)
	if e != nil || ack != "ready" {
		c.t.Fatal("host did not become ready", e)
	}
	return cmd
}

// Test-only trigger observes committed grants, including capacity lost
// between grant and publication. No workflow data or identities are copied.
const observe048 = `
CREATE SEQUENCE public.violation048;
CREATE TABLE public.grant048(seq bigint GENERATED ALWAYS AS IDENTITY,slot int,epoch bigint,pid int,stamp bigint,contended boolean);
CREATE FUNCTION public.observe048() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE
 at_us bigint;
 other jsonb;
 chosen bigint;
 rival bigint;
 both_ready boolean;
BEGIN
 FOR i IN 0..1 LOOP
  IF (NEW.state->'Slots'->i->>'Grants')::bigint > (OLD.state->'Slots'->i->>'Grants')::bigint THEN
   at_us := (NEW.state->>'Next')::bigint-62500;
   other := OLD.state->'Slots'->(1-i);
   both_ready := (other->>'Demand')::bigint>at_us AND (other->>'Next')::bigint<=at_us;
   chosen := greatest((OLD.state->>'Virtual')::bigint,(OLD.state->'Slots'->i->>'Finish')::bigint);
   rival := greatest((OLD.state->>'Virtual')::bigint,(other->>'Finish')::bigint);
   IF both_ready AND (chosen>rival OR (chosen=rival AND i=1)) THEN
     PERFORM nextval('public.violation048');
     RAISE EXCEPTION 'weighted grant went to wrong slot';
   END IF;
   IF (NEW.state->>'Virtual')::bigint<>chosen OR
      (NEW.state->'Slots'->i->>'Finish')::bigint<>chosen+(CASE WHEN i=0 THEN 1048576 ELSE 349525 END) THEN
     PERFORM nextval('public.violation048');
     RAISE EXCEPTION 'incorrect weighted charge';
   END IF;
   INSERT INTO public.grant048(slot,epoch,pid,stamp,contended) VALUES(i,(NEW.state->'Slots'->i->>'Epoch')::bigint,current_setting('application_name')::int,at_us,both_ready);
  END IF;
 END LOOP;
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION public.observe048() FROM PUBLIC;
CREATE TRIGGER observe048 AFTER UPDATE ON wf_security.dispatch_gate FOR EACH ROW EXECUTE FUNCTION public.observe048();`

func TestDistributedProcess048(t *testing.T) {
	if os.Getenv("TESSORA_TEST_PG_CONTAINER") == "" {
		t.Skip("requires ordinary integration")
	}
	c := openHostCell(t, 55*time.Second)
	c.launch()
	ctx, must := c.ctx, c.must
	_, e := c.admin.Exec(ctx, observe048)
	must(e)
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if _, err := c.admin.Exec(cleanup, "DROP TRIGGER observe048 ON wf_security.dispatch_gate; DROP FUNCTION public.observe048(); DROP TABLE public.grant048; DROP SEQUENCE public.violation048"); err != nil {
			t.Error(err)
		}
	})
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		must(c.admin.QueryRow(ctx, q, args...).Scan(&n))
		return n
	}
	await := func(q string, target int, args ...any) {
		t.Helper()
		for start := time.Now(); ; time.Sleep(15 * time.Millisecond) {
			n := count(q, args...)
			if n >= target {
				return
			}
			if time.Since(start) > 14*time.Second {
				t.Fatalf("timed out at %d of %d: %s", n, target, q)
			}
		}
	}
	// First replica holds only slot 0. The second takes slot 1. A third
	// replica joins under load. All use the real host and the same database.
	first := c.process048(false)
	await("SELECT count(*) FROM public.grant048 WHERE slot=0", 1)
	second := c.process048(true)
	await("SELECT count(*) FROM public.grant048 WHERE slot=1", 1)
	var visible int
	must(c.secondary.QueryRow(ctx, "SELECT count(*) FROM wf_security.dispatch_gate").Scan(&visible))
	if visible != 0 {
		t.Fatal("secondary read coordinator state")
	}
	tag, e := c.secondary.Exec(ctx, "UPDATE wf_security.dispatch_gate SET state='{}'")
	must(e)
	if tag.RowsAffected() != 0 {
		t.Fatal("secondary reset authority")
	}
	names := []string{"acme", c.tenant}
	if _, e := transport.OpenDispatchGate(ctx, c.primary, nil, "", "", names); !errors.Is(e, store.ErrDenied) {
		t.Fatal("local bypass", e)
	}
	other, e := parseDispatchPolicy("32,32,acme:1:8,"+c.tenant+":3:16", names)
	must(e)
	if _, e := transport.OpenDispatchGate(ctx, c.primary, other.gate, "different", "1", names); !errors.Is(e, store.ErrDenied) {
		t.Fatal("policy drift", e)
	}
	// Complete the seed dispatches before a late host can run Rebuild.
	seen := map[string]bool{}
	consume := func(id string) {
		t.Helper()
		m, err := c.pending[id].Next(jetstream.FetchMaxWait(3 * time.Second))
		must(err)
		var f struct{ ID, Tenant, Namespace, ExecutionID, TaskID, DispatchID string }
		must(json.Unmarshal(m.Data(), &f))
		if seen[f.ExecutionID] || f.ID != f.DispatchID || f.Tenant != id || f.Namespace != c.ns {
			t.Fatal("unexpected dispatch")
		}
		seen[f.ExecutionID] = true
		db := c.primary.DB
		if id != "acme" {
			db.Pool = c.secondary
		}
		w := store.Principal{Tenant: id, Namespace: c.ns, Actor: "worker", Pool: "echo"}
		l, err := db.Claim(ctx, w, rand.Text(), f.TaskID, f.DispatchID)
		must(err)
		r := store.Result{Run: f.ExecutionID, Task: f.TaskID, Dispatch: f.DispatchID, Attempt: l.Attempt, Epoch: l.Epoch, Status: "success", Payload: store.Object{"text": "sample"}}
		key := rand.Text()
		must(db.Apply(ctx, w, key, r))
		must(db.Apply(ctx, w, key, r))
		must(m.DoubleAck(ctx))
	}
	for _, id := range names {
		consume(id)
	}
	// Hold only the test work out of eligibility until both backlogs exist.
	_, e = c.admin.Exec(ctx, `CREATE FUNCTION public.hold048() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN NEW.due_at=clock_timestamp()+interval '5 minutes';RETURN NEW;END $$;
 CREATE TRIGGER hold048 BEFORE INSERT ON wf.outbox FOR EACH ROW EXECUTE FUNCTION public.hold048()`)
	must(e)
	defer func() {
		_, err := c.admin.Exec(ctx, "DROP TRIGGER hold048 ON wf.outbox; DROP FUNCTION public.hold048()")
		if err != nil {
			t.Error(err)
		}
	}()
	enqueue := func(id string, start, n int) {
		t.Helper()
		var rel string
		must(c.admin.QueryRow(ctx, "SELECT id FROM wf.releases WHERE tenant=$1 AND ns=$2", id, c.ns).Scan(&rel))
		db := c.primary.DB
		p := c.primary.Service
		p.Tenant = id
		if id != "acme" {
			db.Pool = c.secondary
		}
		for i := start; i < start+n; i++ {
			_, e = db.Start(ctx, p, rand.Text(), rel, fmt.Sprint(i), store.Object{"text": "sample"})
			must(e)
		}
	}
	release := func() {
		t.Helper()
		_, err := c.admin.Exec(ctx, "UPDATE wf.outbox SET due_at=clock_timestamp() WHERE ns=$1 AND published_at IS NULL AND due_at>clock_timestamp()", c.ns)
		must(err)
	}
	for _, id := range names {
		enqueue(id, 0, 24)
	}
	release()
	await("SELECT count(*) FROM public.grant048", 26)
	small := count("SELECT count(*) FROM public.grant048 WHERE seq BETWEEN 3 AND 26 AND slot=0")
	if small < 4 || small > 8 {
		t.Fatal("1:3 share out of range", small)
	}
	// Measure the steady backlog separately from join-time Rebuild.
	contended := count("SELECT count(*) FROM public.grant048 WHERE seq BETWEEN 3 AND 26 AND contended")
	if contended < 8 {
		t.Fatal("insufficient simultaneous demand", contended)
	}
	third := c.process048(true)
	await("SELECT count(*) FROM public.grant048", 28)
	// Kill the original owner. No cooperative release is possible.
	// Record the last committed owner and require a subsequent grant
	// from a different, known process after the original owner exits.
	var epoch int64
	var owner int
	must(c.admin.QueryRow(ctx, "SELECT epoch,pid FROM public.grant048 WHERE slot=0 ORDER BY seq DESC LIMIT 1").Scan(&epoch, &owner))
	if owner != first.Process.Pid {
		t.Fatal("original owner no longer active")
	}
	must(first.Process.Kill())
	if first.Wait() == nil {
		t.Fatal("host did not crash")
	}
	// Distinguish a crash from a voluntary surrender just before Kill.
	if count(`SELECT count(*) FROM wf_security.dispatch_gate
 WHERE (state->'Slots'->0->>'Epoch')::bigint=$1
 AND (state->'Slots'->0->>'Until')::bigint>extract(epoch from clock_timestamp())*1000000`, epoch) != 1 {
		t.Fatal("no live lease left behind by killed owner")
	}
	cut := count("SELECT max(seq) FROM public.grant048")
	enqueue("acme", 24, 1)
	release()
	await("SELECT count(*) FROM public.grant048 WHERE seq>$1 AND slot=0 AND epoch>$2 AND pid IN ($3,$4)", 1, cut, epoch, second.Process.Pid, third.Process.Pid)
	t.Logf("takeover after seq %d, owner pid %d replaced by pid %d", cut, owner, count("SELECT pid FROM public.grant048 WHERE slot=0 AND seq>$1 ORDER BY seq LIMIT 1", cut))
	// Restart with the original configuration and a fresh boot ID.
	// The survivor must keep granting while the restarted replica waits.
	rejoined := c.process048(false)
	restart := count("SELECT max(seq) FROM public.grant048")
	enqueue("acme", 25, 4)
	release()
	await("SELECT count(*) FROM public.grant048 WHERE seq>$1 AND slot=0 AND epoch>$2 AND pid IN ($3,$4)", 4, restart, epoch, second.Process.Pid, third.Process.Pid)
	await("SELECT count(*) FROM wf.outbox WHERE ns=$1 AND published_at IS NOT NULL", 55, c.ns)
	if count("SELECT count(*) FROM public.grant048 WHERE pid=$1", rejoined.Process.Pid) != 0 {
		t.Fatal("restarted replica displaced the live owner")
	}
	t.Logf("rejoined pid %d, %d contended grants in first 24", rejoined.Process.Pid, contended)
	if count("SELECT count(*) FROM public.grant048 WHERE contended IS NULL") != 0 || count("SELECT is_called::int FROM public.violation048") != 0 {
		t.Fatal("weighted choice or charge differed from committed demand")
	}
	if count(`SELECT count(*) FROM (SELECT slot,stamp-lag(stamp) OVER(ORDER BY seq) AS delta,
 stamp-lag(stamp) OVER(PARTITION BY slot ORDER BY seq) AS own FROM public.grant048) g
 WHERE delta<62500 OR own<CASE WHEN slot=0 THEN 125000 ELSE 62500 END`) != 0 {
		t.Fatal("shared or per-tenant rate exceeded")
	}
	for _, id := range names {
		want := 25
		if id == "acme" {
			want += 5
		}
		for range want - 1 {
			consume(id)
		}
		info, e := c.pending[id].Info(ctx)
		must(e)
		if info.NumPending != 0 || info.NumAckPending != 0 || info.Delivered.Consumer != uint64(want) {
			t.Fatal("unreconciled WORK")
		}
		if count("SELECT count(*) FROM wf.runs WHERE ns=$1 AND tenant=$2 AND state='COMPLETED'", c.ns, id) != want {
			t.Fatal("unreconciled roots")
		}
	}
	if len(seen) != 55 || count("SELECT count(*) FROM wf.attempts WHERE ns=$1", c.ns) != 55 {
		t.Fatal("duplicate attempt")
	}
	t.Logf("scheduler pids %d/%d/%d, first 24 grants %d:%d, committed grants %d, completed roots %d", first.Process.Pid, second.Process.Pid, third.Process.Pid, small, 24-small, count("SELECT count(*) FROM public.grant048"), len(seen))
}

// Check rollback, unavailable coordination and replica withdrawal against
// the real gate table. A healthy peer must not wait on a failed owner.
func TestDistributedFailures048(t *testing.T) {
	if os.Getenv("TESSORA_TEST_PG_CONTAINER") == "" {
		t.Skip("requires ordinary integration")
	}
	c := openHostCell(t, 30*time.Second)
	c.launch()
	ctx, must := c.ctx, c.must
	names := []string{"acme", c.tenant}
	raw := "16,32,acme:1:8," + c.tenant + ":3:16"
	p, e := parseDispatchPolicy(raw, names)
	must(e)
	open := func() (*transport.DistributedGate, error) {
		return transport.OpenDispatchGate(ctx, c.primary, p.gate, raw, "1", names)
	}
	first, e := open()
	must(e)
	second, e := open()
	must(e)
	lane, e := transport.NewDistributedLane(c.primary, second, 32)
	must(e)
	// A lock stall must surface as an error before the 2 second dispatch
	// deadline. No local fallback, erroneous standby or outbox reservation.
	tx, e := c.admin.Begin(ctx)
	must(e)
	defer tx.Rollback(context.Background())
	_, e = tx.Exec(ctx, "SELECT 1 FROM wf_security.dispatch_gate FOR UPDATE")
	must(e)
	turn := lane.Round(ctx)[0]
	var pgErr *pgconn.PgError
	if !errors.As(turn.Err, &pgErr) || pgErr.Code != "55P03" || turn.Standby || turn.Delivery.ID != "" {
		t.Fatal("missing lock timeout", turn.Err)
	}
	must(tx.Rollback(ctx))
	// Close just the first replica's broker connection. Its Take is valid
	// but the broker probe fails. Withdraw that lease immediately.
	bad := c.primary
	bad.JS = c.connect()
	bad.JS.Conn().Close()
	broken, e := transport.NewDistributedLane(bad, first, 32)
	must(e)
	turn = broken.Round(ctx)[0]
	if turn.Err == nil || turn.Delivery.ID != "" {
		t.Fatal("broken broker ignored")
	}
	var expired bool
	must(c.admin.QueryRow(ctx, "SELECT (state->'Slots'->0->>'Until')::bigint <= extract(epoch from clock_timestamp())*1000000 FROM wf_security.dispatch_gate").Scan(&expired))
	if !expired {
		t.Fatal("failed publisher retained ownership")
	}
	// A failed probe is known to precede publication. The owner must
	// already be cleared. Respect DeferDelivery's 100 ms backoff but
	// require progress well before the original 3 s owner lease.
	var released bool
	must(c.admin.QueryRow(ctx, "SELECT count(*)=1 AND bool_and(owner_id IS NULL) FROM wf.outbox WHERE tenant='acme' AND ns=$1 AND published_at IS NULL", c.ns).Scan(&released))
	if !released {
		t.Fatal("failed broker held delivery")
	}
	recoverCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for {
		turn = lane.Round(recoverCtx)[0]
		if turn.Standby || turn.Err != nil || recoverCtx.Err() != nil {
			t.Fatal("peer did not take over within one second", turn.Err, recoverCtx.Err())
		}
		if turn.Delivery.ID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !errors.Is(c.primary.DB.CheckDelivery(ctx, c.primary.Service, turn.Delivery), store.ErrStale) {
		t.Fatal("published lease still usable")
	}
	if old := broken.Round(ctx)[0]; old.Err != nil || !old.Standby || old.Delivery.ID != "" {
		t.Fatal("previous owner failed to stand down", old.Err)
	}
	// Runtime role must not be able to change pinned policy or delete it.
	for _, stmt := range []string{"DELETE FROM wf_security.dispatch_gate", "UPDATE wf_security.dispatch_gate SET policy='local'"} {
		if _, e = c.pool.Exec(ctx, stmt); !errors.As(e, &pgErr) || pgErr.Code != "42501" {
			t.Fatal("gate permissions", e)
		}
	}
	_, e = c.admin.Exec(ctx, `UPDATE wf_security.dispatch_gate SET state=jsonb_set(state,'{Slots,0,Until}','9223372036854775807')`)
	must(e)
	if _, e = open(); !errors.Is(e, store.ErrEvidence) {
		t.Fatal("bad startup state", e)
	}
	if turn = lane.Round(ctx)[0]; !errors.Is(turn.Err, store.ErrEvidence) || turn.Standby {
		t.Fatal("corrupt state treated as standby", turn.Err)
	}
}
