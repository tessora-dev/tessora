package m2

import (
	"context"
	"errors"
	"os"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Start every probe at the committed QUARANTINED event from liabilityTransitions.
func (l *lab) f7(id string, c charge, command func(int64, string, string) func(*transaction) error) {
	t, ctx := l.t, l.ctx
	apply, err := os.ReadFile("../../tests/f7/apply.sql")
	check(t, err)
	rollback, err := os.ReadFile("../../tests/f7/rollback.sql")
	check(t, err)
	cfg := l.cfg.Copy()
	cfg.Database = "isolated"
	admin, err := pgx.ConnectConfig(ctx, cfg)
	check(t, err)
	defer admin.Close(context.Background())

	const insert = "insert into tessora_m2.liability_events values('company','demo',$1,$2,$3,$4,$5)"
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
	c.Phase, c.Units, c.Evidence = "settle", amount{70, 145, 1}, h("external")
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
		_, err = tx.Exec(ctx, insert, id, 2, "UNDER_REVIEW", "reviewer", h("review"))
		check(t, err)
		_, err = tx.Exec(ctx, insert, id, 3, stage, "reviewer", h("dirty"))
		check(t, err)
		raw := &transaction{Tx: tx, ctx: ctx}
		if stage == "ACCEPTED" {
			check(t, raw.exec("savepoint baseline"))
			check(t, rawPosting(c)(raw))
			check(t, raw.exec("rollback to baseline"))
		}
		_, err = tx.Exec(ctx, "reset role")
		check(t, err)
		_, err = tx.Exec(ctx, string(apply))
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
	t.Log("F7 dirty history rejected (23514), rehearsal rolled back")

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
		tx, err := l.clients["metering"].begin(ctx)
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
		tx, err := l.clients["metering"].begin(ctx)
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
	probe(false, review, self)
	binding(false, false)
	_, err = admin.Exec(ctx, string(apply))
	check(t, err)
	defer func() {
		_, err := admin.Exec(ctx, string(rollback))
		check(t, err)
		var removed bool
		check(t, admin.QueryRow(ctx, `select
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
		t.Log("F7 removed, baseline self-acceptance restored")
	}()
	binding(true, false)
	binding(true, true)
	// Exercise the actual commit boundary without an explicit constraint flush.
	for _, wrong := range []bool{false, true} {
		tx, e := l.clients["metering"].begin(ctx)
		check(t, e)
		defer tx.Rollback(context.Background())
		check(t, tx.exec(insert, id, 2, review.stage, review.actor, h("review")))
		check(t, tx.exec(insert, id, 3, accept.stage, accept.actor, h("accept")))
		legsBeforeEvent(tx)
		if wrong {
			check(t, tx.exec(insert, id, 4, "SETTLED", "officer", h("wrong")))
		}
		rejectConstraint(tx.Commit(ctx), "f7_liability_settlement")
		t.Logf("F7 COMMIT rejected wrongEvidence=%t (23514)", wrong)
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
	cfg := l.cfg.Copy()
	cfg.Database = "isolated"
	admin, err := pgx.ConnectConfig(ctx, cfg)
	check(t, err)
	defer admin.Close(context.Background())
	tx, err := admin.Begin(ctx)
	check(t, err)
	defer tx.Rollback(context.Background())
	apply, err := os.ReadFile("../../tests/f7/apply.sql")
	check(t, err)
	_, err = tx.Exec(ctx, string(apply))
	check(t, err)
	_, err = tx.Exec(ctx, "set local role m2_metering; set local m2.tenant='company'; set local m2.ns='demo'; set local search_path=pg_catalog,tessora_m2")
	check(t, err)
	raw := &transaction{Tx: tx, ctx: ctx}
	other := request("root", 707)
	check(t, rawPosting(other)(raw))
	check(t, raw.exec("set constraints all deferred"))
	other.Phase, other.Units, other.Evidence = "settle", amount{70, 145, 1}, h("external")
	check(t, rawPosting(other)(raw))
	check(t, tx.Rollback(ctx))
	t.Log("F7 unrelated settlement passed with overlay, rolled back")
}

// Reinstall only for the final, already authorized transition of the normal
// test. Check the durable result through a second transaction before removal.
func (l *lab) f7Commit(id, op string, settle func(*transaction) error) {
	t, ctx := l.t, l.ctx
	cfg := l.cfg.Copy()
	cfg.Database = "isolated"
	admin, err := pgx.ConnectConfig(ctx, cfg)
	check(t, err)
	defer admin.Close(context.Background())
	apply, err := os.ReadFile("../../tests/f7/apply.sql")
	check(t, err)
	rollback, err := os.ReadFile("../../tests/f7/rollback.sql")
	check(t, err)
	_, err = admin.Exec(ctx, string(apply))
	check(t, err)
	defer func() { _, e := admin.Exec(ctx, string(rollback)); check(t, e) }()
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
