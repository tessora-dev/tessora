package m2

import (
	"context"
	"errors"

	"example.com/tessora/internal/native"
	"github.com/jackc/pgx/v5"
)

// The caller holds the scope barrier and activation lock throughout each
// step. These logins have no membership in the planner role.
type hostCases struct{ cases, funding store }

func (h hostCases) ensure(ctx context.Context, a preparation) error {
	return h.cases.with(ctx, func(t *transaction) error {
		if e := t.lock(false, "m2.case", a.Case); e != nil {
			return e
		}
		key := "dyn-" + a.Activation[7:]
		if e := t.exec(`insert into cases select $1,$2,$3,$4,null,$5,$6::text,1,1,'OPEN',0,null,'{}'
 where exists(select from releases where id=$6::text and state='PUBLISHED') on conflict do nothing`, t.tenant, t.ns, a.Case, key, a.Owner, a.Host); e != nil {
			return e
		}
		var ok bool
		if e := t.row(`select state='OPEN' and requester=$2 and release=$3 and business_key=$4 from cases where id=$1 for update`, a.Case, a.Owner, a.Host, key).Scan(&ok); e != nil {
			return e
		}
		if !ok {
			return conflict
		}
		var seq int
		if e := t.row("select last_seq from cases where id=$1", a.Case).Scan(&seq); e != nil {
			return e
		}
		if seq != 0 {
			return nil
		}
		at, e := t.now()
		if e != nil {
			return e
		}
		body := obj{"activation": a.Activation, "host": a.Host}
		event := native.Digest([]any{t.tenant, t.ns, a.Case, 1, "CaseStarted", at, a.Owner, a.Case, body, nil})
		if e = t.exec(`insert into journal values($1,$2,$3,1,'CaseStarted',$4,$5,$3,$6,null,$7)`, t.tenant, t.ns, a.Case, at, a.Owner, body, event); e != nil {
			return e
		}
		return t.exec(`insert into receipts values($1,$2,$3,'prepare',$4,$5,$6,$7)`, t.tenant, t.ns, a.Owner, a.Case, a.Activation[7:], native.Digest(a), obj{"case": a.Case})
	})
}
func (h hostCases) fund(ctx context.Context, a preparation) error {
	return h.funding.with(ctx, func(t *transaction) error {
		for _, id := range []string{a.Upstream, a.Budget} {
			if e := t.lock(false, "m2.budget", id); e != nil {
				return e
			}
		}
		if e := t.exec(`insert into budgets select tenant,ns,$1,id,1,$2,$3,$4,0,0,0,0,0,0,$5,profile,'case',$6,$6,period,valid_from,valid_to
 from budgets where id=$7 and profile=$8 and valid_from<=clock_timestamp() and valid_to>=$9 and scope_kind='namespace' on conflict do nothing`,
			a.Budget, a.Limit.Tokens, a.Limit.MicroUSD, a.Limit.Calls, a.Profile, a.Case, a.Upstream, a.ParentProfile, a.PeriodEnd); e != nil {
			return e
		}
		var ok bool
		if e := t.row(`select (parent,profile,case_id,cap_tokens,cap_cost,cap_calls)=($2,$3,$4,$5,$6,$7) from budgets where id=$1`,
			a.Budget, a.Upstream, a.Profile, a.Case, a.Limit.Tokens, a.Limit.MicroUSD, a.Limit.Calls).Scan(&ok); e != nil {
			return e
		}
		if !ok {
			return conflict
		}
		return t.exec(`insert into receipts values($1,$2,$3,'fund',$4,$5,$6,$7) on conflict do nothing`, t.tenant, t.ns, a.Owner, a.Budget, a.Activation[7:], native.Digest(a), obj{"budget": a.Budget})
	})
}
func (h hostCases) cancel(ctx context.Context, a preparation) error {
	return h.cases.with(ctx, func(t *transaction) error {
		if e := t.lock(false, "m2.case", a.Case); e != nil {
			return e
		}
		var state string
		var seq int64
		var prev *string
		e := t.row("select state,last_seq,last_hash from cases where id=$1 and business_key=$2 for update", a.Case, "dyn-"+a.Activation[7:]).Scan(&state, &seq, &prev)
		if errors.Is(e, pgx.ErrNoRows) || state == "CANCELLED" {
			return nil
		}
		if e != nil {
			return e
		}
		if state != "OPEN" {
			return caseBusy
		}
		if e = t.exec("update cases set state='CANCEL_PENDING',version=version+1 where id=$1", a.Case); e != nil {
			return e
		}
		if e = t.exec("update cases set state='CANCELLED',version=version+1 where id=$1", a.Case); e != nil {
			return e
		}
		at, e := t.now()
		if e != nil {
			return e
		}
		seq++
		body := obj{"activation": a.Activation, "reason": "expired", "state": "CANCELLED"}
		event := native.Digest([]any{t.tenant, t.ns, a.Case, seq, "CaseClosed", at, a.Owner, a.Case, body, prev})
		if e = t.exec(`insert into journal values($1,$2,$3,$4,'CaseClosed',$5,$6,$3,$7,$8,$9)`, t.tenant, t.ns, a.Case, seq, at, a.Owner, body, prev, event); e != nil {
			return e
		}
		return t.exec(`insert into outbox values($1,$2,$3,$4,$5,'case',$6,null)`, t.tenant, t.ns, event, a.Case, seq, body)
	})
}

// Append history and its immutable queue reference in the caller's transaction.
func (t *transaction) advance(stream, actor, state, evidence, topic string) error {
	var seq, generation int64
	var prev *string
	e := t.row("select seq,generation,hash from tessora_dynamic.history where stream=$1 order by seq desc limit 1", stream).Scan(&seq, &generation, &prev)
	if errors.Is(e, pgx.ErrNoRows) {
		generation = 1
	} else if e != nil {
		return e
	}
	seq++
	at, e := t.now()
	if e != nil {
		return e
	}
	hash := native.Digest([]any{t.tenant, t.ns, stream, seq, generation, state, actor, prev, evidence, at.Format("2006-01-02T15:04:05.000000Z")})
	if e = t.exec(`insert into tessora_dynamic.history values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, t.tenant, t.ns, stream, seq, generation, state, actor, prev, hash, evidence, at); e != nil {
		return e
	}
	key := native.Digest([]any{t.tenant, t.ns, stream, seq, topic})
	return t.exec(`insert into tessora_dynamic.queue values($1,$2,$3,$4,$5,$6,$7)`, t.tenant, t.ns, key, stream, seq, topic, evidence)
}
