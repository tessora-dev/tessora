package store

import (
	"context"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/sdk/go/effect"
	"github.com/jackc/pgx/v5"
)

// EffectRuntime is registered by the trusted host, never by a graph or
// worker. Authorize must lock and verify current scoped approvals, material
// and cancellation status. It must be read-only and safe to repeat.
type EffectRuntime struct {
	Providers map[string]effect.Provider
	Authorize func(context.Context, pgx.Tx, Principal, effect.Request) error
}

// ApprovedEffect requires the authenticated database session, release and
// exact plan to match a deployment-owned grant through the sending commit.
func ApprovedEffect(ctx context.Context, tx pgx.Tx, p Principal, q effect.Request) error {
	var allowed bool
	err := tx.QueryRow(ctx, "WITH approved AS MATERIALIZED (SELECT expires_at FROM wf.effect_approval WHERE tenant=$1 AND ns=$2 AND run_id=$3 "+
		"AND login=session_user AND session_user=current_user AND login::text=$4 AND login_oid=session_user::regrole::oid "+
		"AND release_digest=$5 AND plan_digest=$6 AND revoked_at IS NULL AND authorized_by IS NOT NULL AND authorized_at IS NOT NULL FOR SHARE) SELECT EXISTS(SELECT FROM approved WHERE expires_at>clock_timestamp())",
		p.Tenant, p.Namespace, q.Run, p.Actor, q.Release, q.Plan).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrDenied
	}
	return nil
}

type EffectStatus struct {
	Run      string `json:"run"`
	Revision int64  `json:"revision"`
	State    string `json:"state"`
	Position int    `json:"position"`
	Reverse  bool   `json:"reverse"`
}

type series struct {
	EffectStatus
	business, creator, initiator, release, digest, actor string
	steps                                                []effect.Step
}

func (db Store) effectPolicy(ctx context.Context, tx pgx.Tx, p Principal) error {
	if !db.WorkflowRecovery || p.Pool != "" || !ValidReconciliationKey(db.ReconciliationKey) {
		return ErrDenied
	}
	return db.reviewPolicy(ctx, tx, p)
}

func (db Store) loadSeries(ctx context.Context, tx pgx.Tx, p Principal, run string) (series, error) {
	s := series{EffectStatus: EffectStatus{Run: run}}
	if err := lockOps(ctx, tx, p, "effect/"+run, true); err != nil {
		return s, err
	}
	err := tx.QueryRow(ctx, `SELECT a.business_key,a.creator,a.initiator,a.release_digest,a.plan_digest,a.steps,
 e.revision,e.state,e.position,e.reverse_step,e.actor
 FROM wf.effect_series a JOIN wf.effect_event e USING(tenant,ns,run_id)
 WHERE a.tenant=$1 AND a.ns=$2 AND a.run_id=$3 ORDER BY e.revision DESC LIMIT 1`, p.Tenant, p.Namespace, run).Scan(
		&s.business, &s.creator, &s.initiator, &s.release, &s.digest, &s.steps, &s.Revision, &s.State, &s.Position, &s.Reverse, &s.actor)
	if err != nil {
		return s, err
	}
	digest, err := registry.Digest(s.steps)
	if err != nil || digest != s.digest || s.Position < 0 || s.Position >= len(s.steps) || len(s.steps) > 32 {
		return s, ErrEvidence
	}
	return s, nil
}

func (s series) request(ctx context.Context, tx pgx.Tx, p Principal) (effect.Request, error) {
	step := s.steps[s.Position]
	q := effect.Request{Tenant: p.Tenant, Namespace: p.Namespace, Run: s.Run, Release: s.release, Plan: s.digest, Position: s.Position, Reverse: s.Reverse, Action: step.Forward}
	key := func(reverse bool) string {
		k, _ := registry.Digest([]any{"tessora.effect.v1", p.Tenant, p.Namespace, s.business, s.Position, reverse})
		return k
	}
	q.Key = key(s.Reverse)
	if s.Reverse {
		if step.Undo == nil {
			return q, ErrEvidence
		}
		q.Action = *step.Undo
		e := tx.QueryRow(ctx, `SELECT receipt FROM wf.effect_event WHERE tenant=$1 AND ns=$2 AND run_id=$3
    AND operation_key=$4 AND outcome='CONFIRMED'`, p.Tenant, p.Namespace, s.Run, key(false)).Scan(&q.OriginalReceipt)
		if e != nil {
			return q, e
		}
	}
	return q, nil
}

func (db Store) appendEffect(ctx context.Context, tx pgx.Tx, p Principal, s *series, q effect.Request, outcome, state, receipt, ref string) error {
	s.Revision++
	s.State = state
	_, err := tx.Exec(ctx, `INSERT INTO wf.effect_event(tenant,ns,run_id,revision,actor,happened_at,operation_key,provider,outcome,receipt,reference,position,reverse_step,state)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),NULLIF($11,''),$12,$13,$14)`, p.Tenant, p.Namespace, s.Run, s.Revision, p.Actor, db.now(), q.Key, q.Action.Provider, outcome, receipt, ref, s.Position, s.Reverse, state)
	return err
}

// PrepareEffects binds one immutable post-completion plan to a root. The
// workflow result is independent of the subsequent external outcomes.
func (db Store) PrepareEffects(ctx context.Context, p Principal, run string, steps []effect.Step) (EffectStatus, error) {
	var out EffectStatus
	if p.Pool != "" || p.Role != "effect-service" || db.Effects == nil || db.Effects.Authorize == nil {
		return out, ErrDenied
	}
	if len(steps) == 0 || len(steps) > 32 || run == "" {
		return out, kernel.ErrInput
	}
	for _, step := range steps {
		if !step.Forward.Valid() || db.Effects.Providers[step.Forward.Provider] == nil ||
			step.Undo != nil && (!step.Undo.Valid() || db.Effects.Providers[step.Undo.Provider] == nil) {
			return out, kernel.ErrInput
		}
	}
	digest, err := registry.Digest(steps)
	if err != nil {
		return out, err
	}
	err = db.scoped(ctx, p, func(tx pgx.Tx) error {
		if e := db.effectPolicy(ctx, tx, p); e != nil {
			return e
		}
		if e := lockOps(ctx, tx, p, "effect/"+run, true); e != nil {
			return e
		}
		s := series{EffectStatus: EffectStatus{Run: run}, creator: p.Actor, digest: digest, steps: steps}
		e := tx.QueryRow(ctx, `SELECT r.business_key,`+initiatorSQL+`,l.digest
 FROM wf.runs r JOIN wf.history h ON (h.tenant,h.ns,h.run_id)=(r.tenant,r.ns,r.id)
 JOIN wf.releases l ON (l.tenant,l.ns,l.id)=(r.tenant,r.ns,r.release_id)
 WHERE r.tenant=$1 AND r.ns=$2 AND r.id=$3 AND h.sequence=1 AND r.state='COMPLETED'
 AND r.snapshot->>'Status'='COMPLETED' AND r.snapshot->>'Digest'=l.digest AND coalesce(r.snapshot->>'Service','')=''
 AND NOT EXISTS(SELECT FROM wf.children WHERE tenant=$1 AND ns=$2 AND child_id=$3)
 FOR SHARE OF r`, p.Tenant, p.Namespace, run).Scan(&s.business, &s.initiator, &s.release)
		if e != nil {
			return e
		}
		if s.business == "" {
			return ErrEvidence
		}
		q, e := s.request(ctx, tx, p)
		if e != nil {
			return e
		}
		if e = db.Effects.Authorize(ctx, tx, p, q); e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `INSERT INTO wf.effect_series(tenant,ns,run_id,business_key,creator,initiator,release_digest,plan_digest,steps)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, run, s.business, s.creator, s.initiator, s.release, digest, steps)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			old, e := db.loadSeries(ctx, tx, p, run)
			if e == pgx.ErrNoRows {
				return ErrReused
			}
			if e != nil {
				return e
			}
			if old.creator != p.Actor || old.digest != digest {
				return ErrReused
			}
			out = old.EffectStatus
			return nil
		}
		if e = db.appendEffect(ctx, tx, p, &s, q, "PREPARED", "READY", "", ""); e != nil {
			return e
		}
		out = s.EffectStatus
		return nil
	})
	if err != nil {
		return EffectStatus{}, err
	}
	return out, nil
}

// Only a terminal negative fact may start cleanup. Never step over an
// irreversible forward operation or a refused reversal.
func (db Store) settleEffect(ctx context.Context, tx pgx.Tx, p Principal, s *series, q effect.Request, f effect.Fact, ref string) error {
	if !f.Matches(q) {
		return ErrEvidence
	}
	state := "READY"
	switch {
	case s.Reverse && f.Outcome == effect.NotExecuted:
		state = "CORRECTION_REQUIRED"
	case !s.Reverse && f.Outcome == effect.Confirmed:
		if s.Position == len(s.steps)-1 {
			state = "SETTLED"
		} else {
			s.Position++
		}
	case s.Position == 0:
		state = "STOPPED"
		if s.Reverse {
			state = "REVERSED"
		}
	default:
		s.Position--
		s.Reverse = true
		if s.steps[s.Position].Undo == nil {
			state = "CORRECTION_REQUIRED"
		}
	}
	return db.appendEffect(ctx, tx, p, s, q, string(f.Outcome), state, f.Receipt, ref)
}

// AdvanceEffects processes exactly one position at a known revision. Commit
// the ambiguous state before any write. A lost response, process crash or
// failed commit cannot make the reserved operation eligible again.
func (db Store) AdvanceEffects(ctx context.Context, p Principal, run string, revision int64) (EffectStatus, error) {
	var out EffectStatus
	if p.Pool != "" || p.Role != "effect-service" || db.Effects == nil || db.Effects.Authorize == nil {
		return out, ErrDenied
	}
	var reserved effect.Request
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		if e := db.effectPolicy(ctx, tx, p); e != nil {
			return e
		}
		s, e := db.loadSeries(ctx, tx, p, run)
		if e != nil {
			return e
		}
		if s.creator != p.Actor {
			return ErrDenied
		}
		if revision != s.Revision || s.State != "READY" {
			return kernel.ErrConflict
		}
		q, e := s.request(ctx, tx, p)
		if e != nil {
			return e
		}
		provider := db.Effects.Providers[q.Action.Provider]
		if provider == nil {
			return ErrDenied
		}
		if e = db.Effects.Authorize(ctx, tx, p, q); e != nil {
			return e
		}
		if db.now().Unix() >= q.Action.Deadline {
			return db.stopExpired(ctx, tx, p, &s, q, &out)
		}
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if provider.Prepare(c, q) != nil {
			return ErrEvidence
		}
		if e = db.appendEffect(ctx, tx, p, &s, q, "RESERVED", "UNKNOWN_OUTCOME", "", ""); e != nil {
			return e
		}
		reserved = q
		out = s.EffectStatus
		return nil
	})
	if err != nil {
		return EffectStatus{}, err
	}
	if out.State != "UNKNOWN_OUTCOME" {
		return out, nil
	}
	uncertain := out
	sent := false
	err = db.scoped(ctx, p, func(tx pgx.Tx) error {
		if sent {
			return ErrEvidence
		}
		if e := db.effectPolicy(ctx, tx, p); e != nil {
			return e
		}
		s, e := db.loadSeries(ctx, tx, p, run)
		if e != nil {
			return e
		}
		if s.Revision != uncertain.Revision || s.State != "UNKNOWN_OUTCOME" || s.creator != p.Actor {
			return kernel.ErrConflict
		}
		q, e := s.request(ctx, tx, p)
		if e != nil {
			return e
		}
		if q != reserved {
			return ErrEvidence
		}
		if e = db.Effects.Authorize(ctx, tx, p, q); e != nil {
			return e
		}
		remaining := time.Unix(q.Action.Deadline, 0).Sub(db.now())
		if remaining <= 0 {
			return db.stopExpired(ctx, tx, p, &s, q, &out)
		}
		c, cancel := context.WithTimeout(ctx, min(remaining, 5*time.Second))
		defer cancel()
		sent = true
		provider := db.Effects.Providers[q.Action.Provider]
		f, e := provider.Submit(c, q)
		if e != nil || !f.Matches(q) {
			return nil
		}
		observed, e := provider.Lookup(c, q)
		if e != nil || observed != f || c.Err() != nil {
			return nil
		}
		if e = db.settleEffect(ctx, tx, p, &s, q, f, ""); e != nil {
			return e
		}
		out = s.EffectStatus
		return nil
	})
	if err != nil {
		return uncertain, err
	}
	return out, nil
}

func (db Store) stopExpired(ctx context.Context, tx pgx.Tx, p Principal, s *series, q effect.Request, out *EffectStatus) error {
	if err := db.appendEffect(ctx, tx, p, s, q, "EXPIRED", "CORRECTION_REQUIRED", "", ""); err != nil {
		return err
	}
	*out = s.EffectStatus
	return nil
}

// SealEffect closes the reserved key at an authoritative provider after
// operator escalation. No forward grant is needed to prohibit a future
// send. This cannot settle the series or replace signed reconciliation.
func (db Store) SealEffect(ctx context.Context, p Principal, run string, revision int64) (string, error) {
	if p.Role != "effect-service" || p.Pool != "" || db.Effects == nil || db.Effects.Authorize == nil {
		return "", ErrDenied
	}
	var digest string
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		if e := db.effectPolicy(ctx, tx, p); e != nil {
			return e
		}
		s, e := db.loadSeries(ctx, tx, p, run)
		if e != nil {
			return e
		}
		if s.creator != p.Actor || s.actor == p.Actor {
			return ErrDenied
		}
		if s.State != "ESCALATED" || s.Revision != revision {
			return kernel.ErrConflict
		}
		q, e := s.request(ctx, tx, p)
		if e != nil {
			return e
		}
		provider := db.Effects.Providers[q.Action.Provider]
		closer, ok := provider.(effect.Sealer)
		if !ok {
			return ErrDenied
		}
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		fact, e := closer.Seal(c, q)
		if e != nil || !fact.Matches(q) {
			return ErrEvidence
		}
		seen, e := provider.Lookup(c, q)
		if e != nil || seen != fact || c.Err() != nil {
			return ErrEvidence
		}
		digest = fact.EvidenceDigest()
		id := db.ID()
		_, e = tx.Exec(ctx, "INSERT INTO wf.audit VALUES($1,$2,$3,$4,'sealEffect',$5,$6,'allow','effect/close-key',$3,$7,NULL)", p.Tenant, p.Namespace, id, p.Actor, hash(run), digest, db.now())
		return e
	})
	if err != nil {
		return "", err
	}
	return digest, nil
}

// Check the current cursor without accepting a caller-selected next step.
func (db Store) EffectProgress(ctx context.Context, p Principal, run string) (EffectStatus, error) {
	var out EffectStatus
	if p.Role != "effect-service" || p.Pool != "" {
		return out, ErrDenied
	}
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		if e := db.effectPolicy(ctx, tx, p); e != nil {
			return e
		}
		s, e := db.loadSeries(ctx, tx, p, run)
		if e != nil {
			return e
		}
		if s.creator != p.Actor {
			return ErrDenied
		}
		out = s.EffectStatus
		return nil
	})
	return out, err
}
