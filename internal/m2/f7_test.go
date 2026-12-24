package m2

import (
	"context"
	"errors"
	"os"
	"time"

	migration "example.com/tessora/migrations/m2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Start every probe at the committed QUARANTINED event from liabilityTransitions.
func (l *lab) f7(id string, c charge, command func(int64, string, string) func(*transaction) error, owner *pgx.Conn) {
	t, ctx := l.t, l.ctx
	const insert = "insert into tessora_m2.liability_events values('company','demo',$1,$2,$3,$4,$5)"
	c.Phase, c.Units, c.Evidence = "settle", amount{70, 145, 1}, h("external")

	rejectConstraint := func(err error, name string) {
		t.Helper()
		expect(t, err, "23514")
		var db *pgconn.PgError
		if !errors.As(err, &db) || db.ConstraintName != name {
			t.Fatalf("expected %s rejection, got %v", name, err)
		}
	}
	reject := func(err error) { t.Helper(); rejectConstraint(err, "f7_liability_duties") }
	// Rehearse installation over dirty history without committing data or DDL.
	// Only this rehearsal switches roles on the isolated management connection.
	if owner != nil {
		cfg := l.cfg.Copy()
		cfg.Database = "baseline"
		admin, err := pgx.ConnectConfig(ctx, cfg)
		check(t, err)
		defer admin.Close(context.Background())

		rehearse := func(stage string) {
			t.Helper()
			tx, err := admin.Begin(ctx)
			check(t, err)
			defer tx.Rollback(context.Background())
			scope := func() {
				_, err := tx.Exec(ctx, "set local role m2_metering; set local m2.tenant='company'; set local m2.ns='demo'; set local search_path=pg_catalog,tessora_m2")
				check(t, err)
			}
			scope()
			preflight := func(dirty bool) {
				t.Helper()
				_, e := tx.Exec(ctx, "savepoint audit_check; set local role m2_audit")
				check(t, e)
				_, e = tx.Exec(ctx, migration.Preflight)
				if dirty {
					rejectConstraint(e, "f7_preflight")
				} else {
					check(t, e)
				}
				_, e = tx.Exec(ctx, "rollback to audit_check; release audit_check")
				check(t, e)
			}
			preflight(false)
			// Corrupt only the rolled-back admin fixture. Services cannot update the log.
			gap := func(query string) {
				t.Helper()
				_, e := tx.Exec(ctx, "savepoint gap; reset role")
				check(t, e)
				tag, e := tx.Exec(ctx, query, id)
				check(t, e)
				if tag.RowsAffected() != 1 {
					t.Fatal("expected a single control event")
				}
				preflight(true)
				_, e = tx.Exec(ctx, "rollback to gap; release gap")
				check(t, e)
				preflight(false)
			}
			gap("delete from tessora_m2.liability_events where tenant='company' and ns='demo' and id=$1 and version=1")
			gap("update tessora_m2.liability_events set version=2 where tenant='company' and ns='demo' and id=$1 and version=1")
			_, err = tx.Exec(ctx, insert, id, 2, "UNDER_REVIEW", "reviewer", h("review"))
			check(t, err)
			gap("update tessora_m2.liability_events set version=3 where tenant='company' and ns='demo' and id=$1 and version=2")
			t.Log("F7 preflight rejected zero events, missing start and missing middle")
			// Start from a clean adjudication so no other violation can mask this assertion.
			clean := &transaction{Tx: tx, ctx: ctx}
			check(t, clean.exec("savepoint settlement"))
			check(t, clean.exec(insert, id, 3, "ACCEPTED", "judge", h("decision")))
			preflight(false)
			check(t, rawPosting(c)(clean))
			preflight(true)
			check(t, clean.exec("savepoint evidence"))
			check(t, clean.exec(insert, id, 4, "SETTLED", "officer", h("wrong")))
			preflight(true)
			check(t, clean.exec("rollback to evidence"))
			check(t, clean.exec(insert, id, 4, "SETTLED", "officer", c.Evidence))
			preflight(false)
			check(t, clean.exec("rollback to settlement; release settlement"))
			t.Log("F7 preflight rejected absent and wrong evidence, accepted matching settlement")
			_, err = tx.Exec(ctx, insert, id, 3, stage, "reviewer", h("dirty"))
			check(t, err)
			preflight(true)
			t.Log("F7 audit preflight refused conflicting history", stage)
			raw := &transaction{Tx: tx, ctx: ctx}
			if stage == "ACCEPTED" {
				check(t, raw.exec("savepoint baseline"))
				check(t, rawPosting(c)(raw))
				check(t, raw.exec("rollback to baseline"))
			}
			_, err = tx.Exec(ctx, "reset role; set local session authorization installer")
			check(t, err)
			err = applyF7(ctx, tx)
			check(t, err)
			_, err = tx.Exec(ctx, "reset session authorization")
			check(t, err)
			scope()
			if stage == "DISPUTED" {
				_, err = tx.Exec(ctx, insert, id, 4, "UNDER_REVIEW", "second", h("clean"))
				reject(err)
			} else {
				// Probe each leg independently so an ancestor cannot mask a missing guard.
				for _, budget := range []string{"namespace", "root", c.Run} {
					check(t, raw.exec("savepoint leg"))
					reject(raw.exec(`insert into postings
					select tenant,ns,id,$1,'settle',version+1,70,145,1,$2
					from budgets where id=$3`, c.op(), c.Evidence, budget))
					check(t, raw.exec("rollback to leg"))
				}
				t.Log("F7 baseline self-approved posting passed, all three legs rejected (23514) with overlay")
			}
			check(t, tx.Rollback(ctx))
		}
		rehearse("DISPUTED")
		rehearse("ACCEPTED")
		check(t, admin.Close(ctx))
		t.Log("F7 dirty history rejected (23514), rehearsal rolled back")
	}

	type event struct{ stage, actor string }
	review := event{"UNDER_REVIEW", "reviewer"}
	dispute := event{"DISPUTED", "judge"}
	second := event{"UNDER_REVIEW", "second"}
	accept := event{"ACCEPTED", "judge"}
	self := event{"ACCEPTED", "reviewer"}
	// rawPosting flushes all constraints before the event can be written.
	legsBeforeEvent := func(tx *transaction) {
		t.Helper()
		for _, budget := range []string{"namespace", "root", c.Run} {
			var version int64
			check(t, tx.row("select version from budgets where id=$1 for update", budget).Scan(&version))
			check(t, tx.exec(`insert into postings values('company','demo',$1,$2,'settle',$3,70,145,1,$4)`,
				budget, c.op(), version+1, c.Evidence))
		}
	}
	binding := func(installed, wrongEvidence bool) {
		t.Helper()
		tx, err := l.clients["metering"].scoped(ctx)
		check(t, err)
		defer tx.Rollback(context.Background())
		check(t, tx.exec(insert, id, 2, review.stage, review.actor, h("review")))
		check(t, tx.exec(insert, id, 3, accept.stage, accept.actor, h("accept")))
		legsBeforeEvent(tx)
		if wrongEvidence {
			check(t, tx.exec(insert, id, 4, "SETTLED", "officer", h("wrong")))
		}
		err = tx.exec("set constraints all immediate")
		if installed {
			rejectConstraint(err, "f7_liability_settlement")
		} else {
			check(t, err)
		}
		check(t, tx.Rollback(ctx))
		t.Logf("F7 clean acceptance installed=%t wrongEvidence=%t rejected=%t rolled back", installed, wrongEvidence, installed)
	}
	probe := func(wantConflict bool, events ...event) {
		t.Helper()
		tx, err := l.clients["metering"].scoped(ctx)
		check(t, err)
		defer tx.Rollback(context.Background())
		for i, e := range events {
			evidence := h(e.stage + e.actor)
			if e.stage == "SETTLED" {
				legsBeforeEvent(tx)
				evidence = c.Evidence
			}
			err = tx.exec(insert, id, i+2, e.stage, e.actor, evidence)
			if i == len(events)-1 && wantConflict {
				reject(err)
			} else {
				check(t, err)
			}
		}
		if !wantConflict {
			check(t, tx.exec("set constraints all immediate"))
		}
		check(t, tx.Rollback(ctx))
		t.Logf("F7 raw %v conflict=%t rolled back", events, wantConflict)
	}
	if owner != nil {
		root := os.Getenv("TESSORA_VERIFY_ROOT")
		probe(false, review, self)
		binding(false, false)
		// SQL permits a reviewer to accept. Go must not settle such a history.
		err := l.run("metering", func(tx *transaction) error {
			for i, e := range []event{review, dispute, second} {
				check(t, tx.exec(insert, id, i+2, e.stage, e.actor, h(e.stage+e.actor)))
			}
			check(t, tx.exec("insert into liability_events values('company','demo',$1,5,'ACCEPTED','second',$2)", id, h("self")))
			if err := command(5, "SETTLED", "officer")(tx); err != nil {
				return err
			}
			return errors.New("settled self-adjudicated liability")
		})
		if err != denied {
			t.Errorf("expected Go denial of unsafe acceptance, got %v", err)
		}

		check(t, Upgrade(ctx, owner, root))
		if Upgrade(ctx, owner, root) == nil {
			t.Fatal("duplicate upgrade")
		}
		probe(true, review, self)
		binding(true, false)
		for _, q := range []string{
			"grant execute on function tessora_m2.f7_liability_duties() to public",
			"grant execute on function tessora_m2.f7_liability_settlement() to m2_metering",
			"grant update(actor) on tessora_m2.liability_events to m2_metering",
			"alter table tessora_m2.postings no force row level security",
			"alter table tessora_m2.postings disable trigger enforce_liability",
			"drop trigger f7_liability_duties on tessora_m2.postings; create trigger f7_liability_duties before insert on tessora_m2.postings for each row when (false) execute function tessora_m2.f7_liability_duties()",
			"grant update(actor) on tessora_m2.liability_events to m2_case",
			"grant insert on tessora_m2.postings to m2_audit",
			"create policy extra on tessora_m2.budget_liabilities using(false)",
			"alter policy scoped on tessora_m2.budget_liabilities using(false) with check(false)",
			"comment on function tessora_m2.f7_liability_duties() is 'unknown'",
		} {
			tx, e := owner.Begin(ctx)
			check(t, e)
			_, e = tx.Exec(ctx, q)
			check(t, e)
			if e = requireF7(ctx, tx); e != denied {
				t.Fatalf("accepted drift %s: %v", q, e)
			}
			check(t, tx.Rollback(ctx))
		}
		expect(t, Withdraw(ctx, owner, root), "42501")
		_, err = l.admin.Exec(ctx, "alter database baseline allow_connections false")
		check(t, err)
		expect(t, Withdraw(ctx, owner, root), "42501") // existing connections
		for _, client := range l.clients {
			check(t, client.db.Close(ctx))
		}
		// Wait for PostgreSQL to finish backend teardown after the socket closes.
		for i := 0; ; i++ {
			if i == 100 {
				t.Fatal("baseline did not drain")
			}
			var drained bool
			check(t, owner.QueryRow(ctx, "select count(*)=1 from pg_stat_activity where datname=current_database()").Scan(&drained))
			if drained {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		check(t, Withdraw(ctx, owner, root))
		// Test-only reopening of the disposable historical control, never the default profile.
		_, err = l.admin.Exec(ctx, "alter database baseline allow_connections true")
		check(t, err)
		l.clients["metering"] = l.client("metering")
		if _, err := l.clients["metering"].begin(ctx); err != denied {
			t.Fatalf("withdrawn profile accepted: %v", err)
		}
		var removed bool
		check(t, owner.QueryRow(ctx, `select
			to_regprocedure('tessora_m2.f7_liability_duties()') is null
			and to_regprocedure('tessora_m2.f7_liability_settlement()') is null
			and not exists (select from pg_trigger where tgrelid in
			('tessora_m2.liability_events'::regclass,'tessora_m2.postings'::regclass)
			and tgname in ('f7_liability_duties','f7_liability_settlement'))`).Scan(&removed))
		if !removed {
			t.Fatal("F7 objects survived rollback")
		}
		binding(false, false)
		probe(false, review, self)
		check(t, l.run("metering", func(tx *transaction) error {
			var events, held, terminal, receipts int
			check(t, tx.row(`select
				(select count(*) from liability_events where id=$1),
				(select count(*) from postings p join budgets b on (p.tenant,p.ns,p.budget)=(b.tenant,b.ns,b.id)
				 where p.op=$2 and p.phase='reserve' and (b.held_tokens,b.held_cost,b.held_calls)=(100,145,1)),
				(select count(*) from postings where op=$2 and phase<>'reserve'),
				(select count(*) from receipts where operation='liability' and target=$1)`,
				id, c.op()).Scan(&events, &held, &terminal, &receipts))
			if events != 1 || held != 3 || terminal != 0 || receipts != 1 {
				t.Fatalf("F7 rollback events=%d held=%d terminal=%d receipts=%d", events, held, terminal, receipts)
			}
			return nil
		}))
		l.migrateCLI("upgrade", "baseline")
		l.historical = false
		t.Log("F7 removed, baseline self-acceptance restored, then upgraded again")
	}
	binding(true, false)
	binding(true, true)
	// Exercise the actual commit boundary without an explicit constraint flush.
	for _, scenario := range []string{"missing", "wrong", "scope"} {
		wrong := scenario == "wrong"
		tx, e := l.clients["metering"].begin(ctx)
		check(t, e)
		defer tx.Rollback(context.Background())
		check(t, tx.exec(insert, id, 2, review.stage, review.actor, h("review")))
		check(t, tx.exec(insert, id, 3, accept.stage, accept.actor, h("accept")))
		legsBeforeEvent(tx)
		if wrong {
			check(t, tx.exec(insert, id, 4, "SETTLED", "officer", h("wrong")))
		}
		if scenario == "scope" {
			check(t, tx.exec(insert, id, 4, "SETTLED", "officer", c.Evidence))
			check(t, tx.exec("set local m2.ns='other'"))
			rejectConstraint(tx.exec("set constraints tessora_m2.f7_liability_settlement immediate"), "f7_liability_settlement")
			check(t, tx.Rollback(ctx))
			continue
		}
		rejectConstraint(tx.Commit(ctx), "f7_liability_settlement")
		t.Logf("F7 COMMIT rejected scenario=%s (23514)", scenario)
	}
	probe(true, event{"UNDER_REVIEW", "reporter"})
	probe(true, review, self)
	probe(true, review, event{"DISPUTED", "reviewer"})
	probe(true, review, dispute, event{"UNDER_REVIEW", "judge"})
	probe(true, review, dispute, second, self)
	probe(true, review, dispute, second, event{"DISPUTED", "reviewer"})
	probe(true, review, accept, event{"SETTLED", "judge"})
	probe(false, review, accept, event{"SETTLED", "officer"})

	// The second investigator may settle after an independent acceptance.
	tx, err := l.clients["metering"].begin(ctx)
	check(t, err)
	defer tx.Rollback(context.Background())
	for i, e := range []event{review, dispute, second, accept, {"SETTLED", "second"}} {
		check(t, command(int64(i+1), e.stage, e.actor)(tx))
	}
	check(t, tx.exec("set constraints all immediate"))
	var legs int
	check(t, tx.row("select count(*) from postings where op=$1 and phase='settle' and tokens=70 and cost=145 and calls=1", c.op()).Scan(&legs))
	if legs != 3 {
		t.Fatalf("F7 settlement legs=%d", legs)
	}
	check(t, tx.Rollback(ctx))
	t.Log("F7 Go settlement passed with three legs, rolled back")
}

// Rehearse before reserving the last call for the liability under test.
// A separate transaction preserves the full budget for the negative cases.
func (l *lab) f7OrdinarySettlement() {
	t, ctx := l.t, l.ctx
	raw, err := l.clients["metering"].begin(ctx)
	check(t, err)
	defer raw.Rollback(context.Background())
	other := request("root", 707)
	check(t, rawPosting(other)(raw))
	check(t, raw.exec("set constraints all deferred"))
	other.Phase, other.Units, other.Evidence = "settle", amount{70, 145, 1}, h("external")
	check(t, rawPosting(other)(raw))
	check(t, raw.Rollback(ctx))
	t.Log("F7 unrelated settlement passed with overlay, rolled back")
}

// Read the actual committed settlement from a second transaction.
func (l *lab) f7Commit(id, op string, settle func(*transaction) error) {
	t := l.t
	check(t, l.run("metering", settle))
	check(t, l.run("metering", func(tx *transaction) error {
		var legs int
		check(t, tx.row(`select count(distinct p.budget) from postings p
 join liability_events e on (e.tenant,e.ns,e.evidence)=(p.tenant,p.ns,p.evidence)
 where e.id=$1 and e.state='SETTLED' and e.version=6 and p.op=$2 and p.phase='settle'
 and (p.tokens,p.cost,p.calls)=(70,145,1)`, id, op).Scan(&legs))
		if legs != 3 {
			t.Fatalf("committed F7 settlement has %d legs", legs)
		}
		return nil
	}))
	t.Log("F7 COMMIT matched SETTLED and three durable legs")
}

// The only unguarded fixture is built directly from the verified historical
// scripts in a separate database. Never remove guards from the fresh install.
func (l lab) f7Baseline() {
	t, ctx := l.t, l.ctx
	_, err := l.admin.Exec(ctx, "create database baseline owner installer")
	check(t, err)
	l.cfg = l.cfg.Copy()
	l.cfg.Database = "baseline"
	l.historical = true
	l.clients = map[string]store{}
	owner := l.conn("installer")
	defer owner.Close(ctx)
	check(t, pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
		for _, name := range order {
			if _, err := tx.Exec(ctx, string(l.f[name])); err != nil {
				return err
			}
		}
		return nil
	}))
	for _, name := range roles {
		l.clients[name] = l.client(name)
	}
	if _, err := l.clients["metering"].begin(ctx); err != denied {
		t.Fatalf("unguarded profile accepted: %v", err)
	}
	l.seed()
	check(t, l.sql("registry", `insert into scope_directory values('company','demo',1,'ACTIVE',0)`))
	check(t, l.sql("registry", `insert into deployments values('company','demo','test',1,$1,'owner','activate')`, h("host")))
	check(t, l.sql("registry", `insert into policy_heads values('company','demo',$1,1,true,'owner','initial')`, h("policy")))
	l.liabilityCases(owner)
}
