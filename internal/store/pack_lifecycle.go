package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"github.com/jackc/pgx/v5"
)

type PackCommand struct {
	Action, Target, Pin string
	Revision            int64
}
type packState struct {
	Revision   int64     `json:"revision"`
	Active     string    `json:"active"`
	Pin        string    `json:"pin"`
	Pending    string    `json:"pending"`
	PendingPin string    `json:"pendingPin"`
	Action     string    `json:"action"`
	Actor      string    `json:"actor"`
	Changed    time.Time `json:"changedAt"`
}

func currentPack(ctx context.Context, tx pgx.Tx, p Principal) (packState, error) {
	var s packState
	err := tx.QueryRow(ctx, `SELECT revision,active,pin,pending,pending_pin,action,actor,changed_at
 FROM wf.pack_event WHERE tenant=$1 AND ns=$2 ORDER BY revision DESC LIMIT 1`, p.Tenant, p.Namespace).Scan(&s.Revision, &s.Active, &s.Pin, &s.Pending, &s.PendingPin, &s.Action, &s.Actor, &s.Changed)
	return s, err
}
func (db Store) recordPack(ctx context.Context, tx pgx.Tx, p Principal, s packState, action string) error {
	_, err := tx.Exec(ctx, `INSERT INTO wf.pack_event(tenant,ns,revision,active,pin,pending,pending_pin,action,actor,changed_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, p.Tenant, p.Namespace, s.Revision+1, s.Active, s.Pin, s.Pending, s.PendingPin, action, p.Actor, db.now())
	return err
}

// Even an unmanaged scheduler must stand down once a namespace is managed.
func (db Store) checkReader(ctx context.Context, tx pgx.Tx, p Principal) error {
	s, err := currentPack(ctx, tx, p)
	if err == pgx.ErrNoRows {
		if db.PackCatalog == nil {
			return nil
		}
		return kernel.ErrConflict
	}
	if err != nil {
		return err
	}
	if db.PackCatalog == nil || db.Pack.Selector() != s.Active || db.Pack.Manifest().Digest != s.Pin {
		return kernel.ErrConflict
	}
	return nil
}

var ErrReadOnly = errors.New("READ_ONLY_DATABASE")

// CheckPack guards readiness and pre-pull admission. Connections can become
// read-only after acquisition. Test the same scoped transaction as the reader.
func (db Store) CheckPack(ctx context.Context, p Principal) error {
	return db.transaction(ctx, p, func(tx pgx.Tx) error {
		var writable bool
		if err := tx.QueryRow(ctx, "SELECT NOT pg_is_in_recovery() AND NOT current_setting('transaction_read_only')::boolean").Scan(&writable); err != nil {
			return err
		}
		if !writable {
			return ErrReadOnly
		}
		return admit(ctx, tx, p)
	})
}

type packReport struct {
	Checked     int `json:"checked"`
	Broken      int `json:"broken"`
	Unsupported int `json:"unsupported"`
}

// Only terminal runs of retired releases can be excluded. In particular,
// INCIDENT and unknown states still need their pinned reader.
func (db Store) inspectPack(ctx context.Context, tx pgx.Tx, p Principal, target *domainpack.Pack) (packReport, error) {
	var r packReport
	rows, err := tx.Query(ctx, `WITH RECURSIVE required(id,lockfile) AS (
 SELECT id,lockfile FROM wf.releases a WHERE tenant=$1 AND ns=$2 AND (
 NOT EXISTS(SELECT FROM wf.retirement b WHERE b.tenant=a.tenant AND b.ns=a.ns AND b.release_id=a.id)
 OR EXISTS(SELECT FROM wf.runs x WHERE x.tenant=a.tenant AND x.ns=a.ns AND x.release_id=a.id
 AND x.state NOT IN ('COMPLETED','REJECTED','CANCELLED','FAILED','CONTINUED')))
 UNION
 SELECT child.id,child.lockfile FROM required parent
 JOIN wf.releases child ON child.tenant=$1 AND child.ns=$2
 AND parent.lockfile->>('release:'||child.digest)=child.digest)
 SELECT r.graph,r.lockfile,r.digest FROM required dep JOIN wf.releases r ON r.tenant=$1 AND r.ns=$2 AND r.id=dep.id`, p.Tenant, p.Namespace)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var graph, lock json.RawMessage
		var digest string
		if err := rows.Scan(&graph, &lock, &digest); err != nil {
			return r, err
		}
		r.Checked++
		var header struct{ Kind string }
		if json.Unmarshal(graph, &header) == nil && header.Kind == "NativeService" {
			// Service tasks use a graph-only digest and a private application
			// lock. A generic workflow compiler cannot attest to either binding.
			reader, ok := db.Application.(interface {
				ValidNativeRelease(*domainpack.Pack, string, []byte, []byte, string) bool
			})
			if !ok || !reader.ValidNativeRelease(target, p.Namespace, graph, lock, digest) {
				r.Unsupported++
			}
			continue
		}
		if pin, e := registry.Digest(Object{"graph": graph, "lock": lock}); e != nil || pin != digest {
			r.Broken++
			continue
		}
		if plan, e := target.Compile(graph); e != nil || plan.Namespace() != p.Namespace || plan.Digest() != digest {
			r.Unsupported++
		}
	}
	return r, rows.Err()
}

// AdoptPack is a host startup operation, never a browser command. Hold the
// exclusive reader lock through validation and commit. A staged preview may
// have gone stale as new releases were published.
func (db Store) AdoptPack(ctx context.Context, p Principal) error {
	if db.PackCatalog == nil || db.Pack == nil {
		return ErrDenied
	}
	m := db.Pack.Manifest()
	target, err := db.PackCatalog.Load(m.Selector)
	if err != nil || m.Digest == "" || target.Manifest().Digest != m.Digest {
		return kernel.ErrConflict
	}
	return db.packTransaction(ctx, p, true, func(tx pgx.Tx) error {
		if err := admit(ctx, tx, p); err != nil {
			return err
		}
		if db.Pack.Permit().Digest != "" {
			var unsafe bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.effects WHERE tenant=$1 AND ns=$2) OR EXISTS(SELECT FROM wf.effect_series WHERE tenant=$1 AND ns=$2)", p.Tenant, p.Namespace).Scan(&unsafe); err != nil {
				return err
			}
			if unsafe {
				return ErrDenied
			}
		}
		s, e := currentPack(ctx, tx, p)
		action := "adopt"
		if e == nil {
			if s.Active == m.Selector && s.Pin == m.Digest {
				action = ""
			} else {
				old, err := db.PackCatalog.Load(s.Active)
				if err != nil || old.ID() != target.ID() || old.Manifest().Digest != s.Pin || s.Pending != m.Selector || s.PendingPin != m.Digest {
					return kernel.ErrConflict
				}
				action = "activate"
			}
		} else if e != pgx.ErrNoRows {
			return e
		}
		report, e := db.inspectPack(ctx, tx, p, target)
		if e != nil {
			return e
		}
		if report.Broken+report.Unsupported != 0 {
			return kernel.ErrConflict
		}
		if action == "" {
			return nil
		}
		s.Active, s.Pin, s.Pending, s.PendingPin = m.Selector, m.Digest, "", ""
		return db.recordPack(ctx, tx, p, s, action)
	})
}

func (db Store) ManagePacks(ctx context.Context, p Principal, c Credentials, key string, cmd PackCommand) (any, error) {
	if db.PackCatalog == nil {
		return nil, ErrHidden
	}
	return db.access(ctx, p, c, "managePacks", "", func(tx pgx.Tx, i identity) (any, error) {
		if !i.allows("package", "manage") || !i.allows("draft", "edit") {
			return nil, ErrDenied
		}
		if key == "" {
			return nil, kernel.ErrInput
		}
		p := i.Principal
		if err := lockOps(ctx, tx, p, "pack-change", true); err != nil {
			return nil, err
		}
		s, err := currentPack(ctx, tx, p)
		if err != nil {
			return nil, err
		}
		if cmd.Action == "status" {
			return Object{"state": s, "editions": db.PackCatalog.Editions(db.Pack.ID())}, nil
		}
		src, _ := registry.Digest([]string{"managePacks", p.Actor})
		digest, err := registry.Digest(cmd)
		if err != nil {
			return nil, kernel.ErrInput
		}
		var previous string
		var raw json.RawMessage
		err = tx.QueryRow(ctx, `SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4`, p.Tenant, p.Namespace, src, key).Scan(&previous, &raw)
		if err == nil {
			if previous != digest {
				return nil, ErrReused
			}
			return raw, nil
		}
		if err != pgx.ErrNoRows {
			return nil, err
		}
		if cmd.Revision != s.Revision {
			return nil, kernel.ErrConflict
		}
		switch cmd.Action {
		case "cancel":
			if s.Pending == "" {
				return nil, kernel.ErrConflict
			}
			s.Pending, s.PendingPin = "", ""
		case "preview", "stage":
			target, e := db.PackCatalog.Load(cmd.Target)
			if e != nil || target == nil || target.ID() != db.Pack.ID() || target.Selector() != cmd.Target {
				return nil, ErrHidden
			}
			if cmd.Pin != target.Manifest().Digest || cmd.Target == s.Active {
				return nil, kernel.ErrConflict
			}
			report, e := db.inspectPack(ctx, tx, p, target)
			if e != nil {
				return nil, e
			}
			if cmd.Action == "preview" {
				return report, nil
			}
			if s.Pending != "" || report.Broken+report.Unsupported != 0 {
				return nil, kernel.ErrConflict
			}
			s.Pending, s.PendingPin = cmd.Target, cmd.Pin
		default:
			return nil, kernel.ErrInput
		}
		if err := db.recordPack(ctx, tx, p, s, cmd.Action); err != nil {
			return nil, err
		}
		out := Object{"revision": s.Revision + 1, "action": cmd.Action}
		_, err = tx.Exec(ctx, `INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,$6)`, p.Tenant, p.Namespace, src, key, digest, out)
		return out, err
	})
}
