package shadow

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"os/exec"
	"testing"
	"time"

	"example.com/tessora/internal/verify"
)

// Seed only the already-authorized frozen K05 fixture. No API issues or
// accepts a human approval. All signatures come from the pinned edition.
func TestProviderLoss(t *testing.T) {
	root := root(t)
	if os.Getenv("SHADOW_OWNER") == "" {
		t.Skip("tests/shadow.sh")
	}
	f, e := verify.FrozenFiles(root)
	check(t, e)
	dir := t.TempDir()
	if b, e := exec.Command("go", "build", "-o", dir+"/provider", "../../examples/keyedprovider").CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, b)
	}
	for _, db := range []string{"recovered", "uncertain", "unverified", "altered"} {
		t.Run(db, func(t *testing.T) {
			s := setup(t, db)
			ctx := t.Context()
			signed := func(name, purpose string) obj {
				for _, item := range decode(f["examples/fixture-keys.json"])["bindings"].([]any) {
					k := item.(obj)
					if k["purpose"] != purpose {
						continue
					}
					jwk := k["jwk"].(obj)
					jwk["typ"] = purpose
					if p, ok := verify.SignedFixture(f["examples/"+name+".json"], jsonBytes(jwk), purpose, s.Now); ok {
						return p
					}
				}
				t.Fatal(name)
				return nil
			}
			op := decode(f["examples/operation.json"])
			begin := decode(f["examples/effect-begin.json"])
			intent := op["intent"].(obj)
			pre := intent["precondition"].(obj)
			release := signed("publish-release", "release")
			grant := signed("publish-grant", "task-grant")
			assertion := signed("assertion", "assertion")
			approval := signed("signed-approval", "approval")["approval"].(obj)
			ext := signed("signed-extension", "extension")
			key := hash([]any{"company", intent["authority"], intent["subject"], intent["action"], intent["unit"]})
			target := hash([]any{"company", "demo", "c", "r", key, hash(intent), hash(decode(f["examples/assertion.json"])), approval["policy"], approval["expires"]})
			if key != op["operationKey"] || hash(intent) != op["intentDigest"] || hash(begin["intent"]) != hash(intent) || hash(begin["arguments"]) != intent["argumentsDigest"] || hash(ext) != intent["extension"] || ext["adapter"] != op["adapter"] || assertion["intentDigest"] != hash(intent) || approval["target"] != target || approval["grant"] != begin["approval"] || grant["task"] != begin["task"] || grant["release"] != hash(release) || !future(approval["expires"], s.Now) {
				t.Fatal("fixture commitments")
			}
			as := func(role string) *Simulation { other := *s; other.DB = connect(t, role, db); return &other }
			check(t, as("PUBLISHER").transact(ctx, func(tx *transaction) error {
				return tx.one("insert into releases values('company','demo',$1,$2)", hash(release), f["examples/publish-release.json"])
			}))
			check(t, as("ISSUER").transact(ctx, func(tx *transaction) error {
				return tx.one("insert into subject_authority values('company',$1,$2,'demo',1,$3)", intent["authority"], intent["subject"], hash(assertion))
			}))
			check(t, s.transact(ctx, func(tx *transaction) error {
				if e := tx.one("insert into cases(tenant,ns,id,business_key)values('company','demo','c','fixture')"); e != nil {
					return e
				}
				if e := tx.one("insert into runs(tenant,ns,id,case_id,release,state)values('company','demo','r','c',$1,'ACTIVE')", hash(release)); e != nil {
					return e
				}
				if e := tx.one("insert into tasks(tenant,ns,id,run,node,state,epoch,holder,lease_until)values('company','demo',$1,'r',$1,'RUNNING',1,$2,$3)", grant["task"], grant["session"], s.Now.Add(time.Minute)); e != nil {
					return e
				}
				return tx.one("insert into recovery_profiles values('company','demo','r',$1,false,1,30)", hash(obj{"mode": "human", "maxLookups": 1, "windowSeconds": 30}))
			}))
			issuer := as("ISSUER")
			check(t, issuer.transact(ctx, func(tx *transaction) error {
				return tx.one("insert into resource_heads values('company','demo',$1,$2,$3,true,null)", pre["resource"], pre["revision"], pre["binding"])
			}))
			effect := as("EFFECT")
			public, private, err := ed25519.GenerateKey(nil)
			check(t, err)
			effect.provider = fixtureProvider{adapter: op["adapter"].(string), public: public}
			check(t, effect.transact(ctx, func(tx *transaction) error {
				return tx.one(`insert into effects(tenant,ns,authority,subject_id,operation_key,id,action,unit,task,epoch,intent,grant_id,resource,resource_revision,binding,adapter,state,changed_at)
 values('company','demo',$1,$2,$3,'eff1',$4,$5,$6,1,$7,$8,$9,$10,$11,$12,'PENDING',clock_timestamp())`, intent["authority"], intent["subject"], key, intent["action"], intent["unit"], grant["task"], hash(intent), approval["grant"], pre["resource"], pre["revision"], pre["binding"], op["adapter"])
			}))
			beginWrite := func() error {
				return effect.transact(ctx, func(tx *transaction) error {
					return tx.one(`update effects set state='EXECUTING',version=2,changed_at=clock_timestamp(),execute_by=clock_timestamp()+interval '30 seconds'
 where tenant='company' and ns='demo' and operation_key=$1 and state='PENDING' and version=1`, key)
				})
			}
			check(t, beginWrite())
			work := t.TempDir()
			run := func(mode string) ([]byte, error) {
				args := []string{mode, key, hash(intent)}
				if mode == "commit-signed" {
					args = append(args, (Lookup{ID: "eff1"}).binding(effect.provider.adapter))
				}
				cmd := exec.CommandContext(ctx, dir+"/provider", args...)
				if mode == "commit-signed" {
					cmd.Stdin = bytes.NewReader(private.Seed())
				}
				cmd.Dir = work
				cmd.Env = []string{}
				return cmd.Output()
			}
			_, e := run("commit-signed")
			if exit, ok := e.(*exec.ExitError); !ok || exit.ExitCode() != 75 {
				t.Fatal("provider crash", e)
			}
			check(t, effect.LostReply(ctx, key))
			check(t, s.transact(ctx, func(tx *transaction) error {
				if e := tx.one("update tasks set state='INCIDENT',holder=null,lease_until=null where id=$1", grant["task"]); e != nil {
					return e
				}
				return tx.one("insert into incidents(tenant,ns,id,run,task,version,reason,state) values('company','demo','lost','r',$1,1,'ambiguous_effect','OPEN')", grant["task"])
			}))
			if beginWrite() == nil {
				t.Fatal("unknown resubmitted")
			}
			time.Sleep(1050 * time.Millisecond)
			q, e := effect.ReserveLookup(ctx, key)
			check(t, e)
			mode, want := "lookup", "CONFIRMED"
			if db == "uncertain" {
				mode, want = "inconclusive", "MANUAL_REVIEW"
			}
			data, e := run(mode)
			check(t, e)
			evidence := decode(data)
			if db == "recovered" {
				proof := effect.provider
				wrong := q
				wrong.ID = "another"
				if proof.verified(wrong, proof.adapter, evidence) || proof.verified(q, "other", evidence) || (fixtureProvider{}).verified(q, proof.adapter, evidence) {
					t.Fatal("unbound evidence")
				}
				changed := decode(data)
				changed["ID"] = "other"
				if proof.verified(q, proof.adapter, changed) {
					t.Fatal("changed receipt accepted")
				}
				other, _, err := ed25519.GenerateKey(nil)
				check(t, err)
				proof.public = other
				if proof.verified(q, proof.adapter, evidence) {
					t.Fatal("untrusted signer")
				}
			}
			if db == "unverified" {
				evidence = obj{"Key": q.Key, "Intent": q.Intent, "ID": "unverified"}
				want = "MANUAL_REVIEW"
			}

			if db == "altered" {
				want = "MANUAL_REVIEW"
				if !effect.provider.verified(q, effect.provider.adapter, evidence) {
					t.Fatal("no real enrolled receipt")
				}
				raw, err := base64.StdEncoding.DecodeString(evidence["Signature"].(string))
				check(t, err)
				raw[0] ^= 1
				evidence["Signature"] = base64.StdEncoding.EncodeToString(raw)
				if len(evidence) != 4 || evidence["Key"] != q.Key || evidence["Intent"] != q.Intent {
					t.Fatal("unexpected receipt shape")
				}
				t.Log("F8 four-field altered signature passed to ResolveFixture")
			}

			check(t, effect.ResolveFixture(ctx, q, evidence))
			if _, e = effect.ReserveLookup(ctx, key); e == nil || beginWrite() == nil {
				t.Fatal("replayed operation")
			}
			check(t, effect.transact(ctx, func(tx *transaction) error {
				var state string
				var count int
				if e := tx.row("select state,(select count(*) from lookup_slots) from effects where tenant='company' and ns='demo' and operation_key=$1", key).Scan(&state, &count); e != nil {
					return e
				}
				if state != want || count != 1 {
					t.Fatalf("effect state=%s want=%s lookups=%d", state, want, count)
				}
				var proofs int
				if err := tx.row("select count(*) from effect_evidence where effect_id=$1", q.ID).Scan(&proofs); err != nil {
					return err
				}
				if (want == "CONFIRMED" && proofs != 1) || (want != "CONFIRMED" && proofs != 0) {
					t.Fatal("unexpected proof count", proofs)
				}
				return nil
			}))
			files, e := os.ReadDir(work)
			check(t, e)
			if len(files) != 1 || files[0].Name() != key {
				t.Fatal("write count")
			}
			t.Log("one durable provider write, one lookup, blocked resubmit", want)
		})
	}
}
