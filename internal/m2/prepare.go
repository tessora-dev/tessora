package m2

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"example.com/tessora/internal/native"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Specified by the trusted planner. The scope and current owner are checked
// again inside each serialized stage, including recovery after partial funding.
type intent struct {
	Activation, Owner, Run, Plan, Host, Profile, ParentProfile, Upstream, Boundary, Policy, Environment string
	MandateEnd, BoundaryEnd, PeriodEnd, PublisherEnd                                                    time.Time
	Nominal, Bound, Parent, Carried                                                                     amount
}
type preparation struct {
	intent
	Case, Budget     string
	Created, Expires time.Time
	Limit            amount
}

// preparedView is the original successful preparation response. The
// immutable response omits internal funding, policy and resource handles.
func (a preparation) preparedView() ([]byte, error) {
	return native.Canonical(obj{"activation": a.Activation, "owner": a.Owner, "host": a.Host, "state": "PREPARED", "created": a.Created.UTC(), "expires": a.Expires.UTC()})
}

type provisioner interface {
	ensure(context.Context, preparation) error
	fund(context.Context, preparation) error
	cancel(context.Context, preparation) error
}
type planner struct {
	store
	cases   provisioner
	current func(intent, time.Time) bool
	idle    func(preparation) bool
}

var quota = errors.New("429 quota")
var caseBusy = errors.New("case not open for expiry")
var expired = errors.New("expired preparation")
var conflict = errors.New("command conflict")

func (t *transaction) now() (time.Time, error) {
	var at time.Time
	e := t.row("select clock_timestamp()").Scan(&at)
	return at.UTC(), e
}

func (p planner) serial(ctx context.Context, i intent, fn func(*transaction, time.Time) error) error {
	if p.role != "planner" || i.Owner == "" || !digestPattern.MatchString(i.Activation) || p.cases == nil || p.current == nil {
		return denied
	}
	return p.with(ctx, func(t *transaction) error {
		if e := t.lock(true, "m2.scope.barrier"); e != nil {
			return e
		}
		if e := t.lock(false, "dynamic.prepare"); e != nil {
			return e
		}
		if e := t.lock(false, "dynamic.owner", i.Owner); e != nil {
			return e
		}
		if e := t.lock(false, "dynamic.activation", i.Activation); e != nil {
			return e
		}
		now, e := t.now()
		if e != nil {
			return e
		}
		return fn(t, now)
	})
}
func (p planner) live(t *transaction, i intent, at time.Time) error {
	if !p.current(i, at) {
		return denied
	}
	var ok bool
	e := t.row(`select exists(select from scope_heads where tenant=$1 and ns=$2 and state='ACTIVE')
 and coalesce((select enabled from policy_heads where policy=$3 order by version desc limit 1),false)
 and coalesce((select release=$4 and action='activate' from deployments where environment=$5 order by generation desc limit 1),false)
 and exists(select from tessora_dynamic.plans where hash=$6 and owner_id=$7)`,
		p.tenant, p.ns, i.Policy, i.Host, i.Environment, i.Plan, i.Owner).Scan(&ok)
	if e != nil {
		return e
	}
	if !ok {
		return denied
	}
	return nil
}

// The immutable command target contains only the typed intent (pins, limits
// and deadlines). The record primary key serializes reuse across owners.
func (t *transaction) pending(i intent) (preparation, error) {
	var result preparation
	var raw, command, content string
	var closed bool
	err := t.row(`select r.target,r.command,d.content,exists(select from tessora_dynamic.receipts z where z.operation='expire' and z.target=d.id)
 from tessora_dynamic.records d join tessora_dynamic.receipts r on r.response=d.id
 where d.category='intent' and d.id=$1 and r.operation='prepare'`, i.Activation).Scan(&raw, &command, &content, &closed)
	if err != nil {
		return result, err
	}
	if closed {
		return result, expired
	}
	if json.Unmarshal([]byte(raw), &result) != nil || command != native.Digest(i) || content != native.Digest(result) || native.Digest(result.intent) != command {
		return result, conflict
	}
	return result, nil
}
func (t *transaction) record(op, owner, target, cmd, response string) error {
	return t.exec(`insert into tessora_dynamic.receipts values($1,$2,$3,$4,$5,$6,$7,$8)`, t.tenant, t.ns, owner, op, target, native.Digest(target)[7:], cmd, response)
}
func (p planner) reserve(ctx context.Context, i intent) (preparation, error) {
	var a preparation
	e := p.serial(ctx, i, func(t *transaction, now time.Time) error {
		if e := p.live(t, i, now); e != nil {
			return e
		}
		saved, e := t.pending(i)
		if e == nil {
			a = saved
			if !now.Before(a.Expires) {
				return expired
			}
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		var total, owned, recent int
		e = t.row(`with intents as (
 select r.actor,d.created_at,not exists(select from tessora_dynamic.runs where activation=d.id)
 and not exists(select from tessora_dynamic.receipts z where z.operation='expire' and z.target=d.id) as active
 from tessora_dynamic.records d join tessora_dynamic.receipts r on r.response=d.id and r.operation='prepare' where d.category='intent')
 select count(*) filter(where active),count(*) filter(where active and actor=$1),
 count(*) filter(where actor=$1 and created_at>$2::timestamptz-interval '60 seconds') from intents`, i.Owner, now).Scan(&total, &owned, &recent)
		if e != nil {
			return e
		}
		if total >= 100 || owned >= 4 || recent >= 20 {
			return quota
		}
		end := now.Add(15 * time.Minute)
		for _, cut := range []time.Time{i.MandateEnd, i.BoundaryEnd, i.PeriodEnd, i.PublisherEnd} {
			if cut.Before(end) {
				end = cut
			}
		}
		if !now.Before(end) {
			return expired
		}
		lim := minimum(i.Nominal, i.Bound, i.Parent)
		if min(i.Carried.Tokens, i.Carried.MicroUSD, i.Carried.Calls) < 0 || lim.Tokens <= i.Carried.Tokens || lim.MicroUSD <= i.Carried.MicroUSD || lim.Calls <= i.Carried.Calls {
			return quota
		}
		lim = amount{lim.Tokens - i.Carried.Tokens, lim.MicroUSD - i.Carried.MicroUSD, lim.Calls - i.Carried.Calls}
		name := native.Digest([]string{p.tenant, p.ns, i.Activation})[7:55]
		a = preparation{i, "c" + name, "b" + name, now, end, lim}
		raw, e := native.Canonical(a)
		if e != nil {
			return e
		}
		if e = t.exec(`insert into tessora_dynamic.records values($1,$2,$3,'intent',$4,$5)`, p.tenant, p.ns, i.Activation, native.Digest(a), now); e != nil {
			return e
		}
		return t.record("prepare", i.Owner, string(raw), native.Digest(i), i.Activation)
	})
	return a, e
}

func (p planner) prepare(ctx context.Context, i intent) (preparation, error) {
	a, e := p.reserve(ctx, i)
	if e != nil {
		return preparation{}, e
	}
	// A committed planner proof precedes funding. A crash at either boundary
	// leaves the same activation outstanding and the case inert.
	for _, funding := range []bool{false, true} {
		e = p.serial(ctx, i, func(t *transaction, at time.Time) error {
			if e := p.live(t, i, at); e != nil {
				return e
			}
			if _, e := t.pending(i); e != nil {
				return e
			}
			if !at.Before(a.Expires) {
				return expired
			}
			if funding {
				if e := p.cases.fund(ctx, a); e != nil {
					return e
				}
				// Only a confirmed funding reply makes a preparation admissible.
				// Recover a lost reply through the idempotent provisioning port.
				ready, e := t.funded(a)
				if e != nil || ready {
					return e
				}
				return t.record("funded", i.Owner, i.Activation, native.Digest(a), i.Activation)
			}
			if e := p.cases.ensure(ctx, a); e != nil {
				return e
			}
			return t.exec(`insert into tessora_dynamic.preparations values($1,$2,$3,$4,$5,$6,$7,$8,null,$9,$10,$11,$12) on conflict(tenant,ns,budget) do nothing`,
				p.tenant, p.ns, a.Budget, a.Case, i.Owner, i.Boundary, i.Profile, i.Upstream, a.Limit.Tokens, a.Limit.MicroUSD, a.Limit.Calls, native.Digest(a))
		})
		if e != nil {
			return preparation{}, e
		}
	}
	return a, nil
}

func (t *transaction) funded(a preparation) (bool, error) {
	var ready bool
	e := t.row(`select exists(select from tessora_dynamic.receipts where actor=$1 and operation='funded' and target=$2 and command=$3)`, a.Owner, a.Activation, native.Digest(a)).Scan(&ready)
	return ready, e
}

// admit receives the verified digest from the admission service. It never
// accepts an admission or an actor from model output.
func (p planner) admit(ctx context.Context, i intent, authorize func(preparation, time.Time) (string, error)) error {
	return p.serial(ctx, i, func(t *transaction, now time.Time) error {
		if e := p.live(t, i, now); e != nil {
			return e
		}
		a, e := t.pending(i)
		if e != nil {
			return e
		}
		if !now.Before(a.Expires) {
			return expired
		}
		ready, e := t.funded(a)
		if e != nil {
			return e
		}
		if !ready || authorize == nil {
			return denied
		}
		proof, e := authorize(a, now)
		if e != nil {
			return e
		}
		var prior string
		e = t.row("select admission from tessora_dynamic.runs where activation=$1", i.Activation).Scan(&prior)
		if e == nil {
			if prior != proof {
				return conflict
			}
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		stream := native.Digest([]string{p.tenant, p.ns, i.Run})
		if e = t.exec(`insert into tessora_dynamic.records values($1,$2,$3,'run',$4)`, p.tenant, p.ns, stream, proof); e != nil {
			return e
		}
		if e = t.exec(`insert into tessora_dynamic.runs values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,null,null,null,$3,1,$13,'restricted')`,
			p.tenant, p.ns, i.Run, stream, i.Plan, i.Boundary, proof, i.Activation, a.Case, i.Host, a.Budget, i.Profile, i.Owner); e != nil {
			return e
		}
		if e = t.advance(stream, i.Owner, "ADMITTED", proof, "admitted"); e != nil {
			return e
		}
		if e = t.record("admit", i.Owner, i.Activation, native.Digest(i), proof); e != nil {
			return e
		}
		end, e := t.now()
		if e != nil {
			return e
		}
		if !end.Before(a.Expires) {
			return expired
		}
		return nil
	})
}

func retryableSweep(err error) bool {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "55P03", "40001", "40P01":
			return true
		}
	}
	return false
}

type expiryIncident struct {
	activation string
	cause      error
}

func (i *expiryIncident) Error() string { return "expiry failed for " + i.activation }
func (i *expiryIncident) Unwrap() error { return i.cause }

func (p planner) sweep(ctx context.Context) error {
	return p.sweepPages(ctx, 32)
}

// Page by the activation and receipt key. Advance even past deferred rows.
// Close each read transaction before taking any per-activation locks.
func (p planner) sweepPages(ctx context.Context, size int) error {
	type entry struct{ activation, actor, target, key string }
	var cursor entry
	var deferred error
	for {
		var page []entry
		err := p.with(ctx, func(t *transaction) error {
			rows, err := t.Query(ctx, `select r.response,r.actor,r.target,r.key from tessora_dynamic.receipts r
 where operation='prepare' and (r.response::text,r.actor::text,r.target,r.key)>($1,$2,$3,$4)
 and not exists(select from tessora_dynamic.runs where activation=r.response)
 and not exists(select from tessora_dynamic.receipts z where z.operation='expire' and z.target=r.response)
 order by r.response::text,r.actor::text,r.target,r.key limit $5`, cursor.activation, cursor.actor, cursor.target, cursor.key, size)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var row entry
				if err := rows.Scan(&row.activation, &row.actor, &row.target, &row.key); err != nil {
					return err
				}
				page = append(page, row)
			}
			return rows.Err()
		})
		if err != nil {
			return err
		}
		for _, r := range page {
			cursor = r
			var a preparation
			if json.Unmarshal([]byte(r.target), &a) != nil || a.Activation != r.activation || a.Owner != r.actor {
				err = conflict
			} else {
				err = p.expireOne(ctx, a.intent)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err == nil || retryableSweep(err) {
				continue
			}
			var pg *pgconn.PgError
			if errors.Is(err, denied) || (errors.As(err, &pg) && pg.Code == "42501") {
				return err
			}
			// The failed transaction is gone. Keep one immutable diagnostic
			// per activation, separate from the successful expiry tombstone.
			id := r.activation
			if !digestPattern.MatchString(id) {
				id = native.Digest(r.activation)
			}
			evidence := native.Digest([]string{"expiry_failed", id, r.key})
			saveErr := p.with(ctx, func(t *transaction) error {
				return t.exec(`insert into tessora_dynamic.receipts values($1,$2,$3,'expiry_failed',$4,$5,$6,$7)
				 on conflict do nothing`, t.tenant, t.ns, r.actor, id, native.Digest(id)[7:], evidence, id)
			})
			incident := &expiryIncident{id, errors.Join(err, saveErr)}
			log.Print(incident)
			if saveErr != nil {
				log.Print("expiry incident persistence failed for ", id)
			}
			if deferred == nil {
				deferred = incident
			}
		}
		if len(page) < size {
			return deferred
		}
	}
}

func (p planner) expireOne(ctx context.Context, i intent) error {
	return p.serial(ctx, i, func(t *transaction, now time.Time) error {
		a, e := t.pending(i)
		if errors.Is(e, expired) {
			return nil
		}
		if e != nil {
			return e
		}
		if now.Before(a.Expires) {
			return nil
		}
		var admitted bool
		if e = t.row("select exists(select from tessora_dynamic.runs where activation=$1)", i.Activation).Scan(&admitted); e != nil || admitted {
			return e
		}
		if p.idle == nil {
			return denied
		}
		// Leave busy activations outstanding for the next pass. No
		// tombstone is valid until the case confirms cancellation.
		if !p.idle(a) {
			return nil
		}
		if e = p.cases.cancel(ctx, a); errors.Is(e, caseBusy) {
			return nil
		}
		if e != nil {
			return e
		}
		evidence := native.Digest(a)
		if e = t.exec(`select append_audit($1,$2,'prepare','expired',$3,$4)`, native.Digest([]string{"expire", i.Activation}), i.Owner, i.Activation, evidence); e != nil {
			return e
		}
		return t.record("expire", i.Owner, i.Activation, evidence, evidence)
	})
}

func (p planner) runSweeper(ctx context.Context) error {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if e := p.sweep(ctx); e != nil {
			var incident *expiryIncident
			if !retryableSweep(e) && !errors.As(e, &incident) {
				return e
			}
			log.Print("M2 expiry sweep incomplete, retrying on next tick")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}
