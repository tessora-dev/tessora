package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/trigger"
)

type transferLab struct {
	t   *testing.T
	ctx context.Context
	p   store.Principal
	cid string
}

func transfer(t *testing.T) *transferLab {
	if os.Getenv("TESSORA_LOAD") != "checkpoint" {
		t.Skip("requires disposable witness fixture")
	}
	return &transferLab{t, t.Context(), store.Principal{Tenant: "handoff", Namespace: "lab", Role: "recovery", Actor: "recovery"}, os.Getenv("TESSORA_TEST_PG_CONTAINER")}
}
func (x *transferLab) pool(name, role string) *pgxpool.Pool {
	dsn := strings.Replace(os.Getenv("TESSORA_TEST_"+role), "/postgres?", "/"+name+"?", 1)
	pool, e := pgxpool.New(x.ctx, dsn)
	check(x.t, e)
	x.t.Cleanup(pool.Close)
	return pool
}
func (x *transferLab) create(name string) store.Store {
	cmd := exec.CommandContext(x.ctx, "docker", "exec", x.cid, "createdb", "-U", "postgres", "-T", "handoff_empty", name)
	if out, e := cmd.CombinedOutput(); e != nil {
		x.t.Fatalf("create %v %.180s", e, out)
	}
	return bpm.Install(store.Store{Pool: x.pool(name, "RECOVERY"), ID: rand.Text})
}
func (x *transferLab) copy(source, name string) store.Store {
	var buf bytes.Buffer
	cmd := exec.CommandContext(x.ctx, "docker", "exec", x.cid, "pg_dump", "-Fc", "-U", "postgres", source)
	cmd.Stdout = &buf
	check(x.t, cmd.Run())
	check(x.t, exec.CommandContext(x.ctx, "docker", "exec", x.cid, "createdb", "-U", "postgres", "-T", "template0", name).Run())
	cmd = exec.CommandContext(x.ctx, "docker", "exec", "-i", x.cid, "pg_restore", "-U", "postgres", "-e", "-d", name)
	cmd.Stdin = &buf
	if out, e := cmd.CombinedOutput(); e != nil {
		x.t.Fatalf("restore %v %.180s", e, out)
	}
	return bpm.Install(store.Store{Pool: x.pool(name, "RECOVERY"), ID: rand.Text})
}
func (x *transferLab) sql(name, sql string) {
	p := x.pool(name, "ADMIN")
	_, e := p.Exec(x.ctx, sql)
	check(x.t, e)
	p.Close()
}

func TestHandoffWitness(t *testing.T) {
	x := transfer(t)
	for _, mode := range []string{"race", "crash"} {
		src := x.create(mode)
		digest, e := src.PureCheckpoint(x.ctx, x.p, "sync", "")
		check(t, e)
		a, b := x.copy(mode, mode+"a"), x.copy(mode, mode+"b")
		activate := func(db store.Store) error { _, e := db.PureCheckpoint(x.ctx, x.p, "sync", digest); return e }
		if mode == "race" {
			gate := make(chan struct{})
			done := make(chan error, 2)
			for _, db := range []store.Store{a, b} {
				go func() { <-gate; done <- activate(db) }()
			}
			close(gate)
			one, two := <-done, <-done
			if one != nil {
				one, two = two, one
			}
			if one != nil || !errors.Is(two, store.ErrDenied) {
				t.Fatal("activation race", one, two)
			}
			ready := 0
			for _, db := range []store.Store{src, a, b} {
				if e := db.Rebuild(x.ctx, x.p); e == nil {
					ready++
				}
			}
			if ready != 1 {
				t.Fatal("writers", ready)
			}
			continue
		}
		// Abort the local transaction after the external commit. A new connection
		// must find the original target token, and a second copy must stay fenced.
		x.sql("crasha", `CREATE FUNCTION abort_activation() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'test abort'; END$$;
 CREATE TRIGGER abort_activation BEFORE INSERT ON wf.restore_check FOR EACH ROW EXECUTE FUNCTION abort_activation()`)
		if e := activate(a); e == nil || !strings.Contains(e.Error(), "test abort") {
			t.Fatal("missed failpoint", e)
		}
		if e := activate(b); !errors.Is(e, store.ErrDenied) {
			t.Fatal("stolen reservation", e)
		}
		if a.Rebuild(x.ctx, x.p) == nil || b.Rebuild(x.ctx, x.p) == nil {
			t.Fatal("uncommitted activation")
		}
		a.Pool.Close()
		x.sql("crasha", "DROP TRIGGER abort_activation ON wf.restore_check")
		a.Pool = x.pool("crasha", "RECOVERY")
		check(t, activate(a))
		if !errors.Is(activate(a), store.ErrAlreadyActive) {
			t.Fatal("lost local receipt")
		}
		if a.CheckPack(x.ctx, x.p) != nil || b.CheckPack(x.ctx, x.p) == nil || src.CheckPack(x.ctx, x.p) == nil {
			t.Fatal("readiness fence")
		}
		if e := activate(b); !errors.Is(e, store.ErrDenied) {
			t.Fatal("second winner", e)
		}
		clone := x.copy("crasha", "postcommit")
		if clone.Rebuild(x.ctx, x.p) == nil {
			t.Fatal("activated clone")
		}
		a.Pool.Close()
		check(t, exec.CommandContext(x.ctx, "docker", "exec", x.cid, "dropdb", "-U", "postgres", "crasha").Run())
		again := x.copy(mode, "crasha")
		if e := activate(again); !errors.Is(e, store.ErrDenied) {
			t.Fatal("same-name replacement", e)
		}
	}
}

func TestHandoffEvents(t *testing.T) {
	x := transfer(t)
	src := x.create("events")
	url := localNATS(t)
	b := testBroker(t, "handoff", url)
	b.DB = bpm.Install(store.Store{ID: rand.Text, Pool: x.pool("events", "DATABASE")})
	l := lab{t: t, scope: b.Service, db: b.DB}
	leaf, e := l.publishChild(immediateChild)
	check(t, e)
	after, e := l.publishChild(strings.ReplaceAll(immediateChild, "text:", "out:"))
	check(t, e)
	rule := store.Trigger{ID: "ingress", Version: 1, Kind: "jetstream", Limit: 8, Release: leaf.ID}
	h, e := b.prepareTrigger(x.ctx, rule, eventKey)
	check(t, e)
	completion := store.Trigger{ID: "chain", Kind: "completion", Version: 1, Source: leaf.ID, Release: after.ID, Limit: 8, Batch: 2, Input: obj{}, From: time.Now().UTC().Truncate(time.Second).Add(-time.Hour), Chained: true, Map: map[string]string{"text": "text"}}
	_, e = b.prepareTrigger(x.ctx, completion, nil)
	check(t, e)
	info, e := h.stream.Info(x.ctx)
	check(t, e)
	cut := store.EventCut{Rule: rule, Created: info.Created}
	push := func(id string, alt ...string) {
		ev := trigger.Event{ID: id, Input: obj{"text": id}}
		if len(alt) > 0 {
			ev.Input["text"] = alt[0]
		}
		addr := rule.Address(h.scope)
		raw, hdr, e := addr.Encode(ev, h.key, time.Now())
		check(t, e)
		ack, e := b.JS.PublishMsg(x.ctx, &nats.Msg{Subject: addr.Subject(), Data: raw, Header: nats.Header(hdr)})
		check(t, e)
		receipt, e := ev.Receipt()
		check(t, e)
		cut.Events = append(cut.Events, receipt)
		if ack.Sequence != uint64(len(cut.Events)) {
			t.Fatal("unexpected sequence")
		}
	}
	push("known")
	m, e := h.consumer.Next(jetstream.FetchMaxWait(3 * time.Second))
	check(t, e)
	check(t, h.receive(x.ctx, m))
	push("waiting")
	push("known")
	push("known", "changed")
	push("known", "changed-again")
	seal := func(c store.EventCut) (string, error) {
		return src.PlannedCheckpoint(x.ctx, x.p, "sync", "", RecoveryCapture([]store.EventCut{c, {Rule: completion}}, b.JS, eventKey))
	}
	wrong := cut
	wrong.Events = wrong.Events[:2]
	if _, e = seal(wrong); e == nil {
		t.Fatal("short cut")
	}
	wrong = cut
	wrong.Events = append([]store.CutReceipt(nil), cut.Events...)
	wrong.Events[0].Digest = strings.Repeat("0", 64)
	if _, e = seal(wrong); e == nil {
		t.Fatal("unproven prefix")
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing") != 1 {
		t.Fatal("partial replay committed")
	}
	wrong = cut
	wrong.Created = wrong.Created.Add(time.Second)
	if _, e = seal(wrong); e == nil {
		t.Fatal("wrong incarnation")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "inventory.json")
	raw, e := json.Marshal([]store.EventCut{cut, {Rule: completion}})
	check(t, e)
	check(t, os.WriteFile(path, raw, 0600))
	check(t, os.WriteFile(filepath.Join(dir, "trigger-ingress."+keyFingerprint(h.key)), h.key, 0600))
	cmd := exec.CommandContext(x.ctx, "go", "run", "./cmd/checkpoint", "seal", "handoff", "lab", "sync")
	cmd.Dir = "../.."
	cmd.Env = append(os.Environ(), "TESSORA_CHECKPOINT_DATABASE="+strings.Replace(os.Getenv("TESSORA_TEST_RECOVERY"), "/postgres?", "/events?", 1), "TESSORA_CHECKPOINT_INVENTORY="+path, "TESSORA_CHECKPOINT_NATS="+url, "TESSORA_CHECKPOINT_KEYS="+dir, "TESSORA_CHECKPOINT_PACK=", "TESSORA_CHECKPOINT_S3=")
	out, e := cmd.Output()
	check(t, e)
	digest := strings.TrimSpace(string(out))
	if again, e := seal(cut); e != nil || again != digest {
		t.Fatal("lost seal response", e)
	}
	info, e = h.stream.Info(x.ctx)
	check(t, e)
	if info.State.Msgs != 4 {
		t.Fatal("source queue modified")
	}
	dest := x.copy("events", "event_copy")
	_, e = dest.PureCheckpoint(x.ctx, x.p, "sync", digest)
	check(t, e)
	fresh := testBroker(t, "handoff", localNATS(t))
	fresh.DB = bpm.Install(store.Store{ID: rand.Text, Pool: x.pool("event_copy", "DATABASE")})
	live, e := fresh.prepareTrigger(x.ctx, rule, eventKey)
	check(t, e)
	b = fresh
	h = live
	cut.Events = nil
	push("waiting")
	m, e = live.consumer.Next(jetstream.FetchMaxWait(3 * time.Second))
	check(t, e)
	check(t, live.receive(x.ctx, m))
	next, e := fresh.prepareTrigger(x.ctx, completion, nil)
	check(t, e)
	for range 3 {
		_, e = next.sweep(x.ctx)
		check(t, e)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.trigger_firing") != 4 || testSQL(t, b, "SELECT count(*) FROM wf.runs WHERE state='COMPLETED'") != 4 {
		t.Fatal("missing or repeated chain")
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.quarantine WHERE source='trigger/ingress'") != 2 {
		t.Fatal("missing conflict")
	}
	t.Log("5 original sequences, 1 acknowledged, 4 inspected, 2 conflicts quarantined, 2 distinct roots, 2 completion firings, 0 extra on redelivery")
}

func TestHandoffIncomplete(t *testing.T) {
	for _, mode := range []string{"missing", "unauthenticated", "capacity", "surplus", "postcheck"} {
		t.Run(mode, func(t *testing.T) {
			x := transfer(t)
			src := x.create(mode)
			b := testBroker(t, "handoff", localNATS(t))
			b.DB = bpm.Install(store.Store{ID: rand.Text, Pool: x.pool(mode, "DATABASE")})
			l := lab{t: t, scope: b.Service, db: b.DB}
			rel, e := l.publishChild(undoChild)
			check(t, e)
			d := store.Trigger{ID: "work", Kind: "jetstream", Version: 1, Release: rel.ID, Limit: 1}
			h, e := b.prepareTrigger(x.ctx, d, eventKey)
			check(t, e)
			info, e := h.stream.Info(x.ctx)
			check(t, e)
			c := store.EventCut{Created: info.Created, Rule: d}
			if mode == "postcheck" {
				// A newly admitted task cannot escape the pure pool allowlist.
				x.sql(mode, "CREATE FUNCTION bad_pool() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN NEW.pool:='unregistered'; RETURN NEW; END$$; CREATE TRIGGER bad_pool BEFORE INSERT ON wf.tasks FOR EACH ROW EXECUTE FUNCTION bad_pool()")
			}
			initial := 0
			for _, id := range []string{"left", "right"} {
				if mode == "surplus" {
					_, e := h.deliver(t, trigger.Event{ID: "unlisted", Input: obj{"text": "old stream"}})
					check(t, e)
					initial = 1
					break
				}
				ev := trigger.Event{ID: id, Input: obj{"text": id}}
				a := d.Address(h.scope)
				key := h.key
				if mode == "unauthenticated" && id == "left" {
					key = bytes.Repeat([]byte{9}, 32)
				}
				data, hdr, e := a.Encode(ev, key, time.Now())
				check(t, e)
				ack, e := b.JS.PublishMsg(x.ctx, &nats.Msg{Subject: a.Subject(), Data: data, Header: nats.Header(hdr)})
				check(t, e)
				receipt, e := ev.Receipt()
				check(t, e)
				c.Events = append(c.Events, receipt)
				if mode == "missing" && id == "left" {
					check(t, h.stream.DeleteMsg(x.ctx, ack.Sequence))
				}
				if mode == "postcheck" {
					break
				}
			}
			_, e = src.PlannedCheckpoint(x.ctx, x.p, "sync", "", RecoveryCapture([]store.EventCut{c}, b.JS, eventKey))
			want := store.ErrEvidence
			if mode == "capacity" {
				want = store.ErrLimit
			}
			if !errors.Is(e, want) {
				t.Fatal("unexpected sealing result", e)
			}
			check(t, b.DB.CheckPack(x.ctx, b.Service))
			if testSQL(t, b, "SELECT count(*) FROM wf.runs") != initial || testSQL(t, b, "SELECT count(*) FROM wf.restore_check") != 0 {
				t.Fatal("rollback incomplete")
			}
		})
	}
}

func TestHandoffPolicies(t *testing.T) {
	x := transfer(t)
	db := x.create("misconfigured")
	check(t, db.CheckBinding(x.ctx, x.p, "recovery"))
	for _, grant := range []string{"DELETE ON wf.traffic_start", "UPDATE (percent) ON wf.upgrade_traffic", "UPDATE (operator_id) ON wf.upgrade_auto", "UPDATE (member_revision) ON wf.upgrade_auto", "DELETE ON wf.upgrade_auto", "UPDATE (source) ON wf.upgrade_job", "DELETE ON wf.upgrade_item", "TRUNCATE ON wf.upgrade_job", "UPDATE (actor) ON wf.upgrade_log"} {
		x.sql("misconfigured", "GRANT "+grant+" TO recovery")
		if err := db.CheckBinding(x.ctx, x.p, "recovery"); !errors.Is(err, store.ErrDenied) {
			t.Fatal(grant, err)
		}
		x.sql("misconfigured", "REVOKE "+grant+" FROM recovery")
		check(t, db.CheckBinding(x.ctx, x.p, "recovery"))
	}
	x.sql("misconfigured", "ALTER TABLE wf.restore_target NO FORCE ROW LEVEL SECURITY")
	if err := db.CheckBinding(x.ctx, x.p, "recovery"); !errors.Is(err, store.ErrDenied) {
		t.Fatal("target missing forced RLS", err)
	}
	x.sql("misconfigured", "ALTER TABLE wf.restore_target FORCE ROW LEVEL SECURITY")
	check(t, db.CheckBinding(x.ctx, x.p, "recovery"))
	x.sql("misconfigured", "DROP POLICY restore_identity ON wf.restore_check; CREATE POLICY restore_identity ON wf.restore_check AS RESTRICTIVE FOR UPDATE USING(false)")
	if err := db.CheckBinding(x.ctx, x.p, "recovery"); !errors.Is(err, store.ErrDenied) {
		t.Fatal("misdirected policy", err)
	}
}
