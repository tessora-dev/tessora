package m2

import (
	"context"
	"errors"
	"time"

	"example.com/tessora/internal/dataflow"
	"example.com/tessora/internal/native"
)

var usageQuarantined = errors.New("model usage quarantined")
var releaseDenied = errors.New("unsent model reservation release denied")
var unknownUsage = errors.New("usage unknown")
var blockedProposal = errors.New("untrusted proposal")

type quote struct {
	Estimated, Maximum amount
	Price              string
	Expires            time.Time
}

func (q quote) estimate(at time.Time, attempts, children int64) (amount, amount, error) {
	const max = 9007199254740991
	if !digestPattern.MatchString(q.Price) || !at.Before(q.Expires) || attempts < 1 || children < 1 || children > max/attempts ||
		q.Maximum.Calls != 1 || q.Estimated.Calls != 1 || minimum(q.Maximum, q.Estimated) != q.Estimated ||
		min(q.Estimated.Tokens, q.Estimated.MicroUSD) < 0 || min(q.Maximum.Tokens, q.Maximum.MicroUSD) <= 0 {
		return amount{}, amount{}, denied
	}
	scale := children * attempts
	if q.Maximum.Tokens > max/scale || q.Maximum.MicroUSD > max/scale {
		return amount{}, amount{}, denied
	}
	times := func(a amount) amount { return amount{a.Tokens * scale, a.MicroUSD * scale, scale} }
	return times(q.Estimated), times(q.Maximum), nil
}

// estimatePlan has no provisioning or posting port. Its caller supplies
// the authorized release and the pinned unit quote.
func (q quote) estimatePlan(plan string, at time.Time, attempts, children int64) ([]byte, error) {
	if !digestPattern.MatchString(plan) {
		return nil, denied
	}
	low, high, e := q.estimate(at, attempts, children)
	if e != nil {
		return nil, e
	}
	units := func(a amount) obj { return obj{"tokens": a.Tokens, "microUSD": a.MicroUSD, "calls": a.Calls} }
	return native.Canonical(obj{"plan": plan, "estimated": units(low), "maximum": units(high), "price": q.Price, "expires": q.Expires.UTC()})
}

// A model sees selected data and identifiers, never the grant, publisher
// credentials, provider handles or the original authorization callbacks.
type modelRequest struct {
	Operation, Build, Prompt, Closure string
	Context                           []string
	Quote                             quote
}
type modelReply struct {
	Operation, Build, Request, Receipt string
	Actual                             amount
	Output                             obj
}
type gateway interface {
	infer(context.Context, modelRequest) (modelReply, error)
	lookup(context.Context, string) (modelReply, error)
}
type turn struct {
	Case, Session, Agent, Budget string
	Epoch                        int64
	Request                      modelRequest
	Charge                       charge
}
type controller struct {
	agent, meter store
	model        gateway
	live         func(turn, time.Time) bool
	trusted      func(modelRequest, modelReply) bool
	authorize    authorizeCharge
	reconcile    authorizeDisposition
	output       obj
}

func (c controller) locked(ctx context.Context, u turn, fn func(*transaction, string) error) error {
	return c.agent.with(ctx, func(t *transaction) error {
		if e := t.lock(true, "m2.scope.barrier"); e != nil {
			return e
		}
		if e := t.lock(false, "m2.case", u.Case); e != nil {
			return e
		}
		var epoch, next int64
		var state string
		if e := t.row(`select epoch,next_turn,state from sessions where id=$1 and case_id=$2 and agent=$3 and budget=$4 for update`,
			u.Session, u.Case, u.Agent, u.Budget).Scan(&epoch, &next, &state); e != nil {
			return e
		}
		if epoch != u.Epoch || next != u.Charge.Ordinal {
			return denied
		}
		return fn(t, state)
	})
}

func (t *transaction) agentEvent(u turn, kind string, body obj) error {
	var seq int64
	var prev *string
	if e := t.row("select last_seq,last_hash from cases where id=$1", u.Case).Scan(&seq, &prev); e != nil {
		return e
	}
	at, e := t.now()
	if e != nil {
		return e
	}
	seq++
	id := native.Digest([]any{t.tenant, t.ns, u.Case, seq, kind, at, u.Charge.Actor, u.Session, body, prev})
	if e = t.exec(`insert into journal values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, t.tenant, t.ns, u.Case, seq, kind, at, u.Charge.Actor, u.Session, body, prev, id); e != nil {
		return e
	}
	return t.exec(`insert into outbox values($1,$2,$3,$4,$5,'session',$6,null)`, t.tenant, t.ns, id, u.Case, seq, body)
}

func (c controller) run(ctx context.Context, u turn) error {
	if c.agent.role != "agent" || c.meter.role != "metering" || c.agent.tenant != c.meter.tenant || c.agent.ns != c.meter.ns ||
		c.model == nil || c.authorize == nil || c.live == nil || c.trusted == nil || u.Charge.Ordinal < 1 || u.Charge.Ordinal > 256 {
		return denied
	}
	k := native.Digest([]any{c.agent.tenant, c.agent.ns, u.Case, u.Session, u.Charge.Ordinal, u.Agent})
	bill := u.Charge
	bill.Model = true
	bill.Activation = k
	bill.Phase = "reserve"
	bill.Units = u.Request.Quote.Maximum
	u.Request.Operation = bill.op()
	bill.Evidence = native.Digest(u.Request)
	u.Charge = bill
	requestHash := native.Digest(u)
	reservation := obj{"command": requestHash, "request": u.Request}
	phase := func(t *transaction) (string, error) {
		var state, command string
		e := t.row(`select state,reservation->>'command' from turns where session_id=$1 and ordinal=$2 and stable_key=$3 and epoch=$4 for update`, u.Session, bill.Ordinal, k, u.Epoch).Scan(&state, &command)
		if e == nil && command != requestHash {
			return "", conflict
		}
		return state, e
	}
	allowed := func(t *transaction) error {
		now, e := t.now()
		if e != nil {
			return e
		}
		if _, _, e = u.Request.Quote.estimate(now, 1, 1); e != nil {
			return e
		}
		if !c.live(u, now) {
			return denied
		}
		var active bool
		if e = t.row(`select exists(select from cases where id=$1 and state='OPEN')
 and coalesce((select enabled and version=$2 from policy_heads where policy=$3 order by version desc limit 1),false)
 and exists(select from scope_heads where tenant=$4 and ns=$5 and generation=$6 and state='ACTIVE')
 and coalesce((select d.generation=$7 and d.action='activate' and r.state='PUBLISHED'
 from deployments d join releases r on (r.tenant,r.ns,r.id)=(d.tenant,d.ns,d.release) where d.environment=$8 order by d.generation desc limit 1),false)`,
			u.Case, bill.PolicyVersion, bill.Policy, t.tenant, t.ns, bill.ScopeVersion, bill.Deployment, bill.Environment).Scan(&active); e != nil {
			return e
		}
		if !active {
			return denied
		}
		return nil
	}
	dispatchBefore := u.Request.Quote.Expires
	meter := func(cost charge) error {
		return c.meter.with(ctx, func(tx *transaction) error {
			if cost.Phase != "reserve" {
				return tx.postAuthorized(cost, nil, bill, c.reconcile)
			}
			if err := tx.post(cost, func(v charge, path []leg, at time.Time) bool {
				return path[len(path)-1].ID == u.Budget && c.authorize(v, path, at)
			}); err != nil {
				return err
			}
			// Include every ancestor in the final database-clock fence, even
			// if a window closes after its reservation was rechecked.
			return tx.row(`select least($2::timestamptz,min(b.valid_to))
			 from postings p join budgets b on (b.tenant,b.ns,b.id)=(p.tenant,p.ns,p.budget)
			 where p.op=$1 and p.phase='reserve' having count(*)>0`, cost.op(), u.Request.Quote.Expires).Scan(&dispatchBefore)
		})
	}
	release := bill
	release.Phase, release.Units = "release", amount{}
	release.Evidence = native.Digest([]any{"unsent", requestHash, k, u.Epoch})
	releaseHold := func() error {
		err := meter(release)
		if errors.Is(err, denied) {
			return releaseDenied
		}
		return err
	}
	// A retry after a crash between services reuses the same metering receipt.
	if e := c.locked(ctx, u, func(t *transaction, state string) error {
		if state == "RUNNING" || state == "WAITING" {
			_, e := phase(t)
			return e
		}
		if state != "READY" || c.reconcile == nil {
			return denied
		}
		e := allowed(t)
		if e == nil {
			e = meter(bill)
		}
		if errors.Is(e, denied) {
			// A previous metering commit may have survived agent rollback.
			// Prove no turn exists under the session lock. Only reconcile
			// the identical reservation, never a different or sent request.
			var exists bool
			if err := t.row("select exists(select from turns where session_id=$1 and ordinal=$2)", u.Session, bill.Ordinal).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return conflict
			}
			op := bill.op()
			if err := c.meter.with(ctx, func(tx *transaction) error {
				return tx.row(`select exists(select from receipts where actor=$1 and operation='reserve'
				 and target=$2 and key=$3 and command=$4)`, bill.Actor, op, op[7:], native.Digest(bill)).Scan(&exists)
			}); err != nil {
				return err
			}
			if exists {
				if err := releaseHold(); err != nil {
					return err
				}
			}
		}
		if e != nil {
			return e
		}
		if e := t.exec(`insert into turns values($1,$2,$3,$4,$5,$6,$7,'HELD',null,null,null)`, t.tenant, t.ns, u.Session, bill.Ordinal, k, u.Epoch, reservation); e != nil {
			return e
		}
		if e := t.exec("update sessions set state='RUNNING',version=version+1 where id=$1", u.Session); e != nil {
			return e
		}
		return t.agentEvent(u, "TurnReserved", obj{"op": bill.op(), "request": bill.Evidence})
	}); e != nil {
		return e
	}
	send, released := false, false
	if e := c.locked(ctx, u, func(t *transaction, state string) error {
		status, e := phase(t)
		if e != nil {
			return e
		}
		if status == "SENT" || status == "UNKNOWN" {
			return nil
		}
		if status != "HELD" || state != "RUNNING" {
			return denied
		}
		// Metering may wait for budget locks. Check expiry after that wait at
		// the final dispatch fence, while the session and HELD turn are locked.
		if e = allowed(t); e == nil {
			e = meter(bill)
		}
		if e == nil {
			e = allowed(t)
		}
		if e == nil {
			result, err := t.Exec(t.ctx, `update turns set state='SENT' where session_id=$1 and ordinal=$2
 and clock_timestamp() < $3`, u.Session, bill.Ordinal, dispatchBefore)
			if err != nil {
				return err
			}
			if result.RowsAffected() == 1 {
				send = true
				return nil
			}
		} else if !errors.Is(e, denied) {
			return e
		}
		// HELD and the case lock prove no dispatch. A lost release receipt
		// replays by the same command and cannot reopen the reservation.
		if e = releaseHold(); e != nil {
			return e
		}
		if e = t.exec("update turns set state='RELEASED' where session_id=$1 and ordinal=$2", u.Session, bill.Ordinal); e != nil {
			return e
		}
		if e = t.exec("update sessions set state='BLOCKED',version=version+1 where id=$1", u.Session); e != nil {
			return e
		}
		released = true
		return t.agentEvent(u, "SessionBlocked", obj{"op": bill.op(), "release": release.Evidence})
	}); e != nil {
		return e
	}
	if released {
		return denied
	}
	var reply modelReply
	var err error
	if send {
		reply, err = c.model.infer(ctx, u.Request)
	} else {
		reply, err = c.model.lookup(ctx, bill.op())
	}
	if err != nil || reply.Operation != bill.op() || reply.Build != u.Request.Build || reply.Request != bill.Evidence || !digestPattern.MatchString(reply.Receipt) || !c.trusted(u.Request, reply) {
		if e := c.locked(ctx, u, func(t *transaction, _ string) error {
			status, e := phase(t)
			if e != nil || status == "UNKNOWN" {
				return e
			}
			if status != "SENT" {
				return denied
			}
			if e = t.exec("update turns set state='UNKNOWN' where session_id=$1 and ordinal=$2", u.Session, bill.Ordinal); e != nil {
				return e
			}
			if e = t.exec("update sessions set state='WAITING',version=version+1 where id=$1", u.Session); e != nil {
				return e
			}
			return t.agentEvent(u, "UsageUnknown", obj{"op": bill.op()})
		}); e != nil {
			return e
		}
		return unknownUsage
	}
	// Detection requires the exclusive metering barrier. Commit it before
	// acquiring the shared case barrier. A crash in between is recoverable
	// through the same liability identity and provider receipt.
	if reply.Actual.exceeds(bill.Units) {
		report := bill
		report.Phase, report.Units, report.Evidence = "quarantine", reply.Actual, reply.Receipt
		if e := meter(report); e != nil {
			return e
		}
		id := native.Digest([]string{c.agent.tenant, c.agent.ns, bill.op()})
		if e := c.locked(ctx, u, func(t *transaction, state string) error {
			status, e := phase(t)
			if e != nil {
				return e
			}
			if status != "SENT" && status != "UNKNOWN" {
				return denied
			}
			// Seal a disposition reference only. No output or checkpoint
			// may be exposed while the original holds are quarantined.
			if e = t.exec(`update turns set state='OBSERVED',model_receipt=$3,observation=$4 where session_id=$1 and ordinal=$2`, u.Session, bill.Ordinal, reply.Receipt, id); e != nil {
				return e
			}
			if e = t.exec("update sessions set state='BLOCKED',version=version+1 where id=$1", u.Session); e != nil {
				return e
			}
			return t.agentEvent(u, "SessionBlocked", obj{"op": bill.op(), "liability": id})
		}); e != nil {
			return e
		}
		return usageQuarantined
	}
	// Settlement is independent of a proposal's authority. This bounded model
	// gateway supports closed final results only. Tool calls use the planner.
	invalid := !dataflow.Valid(reply.Output, c.output)
	err = c.locked(ctx, u, func(t *transaction, _ string) error {
		status, e := phase(t)
		if e != nil {
			return e
		}
		if status != "UNKNOWN" && status != "SENT" {
			return denied
		}
		settle := bill
		settle.Phase = "settle"
		settle.Units = reply.Actual
		settle.Evidence = reply.Receipt
		if e = meter(settle); e != nil {
			return e
		}
		observation := native.Digest([]any{native.Digest(reply.Output), native.Digest(nil), native.Digest(nil), reply.Receipt})
		if e = t.exec(`update turns set state='OBSERVED',model_receipt=$3,observation=$4 where session_id=$1 and ordinal=$2`, u.Session, bill.Ordinal, reply.Receipt, observation); e != nil {
			return e
		}
		var prev *string
		if e = t.row("select checkpoint from sessions where id=$1", u.Session).Scan(&prev); e != nil {
			return e
		}
		checkpoint := obj{"agent": u.Agent, "through": bill.Ordinal, "next": bill.Ordinal + 1, "previous": prev, "observation": observation, "memory": native.Digest(u.Request.Context)}
		digest := native.Digest(checkpoint)
		if e = t.exec("insert into checkpoints values($1,$2,$3,$4,$5,$6)", t.tenant, t.ns, u.Session, bill.Ordinal, digest, checkpoint); e != nil {
			return e
		}
		state, event := "COMPLETED", "TurnCommitted"
		if invalid || allowed(t) != nil {
			invalid = true
			state, event = "BLOCKED", "PolicyDenied"
		}
		if e = t.exec(`update sessions set checkpoint=$2,next_turn=next_turn+1,state=$3,version=version+1 where id=$1`, u.Session, digest, state); e != nil {
			return e
		}
		return t.agentEvent(u, event, obj{"op": bill.op(), "checkpoint": digest})
	})
	if err == nil && invalid {
		return blockedProposal
	}
	return err
}
