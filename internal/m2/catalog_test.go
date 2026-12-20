package m2

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"time"

	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
)

func (l *lab) registry() {
	t := l.t
	clock := time.Date(2026, 12, 19, 0, 0, 20, 0, time.UTC)
	host, ok := verify.SignedFixture(l.f["engineering/fixtures/signed-host.json"], l.f["engineering/fixtures/host-key.json"], "tessora-host-v1", clock)
	if !ok {
		t.Fatal("host signature")
	}
	var allowed []mapping
	b, e := json.Marshal(host["allowed"])
	check(t, e)
	check(t, json.Unmarshal(b, &allowed))
	binding := allowed[0].Binding
	assets := map[string]any{}
	for _, name := range []string{"fixtures/tool-input-shape", "fixtures/tool-output-shape", "registry/fixtures/capability", "registry/fixtures/target", "registry/fixtures/binding", "registry/fixtures/skill", "registry/fixtures/exposure", "registry/fixtures/instructions"} {
		var body any
		check(t, json.Unmarshal(l.f[name+".json"], &body))
		assets[native.Digest(body)] = body
	}
	assets[h("approved-records-adapter")] = "approved-records-adapter"
	resolver := func(kind, id string) (any, bool) {
		if kind == "entry" {
			return h("synthetic-record-lookup-release"), id == binding
		}
		v, ok := assets[id]
		return v, ok
	}
	raw := l.f["registry/fixtures/signed-bundle.json"]
	load := func(data []byte) (catalog, error) {
		return inspect(data, l.f["registry/fixtures/bundle-key.json"], l.f["registry/contracts/signed-bundle.schema.json"], clock, resolver)
	}
	c, e := load(raw)
	check(t, e)
	if host["tenant"] != c.Tenant || host["namespace"] != c.Namespace || host["publisher"] != c.Publisher {
		t.Fatal("host scope")
	}
	original := assets[binding]
	delete(assets, binding)
	if _, e = load(raw); e == nil {
		t.Fatal("missing binding")
	}
	altered := append([]byte(nil), raw...)
	altered[len(altered)/2] ^= 1
	if _, e = load(altered); e == nil {
		t.Fatal("altered bundle")
	}
	assets[binding] = original
	wrong := c
	wrong.Roots = wrong.Roots[:1]
	if wrong.validate(resolver) == nil {
		t.Fatal("unreachable entries")
	}
	approve := func(c catalog) bool { return c.Author == "alice" && c.Publisher == "pat" }
	check(t, l.run("catalog", func(tx *transaction) error { return tx.publish(c, approve) }))
	check(t, l.run("catalog", func(tx *transaction) error { return tx.publish(c, approve) }))
	expect(t, l.sql("catalog", `insert into tessora_registry.members select * from tessora_registry.members where bundle=$1 limit 1`, c.id), "23514")
	expect(t, l.sql("catalog", `insert into tessora_registry.version_names select tenant,ns,kind,name,$1 from tessora_registry.version_names limit 1`, h("replacement")), "23505")
	// A direct insert into an unsealed bundle must still hit the composite FK.
	expect(t, l.sql("catalog", `insert into tessora_registry.members select tenant,ns,$1,entry,kind,name,$2 from tessora_registry.members where bundle=$3 limit 1`, h("bundle"), h("replacement"), c.id), "23503")
	// Exercise the transaction boundary with a second, schema-only catalog.
	// Both bodies resolve, but only the original is pinned to the input name.
	schemaBundle := func(body string) catalog {
		other := c
		schema := c.Entries[0]
		schema.Body = body
		other.Entries = []entry{schema}
		other.Roots = []string{native.Digest(schema)}
		other.id = native.Digest(other.bundle)
		other.evidence = h("test-envelope-" + other.id)
		check(t, other.validate(resolver))
		return other
	}
	conflict := schemaBundle(c.Entries[1].Body)
	if err := l.run("catalog", func(tx *transaction) error { return tx.publish(conflict, approve) }); err != denied {
		t.Fatalf("version-name collision should be denied before member insertion, got %v", err)
	}
	check(t, l.run("catalog", func(tx *transaction) error {
		var clean bool
		check(t, tx.row(`select not exists(select from tessora_registry.records where id=$1)
 and not exists(select from tessora_registry.receipts where target=$1)
 and not exists(select from tessora_registry.history where stream=$1)
 and not exists(select from tessora_registry.queue where stream=$1)`, conflict.id).Scan(&clean))
		if !clean {
			t.Fatal("conflicting publication left evidence")
		}
		return tx.publish(schemaBundle(c.Entries[0].Body), approve)
	}))
	visible := visibility{true, true, true, allowed}
	test := func(s store, id string, v visibility, want string) {
		t.Helper()
		check(t, s.with(l.ctx, func(tx *transaction) error {
			got, e := tx.preflight(c, id, func() visibility { return v })
			if got != want {
				t.Fatalf("preflight want %s got %s %v", want, got, e)
			}
			return e
		}))
	}
	s := l.clients["catalog"]
	test(s, binding, visible, "eligible")
	var routes []rule
	check(t, json.Unmarshal(l.f["engineering/contracts/authority.json"], &routes))
	var route rule
	for _, r := range routes {
		if r.Operation == "engineering_inspect" {
			route = r
		}
	}
	data := l.f["engineering/fixtures/preflight.json"]
	var req map[string]string
	check(t, json.Unmarshal(data, &req))
	if req["host"] != native.Digest(host) || req["binding"] != binding {
		t.Fatal("unbound host")
	}
	grant := visible
	handler := inspectHandler(route, l.f["engineering/contracts/preflight.schema.json"], c, func(*http.Request) store { return s }, func(_ *http.Request, args map[string]string) (authority, visibility) {
		a := authority{Issuer: "issuer", Subject: "reader", Principal: "human", Actor: "reader", Tenant: s.tenant, Namespace: s.ns, Member: true, Directory: 7, Permissions: map[string]bool{route.Permission: true}}
		if args["host"] != req["host"] || args["plan"] != req["plan"] {
			return a, visibility{}
		}
		return a, grant
	})
	expectedBinding := binding
	probe := func(status int, result string) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", "/m2/v1/tenants/company/namespaces/demo/engineering/preflight", bytes.NewReader(data)))
		var body obj
		check(t, json.Unmarshal(w.Body.Bytes(), &body))
		if w.Code != status || status == 200 && (body["result"] != result || body["binding"] != expectedBinding) || status == 404 && (body["reason"] != "invisible" || len(body) != 2 || body["pointer"] != "") {
			t.Fatalf("inspect %d %v", w.Code, body)
		}
	}
	probe(200, "eligible")
	expectedBinding = h("absent")
	data = bytes.Replace(data, []byte(binding), []byte(expectedBinding), 1)
	probe(200, "registry_missing")
	grant.Enumerate = false
	probe(404, "invisible")
	grant = visible
	expectedBinding = binding
	data = l.f["engineering/fixtures/preflight.json"]
	t.Log("C413 absent binding visible to enumerator only")
	grant.Allowed = nil
	probe(200, "host_not_allowed")
	grant.Binding = false
	probe(404, "invisible")
	// A version staged but without a published head cannot be selected.
	check(t, l.sql("catalog", `insert into tessora_registry.members select tenant,ns,$1,entry,kind,name,body from tessora_registry.members where bundle=$2 and kind='binding'`, h("bundle"), c.id))
	published := c.id
	c.id = h("bundle")
	test(s, binding, visible, "invisible")
	c.id = published
	absent := visible
	absent.Allowed = nil
	test(s, binding, absent, "host_not_allowed")
	modified := allowed[0]
	modified.Entry = h("wrong")
	absent.Allowed = []mapping{modified}
	test(s, binding, absent, "host_not_allowed")
	test(s, h("absent"), visible, "registry_missing")
	test(s, binding, visibility{}, "invisible")
	test(s, h("absent"), visibility{}, "invisible")
	foreign := s
	foreign.ns = "foreign"
	test(foreign, binding, visible, "invisible")
	check(t, l.sql("catalog", `insert into tessora_registry.history select tenant,ns,stream,2,2,'REVOKED','reviewer',hash,$1,$1,clock_timestamp() from tessora_registry.history where stream=$2`, h("revoked"), c.id))
	test(s, binding, visible, "invisible")
	var count int
	check(t, l.run("planner", func(tx *transaction) error {
		return tx.row("select count(*) from tessora_dynamic.preparations").Scan(&count)
	}))
	if count != 3 {
		t.Fatal("inspection wrote preparations")
	}
	t.Log("C428–429 signed bundle and Host, missing dependency, substitution, omission, hidden, foreign, revoked. No additional preparations")
}
