package m2

import (
	"encoding/json"
	"errors"
	"time"

	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
	"github.com/jackc/pgx/v5"
)

type rule struct {
	Operation, Method, Path string
	Principal               string `json:"x-principal"`
	Permission              string `json:"x-permission"`
}
type authority struct {
	Issuer, Subject, Actor, Principal, Tenant, Namespace string
	Bound, Member                                        bool
	Permissions                                          map[string]bool
	Directory, Scope, Policy                             int64
	MFAActor, MFAAction                                  string
	MFAAt                                                time.Time
}

func (r rule) permits(s store, a authority, objectAllowed func() bool) bool {
	if a.Issuer == "" || a.Subject == "" || a.Actor == "" || !a.Member || a.Tenant != s.tenant || a.Namespace != s.ns || a.Directory <= 0 || !a.Permissions[r.Permission] || r.Permission == "" || objectAllowed == nil {
		return false
	}
	if a.Principal != "human" && (a.Principal != "service" || !a.Bound) {
		return false
	}
	return (r.Principal == "both" || r.Principal == a.Principal) && objectAllowed()
}

// Only the one-seat, nondelegated protected approval profile is enabled.
// Identity, directory, proof, object ACL and time come from the trusted
// resolver, never from the command or the receipt.
type gate struct {
	Case, Task, Seat, Target, Policy string
	Revision, Generation, Directory  int64
}
type humanBoundary struct {
	issue                          func(obj) ([]byte, error)
	command                        rule
	resolve                        func(gate) (authority, bool)
	clock                          func() time.Time
	key, receiptSchema, formSchema []byte
	tenant, ns                     string
}
type seat struct {
	Principal, Holder, ID string
	Directory             int64
}

func (t *transaction) human(b humanBoundary, g gate, action string, version int64, form, receipt []byte) error {
	if t.role != "case" || b.tenant != t.tenant || b.ns != t.ns || b.resolve == nil || b.clock == nil || b.command.Operation != "task_command" || b.command.Principal != "human" || b.command.Permission != "m2.task_command" {
		return denied
	}
	if action != "claim" && action != "vote" && action != "effect" {
		return denied
	}
	if err := t.lock(true, "m2.scope.barrier"); err != nil {
		return err
	}
	if err := t.lock(false, "m2.case", g.Case); err != nil {
		return err
	}
	authorize := func() (authority, bool) {
		a, visible := b.resolve(g)
		return a, b.command.permits(t.store, a, func() bool { return visible && a.Directory == g.Directory })
	}
	a, ok := authorize()
	if !ok {
		return denied
	}
	var seq int64
	var prev *string
	if err := t.row(`select last_seq,last_hash from cases where id=$1 and revision=$2 and state in ('OPEN','WAITING') for update`, g.Case, g.Revision).Scan(&seq, &prev); err != nil {
		return err
	}
	var state string
	var current int64
	var seats []seat
	var due time.Time
	if err := t.row(`select state,version,seats,due from tasks where id=$1 and case_id=$2 and revision=$3 and generation=$4 and target=$5 and policy=$6 for update`,
		g.Task, g.Case, g.Revision, g.Generation, g.Target, g.Policy).Scan(&state, &current, &seats, &due); err != nil {
		return err
	}
	live, ok := authorize()
	if !ok || live.Actor != a.Actor || live.Issuer != a.Issuer || live.Subject != a.Subject || len(seats) != 1 || seats[0].ID != g.Seat || seats[0].Principal != live.Actor || seats[0].Directory != live.Directory {
		return denied
	}
	var active bool
	if err := t.row(`select exists(select from scope_heads where tenant=$1 and ns=$2 and state='ACTIVE' and generation=$3)
 and coalesce((select enabled and version=$4 from policy_heads where policy=$5 order by version desc limit 1),false)
 and not exists(select from delegations where task=$6 and seat=$7)`, t.tenant, t.ns, live.Scope, live.Policy, g.Policy, g.Task, g.Seat).Scan(&active); err != nil {
		return err
	}
	now := b.clock().UTC()
	if !active {
		return denied
	}
	if action == "effect" {
		if state != "APPROVED" || version != current {
			return denied
		}
		if err := t.row("select receipt from votes where task=$1 and seat=$2 and actor=$3 and target=$4", g.Task, g.Seat, live.Actor, g.Target).Scan(&receipt); err != nil {
			return err
		}
		return b.verifyVote(g, live, form, receipt, now, false)
	}
	if !now.Before(due) {
		return denied
	}
	if action == "vote" {
		// On a lost response recover the committed vote after reauthorizing
		// the reviewer. The command hash below still binds the original form.
		if receipt == nil && b.issue != nil && state == "APPROVED" && version == current-1 {
			if err := t.row("select receipt from votes where task=$1 and seat=$2 and actor=$3 and target=$4", g.Task, g.Seat, live.Actor, g.Target).Scan(&receipt); err != nil {
				return err
			}
		}
		if receipt == nil && b.issue != nil {
			if current != version || state != "CLAIMED" || seats[0].Holder != live.Actor || live.MFAActor != live.Actor || live.MFAAction != "vote" || live.MFAAt.After(now) || now.Sub(live.MFAAt) > 5*time.Minute || !verify.FixtureShape(form, b.formSchema) {
				return denied
			}
			var err error
			receipt, err = b.issue(votePayload(g, live, form, now.Format(time.RFC3339Nano)))
			if err != nil {
				return err
			}
		}
		if err := b.verifyVote(g, live, form, receipt, now, true); err != nil {
			return err
		}
	}
	cmd := native.Digest([]any{g, version, action, native.Digest(json.RawMessage(form)), native.Digest(json.RawMessage(receipt))})
	key := native.Digest([]any{g.Task, g.Generation, version, action})[7:]
	var old string
	err := t.row("select command from receipts where actor=$1 and operation=$2 and target=$3 and key=$4", live.Actor, action, g.Task, key).Scan(&old)
	if err == nil {
		if old != cmd {
			return denied
		}
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if version != current {
		return errors.New("stale_version")
	}
	events := []string{"TaskClaimed"}
	switch action {
	case "claim":
		if state != "OPEN" || seats[0].Holder != "" {
			return denied
		}
		seats[0].Holder = live.Actor
		state = "CLAIMED"
	case "vote":
		if state != "CLAIMED" || seats[0].Holder != live.Actor {
			return denied
		}
		if err = t.exec(`insert into votes values($1,$2,$3,$4,$5,$5,$6,$7)`, t.tenant, t.ns, g.Task, g.Seat, live.Actor, g.Target, receipt); err != nil {
			return err
		}
		state = "APPROVED"
		events = []string{"VoteRecorded", "TaskApproved"}
	}
	if err = t.exec("update tasks set state=$2,version=version+1,seats=$3 where id=$1", g.Task, state, seats); err != nil {
		return err
	}
	for _, event := range events {
		var at time.Time
		if err = t.row("select clock_timestamp()").Scan(&at); err != nil {
			return err
		}
		seq++
		body := obj{"task": g.Task, "version": version + 1, "command": cmd}
		hash := native.Digest([]any{t.tenant, t.ns, g.Case, seq, event, at.UTC(), live.Actor, g.Task, body, prev})
		if err = t.exec(`insert into journal values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, t.tenant, t.ns, g.Case, seq, event, at, live.Actor, g.Task, body, prev, hash); err != nil {
			return err
		}
		if err = t.exec(`insert into outbox values($1,$2,$3,$4,$5,'task',$6,null)`, t.tenant, t.ns, hash, g.Case, seq, body); err != nil {
			return err
		}
		prev = &hash
	}
	return t.exec(`insert into receipts values($1,$2,$3,$4,$5,$6,$7,$8)`, t.tenant, t.ns, live.Actor, action, g.Task, key, cmd, obj{"version": version + 1, "state": state})
}

func (b humanBoundary) verifyVote(g gate, a authority, form, raw []byte, now time.Time, fresh bool) error {
	p, ok := verify.SignedFixture(raw, b.key, "tessora-vote-receipt-v1", now)
	if !ok || !verify.FixtureShape(raw, b.receiptSchema) || !verify.FixtureShape(form, b.formSchema) {
		return denied
	}
	stamp, _ := p["at"].(string)
	at, e := time.Parse(time.RFC3339, stamp)
	if e != nil || at.After(now) || fresh && (a.MFAActor != a.Actor || a.MFAAction != "vote" || a.MFAAt.After(at) || now.Sub(a.MFAAt) > 300*time.Second) {
		return denied
	}
	want := votePayload(g, a, form, stamp)
	if native.Digest(p) != native.Digest(want) {
		return denied
	}
	return nil
}

func votePayload(g gate, a authority, form []byte, stamp string) obj {
	return obj{"actor": a.Actor, "principal": a.Actor, "task": g.Task, "seat": g.Seat, "revision": g.Revision, "policy": g.Policy, "directoryRevision": g.Directory, "target": g.Target, "decision": "approve", "formDigest": native.Digest(json.RawMessage(form)), "at": stamp}
}
