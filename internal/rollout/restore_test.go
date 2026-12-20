package rollout

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/native"
	"github.com/nats-io/nats.go"
)

func check(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

// The fixture stores only opaque keys and state. No production DDL or
// existing installation is used. Both readers see the same data projection.
const seed = `create table gate(singleton bool primary key check(singleton),epoch bigint,enabled bool);
insert into gate values(true,1,true);
create table ledger(ns text,k text,seq bigint,kind text,state text,primary key(ns,k),unique(ns,seq));
insert into ledger values('trial','t',1,'timer','armed'),('trial','r',2,'task','open'),('trial','h',3,'hold','100'),('trial','s',4,'effect','confirmed');
grant select on ledger to pilot;
create function apply_command(f bigint,k text) returns void language plpgsql security definer set search_path=pg_catalog,public as $$
begin
 if not exists(select from gate where epoch=f and enabled for update) then raise exception 'fenced'; end if;
 insert into ledger values('trial',k,(select max(seq)+1 from ledger),'task','open');
end $$;
revoke execute on function apply_command(bigint,text) from public;
grant execute on function apply_command(bigint,text) to pilot;
update gate set enabled=false,epoch=epoch+1;`
const projection = `select json_build_object('epoch',epoch,'closed',not enabled,
 'rows',(select count(*) from ledger),
 'keys',(select json_agg(json_build_array(ns,k) order by seq) from ledger),
 'history',(select json_agg(ledger order by seq) from ledger),
 'timers',(select json_agg(ledger order by seq) from ledger where kind='timer'),
 'tasks',(select json_agg(ledger order by seq) from ledger where kind='task'),
 'holds',(select json_agg(ledger order by seq) from ledger where kind='hold'),
 'effects',(select json_agg(ledger order by seq) from ledger where kind='effect'),
 'unknown',(select count(*) from ledger where kind='effect' and state not in ('confirmed','not_sent')),
 'acl',json_build_array(
   has_table_privilege('pilot','ledger','select'),
   has_function_privilege('pilot','apply_command(bigint,text)','execute'),
   has_any_column_privilege('pilot','ledger','insert,update,references'),
   has_table_privilege('pilot','ledger','delete,truncate,trigger'),
   has_any_column_privilege('pilot','gate','select,insert,update,references'),
   has_table_privilege('pilot','gate','delete,truncate,trigger')))::text from gate`

type region struct {
	db string
	js nats.JetStreamContext
}

func (r region) sql(ctx context.Context, q string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", r.db, "psql", "-XqAt", "-U", "postgres", "-v", "ON_ERROR_STOP=1")
	cmd.Stdin = strings.NewReader(q)
	return cmd.CombinedOutput()
}
func (r region) Inspect(ctx context.Context) (Frozen, error) {
	data, e := r.sql(ctx, projection)
	if e != nil {
		return Frozen{}, e
	}
	return r.checkpoint(ctx, data)
}
func (r region) checkpoint(ctx context.Context, data []byte) (Frozen, error) {
	var f Frozen
	network, e := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{.HostConfig.NetworkMode}}", r.db).Output()
	if e != nil || strings.TrimSpace(string(network)) != "none" {
		return f, ErrClosed
	}
	var row struct {
		Epoch, Rows, Unknown                              uint64
		Closed                                            bool
		Keys, History, ACL, Tasks, Timers, Holds, Effects json.RawMessage
	}
	if e = json.Unmarshal(data, &row); e != nil {
		return f, e
	}
	s, e := r.js.StreamInfo("CHECKPOINT")
	if e != nil {
		return f, e
	}
	c, e := r.js.ConsumerInfo("CHECKPOINT", "observed")
	if e != nil {
		return f, e
	}
	var chain string
	for n := uint64(1); n <= s.State.LastSeq; n++ {
		msg, err := r.js.GetMsg("CHECKPOINT", n)
		if err != nil {
			return f, err
		}
		chain = native.Digest([]any{chain, msg.Sequence, msg.Subject, msg.Data})
	}
	f.Snapshot = Snapshot{Scope: "trial", Keys: native.Digest(row.Keys), Tail: native.Digest(row.History), Grants: native.Digest(row.ACL), Tasks: native.Digest(row.Tasks), Timers: native.Digest(row.Timers), Holds: native.Digest(row.Holds), Effects: native.Digest(row.Effects), Rows: row.Rows, Unknown: row.Unknown, Stream: chain, Last: s.State.LastSeq, Ack: c.AckFloor.Stream, Pending: c.NumPending + uint64(c.NumAckPending)}
	f.Epoch = row.Epoch
	// Matching snapshots must also agree with the fixture's allowed grants.
	f.WritesOff = row.Closed && f.Grants == native.Digest([]bool{true, true, false, false, false, false})
	f.PublicationOff = s.Config.Sealed
	f.AdmissionsOff = row.Closed
	f.EgressOff = true
	return f, nil
}
func (r region) Open(ctx context.Context, expected Frozen, epoch uint64) error {
	// Only apply_command can write. While disabled no pilot session can
	// advance the ledger. The test coordinator owns all administrative access.
	data, e := r.sql(ctx, projection)
	if e != nil {
		return e
	}
	now, e := r.checkpoint(ctx, data)
	if e != nil || now != expected {
		return ErrClosed
	}
	return r.openPinned(ctx, data, expected.Epoch, epoch)
}
func (r region) openPinned(ctx context.Context, data []byte, prior, epoch uint64) error {
	// Recompute the complete SQL projection under the write lock. The
	// sealed broker cannot advance while we hold the deployment lease.
	result, e := r.sql(ctx, fmt.Sprintf(`begin;
lock table gate,ledger in access exclusive mode;
update gate set epoch=%d,enabled=true where epoch=%d and not enabled
and sha256(convert_to((%s), 'UTF8'))=decode('%x','hex') returning epoch;
commit;`, epoch, prior, projection, sha256.Sum256(bytes.TrimSpace(data))))
	if e != nil || strings.TrimSpace(string(result)) != fmt.Sprint(epoch) {
		return ErrClosed
	}
	return nil
}
func broker(t *testing.T, root string) (nats.JetStreamContext, func()) {
	t.Helper()
	ports := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "nats-server", "-a", "127.0.0.1", "-p", "-1", "-js", "-sd", root, "--ports_file_dir", ports)
	check(t, cmd.Start())
	var nc *nats.Conn
	stop := func() {
		if cmd.ProcessState != nil {
			return
		}
		if nc != nil {
			nc.Close()
		}
		cmd.Process.Signal(os.Interrupt)
		cmd.Wait()
	}
	t.Cleanup(stop)
	for range 200 {
		matches, _ := filepath.Glob(ports + "/*.ports")
		if len(matches) > 0 {
			var p struct {
				Nats []string `json:"nats"`
			}
			b, _ := os.ReadFile(matches[0])
			if json.Unmarshal(b, &p) == nil && len(p.Nats) == 1 {
				var e error
				nc, e = nats.Connect(p.Nats[0], nats.NoReconnect())
				check(t, e)
				js, e := nc.JetStream()
				check(t, e)
				return js, stop
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("broker readiness")
	return nil, nil
}

func TestRestore(t *testing.T) {
	a, b := region{db: os.Getenv("RESTORE_SOURCE")}, region{db: os.Getenv("RESTORE_CANDIDATE")}
	if a.db == "" {
		t.Skip("tests/restore.sh")
	}
	valid := regexp.MustCompile("^[a-f0-9]{64}$")
	if !valid.MatchString(a.db) || !valid.MatchString(b.db) || a.db == b.db {
		t.Fatal("separate containers required")
	}
	ctx := t.Context()
	for _, r := range []region{a, b} {
		out, e := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{.HostConfig.NetworkMode}}", r.db).Output()
		check(t, e)
		if strings.TrimSpace(string(out)) != "none" {
			t.Fatal("egress")
		}
	}
	source, dest := t.TempDir(), t.TempDir()
	js, stop := broker(t, source)
	sc := &nats.StreamConfig{Name: "CHECKPOINT", Subjects: []string{"trial.events"}, Storage: nats.FileStorage, Replicas: 1}
	_, e := js.AddStream(sc)
	check(t, e)
	sub, e := js.PullSubscribe("trial.events", "observed")
	check(t, e)
	for _, key := range []string{"first", "second"} {
		_, e = js.Publish("trial.events", []byte(key))
		check(t, e)
	}
	msgs, e := sub.Fetch(2, nats.MaxWait(5*time.Second))
	check(t, e)
	for _, m := range msgs {
		check(t, m.AckSync())
	}
	sc.Sealed = true
	_, e = js.UpdateStream(sc)
	check(t, e)
	a.js = js
	_, e = a.sql(ctx, seed)
	check(t, e)
	before, e := a.Inspect(ctx)
	check(t, e)
	if !before.safe() {
		t.Fatal("drain", before)
	}
	stop()
	check(t, os.CopyFS(dest, os.DirFS(source)))
	dump, e := exec.CommandContext(ctx, "docker", "exec", a.db, "pg_dump", "-U", "postgres", "-Fc", "postgres").Output()
	check(t, e)
	restore := exec.CommandContext(ctx, "docker", "exec", "-i", b.db, "pg_restore", "-U", "postgres", "--single-transaction", "--exit-on-error", "-d", "postgres")
	restore.Stdin = bytes.NewReader(dump)
	check(t, restore.Run())
	a.js, _ = broker(t, source)
	b.js, _ = broker(t, dest)
	old, e := a.Inspect(ctx)
	check(t, e)
	shadow, e := b.Inspect(ctx)
	check(t, e)
	if before != old || old != shadow {
		t.Fatal("checkpoint changed", before, old, shadow)
	}
	pin := before.Snapshot
	w := Witness{t.TempDir()}
	t.Logf("C438 network=none rows=%d tail=%s stream=%s ack=%d checkpoint=%s", pin.Rows, pin.Tail, pin.Stream, pin.Ack, native.Digest(pin))
	write := func(r region, epoch int, ok bool) {
		out, e := r.sql(ctx, fmt.Sprintf("set role pilot; select apply_command(%d,'canary')", epoch))
		if ok {
			check(t, e)
		} else if e == nil || !bytes.Contains(out, []byte("fenced")) {
			t.Fatal("writer not fenced")
		}
	}
	write(a, 1, false)
	write(b, 1, false)
	retained, e := b.sql(ctx, projection)
	check(t, e)
	// Direct column grants bypass the fenced procedure even when table
	// privileges are unchanged. Test both inspection and the final recheck.
	for _, target := range []string{"update(state) on ledger", "update(enabled) on gate", "delete on ledger", "insert on gate"} {
		_, e = b.sql(ctx, "grant "+target+" to pilot")
		check(t, e)
		drift, err := b.Inspect(ctx)
		check(t, err)
		if drift.safe() || drift.Grants == pin.Grants {
			t.Fatal("unobserved direct grant", target)
		}
		if !errors.Is(b.openPinned(ctx, retained, shadow.Epoch, 3), ErrClosed) || !errors.Is(w.Activate(ctx, pin, a, b, false), ErrClosed) {
			t.Fatal("opened after grant", target)
		}
		_, e = b.sql(ctx, "revoke "+target+" from pilot")
		check(t, e)
	}
	for _, state := range []string{"unknown", "not_sent"} {
		_, e = b.sql(ctx, "update ledger set state='"+state+"' where kind='effect'")
		check(t, e)
		if !errors.Is(b.openPinned(ctx, retained, shadow.Epoch, 3), ErrClosed) {
			t.Fatal("changed projection under same epoch")
		}
		if w.Activate(ctx, pin, a, b, false) == nil {
			t.Fatal("opened after", state)
		}
		write(b, 3, false)
	}
	_, e = b.sql(ctx, "update ledger set state='confirmed' where kind='effect'")
	check(t, e)
	check(t, w.Activate(ctx, pin, a, b, false))
	_, e = b.sql(ctx, "update gate set enabled=false,epoch=epoch+1")
	check(t, e)
	check(t, w.Activate(ctx, pin, a, b, true))
	write(a, 2, false)
	_, e = a.sql(ctx, "update gate set enabled=false,epoch=epoch+1")
	check(t, e)
	check(t, w.Activate(ctx, pin, a, b, false))
	write(a, 5, false)
	write(b, 7, true)
	_, e = b.sql(ctx, "update gate set enabled=false,epoch=epoch+1")
	check(t, e)
	if !errors.Is(w.Activate(ctx, pin, a, b, true), ErrForward) {
		t.Fatal("snapshot rollback after write")
	}
	write(a, 5, false)
	write(b, 7, false)
	// Even restoring both stores to their original checkpoint cannot issue
	// another permit with an epoch already witnessed outside the backups.
	if w.claim(pin, 3, true) == nil {
		t.Fatal("reused writer epoch")
	}
	t.Log("C439 unknown and divergent histories blocked, pre-write reversal used a fresh fence, post-write reversal refused, both writers closed")
}
