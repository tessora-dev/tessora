package transport

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/pack"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
)

func TestSignedPack(t *testing.T) {
	if os.Getenv("TESSORA_TEST_IMAGE") == "" {
		t.Skip("tests/signed-pack.sh")
	}
	var prior string
	for _, rotate := range []bool{false, true} {
		t.Run(map[bool]string{false: "retire", true: "rotate"}[rotate], func(t *testing.T) {
			signedDeployment(t, rotate, &prior)
		})
	}
}
func signedDeployment(t *testing.T, rotate bool, prior *string) {
	image, gateway := os.Getenv("TESSORA_TEST_IMAGE"), os.Getenv("TESSORA_TEST_GATEWAY")
	if image == "" || gateway == "" || os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("run tests/signed-pack.sh")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	p := store.Principal{Tenant: "acme", Namespace: "n" + strings.ToLower(rand.Text()), Actor: "kernel"}
	admin, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, e)
	defer admin.Close()
	conn, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, e)
	defer conn.Close()
	db := bpm.Install(store.Store{Pool: conn, ID: rand.Text})
	if os.Getenv("TESSORA_TEST_CORE") == "1" {
		_, e = admin.Exec(ctx, "INSERT INTO wf_security.binding VALUES ('scheduler','scheduler'::regrole,'acme',$1)", p.Namespace)
		check(t, e)
		check(t, db.CheckBinding(ctx, p, "scheduler"))
		defer func() {
			_, err := admin.Exec(ctx, "DELETE FROM wf_security.binding WHERE login='scheduler' AND ns=$1", p.Namespace)
			check(t, err)
		}()
	}
	task := pack.Task{Uses: "inspection.check@1.0.0", Effect: "pure", Inputs: pack.Ports{"asset": "string", "defect": "boolean"}, Outputs: pack.Ports{"asset": "string", "hold": "boolean"}}
	bundle := pack.Bundle{API: pack.Version, Editions: []pack.Edition{{Identity: pack.Identity{ID: "inspection", Title: "Inspection", Version: "1.0.0"}, Tasks: []pack.Task{task}}}}
	raw, e := bundle.Encode()
	check(t, e)
	pk, sk, e := ed25519.GenerateKey(rand.Reader)
	check(t, e)
	pub := hex.EncodeToString(pk)
	release := pack.Release{API: pack.ReleaseVersion, Tenant: p.Tenant, Namespace: p.Namespace, BundleSHA256: pack.Pin(raw), Publisher: pack.Pin(pk), NotBefore: time.Now().Unix() - 5, Expires: time.Now().Unix() + 300, Images: map[string]string{task.Uses: image}}
	builder, buildKey, e := ed25519.GenerateKey(rand.Reader)
	check(t, e)
	source, e := os.ReadFile("../../examples/inspection/isolated/main.go")
	check(t, e)
	proofs := map[string][]byte{}
	var base pack.Verified
	sign := func(r pack.Release, now time.Time) (pack.Verified, []byte) {
		message, e := r.Message()
		check(t, e)
		envelope, e := (pack.Envelope{Release: r, Signature: hex.EncodeToString(ed25519.Sign(sk, message))}).Encode()
		check(t, e)
		v, e := pack.VerifyRelease(raw, envelope, pack.Pin(raw), pub, p.Tenant, p.Namespace, now)
		check(t, e)
		base = v
		statement := pack.Build{API: pack.BuildVersion, Developer: "inspection", Builder: pack.Pin(builder), SourceSHA256: pack.Pin(source), ReleaseSHA256: v.Permit().Digest}
		msg, e := statement.Message()
		check(t, e)
		proof, e := (pack.Attestation{Build: statement, Signature: hex.EncodeToString(ed25519.Sign(buildKey, msg))}).Encode()
		check(t, e)
		v, e = v.WithBuild(proof, hex.EncodeToString(builder))
		check(t, e)
		proofs[v.Permit().Digest] = proof
		return v, envelope
	}
	host := func(v pack.Verified) store.Store {
		tmp := db
		tmp.PackCatalog, e = domainpack.FromRelease(v)
		check(t, e)
		tmp.Pack, e = tmp.PackCatalog.Load("inspection")
		check(t, e)
		return tmp
	}
	v, receipt := sign(release, time.Now())
	db = host(v)
	permit := v.Permit()
	denied := func(err error) {
		t.Helper()
		if !errors.Is(err, store.ErrDenied) {
			t.Fatalf("denial expected, got %v", err)
		}
	}
	denied(db.AdoptPack(ctx, p))
	_, e = admin.Exec(ctx, "INSERT INTO wf.pack_publisher(tenant,ns,developer,publisher,builder,reference) VALUES ($1,$2,'inspection',$3,$4,'TEST-17')", p.Tenant, p.Namespace, permit.Publisher, pack.Pin(builder))
	check(t, e)
	if rotate {
		if *prior == "" || *prior == permit.Publisher {
			t.Fatal("no key rotation")
		}
		var retired bool
		check(t, admin.QueryRow(ctx, "SELECT revoked_at IS NOT NULL AND ns<>$2 FROM wf.pack_publisher WHERE publisher=$1", *prior, p.Namespace).Scan(&retired))
		if !retired {
			t.Fatal("old publisher active")
		}
	} else {
		*prior = permit.Publisher
	}
	unmanaged := bpm.Install(store.Store{Pool: conn, ID: rand.Text})
	denied(unmanaged.CheckPack(ctx, p))
	approve := func(s pack.Verified) {
		b := s.Provenance()
		_, err := admin.Exec(ctx, "INSERT INTO wf.pack_permit(tenant,ns,digest,publisher,source_sha256,release_sha256) VALUES ($1,$2,$3,$4,$5,$6)", p.Tenant, p.Namespace, s.Permit().Digest, permit.Publisher, b.SourceSHA256, b.ReleaseSHA256)
		check(t, err)
	}
	approve(v)
	denied(host(base).AdoptPack(ctx, p))
	if host(base).Pack.Pool(task.Uses) == db.Pack.Pool(task.Uses) {
		t.Fatal("unattested pool overlap")
	}
	denied(unmanaged.CheckPack(ctx, p))
	check(t, db.AdoptPack(ctx, p))
	legacy := db
	legacy.PackCatalog, e = domainpack.FromBundle(raw, pack.Pin(raw))
	check(t, e)
	legacy.Pack, e = legacy.PackCatalog.Load("inspection")
	check(t, e)
	if legacy.AdoptPack(ctx, p) == nil || legacy.CheckPack(ctx, p) == nil {
		t.Fatal("unsigned downgrade")
	}
	graph, e := os.ReadFile("../../examples/inspection/check.yaml")
	check(t, e)
	graph = []byte(strings.Replace(string(graph), "namespace: lab", "namespace: "+p.Namespace, 1))
	plan, e := db.Pack.Compile(graph)
	check(t, e)
	rel, e := db.Publish(ctx, p, rand.Text(), graph, plan.LockDigest())
	check(t, e)
	pool := db.Pack.Pool(task.Uses)
	if pool == "dp_"+task.Digest() || pool != "dp_"+plan.Lock()[task.Uses] {
		t.Fatal("unsigned routing")
	}
	token := rand.Text()
	url := packBroker(t, t.TempDir(), pool, token)
	b := testBroker(t, p.Tenant, url)
	b.DB = db
	b.Service = p
	worker := store.Principal{Tenant: p.Tenant, Namespace: p.Namespace, Actor: "isolated", Pool: pool}
	b.Workers = map[string]store.Principal{pool: worker}
	results, e := b.Setup(ctx)
	check(t, e)
	mux := http.NewServeMux()
	mux.Handle("/", Handler(db, map[string]store.Principal{token: worker}))
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		if db.CheckPack(r.Context(), p) != nil {
			w.WriteHeader(503)
		}
	})
	api := httptest.NewServer(mux)
	defer api.Close()
	serveRuntimeWhile(t, b, func(c context.Context) bool { return db.CheckPack(c, p) == nil })
	dir := t.TempDir()
	file := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		check(t, os.WriteFile(path, data, 0600))
		return path
	}
	cmd := exec.CommandContext(ctx, gateway, "run", task.Uses)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TESSORA_TENANT=" + p.Tenant, "TESSORA_NAMESPACE=" + p.Namespace, "TESSORA_PACK_API=" + api.URL, "TESSORA_PACK_BROKER=nats://" + strings.Split(url, "@")[1], "TESSORA_PACK_SESSION_FILE=" + file("session", []byte(token)), "TESSORA_PACK_FILE=" + file("bundle", raw), "TESSORA_PACK_RELEASE=" + file("release", receipt), "TESSORA_PACK_SHA256=" + pack.Pin(raw), "TESSORA_PACK_PUBLISHER=" + pub}
	releaseOnly := cmd.Env[:len(cmd.Env):len(cmd.Env)]
	cmd.Env = append(cmd.Env, "TESSORA_PACK_PROOF="+file("proof", proofs[permit.Digest]), "TESSORA_PACK_BUILDER="+hex.EncodeToString(builder))
	cmd.Stderr = os.Stderr
	inspect := exec.CommandContext(ctx, gateway, "inspect", task.Uses)
	sourceArg := "TESSORA_PACK_SOURCE=" + file("source", source)
	inspect.Env = append(cmd.Env[:len(cmd.Env):len(cmd.Env)], sourceArg)
	noProof := exec.CommandContext(ctx, gateway, "inspect", task.Uses)
	noProof.Env = append(releaseOnly, sourceArg)
	if out, err := noProof.Output(); err == nil || len(out) != 0 {
		t.Fatal("source-only inspection accepted")
	}
	old := exec.CommandContext(ctx, gateway, "inspect", task.Uses)
	old.Env = releaseOnly
	if out, err := old.Output(); err != nil || !strings.HasPrefix(string(out), "permit "+base.Permit().Digest+" ") || strings.Contains(string(out), "developer") {
		t.Fatal("legacy inspection changed")
	}
	wrong := exec.CommandContext(ctx, gateway, "inspect", task.Uses)
	wrong.Env = append(cmd.Env, "TESSORA_PACK_SOURCE="+file("wrong", append([]byte("x"), source...)))
	if out, err := wrong.Output(); err == nil || len(out) > 0 {
		t.Fatal("unverified build source")
	}
	printed, err := inspect.Output()
	check(t, err)
	if strings.TrimSpace(string(printed)) != "developer inspection builder "+pack.Pin(builder)+" source "+pack.Pin(source)+" release "+pack.Pin(receipt)+"\npermit "+permit.Digest+" publisher "+permit.Publisher+" pool "+pool+" image "+image {
		t.Fatal("publisher inspection mismatch")
	}
	check(t, cmd.Start())
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	deliver := func() (string, jetstream.Msg) {
		t.Helper()
		r, err := db.Start(ctx, p, rand.Text(), rel.ID, rand.Text(), obj{"asset": "A", "defect": true})
		check(t, err)
		check(t, b.Relay(ctx, nil))
		msg, err := results.Next(jetstream.FetchMaxWait(24 * time.Second))
		check(t, err)
		if msg.Subject() != "evt.v1.acme."+pool+".result" {
			t.Fatal("wrong subject")
		}
		return r.ID, msg
	}
	first, msg := deliver()
	check(t, b.Receive(ctx, msg))
	r, e := db.Get(ctx, p, first)
	check(t, e)
	if r.Status != "COMPLETED" {
		t.Fatal(r.Status)
	}
	var matches bool
	check(t, admin.QueryRow(ctx, `SELECT snapshot->'Summary'='{"asset":"A","hold":true}'::jsonb FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3`, p.Tenant, p.Namespace, first).Scan(&matches))
	if !matches {
		t.Fatal("wrong output")
	}
	// Queue a genuine result before revocation. Observe the real DB lock chain.
	second, pending := deliver()
	before, e := db.Get(ctx, p, second)
	check(t, e)
	if before.Status != "RUNNING" {
		t.Fatal("no active lease")
	}
	revoke := "UPDATE wf.pack_permit SET revoked_at=clock_timestamp() WHERE tenant=$1 AND ns=$2 AND digest=$3"
	tx, e := admin.Begin(ctx)
	check(t, e)
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, "SELECT * FROM wf.pack_permit WHERE tenant=$1 AND ns=$2 FOR SHARE", p.Tenant, p.Namespace)
	check(t, e)
	blocker := tx.Conn().PgConn().PID()
	stop := make(chan error, 1)
	go func() {
		statement, target := revoke, permit.Digest
		if !rotate {
			statement = "UPDATE wf.pack_publisher SET revoked_at=clock_timestamp() WHERE tenant=$1 AND ns=$2 AND publisher=$3"
			target = permit.Publisher
		}
		tag, err := admin.Exec(ctx, statement, p.Tenant, p.Namespace, target)
		if err == nil && tag.RowsAffected() != 1 {
			err = errors.New("no revocation")
		}
		stop <- err
	}()
	until := time.Now().Add(5 * time.Second)
	for {
		var blocked bool
		check(t, admin.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))", int32(blocker)).Scan(&blocked))
		if blocked {
			break
		}
		if time.Now().After(until) {
			t.Fatal("no revocation waiter")
		}
		time.Sleep(10 * time.Millisecond)
	}
	check(t, tx.Commit(ctx))
	check(t, <-stop)
	denied(db.CheckPack(ctx, p))
	denied(legacy.CheckPack(ctx, p))
	denied(unmanaged.CheckPack(ctx, p))
	if _, err := admin.Exec(ctx, "INSERT INTO wf.pack_permit(tenant,ns,digest,publisher) VALUES ($1,$2,repeat('a',64),repeat('b',64))", p.Tenant, p.Namespace); err == nil {
		t.Fatal("publisher replaced")
	}
	denied(db.AdoptPack(ctx, p))
	_, e = db.Claim(ctx, worker, rand.Text(), "task", "dispatch")
	denied(e)
	_, e = db.Renew(ctx, worker, rand.Text(), "task", "attempt", 1)
	denied(e)
	denied(b.Receive(ctx, pending))
	after, e := db.Get(ctx, p, second)
	check(t, e)
	if after != before {
		t.Fatal("revoked output applied")
	}
	if _, e = admin.Exec(ctx, "UPDATE wf.pack_permit SET revoked_at=NULL WHERE digest=$1", permit.Digest); e == nil {
		t.Fatal("revocation undone")
	}
	final, e := db.Action(ctx, p, rand.Text(), second, "cancel", "revoked", after.Revision)
	check(t, e)
	if final.Status != "CANCELLED" {
		t.Fatal(final.Status)
	}
	// The DB clock rejects an already expired approval even if the process clock lagged.
	if !rotate {
		var removed bool
		check(t, admin.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM wf.pack_permit WHERE tenant=$1 AND ns=$2", p.Tenant, p.Namespace).Scan(&removed))
		if !removed {
			t.Fatal("permit survived retirement")
		}
		committed, err := db.Get(ctx, p, first)
		check(t, err)
		if committed != r {
			t.Fatal("prior completion lost")
		}
		return
	}
	expired := release
	expired.NotBefore -= 300
	expired.Expires = time.Now().Unix() - 1
	stale, _ := sign(expired, time.Now().Add(-time.Minute))
	approve(stale)
	denied(host(stale).AdoptPack(ctx, p))
	_, e = admin.Exec(ctx, revoke, p.Tenant, p.Namespace, stale.Permit().Digest)
	check(t, e)
	release.Expires += 100
	renewed, _ := sign(release, time.Now())
	approve(renewed)
	check(t, host(renewed).AdoptPack(ctx, p))
	denied(db.CheckPack(ctx, p))
	_, e = admin.Exec(ctx, revoke, p.Tenant, p.Namespace, renewed.Permit().Digest)
	check(t, e)
	release.Expires += 200
	concurrent, _ := sign(release, time.Now())
	testConcurrentRetirement(t, ctx, admin, p, concurrent)
	testRetirementFirst(t, ctx, admin, p)
	denied(host(concurrent).AdoptPack(ctx, p))
}

// Hold an uncommitted approval while the registrar retires this publisher.
// A stale UPDATE snapshot must not strand the just-committed permit.
func testConcurrentRetirement(t *testing.T, ctx context.Context, admin *pgxpool.Pool, p store.Principal, v pack.Verified) {
	t.Helper()
	tx, e := admin.Begin(ctx)
	check(t, e)
	defer tx.Rollback(ctx)
	permit, b := v.Permit(), v.Provenance()
	_, e = tx.Exec(ctx, "INSERT INTO wf.pack_permit(tenant,ns,digest,publisher,source_sha256,release_sha256) VALUES ($1,$2,$3,$4,$5,$6)", p.Tenant, p.Namespace, permit.Digest, permit.Publisher, b.SourceSHA256, b.ReleaseSHA256)
	check(t, e)
	pid := int32(tx.Conn().PgConn().PID())
	done := make(chan error, 1)
	go func() {
		tag, err := admin.Exec(ctx, "UPDATE wf.pack_publisher SET revoked_at=clock_timestamp() WHERE tenant=$1 AND ns=$2 AND revoked_at IS NULL", p.Tenant, p.Namespace)
		if err == nil && tag.RowsAffected() != 1 {
			err = errors.New("retirement missed")
		}
		done <- err
	}()
	waitOnPackLock(t, ctx, admin, pid)
	check(t, tx.Commit(ctx))
	check(t, <-done)
	var revoked bool
	check(t, admin.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM wf.pack_permit WHERE tenant=$1 AND ns=$2 AND digest=$3", p.Tenant, p.Namespace, permit.Digest).Scan(&revoked))
	if !revoked {
		t.Fatal("approval survived retirement")
	}
}

func waitOnPackLock(t *testing.T, ctx context.Context, admin *pgxpool.Pool, pid int32) {
	t.Helper()
	limit := time.Now().Add(5 * time.Second)
	for {
		var waits bool
		check(t, admin.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))", pid).Scan(&waits))
		if waits {
			break
		}
		if time.Now().After(limit) {
			t.Fatal("expected concurrent lock wait")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Reverse the ordering with a real transaction holding the retirement lock.
// Use a separate disposable scope and keep the evidence row for inspection.
func testRetirementFirst(t *testing.T, ctx context.Context, admin *pgxpool.Pool, p store.Principal) {
	t.Helper()
	ns := rand.Text()
	_, e := admin.Exec(ctx, `INSERT INTO wf.pack_publisher(tenant,ns,developer,publisher,builder,reference)
 VALUES ($1,$2,'inspection',repeat('a',64),repeat('b',64),'ORDER-TEST')`, p.Tenant, ns)
	check(t, e)
	tx, e := admin.Begin(ctx)
	check(t, e)
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, `UPDATE wf.pack_publisher SET revoked_at=clock_timestamp() WHERE tenant=$1 AND ns=$2`, p.Tenant, ns)
	check(t, e)
	pid := int32(tx.Conn().PgConn().PID())
	done := make(chan error, 1)
	go func() {
		_, err := admin.Exec(ctx, `INSERT INTO wf.pack_permit(tenant,ns,digest,publisher,source_sha256,release_sha256)
    VALUES ($1,$2,repeat('c',64),repeat('a',64),repeat('d',64),repeat('e',64))`, p.Tenant, ns)
		done <- err
	}()
	waitOnPackLock(t, ctx, admin, pid)
	check(t, tx.Commit(ctx))
	var refusal *pgconn.PgError
	if err := <-done; !errors.As(err, &refusal) || refusal.Code != "P0001" || refusal.Message != "active developer registration required" {
		t.Fatalf("expected registration refusal, got %v", err)
	}
	var stranded bool
	check(t, admin.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.pack_permit WHERE tenant=$1 AND ns=$2)", p.Tenant, ns).Scan(&stranded))
	if stranded {
		t.Fatal("approval committed after retirement")
	}
}
