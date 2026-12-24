package m2

import (
	"errors"
	"time"

	"example.com/tessora/internal/native"
	"github.com/jackc/pgx/v5"
)

type review struct {
	Op, Route, Actor, Stage, Evidence string
	Expected                          int64
	Actual                            amount
}

// verify must validate the provider or external disposition evidence, current
// scope and duties, and (for human commands) action-bound MFA. It must use
// local evidence only. An unknown outcome cannot remove a reservation.
type reviewAuthority func(review, time.Time) bool

func (t *transaction) liability(r review, verify reviewAuthority) error {
	if t.role != "metering" || verify == nil || r.Route == "" || r.Actual.Calls != 1 || r.Expected < 0 {
		return denied
	}
	if err := t.lock(false, "m2.command", r.Op); err != nil {
		return err
	}
	if err := t.lock(false, "m2.scope.barrier"); err != nil {
		return err
	}
	var now time.Time
	if err := t.row("select clock_timestamp()").Scan(&now); err != nil {
		return err
	}
	if !verify(r, now) {
		return denied
	}
	id := native.Digest([]string{t.tenant, t.ns, r.Op})
	key := native.Digest([]any{id, r.Expected})[7:]
	cmd := native.Digest(r)
	var old string
	err := t.row(`select command from receipts where actor=$1 and operation='liability' and target=$2 and key=$3`, r.Actor, id, key).Scan(&old)
	if err == nil {
		if cmd != old {
			return denied
		}
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	// Use the original linked leaf even after a deployment or period change.
	var path []string
	if err = t.row(`with recursive ancestors(id,n) as (
 select leaf,0 from tessora_dynamic.operation_links where op=$1
 and exists(select from receipts where target=$1::text and operation='reserve' and response->>'route'=$2)
 union all select b.parent,n+1 from budgets b join ancestors a on b.id=a.id where b.parent is not null and n<18)
 select array_agg(id::text order by n desc) from ancestors`, r.Op, r.Route).Scan(&path); err != nil {
		return err
	}
	if len(path) == 0 {
		return denied
	}
	versions := make([]int64, len(path))
	var held amount
	var parent any
	for i, b := range path {
		if err = t.lock(false, "m2.budget", b); err != nil {
			return err
		}
		var reservation amount
		if err = t.row(`select b.version,p.tokens,p.cost,p.calls from budgets b join postings p on b.id=p.budget
  where b.id=$1 and b.parent is not distinct from $2 and p.op=$3 and p.phase='reserve'
  and not exists(select from postings where op=$3 and phase<>'reserve') for update of b`, b, parent, r.Op).Scan(&versions[i], &reservation.Tokens, &reservation.MicroUSD, &reservation.Calls); err != nil {
			return err
		}
		if i > 0 && reservation != held {
			return denied
		}
		parent = b
		held = reservation
	}
	if minimum(held, r.Actual) == r.Actual {
		return denied
	}
	leaf := path[len(path)-1]
	if r.Stage == "QUARANTINED" {
		if r.Expected != 0 {
			return denied
		}
		err = t.exec(`insert into budget_liabilities values($1,$2,$3,$4,$5,'reserve',$6,$7,$8,$9,$10,$11,$12)`,
			t.tenant, t.ns, id, leaf, r.Op, r.Route, r.Actual.MicroUSD, r.Actual.Tokens, held.MicroUSD, held.Tokens, r.Evidence, r.Actor)
		if err != nil {
			return err
		}
	} else {
		// The command lock serializes writers. Use the latest event for the
		// transition and all review rounds for separation of duties. Keep this independent
		// of the database guard for histories created before revision 001.
		var reporter, prior, priorActor string
		var version int64
		var reviewed, adjudicated, conflict bool
		err = t.row(`with duties as (
 select actor, bool_or(state='UNDER_REVIEW') as reviewed,
        bool_or(state in ('DISPUTED','ACCEPTED')) as adjudicated
 from liability_events where id=$1 group by actor)
 select l.reported_by,e.state,e.actor,e.version,
  exists(select from duties where actor=$6 and reviewed),
  exists(select from duties where actor=$6 and adjudicated),
  exists(select from duties where reviewed and (adjudicated or actor=l.reported_by))
 from budget_liabilities l join liability_events e using(tenant,ns,id)
 where l.id=$1 and l.budget=$2 and l.route=$3 and l.actual_tokens=$4 and l.actual_cost=$5
 order by e.version desc limit 1`,
			id, leaf, r.Route, r.Actual.Tokens, r.Actual.MicroUSD, r.Actor).
			Scan(&reporter, &prior, &priorActor, &version, &reviewed, &adjudicated, &conflict)
		if errors.Is(err, pgx.ErrNoRows) {
			return denied
		}
		if err != nil {
			return err
		}
		if version != r.Expected || r.Actor == reporter || conflict {
			return denied
		}
		switch r.Stage {
		case "UNDER_REVIEW":
			if (prior != "QUARANTINED" && prior != "DISPUTED") || adjudicated {
				return denied
			}
		case "DISPUTED", "ACCEPTED":
			if prior != "UNDER_REVIEW" || reviewed {
				return denied
			}
		case "SETTLED":
			if prior != "ACCEPTED" || r.Actor == priorActor {
				return denied
			}
			authorized := minimum(held, r.Actual)
			for i, b := range path {
				if err = t.exec(`insert into postings values($1,$2,$3,$4,'settle',$5,$6,$7,1,$8)`, t.tenant, t.ns, b, r.Op, versions[i]+1, authorized.Tokens, authorized.MicroUSD, r.Evidence); err != nil {
					return err
				}
			}
		default:
			return denied
		}
	}
	if err = t.exec(`insert into liability_events values($1,$2,$3,$4,$5,$6,$7)`, t.tenant, t.ns, id, r.Expected+1, r.Stage, r.Actor, r.Evidence); err != nil {
		return err
	}
	if err = t.exec(`insert into audit values($1,$2,$3,clock_timestamp(),$4,'liability',$5,'recorded',$6)`, t.tenant, t.ns, cmd, r.Actor, id, r.Evidence); err != nil {
		return err
	}
	return t.exec(`insert into receipts values($1,$2,$3,'liability',$4,$5,$6,$7)`, t.tenant, t.ns, r.Actor, id, key, cmd, obj{"resource": leaf, "version": r.Expected + 1})
}
