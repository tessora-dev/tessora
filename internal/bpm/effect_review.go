package bpm

import (
	"context"
	"encoding/json"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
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
func ReviewEffects(ctx context.Context, db store.Store, scope store.Principal, c store.Credentials, key string, cmd EffectCommand) (any, error) {
	raw, err := json.Marshal(cmd)
	if err != nil || key == "" || len(key) > 128 || !registry.Decode("reviewEffects", raw, &EffectCommand{}) {
		return nil, kernel.ErrInput
	}
	return db.Access(ctx, scope, c, "reviewEffects", cmd.Run, func(tx pgx.Tx, i store.Identity) (any, error) {
		p := i.Principal
		operator, reconciler := rules(db).Operator(i.Role), rules(db).reconciler(i.Role)
		if scope.Pool != "" || !operator && !reconciler {
			return nil, store.ErrDenied
		}
		if e := db.EffectPolicy(ctx, tx, p); e != nil {
			return nil, e
		}
		if cmd.Action == "list" {
			return effectList(ctx, tx, p, cmd.After)
		}
		s, e := db.LoadSeries(ctx, tx, p, cmd.Run)
		if e != nil {
			return nil, e
		}
		if i.Actor == s.Initiator() || i.Actor == s.Creator() {
			return nil, store.ErrDenied
		}
		if cmd.Action == "inspect" {
			return s.EffectStatus, nil
		}
		if cmd.Action == "escalate" && !operator || cmd.Action != "escalate" && !reconciler {
			return nil, store.ErrDenied
		}
		if !db.Clock().Before(i.Expiry()) {
			return nil, store.ErrUnauthenticated
		}
		src, _ := registry.Digest([]string{"reviewEffects", i.Actor, cmd.Run})
		digest, _ := registry.Digest(cmd)
		var previous string
		var result json.RawMessage
		if cmd.Action != "observe" {
			err := tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", p.Tenant, p.Namespace, src, key).Scan(&previous, &result)
			if err == nil {
				if previous != digest {
					return nil, store.ErrReused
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
			if e = refer(ctx, db, tx, p, s.Run, s.Revision, cmd.Reference, "EFFECT_REVIEW"); e != nil {
				return nil, e
			}
			if s.State == "UNKNOWN_OUTCOME" {
				q, e := s.Request(ctx, tx, p)
				if e != nil {
					return nil, e
				}
				if e = db.AppendEffect(ctx, tx, p, &s, q, "REFERRED", "ESCALATED", "", ""); e != nil {
					return nil, e
				}
			}
		case "observe", "reconcile":
			if s.State != "ESCALATED" {
				return nil, kernel.ErrConflict
			}
			if s.Actor() == p.Actor || db.Effects == nil {
				return nil, store.ErrDenied
			}
			q, e := s.Request(ctx, tx, p)
			if e != nil {
				return nil, e
			}
			provider := db.Effects.Providers[q.Action.Provider]
			if provider == nil {
				return nil, store.ErrDenied
			}
			lookup, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			f, e := provider.Lookup(lookup, q)
			if e != nil || lookup.Err() != nil || !f.Matches(q) {
				return nil, store.ErrEvidence
			}
			evidence := f.EvidenceDigest()
			now := db.Clock().Unix()
			if cmd.Expires <= now || cmd.Expires > now+86400 {
				return nil, kernel.ErrConflict
			}
			if err := recordMatches(ctx, tx, p, s.Run, cmd.Reference, evidence); err != nil {
				return nil, err
			}
			proof, _ := json.Marshal(store.Object{"protocol": "tessora.effect.observation.v1", "keyId": store.Hash(db.ReconciliationKey), "tenant": p.Tenant, "namespace": p.Namespace, "run": s.Run, "revision": s.Revision, "operation": q.Key, "provider": q.Action.Provider, "evidence": evidence, "reference": cmd.Reference, "outcome": f.Outcome, "actor": p.Actor, "memberRevision": i.Revision(), "expires": cmd.Expires})
			if !db.Clock().Before(i.Expiry()) {
				return nil, store.ErrUnauthenticated
			}
			if cmd.Action == "observe" {
				return store.Object{"statement": string(proof)}, nil
			}
			if !verifyStatement(db, string(proof), cmd.Signature) || db.Clock().Unix() >= cmd.Expires {
				return nil, store.ErrDenied
			}
			if e = db.SettleEffect(ctx, tx, p, &s, q, f, cmd.Reference); e != nil {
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

func refer(ctx context.Context, db store.Store, tx pgx.Tx, p store.Principal, run string, revision int64, ref, kind string) error {
	tag, err := tx.Exec(ctx, `INSERT INTO wf.workflow_referral(tenant,ns,run_id,revision,actor,reference,referred_at)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, run, revision, p.Actor, ref, db.Clock())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return kernel.ErrConflict
	}
	id := db.ID()
	_, err = tx.Exec(ctx, "INSERT INTO wf.outbox(tenant,ns,id,subject,envelope) VALUES($1,$2,$3,$4,$5)", p.Tenant, p.Namespace, id, "notify.v1."+p.Tenant+".human", store.Object{"id": id, "kind": kind, "run": run, "namespace": p.Namespace, "revision": revision})
	return err
}

func effectList(ctx context.Context, tx pgx.Tx, p store.Principal, after string) (store.Object, error) {
	rows, err := tx.Query(ctx, `SELECT a.run_id,e.revision,e.state,e.position,e.reverse_step FROM wf.effect_series a
 CROSS JOIN LATERAL (SELECT revision,state,position,reverse_step FROM wf.effect_event
 WHERE tenant=a.tenant AND ns=a.ns AND run_id=a.run_id ORDER BY revision DESC LIMIT 1) e
 WHERE a.tenant=$1 AND a.ns=$2 AND a.run_id>$3 AND a.initiator<>$4 AND a.creator<>$4
 AND e.state IN ('ESCALATED','UNKNOWN_OUTCOME','CORRECTION_REQUIRED') ORDER BY a.run_id LIMIT 51`, p.Tenant, p.Namespace, after, p.Actor)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[store.EffectStatus])
	if err != nil {
		return nil, err
	}
	out := store.Object{"items": items}
	if len(items) > 50 {
		out["after"] = items[49].Run
		out["items"] = items[:50]
	}
	return out, nil
}
