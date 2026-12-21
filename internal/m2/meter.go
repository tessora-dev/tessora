package m2

import (
	"errors"
	"time"

	"example.com/tessora/internal/native"
	"github.com/jackc/pgx/v5"
)

type amount struct{ Tokens, MicroUSD, Calls int64 }

func (a amount) exceeds(cap amount) bool {
	return a.Tokens > cap.Tokens || a.MicroUSD > cap.MicroUSD
}

func minimum(a amount, limits ...amount) amount {
	for _, v := range limits {
		a = amount{min(a.Tokens, v.Tokens), min(a.MicroUSD, v.MicroUSD), min(a.Calls, v.Calls)}
	}
	return a
}

// Only authenticated server evidence belongs here. Authority is checked again
// inside the barrier, including on replay. No worker supplies a budget path.
type charge struct {
	Model                                                        bool `json:",omitempty"`
	Actor, Goal, Run, Route, Node, Activation, Phase, Evidence   string
	Ordinal, Generation, ScopeVersion, PolicyVersion, Deployment int64
	Policy, Environment                                          string
	Units                                                        amount
}
type leg struct {
	ID, Profile, Proof, Admission, Boundary, Plan, Host string
	Limit                                               amount
}
type authorizeCharge func(charge, []leg, time.Time) bool

// Disposition authority is distinct from permission to execute. The verifier
// sees the live heads under the scope barrier, even for a revoked execution
// policy. It can authorize only disposition of the original hold.
type accountingHead struct {
	ScopeVersion, PolicyVersion int64
	State                       string
	Enabled                     bool
}
type authorizeDisposition func(charge, []leg, accountingHead, time.Time) bool

func (c charge) op() string {
	if c.Model {
		return native.Digest([]string{c.Activation, "model"})
	}
	return native.Digest([]any{c.Activation, c.Ordinal, c.Node})
}

func (t *transaction) path(c charge, root string) ([]leg, error) {
	var reverse []leg
	id := c.Run
	for depth := 0; depth <= 16; depth++ {
		var v leg
		var parent *string
		var upstream string
		var revoked bool
		err := t.row(`select r.budget,r.profile,p.proof,r.admission,r.boundary,r.plan,r.host,p.tokens,p.cost,p.calls,a.id,p.upstream,
  exists(select from tessora_dynamic.revocations where admission=r.admission)
  from tessora_dynamic.runs r join tessora_dynamic.preparations p using(tenant,ns,budget)
  left join tessora_dynamic.runs a on (a.tenant,a.ns,a.admission)=(r.tenant,r.ns,r.parent)
  where r.id=$1 and r.owner_id=$2 and r.root_id=$3 and r.root_gen=$4
  and (r.parent is null or (a.budget=p.upstream and exists(select from tessora_dynamic.allocations x
   where (x.tenant,x.ns,x.run,x.parent,x.activation,x.child,x.delegation,x.child_plan)=(r.tenant,r.ns,a.id,a.admission,r.parent_activation,r.boundary,r.delegation,r.plan))))`,
			id, c.Actor, root, c.Generation).Scan(&v.ID, &v.Profile, &v.Proof, &v.Admission, &v.Boundary, &v.Plan, &v.Host, &v.Limit.Tokens, &v.Limit.MicroUSD, &v.Limit.Calls, &parent, &upstream, &revoked)
		if err != nil {
			return nil, err
		}
		if c.Phase == "reserve" && revoked {
			return nil, denied
		}
		reverse = append(reverse, v)
		if parent != nil {
			id = *parent
			continue
		}
		if id != root {
			return nil, denied
		}
		// Include the namespace and its optional tenant envelope.
		for i := 0; i < 2; i++ {
			var b leg
			if err = t.row(`select id,profile,cap_tokens,cap_cost,cap_calls,parent from budgets where id=$1 and scope_kind in ('tenant','namespace')`, upstream).Scan(&b.ID, &b.Profile, &b.Limit.Tokens, &b.Limit.MicroUSD, &b.Limit.Calls, &parent); err != nil {
				return nil, err
			}
			reverse = append(reverse, b)
			if parent == nil {
				for i, j := 0, len(reverse)-1; i < j; i, j = i+1, j-1 {
					reverse[i], reverse[j] = reverse[j], reverse[i]
				}
				return reverse, nil
			}
			upstream = *parent
		}
		return nil, denied
	}
	return nil, denied
}

func (t *transaction) post(c charge, allow authorizeCharge) error {
	return t.postAuthorized(c, allow, charge{}, nil)
}

func (t *transaction) postAuthorized(c charge, allow authorizeCharge, original charge, reconcile authorizeDisposition) error {
	if t.role != "metering" || c.Route == "" || c.Goal == "" || c.Ordinal < 1 || c.Evidence == "" || c.Units.Tokens < 0 || c.Units.MicroUSD < 0 {
		return denied
	}
	switch c.Phase {
	case "reserve", "settle", "quarantine":
		if c.Units.Calls != 1 {
			return denied
		}
	case "release":
		if c.Units != (amount{}) {
			return denied
		}
	default:
		return denied
	}
	op := c.op()
	if err := t.lock(false, "m2.command", op); err != nil {
		return err
	}
	if err := t.lock(c.Phase != "quarantine", "m2.scope.barrier"); err != nil {
		return err
	}
	var root string
	if err := t.row("select root_id from tessora_dynamic.runs where id=$1", c.Run).Scan(&root); err != nil {
		return err
	}
	if err := t.lock(false, "dynamic.goal", c.Goal); err != nil {
		return err
	}
	if err := t.lock(false, "dynamic.spend", root); err != nil {
		return err
	}
	path, err := t.path(c, root)
	if err != nil {
		return err
	}
	versions := make([]int64, len(path))
	var prev any
	for i, b := range path {
		if err = t.lock(false, "m2.budget", b.ID); err != nil {
			return err
		}
		var open bool
		if err = t.row(`select version,valid_from<=clock_timestamp() and clock_timestamp()<valid_to from budgets where id=$1 and parent is not distinct from $2
  and profile=$3 and (cap_tokens,cap_cost,cap_calls)=($4,$5,$6) for update`,
			b.ID, prev, b.Profile, b.Limit.Tokens, b.Limit.MicroUSD, b.Limit.Calls).Scan(&versions[i], &open); err != nil {
			return err
		}
		if c.Phase == "reserve" && !open {
			return denied
		}
		prev = b.ID
	}
	leaf := path[len(path)-1]
	var now time.Time
	var head accountingHead
	if err = t.row(`select clock_timestamp(),s.generation,s.state,p.version,p.enabled
 from scope_heads s cross join (select version,enabled from policy_heads where policy=$3 order by version desc limit 1) p
 where s.tenant=$1 and s.ns=$2 and s.state in ('ACTIVE','DRAINING')
 and ($4::text<>'reserve' or (s.state='ACTIVE' and (select d.generation=$5 and d.release=$6 and d.action='activate' and r.state='PUBLISHED'
 from deployments d join releases r on (r.tenant,r.ns,r.id)=(d.tenant,d.ns,d.release) where d.environment=$7 order by generation desc limit 1)))`,
		t.tenant, t.ns, c.Policy, c.Phase, c.Deployment, leaf.Host, c.Environment).Scan(&now, &head.ScopeVersion, &head.State, &head.PolicyVersion, &head.Enabled); err != nil {
		return err
	}
	if c.Phase != "reserve" && (c.Model || reconcile != nil) {
		// Require exact original pins, route, owner, quote and charge identity.
		reserved := c
		reserved.Phase, reserved.Evidence, reserved.Units = "reserve", original.Evidence, original.Units
		if reconcile == nil || reserved != original {
			return denied
		}
		var command string
		if err = t.row(`select command from receipts where actor=$1 and operation='reserve' and target=$2 and key=$3`, c.Actor, op, op[7:]).Scan(&command); err != nil {
			return err
		}
		if command != native.Digest(original) || (c.Phase != "quarantine" && !reconcile(c, path, head, now)) {
			return denied
		}
	} else {
		if head.ScopeVersion != c.ScopeVersion || head.PolicyVersion != c.PolicyVersion || !head.Enabled {
			return pgx.ErrNoRows
		}
		if allow == nil || !allow(c, path, now) {
			return denied
		}
	}
	if c.Phase == "quarantine" {
		if !c.Model || !c.Units.exceeds(original.Units) {
			return denied
		}
		// The command matches the reservation. Check disposition authority
		// under the exclusive barrier, including on liability replay.
		r := review{op, c.Route, c.Actor, "QUARANTINED", c.Evidence, 0, c.Units}
		return t.liability(r, func(v review, at time.Time) bool { return v == r && reconcile(c, path, head, at) })
	}
	if c.Model && c.Phase == "settle" && c.Units.exceeds(original.Units) {
		return denied
	}
	var fenced bool
	if err = t.row(`select exists(select from budget_liabilities l where
 ($1::text='reserve' and route=$2 and not exists(select from liability_events where id=l.id and state='SETTLED'))
 or ($1::text<>'reserve' and op=$3)) or ($1::text='reserve' and exists(select from postings where op=$3 and phase<>'reserve'))`, c.Phase, c.Route, op).Scan(&fenced); err != nil {
		return err
	}
	if fenced {
		return denied
	}
	cmd := native.Digest(c)
	var old string
	err = t.row(`select command from receipts where actor=$1 and operation=$2 and target=$3 and key=$4`, c.Actor, c.Phase, op, op[7:]).Scan(&old)
	if err == nil {
		if old != cmd {
			return denied
		}
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	args := []any{t.tenant, t.ns, op, c.Run, leaf.ID, c.Node, c.Activation, c.Ordinal, native.Digest(path)}
	if c.Phase == "reserve" {
		err = t.exec(`insert into tessora_dynamic.operation_links values($1,$2,$3,$4,$5,$6,$7,$8,'reserve',$9)`, args...)
	} else {
		var exists bool
		err = t.row(`select exists(select from tessora_dynamic.operation_links where
   (tenant,ns,op,run,leaf,node,activation,ordinal,attribution)=($1,$2,$3,$4,$5,$6,$7,$8,$9))`, args...).Scan(&exists)
		if err == nil && !exists {
			return denied
		}
	}
	if err != nil {
		return err
	}
	for i, b := range path {
		if err = t.exec(`insert into postings values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, t.tenant, t.ns, b.ID, op, c.Phase, versions[i]+1, c.Units.Tokens, c.Units.MicroUSD, c.Units.Calls, c.Evidence); err != nil {
			return err
		}
	}
	return t.exec(`insert into receipts values($1,$2,$3,$4,$5,$6,$7,$8)`, t.tenant, t.ns, c.Actor, c.Phase, op, op[7:], cmd, obj{"op": op, "phase": c.Phase, "route": c.Route, "authority": head})
}
