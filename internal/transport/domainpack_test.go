package transport

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"

	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"

	maintenance "example.com/tessora/examples/maintenance/pack"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/registry"
)

func TestDomainPackCapabilities(t *testing.T) {
	l := studioLab(t)
	other, err := maintenance.New()
	check(t, err)
	digest, err := registry.TextDigest()
	check(t, err)
	l.call("john", "registry", obj{"action": "install", "digest": digest}, 200)
	_, graph := l.forkGraph()
	path := "drafts/" + l.call("bob", "drafts", obj{"graph": graph}, 200)["id"].(string) + "/design"
	for _, p := range []*domainpack.Pack{l.db.Pack, nil, other} {
		l.db.Pack = p
		l.api = AccessHandler(l.db, l.scope, nil)
		l.call("may", "capabilities", nil, 403)
		data := l.call("bob", "capabilities", nil, 200)
		meta, present := data["domainPack"]
		if present != (p != nil) || present && meta.(obj)["id"] != p.ID() {
			t.Fatal(data)
		}
		for owner, instruction := range map[string]string{"procurement": "Add legal review for software licenses", "maintenance": "Suggest an equipment inspection checklist."} {
			status := 403
			if owner == p.ID() {
				status = 200
			}
			body := obj{"baseRevision": 1, "instruction": instruction}
			l.call("may", path, body, 403)
			l.call("bob", path, body, status)
		}
	}
}

func TestDomainPackInbox(t *testing.T) {
	l := accessLab(t)
	task := l.task("manager")
	other, err := maintenance.New()
	check(t, err)
	for _, p := range []*domainpack.Pack{l.db.Pack, nil, other} {
		l.db.Pack = p
		l.api = AccessHandler(l.db, l.scope, nil)
		count, status := 0, 403
		if p.ID() == "procurement" {
			count, status = 1, 200
		}
		for _, actor := range []string{"john", "david"} {
			if got := l.call(actor, "human-tasks", nil, 200)["count"]; got != count {
				t.Fatalf("%s inbox under %q: %v", actor, p.ID(), got)
			}
			l.call(actor, task, nil, status)
		}
	}
}

// Exercise a new, isolated browser profile against each real capabilities
// response. Only the test server supplies the scoped synthetic session.
func TestDomainPackBrowser(t *testing.T) {
	chrome := os.Getenv("TESSORA_TEST_CHROME")
	if chrome == "" {
		t.Skip("set TESSORA_TEST_CHROME to a local Chrome executable")
	}
	l := studioLab(t)
	other, err := maintenance.New()
	check(t, err)
	for _, p := range []*domainpack.Pack{nil, l.db.Pack, other} {
		t.Run("pack_"+p.ID(), func(t *testing.T) {
			db := l.db
			db.Pack = p
			api := AccessHandler(db, l.scope, nil)
			base := "/v1/namespaces/" + l.scope.Namespace + "/studio/"
			meta, err := json.Marshal(p.Studio())
			check(t, err)
			var mutations atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					mutations.Add(1)
				}
				if r.URL.Path == base+"studio.js" {
					b, e := assets.ReadFile("studio/studio.js")
					if e != nil {
						http.Error(w, "missing script", 500)
						return
					}
					w.Header().Set("Content-Type", "text/javascript")
					w.Write(b)
					fmt.Fprintf(w, `
 ;(async()=>{
 const expected=%s;
 await document.getElementById('refresh').onclick()
 const group=document.getElementById('domainPack')
 const choices=group.querySelectorAll('button')
 if(!document.getElementById('status').textContent.includes('capabilities installed'))return
 if(!expected.id){
 if(!group.hidden || choices.length || group.textContent.trim())return
 }else{
 if(group.hidden || document.getElementById('packTitle').textContent!==expected.title || choices.length!==expected.suggestions.length)return
 const field=document.getElementById('instruction')
 choices[0].click()
 if(field.value!==expected.suggestions[0].instruction || choices[0].textContent!==expected.suggestions[0].label || document.activeElement!==field)return
 }
 document.body.dataset.packverified='yes'
 })()
 `, meta)
					return
				}
				r.Header.Set("Authorization", "Bearer "+l.sessions["bob"].Token)
				api.ServeHTTP(w, r)
			}))
			defer srv.Close()
			cmd := exec.CommandContext(t.Context(), chrome, "--headless", "--disable-background-networking", "--no-first-run", "--disable-sync", "--disable-extensions", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--user-data-dir="+t.TempDir(), "--virtual-time-budget=10000", "--dump-dom", srv.URL+base)
			out, err := cmd.Output()
			check(t, err)
			if !bytes.Contains(out, []byte(`data-packverified="yes"`)) || mutations.Load() != 0 {
				t.Fatalf("pack %q did not render safely, mutation requests %d", p.ID(), mutations.Load())
			}
		})
	}
}

func TestDomainPackRoutes(t *testing.T) {
	for _, name := range []string{"", "maintenance", "procurement"} {
		p, err := packs.Load(name)
		check(t, err)
		h := AccessHandler(bpm.Install(store.Store{Pack: p}), store.Principal{Tenant: "test", Namespace: "lab"}, nil)
		for _, path := range []string{"cases/one/procurement", "rfqs/one/bids/two", "capabilities"} {
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, httptest.NewRequest("GET", "/v1/namespaces/lab/"+path, nil))
			want := 404
			if name == "procurement" || path == "capabilities" {
				want = 401
			}
			if rr.Code != want {
				t.Fatalf("pack %q %s status %d want %d", name, path, rr.Code, want)
			}
		}
	}
}

// A draft command that already committed must not replay or execute again
// under another pack, even when its body is a neutral M1 graph.
func TestDomainPackReplay(t *testing.T) {
	l := studioLab(t)
	digest, err := registry.TextDigest()
	check(t, err)
	l.call("john", "registry", obj{"action": "install", "digest": digest}, 200)
	_, graph := l.forkGraph()
	credentials := store.Credentials{Token: l.sessions["bob"].Token}
	create := func() error {
		_, err := l.db.Studio(t.Context(), l.scope, credentials, "createDraft", "", "same-key", store.StudioCommand{Graph: graph})
		return err
	}
	check(t, create())
	check(t, create())
	agentDigest, err := l.db.Pack.AgentDigest()
	check(t, err)
	compare := store.StudioCommand{Digest: agentDigest, Capability: l.db.Pack.AgentFlow().OnDocument, Candidate: obj{}}
	retryCompare := func() error {
		_, err := l.db.Studio(t.Context(), l.scope, store.Credentials{Token: l.sessions["john"].Token}, "comparePackage", "", "compare-agent", compare)
		return err
	}
	check(t, retryCompare())
	original := l.db.Pack
	l.db.Pack = original.WithAgents(nil)
	if err := retryCompare(); err != store.ErrDenied {
		t.Fatalf("unbound receipt: %v", err)
	}
	l.db.Pack = original
	other, err := maintenance.New()
	check(t, err)
	for _, p := range []*domainpack.Pack{nil, other} {
		l.db.Pack = p
		if err := retryCompare(); err != store.ErrDenied {
			t.Fatalf("cross-pack comparison: %v", err)
		}
		if err := create(); !errors.Is(err, store.ErrReused) {
			t.Fatalf("cross-pack retry under %q: %v", p.ID(), err)
		}
		l.api = AccessHandler(l.db, l.scope, nil)
		l.call("john", "registry", obj{"action": "install", "digest": agentDigest}, 403)
	}
	l.count("draft WHERE ns=$1", 1)
}

func TestDomainPackRelease(t *testing.T) {
	l := accessLab(t)
	ctx := t.Context()
	src, err := os.ReadFile("../../examples/maintenance/pack/inspection.yaml")
	check(t, err)
	src = bytes.Replace(src, []byte("namespace: lab"), []byte("namespace: "+l.scope.Namespace), 1)
	p, err := packs.Load("maintenance")
	check(t, err)
	plan, err := p.Compile(src)
	check(t, err)
	l.db.Pack = p
	release, err := l.db.Publish(ctx, l.scope, rand.Text(), src, plan.LockDigest())
	check(t, err)
	owner := l.scope
	owner.Actor = "bob"
	start := func(key string, defect bool) (store.Run, error) {
		return l.db.Start(ctx, owner, key, release.ID, key, obj{"defect": defect})
	}
	for _, tc := range []struct {
		defect bool
		want   string
	}{{true, "REJECTED"}, {false, "COMPLETED"}} {
		key := rand.Text()
		l.db.Pack, err = packs.Load("maintenance")
		check(t, err)
		first, e := start(key, tc.defect)
		check(t, e)
		again, e := start(key, tc.defect)
		check(t, e)
		if first.Status != tc.want || again.ID != first.ID {
			t.Fatalf("maintenance result %v retry %v", first, again)
		}
		for _, name := range []string{"", "procurement"} {
			l.db.Pack, err = packs.Load(name)
			check(t, err)
			if _, e := start(key, tc.defect); !errors.Is(e, store.ErrReused) {
				t.Fatalf("cached result after switching to %q: %v", name, e)
			}
			if _, e := start(rand.Text(), tc.defect); e == nil {
				t.Fatalf("foreign release accepted by %q", name)
			}
		}
	}
	l.count("runs WHERE ns=$1", 2)
}

// A shared graph is valid under all three compilers. The inbox must still
// distinguish the applications even when the lock and plan digests match.
func TestDomainPackPublishRetry(t *testing.T) {
	l := studioLab(t)
	ctx := t.Context()
	digest, err := registry.TextDigest()
	check(t, err)
	l.call("john", "registry", obj{"action": "install", "digest": digest}, 200)
	plan, _ := l.forkGraph()
	publish := func() (store.Release, error) {
		return l.db.Publish(ctx, l.scope, "publish-one", plan.Graph(), plan.LockDigest())
	}
	first, err := publish()
	check(t, err)
	again, err := publish()
	check(t, err)
	if first != again {
		t.Fatal("same pack did not replay")
	}
	for _, name := range []string{"", "maintenance"} {
		l.db.Pack, err = packs.Load(name)
		check(t, err)
		q, e := l.db.Pack.Compile(plan.Graph())
		check(t, e)
		if q.Digest() != plan.Digest() || q.LockDigest() != plan.LockDigest() {
			t.Fatal("expected neutral graph")
		}
		if _, e = publish(); !errors.Is(e, store.ErrReused) {
			t.Fatalf("publish retry under %q: %v", name, e)
		}
	}
	l.count("releases WHERE ns=$1", 1)
}
