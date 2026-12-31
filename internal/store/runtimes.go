package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

// RuntimeCommand is one request on the runtimes route of the operator
// listener.
type RuntimeCommand struct {
	Action   string `json:"action"`
	Pool     string `json:"pool"`
	Instance string `json:"instance,omitempty"`
	Slots    int    `json:"slots,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// RuntimeView is one open session as an operator sees it.
type RuntimeView struct {
	Instance   string    `json:"instance"`
	Session    string    `json:"session"`
	Mode       string    `json:"mode"`
	Version    string    `json:"version"`
	Desired    Desired   `json:"desired"`
	Observed   string    `json:"observed"`
	InHand     int       `json:"inHand"`
	Registered time.Time `json:"registeredAt"`
	Seen       time.Time `json:"seenAt"`
	// DrainCutoff is when a draining session closes.
	DrainCutoff *time.Time `json:"drainCutoff,omitempty"`
	// Report is the last report as the Runtime sent it. It has no authority.
	Report json.RawMessage `json:"report,omitempty"`
}

// runtimeListLimit is the most sessions one list returns.
const runtimeListLimit = 1000

// ManageRuntimes serves the runtimes route: a member with the role
// workflow-operator pauses, resumes, drains or disables a pool or one
// instance of it, sets the pool's slot limit, or lists its open sessions. A
// change is stored under the member's own identity with the pool's next
// generation. Repeating key returns the first answer. The caller publishes
// the hint.
func (db Store) ManageRuntimes(ctx context.Context, scope Principal, c Credentials, key string, cmd RuntimeCommand) (any, error) {
	raw, err := json.Marshal(cmd)
	if err != nil || key == "" || len(key) > 128 || !registry.Decode("manageRuntimes", raw, &RuntimeCommand{}) {
		return nil, kernel.ErrInput
	}
	return db.access(ctx, scope, c, "manageRuntimes", cmd.Pool, func(tx pgx.Tx, i identity) (any, error) {
		p := i.Principal
		if scope.Pool != "" || p.Pool != "" || i.Role != "workflow-operator" {
			return nil, ErrDenied
		}
		if !slices.Contains(db.Pack.Pools(), cmd.Pool) {
			return nil, ErrHidden
		}
		if cmd.Action == "list" {
			views, err := runtimeList(ctx, tx, p, cmd.Pool)
			if err != nil {
				return nil, err
			}
			if !db.now().Before(i.expiry) {
				return nil, ErrUnauthenticated
			}
			return Object{"pool": cmd.Pool, "runtimes": views}, nil
		}
		// The pool's lock orders a repeat after the request it repeats.
		if err := lockOps(ctx, tx, p, "runtime/"+cmd.Pool, true); err != nil {
			return nil, err
		}
		src, _ := registry.Digest([]string{"manageRuntimes", p.Actor, cmd.Pool})
		digest, err := registry.Digest(cmd)
		if err != nil {
			return nil, kernel.ErrInput
		}
		var previous string
		var result json.RawMessage
		err = tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", p.Tenant, p.Namespace, src, key).Scan(&previous, &result)
		if err == nil {
			if digest != previous {
				return nil, ErrReused
			}
			return result, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		change := RuntimeChange{Pool: cmd.Pool, Instance: cmd.Instance, Slots: cmd.Slots, Reason: cmd.Reason}
		switch cmd.Action {
		case "pause":
			change.State = "PAUSED"
		case "resume":
			change.State = "ACTIVE"
		case "disable":
			change.State = "DISABLED"
		case "drain":
			change.State = "DRAINING"
		case "slots":
			// The limit is a setting of the pool. Its state stays as it is.
			change.State = "ACTIVE"
			err = tx.QueryRow(ctx, "SELECT state FROM wf.runtime_desired WHERE tenant=$1 AND ns=$2 AND pool=$3 AND instance=''", p.Tenant, p.Namespace, cmd.Pool).Scan(&change.State)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		default:
			return nil, kernel.ErrInput
		}
		d, err := setRuntime(ctx, tx, p, change)
		if err != nil {
			return nil, err
		}
		if !db.now().Before(i.expiry) {
			return nil, ErrUnauthenticated
		}
		out := Object{"action": cmd.Action, "pool": cmd.Pool, "instance": cmd.Instance, "desired": d}
		_, err = tx.Exec(ctx, "INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,$6)", p.Tenant, p.Namespace, src, key, digest, out)
		return out, err
	})
}

// runtimeList reads the open sessions of a pool. The lease tables say what a
// session has in hand, not its report. A session that has not spoken for
// RuntimeSilence is unknown, whatever it last reported.
func runtimeList(ctx context.Context, tx pgx.Tx, p Principal, pool string) ([]RuntimeView, error) {
	var generation int64
	err := tx.QueryRow(ctx, "SELECT coalesce(max(generation),0) FROM wf.runtime_change WHERE tenant=$1 AND ns=$2 AND pool=$3", p.Tenant, p.Namespace, pool).Scan(&generation)
	if err != nil {
		return nil, err
	}
	// As in admitClaim, the tasks in hand are counted from the pool's
	// running tasks, and not from every hold that a session ever had.
	rows, err := tx.Query(ctx, `WITH running AS MATERIALIZED (SELECT id,epoch FROM wf.tasks
 WHERE tenant=$1 AND ns=$2 AND state='RUNNING' AND pool=$3)
 SELECT s.id,s.instance,s.mode,s.version,s.slots,s.registered_at,s.seen_at,s.drain_cutoff,
 s.seen_at>clock_timestamp()-$4::interval,coalesce(s.report->>'state',''),s.report,
 coalesce((SELECT max(array_position(ARRAY['ACTIVE','PAUSED','DRAINING','DISABLED'],d.state)) FROM wf.runtime_desired d
  WHERE (d.tenant,d.ns,d.pool)=(s.tenant,s.ns,s.pool) AND d.instance IN ('',s.instance)),1),
 coalesce((SELECT min(d.slots) FROM wf.runtime_desired d
  WHERE (d.tenant,d.ns,d.pool)=(s.tenant,s.ns,s.pool) AND d.instance IN ('',s.instance)),0),
 (SELECT count(*) FROM running t
  JOIN wf.runtime_hold h ON h.tenant=s.tenant AND h.ns=s.ns AND h.task_id=t.id AND h.epoch=t.epoch
  JOIN wf.attempts a ON a.tenant=s.tenant AND a.ns=s.ns AND a.task_id=t.id AND a.epoch=t.epoch
  WHERE h.session=s.id AND a.disposition IS NULL AND a.expires_at>clock_timestamp())
 FROM wf.runtime_session s WHERE s.tenant=$1 AND s.ns=$2 AND s.pool=$3 AND s.closed_at IS NULL
 ORDER BY s.instance LIMIT $5`, p.Tenant, p.Namespace, pool, RuntimeSilence, runtimeListLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	views := []RuntimeView{}
	for rows.Next() {
		var v RuntimeView
		var fresh bool
		var state, slots int
		var report []byte
		if err = rows.Scan(&v.Session, &v.Instance, &v.Mode, &v.Version, &v.Desired.Slots, &v.Registered, &v.Seen, &v.DrainCutoff,
			&fresh, &v.Observed, &report, &state, &slots, &v.InHand); err != nil {
			return nil, err
		}
		v.Desired.State = []string{"ACTIVE", "PAUSED", "DRAINING", "DISABLED"}[state-1]
		if v.DrainCutoff != nil && rank(v.Desired.State) < rank("DRAINING") {
			v.Desired.State = "DRAINING"
		}
		if slots > 0 && slots < v.Desired.Slots {
			v.Desired.Slots = slots
		}
		v.Desired.Generation = generation
		if !fresh || v.Observed == "" {
			v.Observed = "unknown"
		}
		v.Report = report
		v.Registered, v.Seen = v.Registered.UTC(), v.Seen.UTC()
		if v.DrainCutoff != nil {
			cutoff := v.DrainCutoff.UTC()
			v.DrainCutoff = &cutoff
		}
		views = append(views, v)
	}
	return views, rows.Err()
}
