package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/pack"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
)

// Only the trusted lab sees the database or the broker. The developer and
// independent builder already compared artifacts in separate clean modules.
func TestDeveloperKit(t *testing.T) {
	root := os.Getenv("TESSORA_TEST_KIT")
	if root == "" || os.Getenv("TESSORA_PREVIEW_ID") != "" {
		t.Skip("python3 -B tests/pack_kit.py")
	}
	if os.Getenv("TESSORA_TEST_CORE") != "1" || os.Getenv("TESSORA_TEST_PG_CONTAINER") == "" {
		t.Fatal("requires disposable core cell")
	}
	names := []string{"inspection", "classification"}
	for i, name := range names {
		t.Run(name, func(t *testing.T) { testKitDelivery(t, root, name, names[1-i]) })
	}
	if !t.Failed() {
		check(t, os.WriteFile(filepath.Join(root, "accepted"), []byte("both\n"), 0600))
	}
}

var previewName = regexp.MustCompile("^[a-z][a-z0-9_]{0,30}$")

// previewID accepts one new domain ID. The ID becomes a directory name, a
// pack ID and part of two database role names, so it is checked before any
// of those is built. Reserved names belong to built-in task owners, built-in
// packs, the 0.36 samples and the other entries of the kit root.
func previewID(id string) error {
	if !previewName.MatchString(id) {
		return errors.New("preview ID must match " + previewName.String())
	}
	switch id {
	case "text", "lab", "agent", "effect", "sdk", "maintenance", "procurement", "inspection", "classification", "gateway", "accepted":
		return errors.New("preview ID is reserved")
	}
	return nil
}

func TestPreviewID047(t *testing.T) {
	for _, id := range []string{"billing", "a", "x_1", "a" + strings.Repeat("b", 30)} {
		if e := previewID(id); e != nil {
			t.Fatal(id, e)
		}
	}
	for _, id := range []string{"", "Billing", "1st", "_x", "a-b", "a.b", "a b", "a/b", "../a", "a;b", "a\n", "a" + strings.Repeat("b", 31),
		"text", "lab", "agent", "effect", "sdk", "maintenance", "procurement", "inspection", "classification", "gateway", "accepted"} {
		if previewID(id) == nil {
			t.Fatalf("accepted %q", id)
		}
	}
}

// One independent developer delivers one new pure-task domain. The driver
// names it and supplies a root that holds only that delivery and the gateway.
func TestDeveloperPreview047(t *testing.T) {
	root, id := os.Getenv("TESSORA_TEST_KIT"), os.Getenv("TESSORA_PREVIEW_ID")
	if root == "" || id == "" {
		t.Skip("requires the 0.47 preview driver")
	}
	if os.Getenv("TESSORA_TEST_CORE") != "1" || os.Getenv("TESSORA_TEST_PG_CONTAINER") == "" {
		t.Fatal("requires disposable core cell")
	}
	check(t, previewID(id))
	for _, dir := range []string{root, filepath.Join(root, id)} {
		info, err := os.Lstat(dir)
		check(t, err)
		if !info.IsDir() {
			t.Fatal("expected a real directory")
		}
	}
	inputs, e := os.ReadDir(filepath.Join(root, id))
	check(t, e)
	for _, f := range inputs {
		if !f.Type().IsRegular() {
			t.Fatal("expected plain build artifacts")
		}
	}
	entries, e := os.ReadDir(root)
	check(t, e)
	if len(entries) != 2 {
		t.Fatal("kit root must hold only the delivery and the gateway")
	}
	for _, entry := range entries {
		switch {
		case entry.Name() == id && entry.Type() == os.ModeDir:
		case entry.Name() == "gateway" && entry.Type().IsRegular():
		default:
			t.Fatal("unexpected entry in kit root")
		}
	}
	t.Setenv("TESSORA_TEST_GATEWAY", filepath.Join(root, "gateway"))
	t.Run("lifecycle", func(t *testing.T) { testKitDelivery(t, root, id, "") })
	t.Run("drain", func(t *testing.T) { testKitDrain(t, root, id) })
	if !t.Failed() {
		check(t, os.WriteFile(filepath.Join(root, "accepted"), []byte(id+"\n"), 0600))
	}
}

type kitRelease struct {
	v                               pack.Verified
	bundle, source, envelope, proof []byte
	pub, builder                    string
	// suffix keeps the operator logins of a second scope distinct. A login
	// is bound to exactly one tenant and namespace.
	suffix string
}

func (k kitRelease) role(duty string) string {
	return duty + "_" + k.v.Provenance().Developer + k.suffix
}

func kitRead(t *testing.T, dir, name string) []byte {
	t.Helper()
	raw, e := os.ReadFile(filepath.Join(dir, name))
	check(t, e)
	return raw
}

// With no second sample, other is empty and the counterexamples are a valid
// bundle that differs from the delivered one and a source that was not built.
func attestKit(t *testing.T, root, name, other string, p store.Principal) kitRelease {
	dir := filepath.Join(root, name)
	raw := kitRead(t, dir, "pack.json")
	source := kitRead(t, dir, "source.zip")
	bundle, e := pack.Parse(raw, pack.Pin(raw))
	check(t, e)
	var ids map[string]string
	check(t, json.Unmarshal(kitRead(t, dir, "images.json"), &ids))
	now := time.Now()
	pk, sk, e := ed25519.GenerateKey(rand.Reader)
	check(t, e)
	bk, bpriv, e := ed25519.GenerateKey(rand.Reader)
	check(t, e)
	pub, builder := hex.EncodeToString(pk), hex.EncodeToString(bk)
	r := pack.Release{API: pack.ReleaseVersion, Publisher: pack.Pin(pk), Tenant: p.Tenant, Namespace: p.Namespace, BundleSHA256: pack.Pin(raw), Images: map[string]string{}, NotBefore: now.Unix() - 1, Expires: now.Unix() + 300}
	for _, ed := range bundle.Editions {
		for _, task := range ed.Tasks {
			_, version, _ := strings.Cut(task.Uses, "@")
			r.Images[task.Uses] = ids[version]
		}
	}
	msg, e := r.Message()
	check(t, e)
	envelope, e := (pack.Envelope{Release: r, Signature: hex.EncodeToString(ed25519.Sign(sk, msg))}).Encode()
	check(t, e)
	v, e := pack.VerifyRelease(raw, envelope, r.BundleSHA256, pub, p.Tenant, p.Namespace, now)
	check(t, e)
	variant := bundle
	variant.Editions = append([]pack.Edition(nil), bundle.Editions...)
	for i := range variant.Editions {
		variant.Editions[i].Title = "variant of " + name
		if bundle.Editions[i].Title == variant.Editions[i].Title {
			variant.Editions[i].Title = "second variant of " + name
		}
	}
	swapped, e := variant.Encode()
	check(t, e)
	if other != "" {
		swapped = kitRead(t, filepath.Join(root, other), "pack.json")
	}
	if _, e = pack.Parse(swapped, pack.Pin(swapped)); e != nil || pack.Pin(swapped) == r.BundleSHA256 {
		t.Fatal("counterexample is not a valid different bundle")
	}
	if _, e = pack.VerifyRelease(swapped, envelope, pack.Pin(swapped), pub, p.Tenant, p.Namespace, now); e == nil {
		t.Fatal("swapped bundle")
	}
	if _, e = pack.VerifyRelease(raw, envelope, r.BundleSHA256, builder, p.Tenant, p.Namespace, now); e == nil {
		t.Fatal("wrong publisher")
	}
	if _, e = pack.VerifyRelease(raw, envelope, r.BundleSHA256, pub, p.Tenant, p.Namespace, time.Unix(r.Expires, 0)); e == nil {
		t.Fatal("expired")
	}
	if _, e = pack.VerifyRelease(raw, envelope, r.BundleSHA256, pub, p.Tenant, "other", now); e == nil {
		t.Fatal("scope changed")
	}
	if _, e = pack.VerifyRelease(raw, envelope, r.BundleSHA256, pub, "other", p.Namespace, now); e == nil {
		t.Fatal("tenant changed")
	}
	b := pack.Build{API: pack.BuildVersion, Developer: name, Builder: pack.Pin(bk), SourceSHA256: pack.Pin(source), ReleaseSHA256: pack.Pin(envelope)}
	same := b
	same.Builder = r.Publisher
	msg, e = same.Message()
	check(t, e)
	self, e := (pack.Attestation{Build: same, Signature: hex.EncodeToString(ed25519.Sign(sk, msg))}).Encode()
	check(t, e)
	if _, e = v.WithBuild(self, pub); e == nil {
		t.Fatal("publisher self-attested")
	}
	msg, e = b.Message()
	check(t, e)
	proof, e := (pack.Attestation{Build: b, Signature: hex.EncodeToString(ed25519.Sign(bpriv, msg))}).Encode()
	check(t, e)
	if _, e = v.WithBuild(proof, pub); e == nil {
		t.Fatal("wrong builder")
	}
	// The same builder attests another source for this release. That is a
	// different identity and does not vouch for the delivered source.
	wrong := append(bytes.Clone(source), 0)
	if other != "" {
		wrong = kitRead(t, filepath.Join(root, other), "source.zip")
	}
	stray := b
	stray.SourceSHA256 = pack.Pin(wrong)
	msg, e = stray.Message()
	check(t, e)
	elsewhere, e := (pack.Attestation{Build: stray, Signature: hex.EncodeToString(ed25519.Sign(bpriv, msg))}).Encode()
	check(t, e)
	misbuilt, e := v.WithBuild(elsewhere, builder)
	check(t, e)
	v, e = v.WithBuild(proof, builder)
	check(t, e)
	if misbuilt.VerifySource(bytes.NewReader(source)) || !misbuilt.VerifySource(bytes.NewReader(wrong)) || misbuilt.Permit().Digest == v.Permit().Digest {
		t.Fatal("wrong source attestation")
	}
	if !v.VerifySource(bytes.NewReader(source)) || v.VerifySource(bytes.NewReader(wrong)) {
		t.Fatal("source binding")
	}
	return kitRelease{v, raw, source, envelope, proof, pub, builder, ""}
}

// Invoke the real operator scripts as a dedicated, bound login. The
// disposable database has local socket authentication inside the fixture.
func kitOperator(t *testing.T, p store.Principal, k kitRelease, action string) {
	duty := "enrollment"
	if action == "approve" || action == "revoke" || action == "bind-approval" {
		duty = "approval"
	}
	kitAs(t, p, k, action, duty, "")
}

func kitAs(t *testing.T, p store.Principal, k kitRelease, action, duty, wantError string) {
	t.Helper()
	b := k.v.Provenance()
	permit := k.v.Permit()
	role := k.role(duty)
	user, file := role, "pack-publisher.sql"
	if strings.HasPrefix(action, "bind-") {
		user, file = "postgres", "pack-registrar.sql"
	}
	if action == "revoke" {
		file = "pack-permit.sql"
	}
	args := []string{"exec", "-i", os.Getenv("TESSORA_TEST_PG_CONTAINER"), "psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-d", "pack_cell", "-U", user}
	for key, value := range map[string]string{"duty": duty, "registrar": role, "tenant": p.Tenant, "ns": p.Namespace, "action": action, "developer": b.Developer, "publisher": permit.Publisher, "builder": b.Builder, "reference": "LAB-036", "digest": permit.Digest, "source": b.SourceSHA256, "release": b.ReleaseSHA256} {
		args = append(args, "-v", key+"="+value)
	}
	cmd := exec.CommandContext(t.Context(), "docker", args...)
	sql := kitRead(t, "../../deploy", file)
	if action == "reactivate" {
		sql = []byte(`BEGIN;
SELECT set_config('wf.tenant',:'tenant',true),set_config('wf.ns',:'ns',true);
UPDATE wf.pack_permit SET revoked_at=NULL WHERE digest=:'digest';
COMMIT;`)
	}
	cmd.Stdin = bytes.NewReader(sql)
	out, e := cmd.CombinedOutput()
	if wantError != "" {
		if e == nil || !bytes.Contains(out, []byte(wantError)) {
			t.Fatalf("%s: expected %q, got %v %s", action, wantError, e, out)
		}
		return
	}
	if e != nil {
		t.Fatalf("%s: %v %s", action, e, out)
	}
}

// With other empty this is the 0.47 preview of a single delivery. It also
// completes one 1.0.0 run after the downgrade.
func testKitDelivery(t *testing.T, root, name, other string) {
	ctx := t.Context()
	p := store.Principal{Tenant: "acme", Namespace: "n" + strings.ToLower(rand.Text()), Actor: "kernel"}
	k := attestKit(t, root, name, other, p)
	admin, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, e)
	defer admin.Close()
	conn, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, e)
	defer conn.Close()
	_, e = admin.Exec(ctx, "INSERT INTO wf_security.binding VALUES ('scheduler','scheduler'::regrole,'acme',$1)", p.Namespace)
	check(t, e)
	defer func() {
		_, err := admin.Exec(ctx, "DELETE FROM wf_security.binding WHERE login='scheduler' AND ns=$1", p.Namespace)
		check(t, err)
	}()
	db := bpm.Install(store.Store{Pool: conn, ID: rand.Text})
	check(t, db.CheckBinding(ctx, p, "scheduler"))
	db.PackCatalog, e = domainpack.FromRelease(k.v)
	check(t, e)
	db.Pack, e = db.PackCatalog.Load(name)
	check(t, e)
	denied := func(err error) {
		t.Helper()
		if !errors.Is(err, store.ErrDenied) {
			t.Fatalf("expected denial, got %v", err)
		}
	}
	denied(db.AdoptPack(ctx, p))
	for _, duty := range []string{"enrollment", "approval"} {
		_, e = admin.Exec(ctx, "CREATE ROLE "+k.role(duty)+" LOGIN NOSUPERUSER NOBYPASSRLS")
		check(t, e)
		kitOperator(t, p, k, "bind-"+duty)
	}
	var split bool
	check(t, admin.QueryRow(ctx, `SELECT NOT has_any_column_privilege($1,'wf.pack_permit','INSERT')
 AND NOT has_any_column_privilege($2,'wf.pack_publisher','INSERT')
 AND NOT has_column_privilege($2,'wf.pack_publisher','revoked_at','UPDATE')`, k.role("enrollment"), k.role("approval")).Scan(&split))
	if !split {
		t.Fatal("overlapping duties")
	}
	foreign := p
	foreign.Namespace = rand.Text()
	kitAs(t, foreign, k, "enroll", "enrollment", "row-level security")
	foreign = p
	foreign.Tenant = "other"
	kitAs(t, foreign, k, "enroll", "enrollment", "row-level security")
	kitOperator(t, p, k, "enroll")
	kitAs(t, p, k, "approve", "enrollment", "permission denied for table pack_permit")
	kitAs(t, p, k, "retire", "approval", "permission denied for table pack_publisher")
	denied(db.AdoptPack(ctx, p))
	kitOperator(t, p, k, "approve")
	check(t, db.AdoptPack(ctx, p))
	var runtimeCanApprove bool
	check(t, conn.QueryRow(ctx, "SELECT has_column_privilege(current_user,'wf.pack_permit','digest','INSERT')").Scan(&runtimeCanApprove))
	if runtimeCanApprove {
		t.Fatal("scheduler can grant permits")
	}
	sessions := map[string]store.Credentials{}
	for actor, role := range map[string]string{"lead": "admin", "writer": "designer"} {
		_, e = admin.Exec(ctx, "INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('acme',$1,$2,'https://test.invalid',$2,$3,'ops')", p.Namespace, actor, role)
		check(t, e)
		session, err := db.NewSession(ctx, p, "https://test.invalid", actor, time.Now().Add(time.Hour))
		check(t, err)
		sessions[actor] = store.Credentials{Token: session.Token}
	}
	stage := func(actor, version string, revision int64) (store.Store, error) {
		next := db
		next.Pack, e = db.PackCatalog.Load(name + "@" + version)
		check(t, e)
		m := next.Pack.Manifest()
		_, err := db.ManagePacks(ctx, p, sessions[actor], rand.Text(), store.PackCommand{Action: "stage", Revision: revision, Target: m.Selector, Pin: m.Digest})
		return next, err
	}
	dir := filepath.Join(root, name)
	graph := strings.Replace(string(kitRead(t, dir, "workflow.yaml")), "namespace: lab", "namespace: "+p.Namespace, 1)
	var vectors map[string]obj
	check(t, json.Unmarshal(kitRead(t, dir, "vectors.json"), &vectors))
	publish := func(version string) store.Release {
		data := []byte(strings.ReplaceAll(graph, "1.0.0", version))
		plan, err := db.Pack.Compile(data)
		check(t, err)
		rel, err := db.Publish(ctx, p, rand.Text(), data, plan.LockDigest())
		check(t, err)
		return rel
	}
	start := func(rel store.Release) store.Run {
		r, err := db.Start(ctx, p, rand.Text(), rel.ID, rand.Text(), vectors["input"])
		check(t, err)
		return r
	}
	old := db
	v1 := publish("1.0.0")
	// Require the scoped BEFORE INSERT guard itself, not a duplicate-key error.
	kitAs(t, p, k, "enroll", "enrollment", "enrollment requires a fresh workflow namespace")
	pending := start(v1)
	_, e = stage("writer", "1.1.0", 1)
	denied(e)
	db, e = stage("lead", "1.1.0", 1)
	check(t, e)
	check(t, db.AdoptPack(ctx, p))
	if !errors.Is(old.CheckPack(ctx, p), kernel.ErrConflict) {
		t.Fatal("superseded host still active")
	}
	tasks := k.v.Bundle().Editions[1].Tasks
	if db.Pack.Pool(tasks[0].Uses) == db.Pack.Pool(tasks[1].Uses) {
		t.Fatal("same routing identity")
	}
	first := kitExecute(t, db, p, k, tasks[0].Uses, pending, admin, vectors["1.0.0"])
	v11 := publish("1.1.0")
	current := start(v11)
	releaseAdmin := p
	releaseAdmin.Role = "release-admin"
	check(t, db.Retire(ctx, releaseAdmin, v11.ID, rand.Text()))
	if _, e = stage("lead", "1.0.0", 3); !errors.Is(e, kernel.ErrConflict) {
		t.Fatalf("unsafe downgrade: %v", e)
	}
	second := kitExecute(t, db, p, k, tasks[1].Uses, current, admin, vectors["1.1.0"])
	db, e = stage("lead", "1.0.0", 3)
	check(t, e)
	check(t, db.AdoptPack(ctx, p))
	if _, e = db.Start(ctx, p, rand.Text(), v11.ID, rand.Text(), vectors["input"]); !errors.Is(e, kernel.ErrConflict) {
		t.Fatalf("retired release: %v", e)
	}
	completed, attempts := []store.Run{first, second}, 3
	if other == "" {
		// The restored 1.0.0 reader completes new work through the gateway.
		completed = append(completed, kitExecute(t, db, p, k, tasks[0].Uses, start(v1), admin, vectors["1.0.0"]))
		attempts++
	}
	// The restored reader must admit real work. Leave one task claimed and
	// another queued across revocation in this disposable negative test.
	worker := store.Principal{Tenant: p.Tenant, Namespace: p.Namespace, Actor: "isolated", Pool: db.Pack.Pool(tasks[0].Uses)}
	queued := func() (string, string, string) {
		run := start(v1)
		var id, dispatch string
		check(t, admin.QueryRow(ctx, "SELECT id,dispatch_id FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND pool=$4 AND state='QUEUED'", p.Tenant, p.Namespace, run.ID, worker.Pool).Scan(&id, &dispatch))
		return run.ID, id, dispatch
	}
	claimed, id, dispatch := queued()
	lease, err := db.Claim(ctx, worker, rand.Text(), id, dispatch)
	check(t, err)
	renew := func() error { _, err := db.Renew(ctx, worker, rand.Text(), id, lease.Attempt, lease.Epoch); return err }
	check(t, renew())
	_, late, ticket := queued()
	kitOperator(t, p, k, "revoke")
	kitAs(t, p, k, "reactivate", "approval", "immutable pack permit")
	denied(renew())
	denied(db.Apply(ctx, worker, rand.Text(), store.Result{Run: claimed, Task: id, Dispatch: dispatch, Attempt: lease.Attempt, Epoch: lease.Epoch, Status: "success", Payload: vectors["1.0.0"]}))
	_, e = db.Claim(ctx, worker, rand.Text(), late, ticket)
	denied(e)
	denied(db.CheckPack(ctx, p))
	if _, e = db.Start(ctx, p, rand.Text(), v1.ID, rand.Text(), vectors["input"]); !errors.Is(e, store.ErrDenied) {
		t.Fatalf("revoked start: %v", e)
	}
	kitOperator(t, p, k, "retire")
	denied(db.AdoptPack(ctx, p))
	_, e = db.Claim(ctx, worker, rand.Text(), late, ticket)
	denied(e)
	for _, saved := range completed {
		after, err := db.Get(ctx, p, saved.ID)
		check(t, err)
		if after != saved {
			t.Fatal("completed history lost")
		}
	}
	var valid bool
	check(t, admin.QueryRow(ctx, `SELECT registered_by=$2 AND revoked_by=$2 AND revoked_at IS NOT NULL
 AND EXISTS (SELECT FROM wf.pack_permit WHERE ns=$1 AND approved_by=$3 AND revoked_by=$3 AND revoked_at IS NOT NULL)
 AND (SELECT count(*) FROM wf.attempts WHERE ns=$1)=$5 AND EXISTS(SELECT FROM wf.tasks WHERE ns=$1 AND id=$4 AND state='QUEUED' AND epoch=0) FROM wf.pack_publisher WHERE ns=$1`, p.Namespace, k.role("enrollment"), k.role("approval"), late, attempts).Scan(&valid))
	if !valid {
		t.Fatal("operator or attempt mismatch")
	}
	t.Log(name, "v1 in flight at upgrade, v1.1 drained before downgrade,", len(completed), "completed, revoked with real lease and queued work, retired")
}

// An ordinary retirement in its own scope, with its own operator logins.
// All admitted work finishes first. Nothing is revoked while work is open.
func testKitDrain(t *testing.T, root, name string) {
	ctx := t.Context()
	p := store.Principal{Tenant: "acme", Namespace: "n" + strings.ToLower(rand.Text()), Actor: "kernel"}
	k := attestKit(t, root, name, "", p)
	k.suffix = "_drain"
	admin, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, e)
	defer admin.Close()
	conn, e := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, e)
	defer conn.Close()
	_, e = admin.Exec(ctx, "INSERT INTO wf_security.binding VALUES ('scheduler','scheduler'::regrole,'acme',$1)", p.Namespace)
	check(t, e)
	defer func() {
		_, err := admin.Exec(ctx, "DELETE FROM wf_security.binding WHERE login='scheduler' AND ns=$1", p.Namespace)
		check(t, err)
	}()
	db := bpm.Install(store.Store{Pool: conn, ID: rand.Text})
	check(t, db.CheckBinding(ctx, p, "scheduler"))
	db.PackCatalog, e = domainpack.FromRelease(k.v)
	check(t, e)
	db.Pack, e = db.PackCatalog.Load(name)
	check(t, e)
	denied := func(err error) {
		t.Helper()
		if !errors.Is(err, store.ErrDenied) {
			t.Fatalf("expected denial, got %v", err)
		}
	}
	for _, duty := range []string{"enrollment", "approval"} {
		_, e = admin.Exec(ctx, "CREATE ROLE "+k.role(duty)+" LOGIN NOSUPERUSER NOBYPASSRLS")
		check(t, e)
		kitOperator(t, p, k, "bind-"+duty)
	}
	kitOperator(t, p, k, "enroll")
	kitOperator(t, p, k, "approve")
	check(t, db.AdoptPack(ctx, p))
	dir := filepath.Join(root, name)
	graph := []byte(strings.Replace(string(kitRead(t, dir, "workflow.yaml")), "namespace: lab", "namespace: "+p.Namespace, 1))
	var vectors map[string]obj
	check(t, json.Unmarshal(kitRead(t, dir, "vectors.json"), &vectors))
	plan, e := db.Pack.Compile(graph)
	check(t, e)
	v1, e := db.Publish(ctx, p, rand.Text(), graph, plan.LockDigest())
	check(t, e)
	start := func() (store.Run, error) {
		return db.Start(ctx, p, rand.Text(), v1.ID, rand.Text(), vectors["input"])
	}
	admitted, e := start()
	check(t, e)
	// Close the release to new starts. The reader stays permitted, so this
	// step alone revokes nothing.
	denied(db.Retire(ctx, p, v1.ID, rand.Text()))
	releaseAdmin := p
	releaseAdmin.Role = "release-admin"
	check(t, db.Retire(ctx, releaseAdmin, v1.ID, rand.Text()))
	if _, e = start(); !errors.Is(e, kernel.ErrConflict) {
		t.Fatalf("retired release: %v", e)
	}
	check(t, db.CheckPack(ctx, p))
	done := kitExecute(t, db, p, k, k.v.Bundle().Editions[1].Tasks[0].Uses, admitted, admin, vectors["1.0.0"])
	var drained bool
	check(t, admin.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM wf.runs WHERE tenant=$1 AND ns=$2 AND state NOT IN ('COMPLETED','REJECTED','CANCELLED','FAILED','CONTINUED'))
 AND NOT EXISTS(SELECT FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND state IN ('QUEUED','RUNNING'))
 AND NOT EXISTS(SELECT FROM wf.outbox WHERE tenant=$1 AND ns=$2 AND published_at IS NULL AND subject LIKE 'cmd.%')`, p.Tenant, p.Namespace).Scan(&drained))
	if !drained {
		t.Fatal("open work before retirement")
	}
	kitOperator(t, p, k, "revoke")
	kitAs(t, p, k, "reactivate", "approval", "immutable pack permit")
	denied(db.CheckPack(ctx, p))
	kitOperator(t, p, k, "retire")
	denied(db.CheckPack(ctx, p))
	denied(db.AdoptPack(ctx, p))
	if _, e = start(); !errors.Is(e, store.ErrDenied) {
		t.Fatalf("start after retirement: %v", e)
	}
	kitAs(t, p, k, "enroll", "enrollment", "enrollment requires a fresh workflow namespace")
	after, e := db.Get(ctx, p, done.ID)
	check(t, e)
	if after != done || after.Status != "COMPLETED" {
		t.Fatal("completed history lost")
	}
	var valid bool
	check(t, admin.QueryRow(ctx, `SELECT registered_by=$2 AND revoked_by=$2 AND revoked_at IS NOT NULL
 AND EXISTS (SELECT FROM wf.pack_permit WHERE ns=$1 AND approved_by=$3 AND revoked_by=$3 AND revoked_at IS NOT NULL)
 AND NOT EXISTS (SELECT FROM wf.pack_permit WHERE ns=$1 AND revoked_at IS NULL)
 AND (SELECT count(*) FROM wf.attempts WHERE ns=$1)=1
 AND NOT EXISTS(SELECT FROM wf.tasks WHERE ns=$1 AND state IN ('QUEUED','RUNNING')) FROM wf.pack_publisher WHERE ns=$1`, p.Namespace, k.role("enrollment"), k.role("approval")).Scan(&valid))
	if !valid {
		t.Fatal("operator or drained work mismatch")
	}
	t.Log(name, "drained 1 completed run, release retired, registration retired, history readable, new start refused")
}

func kitExecute(t *testing.T, db store.Store, p store.Principal, k kitRelease, uses string, r store.Run, admin *pgxpool.Pool, want obj) store.Run {
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	pool, token := db.Pack.Pool(uses), rand.Text()
	_, image, pin, e := k.v.Binding(uses)
	check(t, e)
	if pool != "dp_"+pin {
		t.Fatal("unattested pool")
	}
	url := packBroker(t, t.TempDir(), pool, token)
	b := testBroker(t, p.Tenant, url)
	b.DB, b.Service = db, p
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
	env := []string{"PATH=" + os.Getenv("PATH"), "TESSORA_TENANT=" + p.Tenant, "TESSORA_NAMESPACE=" + p.Namespace,
		"TESSORA_PACK_FILE=" + file("pack", k.bundle), "TESSORA_PACK_SHA256=" + pack.Pin(k.bundle), "TESSORA_PACK_PUBLISHER=" + k.pub,
		"TESSORA_PACK_RELEASE=" + file("release", k.envelope), "TESSORA_PACK_BUILDER=" + k.builder, "TESSORA_PACK_PROOF=" + file("proof", k.proof)}
	gateway := os.Getenv("TESSORA_TEST_GATEWAY")
	inspect := exec.CommandContext(ctx, gateway, "inspect", uses)
	inspect.Env = append(env, "TESSORA_PACK_SOURCE="+file("source", k.source))
	out, e := inspect.Output()
	check(t, e)
	build, permit := k.v.Provenance(), k.v.Permit()
	expected := fmt.Sprintf("developer %s builder %s source %s release %s\npermit %s publisher %s pool %s image %s\n", build.Developer, build.Builder, pack.Pin(k.source), pack.Pin(k.envelope), permit.Digest, permit.Publisher, pool, image)
	if string(out) != expected {
		t.Fatal("gateway inspection mismatch")
	}
	// Change only one binding of the successful subprocess. Reject before
	// disclosing a routing identity or accepting any work.
	for key, bad := range map[string]string{
		"TESSORA_TENANT":      "other",
		"TESSORA_NAMESPACE":   "other",
		"TESSORA_PACK_SOURCE": file("other-source", append(bytes.Clone(k.source), 0)),
	} {
		probe := exec.CommandContext(ctx, gateway, "inspect", uses)
		probe.Env = append([]string(nil), inspect.Env...)
		for i, variable := range probe.Env {
			if strings.HasPrefix(variable, key+"=") {
				probe.Env[i] = key + "=" + bad
			}
		}
		output, err := probe.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || string(output) != "pack gateway unavailable\n" {
			t.Fatalf("gateway did not reject mismatched %s", key)
		}
	}
	cmd := exec.CommandContext(ctx, gateway, "run", uses)
	cmd.Dir = dir
	cmd.Env = append(env, "TESSORA_PACK_API="+api.URL, "TESSORA_PACK_BROKER=nats://"+strings.Split(url, "@")[1], "TESSORA_PACK_SESSION_FILE="+file("token", []byte(token)))
	cmd.Stderr = os.Stderr
	check(t, cmd.Start())
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	check(t, b.Relay(ctx, nil))
	msg, e := results.Next(jetstream.FetchMaxWait(32 * time.Second))
	check(t, e)
	if msg.Subject() != "evt.v1.acme."+pool+".result" {
		t.Fatal("wrong result subject")
	}
	check(t, b.Receive(ctx, msg))
	got, e := db.Get(ctx, p, r.ID)
	check(t, e)
	var matches bool
	check(t, admin.QueryRow(ctx, "SELECT snapshot->'Summary'=$4::jsonb FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, r.ID, want).Scan(&matches))
	if got.Status != "COMPLETED" || !matches {
		t.Fatal("wrong execution or output")
	}
	return got
}
