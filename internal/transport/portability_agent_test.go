package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/blob"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
)

// The real store has already written and read back the object at this
// point. Exit before the SQL insert so PostgreSQL rolls back the report.
type cutReport struct{}

func (cutReport) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if strings.HasPrefix(d.SQL, "INSERT INTO wf.agent_report ") {
		os.Exit(77)
	}
	return ctx
}
func (cutReport) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// A restricted test host consumes model or tool jobs from AGENTS.
// Drop the host at the selected boundary without graceful shutdown.
func modelHost(t *testing.T, s restartSpec) {
	ctx := t.Context()
	b := testBroker(t, "acme", s.Broker)
	pack, err := procurementpack.New()
	check(t, err)
	b.DB.Now = func() time.Time { return s.Now }
	b.DB.Agents = true
	b.DB.Pack = pack
	stage := "model"
	if s.Stage == "tool-put" {
		stage = "tool"
		config, err := pgxpool.ParseConfig(os.Getenv("TESSORA_TEST_DATABASE"))
		check(t, err)
		config.ConnConfig.Tracer = cutReport{}
		b.DB.Pool, err = pgxpool.NewWithConfig(ctx, config)
		check(t, err)
		defer b.DB.Pool.Close()
		b.DB.Objects, err = blob.Existing(os.Getenv("TESSORA_TEST_S3"), "tessora", os.Getenv("TESSORA_TEST_S3_SECRET"), false)
		check(t, err)
	}
	p := store.Principal{Tenant: "acme", Namespace: s.NS, Actor: "one", Role: "agent"}
	sub := store.AgentSubject(p)
	c, err := b.JS.Consumer(ctx, "AGENTS", "agent-"+strings.ReplaceAll(sub, ".", "-"))
	check(t, err)
	m, err := c.Next(jetstream.FetchMaxWait(4 * time.Second))
	check(t, err)
	var event struct{ ID, Turn, Stage string }
	check(t, json.Unmarshal(m.Data(), &event))
	if event.Turn != s.ID || event.Stage != stage || m.Subject() != sub || event.ID == "" || event.ID != m.Headers().Get("Nats-Msg-Id") {
		t.Fatal("unexpected dispatch")
	}
	job, err := b.DB.ClaimAgent(ctx, p, "claim-"+stage, s.ID, stage)
	check(t, err)
	check(t, m.DoubleAck(ctx))
	if stage == "tool" {
		_, err = b.DB.CompleteAgent(ctx, p, "report", store.AgentCommand{ID: s.ID, Lease: job["lease"].(string), Manifest: job["manifest"].(string)})
		t.Fatal("missed object cut", err)
	}
	// Save the exact simulated reply for a delayed completion. No input or
	// session token leaves the host.
	cmd := store.AgentCommand{ID: s.ID, Lease: job["lease"].(string), Manifest: job["manifest"].(string), Output: obj{"result": "ok", "tool": "report.write", "namespace": s.NS}}
	raw, err := json.Marshal(cmd)
	check(t, err)
	check(t, os.WriteFile(filepath.Join(s.Directory, "completion"), raw, 0600))
	if s.Stage == "model-held" {
		os.Exit(75)
	}
	got, err := b.DB.CompleteAgent(ctx, p, "decision", cmd)
	check(t, err)
	if got["state"] != "tool" {
		t.Fatal("missing tool checkpoint")
	}
	os.Exit(76)
}

func agentBalance(l *agentLab, held, spent int) {
	l.t.Helper()
	var rows int
	check(l.t, l.admin.QueryRow(l.t.Context(), `SELECT count(*) FROM wf.budgets b JOIN wf.agent_turn a
 ON (b.tenant,b.ns)=(a.tenant,a.ns) AND b.id IN ('namespace','case:'||a.budget_root)
 WHERE b.ns=$1 AND held=$2 AND spent=$3 AND micro_held=held*2 AND micro_spent=spent*2
 AND token_limit=CASE WHEN b.id='namespace' THEN 100000 ELSE 10000 END AND micro_limit=token_limit*2`, l.scope.Namespace, held, spent).Scan(&rows))
	if rows != 2 {
		l.t.Fatalf("budget mismatch %d/2, want held=%d spent=%d", rows, held, spent)
	}
	l.count("reservations WHERE ns=$1", 2)
	l.count("agent_turn WHERE ns=$1", 1)
}

func portableAgent(t *testing.T) {
	for _, mode := range []string{"held", "done", "tool", "revoked", "exhausted"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			l := agents(t)
			if mode == "exhausted" {
				l.exec("INSERT INTO wf.budgets(tenant,ns,id,token_limit,micro_limit) VALUES('acme',$1,'namespace',999,1998)")
			}
			l.create("warranty: 3 years")
			if mode == "exhausted" {
				check(t, l.db.Rebuild(ctx, l.scope))
				l.count("agent_turn WHERE ns=$1 AND state='BUDGET_EXHAUSTED' AND child_id IS NULL", 1)
				l.count("reservations WHERE ns=$1", 0)
				l.count("outbox WHERE ns=$1 AND envelope->>'stage' IN ('model','tool')", 0)
				l.count("agent_report WHERE ns=$1", 0)
				return
			}
			var id, call string
			check(t, l.admin.QueryRow(ctx, "SELECT id,provider_call_id FROM wf.agent_turn WHERE ns=$1", l.scope.Namespace).Scan(&id, &call))
			agentBalance(l, 1000, 0)
			for range 4 {
				check(t, l.broker.Relay(ctx, nil))
			}
			spec := restartSpec{Now: l.now, NS: l.scope.Namespace, ID: id, Broker: l.broker.JS.Conn().ConnectedUrl(), Directory: t.TempDir(), Stage: "model-done"}
			exit := 76
			if mode == "held" {
				spec.Stage = "model-held"
				exit = 75
			}
			runHost(t, spec, exit)
			raw, err := os.ReadFile(filepath.Join(spec.Directory, "completion"))
			check(t, err)
			var decision store.AgentCommand
			check(t, json.Unmarshal(raw, &decision))
			p := l.scope
			p.Actor, p.Role = "one", "agent"
			if mode == "held" {
				var expiry time.Time
				check(t, l.admin.QueryRow(ctx, "SELECT expiry FROM wf.agent_turn WHERE ns=$1 AND id=$2", l.scope.Namespace, id).Scan(&expiry))
				if !expiry.Equal(l.now.Add(30 * time.Second)) {
					t.Fatal("unexpected model lease boundary")
				}
				l.now = expiry
			}
			for range 2 {
				check(t, l.db.Rebuild(ctx, l.scope))
				check(t, l.db.RecoverAgent(ctx, l.scope))
			}
			replay, err := l.db.CompleteAgent(ctx, p, "decision", decision)
			if mode == "held" {
				if err != store.ErrStale {
					t.Fatal("late outcome accepted", err)
				}
				agentBalance(l, 1000, 0)
				l.count("reservations WHERE ns=$1 AND state='HELD'", 2)
				l.count("agent_turn WHERE ns=$1 AND state='INCIDENT' AND child_id IS NULL", 1)
				l.count("usage WHERE ns=$1", 0)
				l.count("outbox WHERE ns=$1 AND envelope->>'stage'='tool'", 0)
				if _, err = l.db.ClaimAgent(ctx, p, "replacement", id, "model"); err != store.ErrStale {
					t.Fatal("unknown model reclaimed", err)
				}
				return
			}
			check(t, err)
			if replay["state"] != "tool" {
				t.Fatal("lost decision receipt")
			}
			if _, err = l.db.CompleteAgent(ctx, p, "another", decision); err != store.ErrStale {
				t.Fatal("duplicate decision accepted", err)
			}
			var child string
			check(t, l.admin.QueryRow(ctx, "SELECT child_id FROM wf.agent_turn WHERE ns=$1 AND id=$2 AND provider_call_id=$3 AND state='tool'", l.scope.Namespace, id, call).Scan(&child))
			if child == "" {
				t.Fatal("no tool key")
			}
			l.count("outbox WHERE ns=$1 AND envelope->>'stage'='tool'", 1)
			if mode == "revoked" {
				l.exec("UPDATE wf.member SET role='admin' WHERE ns=$1 AND actor='john'")
				l.fresh("john")
				l.call("john", "registry", obj{"action": "revoke", "digest": decision.Manifest}, 200)
				if _, err = l.db.ClaimAgent(ctx, p, "tool-claim", id, "tool"); err != store.ErrDenied {
					t.Fatal("revoked tool granted", err)
				}
				l.count("agent_report WHERE ns=$1", 0)
				l.count("agent_turn WHERE ns=$1 AND lease IS NOT NULL", 0)
			} else {
				var before []byte
				key := fmt.Sprintf("report-%x", sha256.Sum256([]byte(p.Tenant+"\x00"+p.Namespace+"\x00"+child)))
				if mode == "tool" {
					exists, e := l.db.Objects.Exists(ctx, key)
					check(t, e)
					if exists {
						t.Fatal("report object predates the first tool attempt")
					}
					for range 4 {
						check(t, l.broker.Relay(ctx, nil))
					}
					spec.Stage = "tool-put"
					runHost(t, spec, 77)
					before, err = l.db.Objects.Read(ctx, key)
					check(t, err)
					if len(before) == 0 {
						t.Fatal("missing object before replay")
					}
					l.count("agent_report WHERE ns=$1", 0)
					l.count("agent_turn WHERE ns=$1 AND state='tool' AND lease IS NOT NULL", 1)
					l.now = l.now.Add(30 * time.Second)
					check(t, l.db.Rebuild(ctx, l.scope))
					for range 2 {
						check(t, l.db.RecoverAgent(ctx, l.scope))
					}
					l.count("outbox WHERE ns=$1 AND envelope->>'stage'='tool'", 2)
				}
				l.run("two", "DONE")
				if mode == "tool" {
					l.count("outbox WHERE ns=$1 AND envelope->>'stage'='tool' AND published_at IS NOT NULL", 2)
					after, e := l.db.Objects.Read(ctx, key)
					check(t, e)
					if !bytes.Equal(before, after) {
						t.Fatal("report changed during replay")
					}
					t.Log("object persisted before SQL rollback, lease expired, same child and report bytes")
				}
				check(t, l.db.Rebuild(ctx, l.scope))
				if _, err = l.db.ClaimAgent(ctx, p, "again", id, "tool"); err != store.ErrStale {
					t.Fatal("tool claim repeated", err)
				}
				var count int
				check(t, l.admin.QueryRow(ctx, "SELECT count(*) FROM wf.agent_report WHERE ns=$1 AND child_id=$2 AND turn_id=$3 AND worker='two'", l.scope.Namespace, child, id).Scan(&count))
				if count != 1 {
					t.Fatal("tool output was not preserved")
				}
				l.count("agent_report WHERE ns=$1", 1)
				l.count("human_task WHERE ns=$1", 1)
			}
			agentBalance(l, 0, 320)
			l.count("reservations WHERE ns=$1 AND state='SETTLED'", 2)
			l.count("usage WHERE ns=$1 AND quantity=320 AND cost_micro_usd=640", 1)
		})
	}
}
