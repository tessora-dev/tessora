package m2

import (
	"errors"
	"os"
	"time"

	"example.com/tessora/internal/native"
)

// The frozen SQL handles transitions and the reporter guard. Separation
// between reviewers, adjudicators and settlement officers belongs to Go.
func (l *lab) liabilityTransitions() {
	t := l.t
	if os.Getenv("TESSORA_TEST_F7") == "1" {
		l.f7OrdinarySettlement()
	}
	c := request("right", 21)
	c.PolicyVersion = 3
	check(t, l.run("metering", decision(c)))
	op := c.op()
	id := native.Digest([]string{"company", "demo", op})
	command := func(version int64, stage, actor string) func(*transaction) error {
		r := review{op, c.Route, actor, stage, h(stage + actor), version, amount{70, 175, 1}}
		return func(tx *transaction) error {
			return tx.liability(r, func(v review, at time.Time) bool { return v == r && !at.IsZero() })
		}
	}
	refuse := func(version int64, stage, actor string) {
		t.Helper()
		// Roll back even an unexpected success so later probes stay independent.
		err := l.run("metering", func(tx *transaction) error {
			if err := command(version, stage, actor)(tx); err != nil {
				return err
			}
			return errors.New("unexpected success")
		})
		if err != denied {
			t.Errorf("v%d %s by %s: expected Go denial, got %v", version, stage, actor, err)
		}
	}
	rawEvent := func(version int64, stage string) {
		t.Helper()
		expect(t, l.sql("metering", "insert into liability_events values('company','demo',$1,$2,$3,'other',$4)", id, version, stage, h(stage)), "23514")
	}

	check(t, l.run("metering", command(0, "QUARANTINED", "reporter")))
	if os.Getenv("TESSORA_TEST_F7") == "1" {
		l.f7(id, c, command)
	}
	refuse(1, "UNDER_REVIEW", "reporter")
	refuse(1, "ACCEPTED", "judge")
	refuse(1, "DISPUTED", "judge")
	check(t, l.run("metering", command(1, "UNDER_REVIEW", "reviewer")))
	refuse(2, "UNDER_REVIEW", "other")
	refuse(2, "DISPUTED", "reviewer")
	refuse(2, "ACCEPTED", "reporter")

	dispute := command(2, "DISPUTED", "judge")
	if err := l.contend("metering", false, dispute, command(2, "ACCEPTED", "other")); err != denied {
		t.Fatal("stale acceptance after dispute", err)
	}
	check(t, l.run("metering", dispute)) // Same command replays despite its old version.
	refuse(3, "SETTLED", "officer")
	refuse(3, "ACCEPTED", "other")
	refuse(3, "UNDER_REVIEW", "judge")
	rawEvent(3, "UNDER_REVIEW") // Correct next state, stale version.
	rawEvent(4, "ACCEPTED")
	c.Phase, c.Units, c.Evidence = "settle", amount{70, 145, 1}, h("external")
	expect(t, l.run("metering", rawPosting(c)), "23514")
	check(t, l.run("metering", func(tx *transaction) error {
		var stage string
		var held, terminal, receipts int
		check(t, tx.row(`select
 (select state from liability_events where id=$1 order by version desc limit 1),
 (select count(*) from postings p join budgets b on p.budget=b.id where p.op=$2 and p.phase='reserve'
  and (b.held_tokens,b.held_cost,b.held_calls)=(100,145,1)),
 (select count(*) from postings where op=$2 and phase<>'reserve'),
 (select count(*) from receipts where operation='liability' and target=$1)`, id, op).Scan(&stage, &held, &terminal, &receipts))
		if stage != "DISPUTED" || held != 3 || terminal != 0 || receipts != 3 {
			t.Fatalf("dispute: stage=%s held=%d terminal=%d receipts=%d", stage, held, terminal, receipts)
		}
		t.Logf("D52 %s held=%d terminal=%d receipts=%d, SQL rejected stale version, acceptance and settlement (23514)", stage, held, terminal, receipts)
		return nil
	}))

	check(t, l.run("metering", command(3, "UNDER_REVIEW", "second")))
	// The predecessor matches again, but the losing command is still stale.
	refuse(2, "ACCEPTED", "other")
	refuse(4, "ACCEPTED", "reviewer")
	refuse(4, "DISPUTED", "second")
	// SQL permits a reviewer to accept. Go must not settle such a history.
	err := l.run("metering", func(tx *transaction) error {
		check(t, tx.exec("insert into liability_events values('company','demo',$1,5,'ACCEPTED','second',$2)", id, h("self")))
		if err := command(5, "SETTLED", "officer")(tx); err != nil {
			return err
		}
		return errors.New("settled self-adjudicated liability")
	})
	if err != denied {
		t.Errorf("expected Go denial of unsafe acceptance, got %v", err)
	}
	check(t, l.contend("metering", true, command(4, "DISPUTED", "other"), command(4, "ACCEPTED", "judge")))
	refuse(5, "DISPUTED", "other")
	refuse(5, "UNDER_REVIEW", "second")
	rawEvent(6, "DISPUTED")
	refuse(5, "SETTLED", "judge")
	refuse(5, "SETTLED", "reporter")
	if os.Getenv("TESSORA_TEST_F7") == "1" {
		l.f7Commit(id, op, command(5, "SETTLED", "second"))
	} else {
		check(t, l.run("metering", command(5, "SETTLED", "second")))
	}
}
