package shadow

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/verify"
)

func TestBridgeGolden(t *testing.T) {
	f, e := verify.FrozenFiles(root(t))
	check(t, e)
	var traces []struct {
		Schedule []struct {
			At                 time.Time
			Operation, Fixture string
			Peer, Revoked      bool
		}
		History         []obj
		Digest          string
		Creates, Starts int
	}
	check(t, json.Unmarshal(f["bridge/goldens.json"], &traces))
	if len(traces) != 3 {
		t.Fatal("missing traces")
	}
	for index, db := range []string{"life", "lost", "refused"} {
		t.Run(db, func(t *testing.T) {
			s := setup(t, db)
			s.ID = func(k, n string) string {
				switch k {
				case "case":
					return "kc1"
				case "run":
					return "kr1"
				}
				return (&transaction{Simulation: &Simulation{}}).id(k, n)
			}
			var a Assignment
			var outcome string
			api := Bridge(s.Plan, func(*http.Request) *Simulation { return s }, func(r *http.Request, _ string) Assignment {
				if r.Header.Get("Authorization") != "Bearer fixture" {
					return Assignment{}
				}
				return a
			}, func(v string) { outcome = v })
			var history []obj
			var previous any
			trace := traces[index]
			for i, step := range trace.Schedule {
				op := step.Operation
				s.Now = step.At
				if op == "resume" {
					check(t, s.Drain(t.Context(), "kr1"))
				}
				file, name, _ := strings.Cut(step.Fixture, "#/")
				v := object(f["bridge/"+file+".json"])[name].(obj)
				p := v["payload"].(obj)
				perm := "tessora.bridge.run." + op
				path := "runs/kr1/" + op
				if op == "create" {
					perm = "tessora.bridge.case.create"
					path = "cases"
				} else if op == "start" {
					path = "runs"
				}
				a = Assignment{"bridge1", "bridge1", perm, hash(p["origin"]), s.Plan.Release, step.Revoked, false}
				send := func(target string) *httptest.ResponseRecorder {
					r := httptest.NewRequest("POST", "https://fixture/bridge/v1/tenants/company/namespaces/demo/"+target, bytes.NewReader(jsonBytes(v)))
					if step.Peer {
						r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}
					}
					r.Header.Set("Authorization", "Bearer fixture")
					if op != "read" {
						r.Header.Set("Idempotency-Key", strings.TrimPrefix(p["key"].(string), "sha256:"))
					}
					w := httptest.NewRecorder()
					api.ServeHTTP(w, r)
					return w
				}
				if db == "life" {
					original := a.Permission
					a.Permission = "wrong"
					if send(path).Code != 403 || outcome != "denied" {
						t.Fatal("permission", op, outcome)
					}
					a.Permission = original
				}
				if db == "life" && op == "start" {
					probe := func(want int, reason string) {
						t.Helper()
						w := send(path)
						if w.Code != want || outcome != reason {
							t.Fatal(w.Code, outcome)
						}
					}
					a.Subject = "human"
					probe(403, "denied")
					a.Subject = a.Peer
					a.Protected = true
					probe(422, "invalid_approval")
					a.Protected = false
					audience := p["audience"]
					p["audience"] = "other"
					probe(401, "invalid_identity")
					p["audience"] = audience
					origin := p["origin"]
					delete(p, "origin")
					probe(400, "malformed")
					p["origin"] = origin
					original := origin.(obj)["caseId"]
					origin.(obj)["caseId"] = "altered"
					probe(401, "invalid_identity")
					origin.(obj)["caseId"] = original
					if send("runs/kr1/migrate").Code != 404 {
						t.Fatal("unexpected migration route")
					}
				}
				if op == "cancel" && db == "life" {
					// Replay the current cancel proof once the first commit advances the version.
					defer func() {
						if send(path).Code != 200 {
							t.Fatal("cancel replay")
						}
					}()
				}
				if op == "read" && send("runs/foreign/read").Code != 404 {
					t.Fatal("path")
				}
				w := send(path)
				if w.Code == 200 {
					if hash(object(w.Body.Bytes())) != hash(object(f["bridge/responses.json"])[op]) {
						t.Fatal("reply", op)
					}
				} else if w.Code != map[string]int{"peer_required": 403, "revoked": 403, "key_reuse": 409, "malformed": 400}[outcome] {
					t.Fatal(op, w.Code, outcome)
				}
				row := obj{"seq": i + 1, "at": step.At, "operation": op, "key": p["key"], "previous": previous, "outcome": outcome}
				if hash(row) != hash(trace.History[i]) {
					t.Fatalf("%s %v", op, row)
				}
				previous = hash(row)
				history = append(history, row)
				if op == "suspend" && send(path).Code != 200 {
					t.Fatal("receipt replay")
				}
			}
			if hash(history) != trace.Digest {
				t.Fatal("history")
			}
			check(t, s.transact(t.Context(), func(tx *transaction) error {
				var cases, runs, held int
				if e := tx.row("select (select count(*) from cases),(select count(*) from runs),(select count(*) from holds where released is null)").Scan(&cases, &runs, &held); e != nil {
					return e
				}
				if cases != trace.Creates || runs != trace.Starts || db == "life" && held != 0 {
					t.Fatal(cases, runs, held)
				}
				return nil
			}))
			t.Logf("observed Bridge %s rows=%d history=%s tail=%s", db, len(history), hash(history), previous)
			if db == "lost" {
				// At second 37 the signed resume expects v3 while this run is v1.
				v := object(f["bridge/requests.json"])["resume"].(obj)
				p := v["payload"].(obj)
				a = Assignment{"bridge1", "bridge1", "tessora.bridge.run.resume", hash(p["origin"]), s.Plan.Release, false, false}
				for _, ns := range []string{"foreign", "demo"} {
					r := httptest.NewRequest("POST", "https://fixture/bridge/v1/tenants/company/namespaces/"+ns+"/runs/kr1/resume", bytes.NewReader(jsonBytes(v)))
					r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}
					r.Header.Set("Authorization", "Bearer fixture")
					r.Header.Set("Idempotency-Key", strings.TrimPrefix(p["key"].(string), "sha256:"))
					w := httptest.NewRecorder()
					api.ServeHTTP(w, r)
					if ns == "foreign" && (w.Code != 404 || outcome != "invisible") || ns == "demo" && (w.Code != 409 || outcome != "stale_version") {
						t.Fatal(ns, w.Code, outcome)
					}
				}
			}
			t.Log(db, hash(history))
		})
	}
}

func TestBridgeDrain(t *testing.T) {
	s := setup(t, "drain")
	ctx := t.Context()
	s.ID = func(kind, n string) string {
		if kind == "task" {
			return n
		}
		if kind == "dispatch" {
			return "d" + n
		}
		return (&transaction{Simulation: &Simulation{}}).id(kind, n)
	}
	check(t, s.transact(ctx, func(tx *transaction) error {
		if e := tx.one("insert into cases(tenant,ns,id,business_key) values('company','demo','kc1','kc1')"); e != nil {
			return e
		}
		return tx.start("kc1", "kr1", obj{"text": "Tessora"})
	}))
	f, e := verify.FrozenFiles(root(t))
	check(t, e)
	payloads := object(f["acceptance/schedules/fork-history.json"])["payloads"].(obj)
	apply := func(id string) {
		p := payloads[id].(obj)
		op := "submit"
		if p["session"] != nil {
			op = "claim"
		}
		_, e := s.Apply(ctx, "kr1", "s"+p["task"].(string), op, p)
		check(t, e)
	}
	apply("p2")
	apply("p3")
	move := func(op string) {
		check(t, s.transact(ctx, func(tx *transaction) error {
			var state string
			check(t, tx.row("select state from runs where id='kr1' for update").Scan(&state))
			next, event := transition(op, state)
			return tx.lifecycle("kr1", next, event, "bridge1")
		}))
	}
	move("suspend")
	if s.Drain(ctx, "kr1") == nil {
		t.Fatal("busy drain")
	}
	apply("p4")
	apply("p5")
	check(t, s.Drain(ctx, "kr1"))
	verifyState := func(want string, joins int) {
		check(t, s.transact(ctx, func(tx *transaction) error {
			var state string
			var n int
			check(t, tx.row("select state,(select count(*) from history where kind='JoinFired') from runs where id='kr1'").Scan(&state, &n))
			if state != want || n != joins {
				t.Fatal(state, n)
			}
			return nil
		}))
	}
	verifyState("SUSPENDED", 0)
	move("resume")
	verifyState("COMPLETED", 1)
}
