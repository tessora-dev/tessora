// Package store serializes transitions under a PostgreSQL execution lock.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/tessora/internal/blob"
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/policy"
	"example.com/tessora/internal/registry"
)

type Object = map[string]any
type Principal = policy.Principal
type Store struct {
	permitMaintenance bool
	Pack              *domainpack.Pack
	PackCatalog       *domainpack.Catalog
	Agents            bool
	WorkflowRecovery  bool
	ContinueAfter     int
	AutoMixed         bool
	ReconciliationKey string
	WorkflowVersions  bool
	// PoolLimits holds the pools whose lease, task time or slots depart
	// from the defaults. See ParsePoolLimits.
	PoolLimits  map[string]PoolLimits
	Pool        *pgxpool.Pool
	ID          func() string
	Now         func() time.Time
	Objects     *blob.Bucket
	Application EffectApplication
	Routes      RouteApplication
	Effects     *EffectRuntime
	// Operations holds the API operations that a module serves, by name.
	// The binary sets it. See module.go.
	Operations map[string]Operation
	// Waits holds the handler of each kind of node that a module serves.
	Waits map[string]WaitHandler
	// Cases is the module that owns cases and their documents, or nil.
	Cases CaseHandler
	// Incidents says who recovers a run and what one operator may do alone
	// to an incident. Operators{} when nil.
	Incidents IncidentPolicy
}

var (
	ErrHidden = errors.New("HIDDEN_RESOURCE")
	ErrDenied = errors.New("ACCESS_DENIED")
	ErrReused = errors.New("KEY_REUSED")
	ErrStale  = errors.New("STALE_LEASE")
	ErrLimit  = errors.New("LIMIT_EXCEEDED")
)

type Release struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
}
type Run struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Revision int    `json:"revision"`
}

func (db Store) scoped(ctx context.Context, p Principal, fn func(pgx.Tx) error) error {
	return db.transaction(ctx, p, func(tx pgx.Tx) error {
		if err := admit(ctx, tx, p); err != nil {
			return err
		}
		return fn(tx)
	})
}

// transaction applies RLS. Normal operations must use scoped, which also
// serializes them against a regional recovery fence.
func (db Store) transaction(ctx context.Context, p Principal, fn func(pgx.Tx) error) error {
	return db.packTransaction(ctx, p, false, fn)
}

func (db Store) packTransaction(ctx context.Context, p Principal, adopting bool, fn func(pgx.Tx) error) error {
	if !p.Valid() {
		return ErrDenied
	}
	var err error
	for range 3 {
		err = pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SELECT set_config('wf.tenant',$1,true),set_config('wf.ns',$2,true)", p.Tenant, p.Namespace); err != nil {
				return err
			}
			if err := lockOps(ctx, tx, p, "pack-reader", adopting); err != nil {
				return err
			}
			if err := db.checkPackPermit(ctx, tx, p); err != nil {
				return err
			}
			if !adopting {
				if err := db.checkReader(ctx, tx, p); err != nil {
					return err
				}
			}
			return fn(tx)
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || (pg.Code != "40001" && pg.Code != "40P01") {
			break
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrHidden
	}
	return err
}

// Reserve a command identity before locking the aggregate. The unique key
// makes a concurrent retry wait for the original transaction's disposition.
func command[T any](ctx context.Context, db Store, p Principal, op, target, key string, body any, fn func(pgx.Tx) (T, error)) (T, error) {
	var out T
	if key == "" {
		return out, kernel.ErrInput
	}
	source, _ := registry.Digest([]string{p.Actor, p.Pool, op, target})
	digest, err := registry.Digest(body)
	if err != nil {
		return out, kernel.ErrInput
	}
	var disposition error
	err = db.scoped(ctx, p, func(tx pgx.Tx) error {
		disposition = nil
		tag, err := tx.Exec(ctx, `INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,'{}') ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, source, key, digest)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var prior string
			var raw []byte
			err = tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", p.Tenant, p.Namespace, source, key).Scan(&prior, &raw)
			if err != nil {
				return err
			}
			if prior != digest {
				disposition = ErrReused
				_, err = tx.Exec(ctx, "INSERT INTO wf.quarantine(tenant,ns,source,id,digest) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", p.Tenant, p.Namespace, source, key, digest)
				return err
			}
			var receipt struct {
				Value T
				Stale bool
			}
			if err = json.Unmarshal(raw, &receipt); err != nil {
				return err
			}
			out = receipt.Value
			if receipt.Stale {
				disposition = ErrStale
			}
			return nil
		}
		out, err = fn(tx)
		if errors.Is(err, ErrStale) {
			disposition = err
		} else if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE wf.inbox SET disposition=$5 WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", p.Tenant, p.Namespace, source, key, Object{"Value": out, "Stale": disposition != nil})
		return err
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return out, disposition
}

func (db Store) Publish(ctx context.Context, p Principal, key string, src []byte, lock string) (Release, error) {
	if p.Pool != "" || p.Role != "" {
		return Release{}, ErrDenied
	}
	plan, err := db.Pack.Compile(src)
	if err != nil {
		return Release{}, err
	}
	if plan.Namespace() != p.Namespace {
		return Release{}, ErrHidden
	}
	if plan.LockDigest() != lock {
		return Release{}, kernel.ErrInput
	}
	return command(ctx, db, p, "publish", "", key, []any{db.Pack.ID(), db.Pack.Studio().Version, plan.Digest()}, func(tx pgx.Tx) (Release, error) {
		if err := db.admitTree(ctx, tx, p, plan); err != nil {
			return Release{}, err
		}
		r := Release{db.ID(), plan.Digest()}
		_, err := tx.Exec(ctx, "INSERT INTO wf.releases VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING", p.Tenant, p.Namespace, r.ID, r.Digest, plan.Graph(), plan.Lock())
		if err == nil {
			err = tx.QueryRow(ctx, "SELECT id FROM wf.releases WHERE tenant=$1 AND ns=$2 AND digest=$3", p.Tenant, p.Namespace, r.Digest).Scan(&r.ID)
		}
		return r, err
	})
}

func (db Store) loadPlan(ctx context.Context, tx pgx.Tx, p Principal, id string) (*compiler.Plan, error) {
	plan, err := db.readPlan(ctx, tx, p, id, "")
	if errors.Is(err, errReaderMissing) || errors.Is(err, errBrokenPin) {
		return nil, kernel.ErrConflict
	}
	return plan, err
}

var errBrokenPin = errors.New("PINNED_PLAN_UNAVAILABLE")
var errReaderMissing = errors.New("PINNED_READER_REQUIRED")

// A local compiler error alone cannot establish corruption. Compare the
// stored graph and lock against their original digest without a compiler.
func (db Store) readPlan(ctx context.Context, tx pgx.Tx, p Principal, id, expected string) (*compiler.Plan, error) {
	var graph, lock json.RawMessage
	var digest string
	if err := tx.QueryRow(ctx, "SELECT graph,lockfile,digest FROM wf.releases WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, id).Scan(&graph, &lock, &digest); err != nil {
		return nil, err
	}
	actual, err := registry.Digest(Object{"graph": graph, "lock": lock})
	if err != nil {
		return nil, err
	}
	if actual != digest || (expected != "" && expected != digest) {
		return nil, errBrokenPin
	}
	plan, err := db.Pack.Compile(graph)
	if err != nil || plan.Digest() != digest || plan.Namespace() != p.Namespace {
		return nil, errReaderMissing
	}
	return plan, nil
}

func (db Store) Start(ctx context.Context, p Principal, key, release, business string, input Object) (Run, error) {
	if p.Pool != "" {
		return Run{}, ErrDenied
	}
	if business == "" {
		return Run{}, kernel.ErrInput
	}
	return command(ctx, db, p, "start", "", key, []any{db.Pack.ID(), db.Pack.Studio().Version, release, business, input}, func(tx pgx.Tx) (Run, error) {
		return db.startTx(ctx, tx, p, release, business, input, nil)
	})
}

func (db Store) startTx(ctx context.Context, tx pgx.Tx, p Principal, release, business string, input Object, rule *Trigger) (Run, error) {
	if err := activeRelease(ctx, tx, p, release); err != nil {
		return Run{}, err
	}
	plan, err := db.loadPlan(ctx, tx, p, release)
	if err != nil {
		return Run{}, err
	}
	if _, bound := input["caseId"]; rule != nil && bound && !rule.Case {
		return Run{}, kernel.ErrInput
	}
	if err := db.admitGraphs(ctx, tx, p, plan, rule); err != nil {
		return Run{}, err
	}
	if plan.Extended() {
		// Only the active owner can start a run linked to a case. The
		// snapshot retains the revision even if a document changes later.
		raw, e := json.Marshal(input)
		if e != nil || len(raw) > 64<<10 {
			return Run{}, kernel.ErrInput
		}
		var normalized Object
		if json.Unmarshal(raw, &normalized) != nil {
			return Run{}, kernel.ErrInput
		}
		input = normalized
		if id, ok := input["caseId"]; ok {
			if _, ok = id.(string); !ok {
				return Run{}, kernel.ErrInput
			}
			var revision int64
			if err = tx.QueryRow(ctx, "SELECT revision FROM wf.case_record WHERE tenant=$1 AND ns=$2 AND id=$3 AND owner_id=$4 AND status='ACTIVE' FOR SHARE", p.Tenant, p.Namespace, id, p.Actor).Scan(&revision); err != nil {
				return Run{}, err
			}
			if input["revision"] != float64(revision) {
				return Run{}, kernel.ErrConflict
			}
		}
	}
	var now time.Time
	if err = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
		return Run{}, err
	}
	runID := db.ID()
	s, err := (kernel.Reducer{Plan: plan, Now: now, ID: db.ID}).StartExecution(input, runID)
	if err != nil {
		return Run{}, err
	}
	input = s.Input
	run := Run{runID, s.Status, 1}
	_, err = tx.Exec(ctx, "INSERT INTO wf.runs(tenant,ns,id,release_id,business_key,input,state,snapshot) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", p.Tenant, p.Namespace, run.ID, release, business, input, s.Status, s)
	if err != nil {
		return Run{}, err
	}
	if err = indexRoot(ctx, tx, p, run.ID); err != nil {
		return Run{}, err
	}
	if err = pinInputs(ctx, tx, p, plan, run.ID, "", p.Actor, input); err != nil {
		return Run{}, err
	}
	if len(s.Opened) > 0 {
		s, err = db.transition(ctx, tx, p, run.ID, plan).enter(s)
		if err != nil {
			return Run{}, err
		}
		run.Status = s.Status
		_, err = tx.Exec(ctx, "UPDATE wf.runs SET state=$4,snapshot=$5 WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, run.ID, s.Status, s)
		if err != nil {
			return Run{}, err
		}
	}
	return run, db.persist(ctx, tx, p, run.ID, kernel.State{}, s)
}

func (db Store) Get(ctx context.Context, p Principal, id string) (Run, error) {
	db.permitMaintenance = p.Pool == ""
	if p.Pool != "" {
		return Run{}, ErrDenied
	}
	r := Run{ID: id}
	err := db.transaction(ctx, p, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT state,revision FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, id).Scan(&r.Status, &r.Revision)
	})
	return r, err
}

func (db Store) History(ctx context.Context, p Principal, id string) ([]kernel.Event, error) {
	if p.Pool != "" {
		return nil, ErrDenied
	}
	var events []kernel.Event
	err := db.transaction(ctx, p, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT id,event_type,sequence,payload FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3 ORDER BY sequence", p.Tenant, p.Namespace, id)
		if err != nil {
			return err
		}
		events, err = pgx.CollectRows(rows, pgx.RowToStructByPos[kernel.Event])
		if err == nil && len(events) == 0 {
			return ErrHidden
		}
		return err
	})
	return events, err
}
