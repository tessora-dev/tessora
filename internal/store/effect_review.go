package store

import (
	"context"
	"encoding/json"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"github.com/jackc/pgx/v5"
)

type EffectCommand struct {
	Action    string `json:"action"`
	Run       string `json:"run,omitempty"`
	After     string `json:"after,omitempty"`
	Revision  int64  `json:"revision,omitempty"`
	Reference string `json:"reference,omitempty"`
	Expires   int64  `json:"expires,omitempty"`
	Signature string `json:"signature,omitempty"`
}

// ReviewEffects has no submit path. One operator escalates and a distinct
// reconciler can import only a matching, registered and signed observation.
func (db Store) ReviewEffects(ctx context.Context, scope Principal, c Credentials, key string, cmd EffectCommand) (any, error) {
	raw, err := json.Marshal(cmd)
	if err != nil || key == "" || len(key) > 128 || !registry.Decode("reviewEffects", raw, &EffectCommand{}) {
		return nil, kernel.ErrInput
	}
	return db.access(ctx, scope, c, "reviewEffects", cmd.Run, func(tx pgx.Tx, i identity) (any, error) {
		p := i.Principal
		if scope.Pool != "" || (i.Role != "workflow-operator" && i.Role != "effect-reconciler") {
			return nil, ErrDenied
		}
		if e := db.effectPolicy(ctx, tx, p); e != nil {
			return nil, e
		}
		if cmd.Action == "list" {
			return effectList(ctx, tx, p, cmd.After)
		}
		s, e := db.loadSeries(ctx, tx, p, cmd.Run)
		if e != nil {
			return nil, e
		}
		if i.Actor == s.initiator || i.Actor == s.creator {
			return nil, ErrDenied
		}
		if cmd.Action == "inspect" {
			return s.EffectStatus, nil
		}
		if cmd.Action == "escalate" && i.Role != "workflow-operator" || cmd.Action != "escalate" && i.Role != "effect-reconciler" {
			return nil, ErrDenied
		}
		if !db.now().Before(i.expiry) {
			return nil, ErrUnauthenticated
		}
		src, _ := registry.Digest([]string{"reviewEffects", i.Actor, cmd.Run})
		digest, _ := registry.Digest(cmd)
		var previous string
		var result json.RawMessage
		if cmd.Action != "observe" {
			err := tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", p.Tenant, p.Namespace, src, key).Scan(&previous, &result)
			if err == nil {
				if previous != digest {
					return nil, ErrReused
				}
				return result, nil
			}
			if err != pgx.ErrNoRows {
				return nil, err
			}
		}
		if cmd.Revision != s.Revision {
			return nil, kernel.ErrConflict
		}
		switch cmd.Action {
		case "escalate":
			if s.State != "UNKNOWN_OUTCOME" && s.State != "CORRECTION_REQUIRED" {
				return nil, kernel.ErrConflict
			}
			if e = db.refer(ctx, tx, p, s.Run, s.Revision, cmd.Reference, "EFFECT_REVIEW"); e != nil {
				return nil, e
			}
			if s.State == "UNKNOWN_OUTCOME" {
				q, e := s.request(ctx, tx, p)
				if e != nil {
					return nil, e
				}
				if e = db.appendEffect(ctx, tx, p, &s, q, "REFERRED", "ESCALATED", "", ""); e != nil {
					return nil, e
				}
			}
		case "observe", "reconcile":
			if s.State != "ESCALATED" {
				return nil, kernel.ErrConflict
			}
			if s.actor == p.Actor || db.Effects == nil {
				return nil, ErrDenied
			}
			q, e := s.request(ctx, tx, p)
			if e != nil {
				return nil, e
			}
			provider := db.Effects.Providers[q.Action.Provider]
			if provider == nil {
				return nil, ErrDenied
			}
			lookup, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			f, e := provider.Lookup(lookup, q)
			if e != nil || lookup.Err() != nil || !f.Matches(q) {
				return nil, ErrEvidence
			}
			evidence := f.EvidenceDigest()
			now := db.now().Unix()
			if cmd.Expires <= now || cmd.Expires > now+86400 {
				return nil, kernel.ErrConflict
			}
			if err := recordMatches(ctx, tx, p, s.Run, cmd.Reference, evidence); err != nil {
				return nil, err
			}
			proof, _ := json.Marshal(Object{"protocol": "tessora.effect.observation.v1", "keyId": hash(db.ReconciliationKey), "tenant": p.Tenant, "namespace": p.Namespace, "run": s.Run, "revision": s.Revision, "operation": q.Key, "provider": q.Action.Provider, "evidence": evidence, "reference": cmd.Reference, "outcome": f.Outcome, "actor": p.Actor, "memberRevision": i.revision, "expires": cmd.Expires})
			if !db.now().Before(i.expiry) {
				return nil, ErrUnauthenticated
			}
			if cmd.Action == "observe" {
				return Object{"statement": string(proof)}, nil
			}
			if !db.verifyStatement(string(proof), cmd.Signature) || db.now().Unix() >= cmd.Expires {
				return nil, ErrDenied
			}
			if e = db.settleEffect(ctx, tx, p, &s, q, f, cmd.Reference); e != nil {
				return nil, e
			}
			if _, e = tx.Exec(ctx, `INSERT INTO wf.effect_attestation(tenant,ns,run_id,revision,statement,signature) VALUES($1,$2,$3,$4,$5,$6)`, p.Tenant, p.Namespace, s.Run, s.Revision, string(proof), cmd.Signature); e != nil {
				return nil, e
			}
		default:
			return nil, kernel.ErrInput
		}
		_, e = tx.Exec(ctx, "INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,$6)", p.Tenant, p.Namespace, src, key, digest, s.EffectStatus)
		return s.EffectStatus, e
	})
}

func (db Store) refer(ctx context.Context, tx pgx.Tx, p Principal, run string, revision int64, ref, kind string) error {
	tag, err := tx.Exec(ctx, `INSERT INTO wf.workflow_referral(tenant,ns,run_id,revision,actor,reference,referred_at)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, run, revision, p.Actor, ref, db.now())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return kernel.ErrConflict
	}
	id := db.ID()
	_, err = tx.Exec(ctx, "INSERT INTO wf.outbox(tenant,ns,id,subject,envelope) VALUES($1,$2,$3,$4,$5)", p.Tenant, p.Namespace, id, "notify.v1."+p.Tenant+".human", Object{"id": id, "kind": kind, "run": run, "namespace": p.Namespace, "revision": revision})
	return err
}

func effectList(ctx context.Context, tx pgx.Tx, p Principal, after string) (Object, error) {
	rows, err := tx.Query(ctx, `SELECT a.run_id,e.revision,e.state,e.position,e.reverse_step FROM wf.effect_series a
 CROSS JOIN LATERAL (SELECT revision,state,position,reverse_step FROM wf.effect_event
 WHERE tenant=a.tenant AND ns=a.ns AND run_id=a.run_id ORDER BY revision DESC LIMIT 1) e
 WHERE a.tenant=$1 AND a.ns=$2 AND a.run_id>$3 AND a.initiator<>$4 AND a.creator<>$4
 AND e.state IN ('ESCALATED','UNKNOWN_OUTCOME','CORRECTION_REQUIRED') ORDER BY a.run_id LIMIT 51`, p.Tenant, p.Namespace, after, p.Actor)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[EffectStatus])
	if err != nil {
		return nil, err
	}
	out := Object{"items": items}
	if len(items) > 50 {
		out["after"] = items[49].Run
		out["items"] = items[:50]
	}
	return out, nil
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
