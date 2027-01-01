package store

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
)

// Runtime sessions and desired state, the Controller's half of the worker
// Runtime contract in design/runtime-contract.md. A session is one
// registration of one Runtime process. The lease stays in attempts and grants.

var (
	// ErrPaused refuses a claim while the pool or the instance is not ACTIVE,
	// or while the session drains. Work in hand may still be renewed.
	ErrPaused = errors.New("RUNTIME_PAUSED")
	// ErrSession means the session is unknown, closed, replaced or past its
	// drain cutoff. The Runtime registers again.
	ErrSession = errors.New("SESSION_CLOSED")
	// ErrDisabled refuses claims and renewals of a disabled pool or instance.
	// Registering again does not help. The Runtime keeps reporting and waits.
	ErrDisabled = errors.New("RUNTIME_DISABLED")
	// ErrUnobserved refuses a claim from a session that has been silent for
	// longer than RuntimeSilence. The Runtime syncs and tries again.
	ErrUnobserved = errors.New("RUNTIME_UNOBSERVED")
	// ErrFull refuses a claim beyond the session's slots.
	ErrFull = errors.New("RUNTIME_FULL")
	// ErrSidecarOnly refuses an embedded session for a sidecar-only pool.
	ErrSidecarOnly = errors.New("SIDECAR_ONLY")
)

const (
	// LeaseTime is the lease of a claim and of each renewal in a pool that
	// sets no other. See PoolLimits.
	LeaseTime = time.Minute
	// TaskLimit is how long a Runtime renews a task that sends no heartbeat,
	// in a pool that sets no other.
	TaskLimit = 45 * time.Second
	// RuntimeSilence is the age at which a session's last word no longer
	// authorizes a claim.
	RuntimeSilence = 45 * time.Second
	// DrainTime is the time between the start of a drain and its cutoff.
	DrainTime = time.Minute
	// A session silent for this long is closed when its pool is next touched.
	runtimeRetire = 5 * time.Minute
)

var (
	runtimeInstance = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,62}$")
	runtimeVersion  = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$")
)

// RuntimeRef names the session a Runtime request claims to speak for. The
// pool comes from the principal, which the transport takes from the subject.
type RuntimeRef struct{ Instance, Session string }

// Desired is what the Controller asks of one session: the stricter of its
// pool's state and its instance's state.
type Desired struct {
	State      string `json:"state"`
	Generation int64  `json:"generation"`
	Slots      int    `json:"slots"`
}

type RuntimeRegistration struct {
	Instance, Mode, Version string
	Slots                   int
}

type RuntimeSession struct {
	Session string  `json:"session"`
	Desired Desired `json:"desired"`
}

func rank(state string) int {
	return slices.Index([]string{"ACTIVE", "PAUSED", "DRAINING", "DISABLED"}, state)
}

func (db Store) runtimePool(p Principal) bool {
	return p.Valid() && p.Pool != "" && slices.Contains(db.Pack.Pools(), p.Pool)
}

// desired reads the rows that govern one instance of a pool. It first takes
// the pool's shared lock, which SetRuntime takes exclusively. A change of
// desired state so waits for every transaction that read the old rows, and no
// claim that saw ACTIVE commits after a pause has committed.
func desired(ctx context.Context, tx pgx.Tx, p Principal, instance string, sessionSlots int) (Desired, error) {
	d := Desired{State: "ACTIVE", Slots: sessionSlots}
	if err := lockOps(ctx, tx, p, "runtime/"+p.Pool, false); err != nil {
		return d, err
	}
	rows, err := tx.Query(ctx, `SELECT state,coalesce(slots,0) FROM wf.runtime_desired
 WHERE tenant=$1 AND ns=$2 AND pool=$3 AND instance IN ('',$4)`, p.Tenant, p.Namespace, p.Pool, instance)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var slots int
		if err = rows.Scan(&state, &slots); err != nil {
			return d, err
		}
		if rank(state) > rank(d.State) {
			d.State = state
		}
		if slots > 0 && (d.Slots == 0 || slots < d.Slots) {
			d.Slots = slots
		}
	}
	if err = rows.Err(); err != nil {
		return d, err
	}
	rows.Close()
	// The counter belongs to the pool. An instance row may be older.
	err = tx.QueryRow(ctx, "SELECT coalesce(max(generation),0) FROM wf.runtime_change WHERE tenant=$1 AND ns=$2 AND pool=$3", p.Tenant, p.Namespace, p.Pool).Scan(&d.Generation)
	return d, err
}

type sessionRow struct {
	slots           int
	fresh, draining bool
	cutoff          *time.Time
	instance        string
}

// session locks the caller's session and proves that it is open and belongs
// to this pool and instance.
func session(ctx context.Context, tx pgx.Tx, p Principal, s RuntimeRef, lock string) (sessionRow, error) {
	var r sessionRow
	var pool string
	var closed bool
	err := tx.QueryRow(ctx, `SELECT pool,instance,slots,seen_at>clock_timestamp()-$4::interval,
 closed_at IS NOT NULL OR coalesce(drain_cutoff<=clock_timestamp(),false),drain_cutoff
 FROM wf.runtime_session WHERE tenant=$1 AND ns=$2 AND id=$3 FOR `+lock, p.Tenant, p.Namespace, s.Session, RuntimeSilence).Scan(&pool, &r.instance, &r.slots, &r.fresh, &closed, &r.cutoff)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrSession
	}
	if err != nil {
		return r, err
	}
	if pool != p.Pool || r.instance != s.Instance {
		return r, ErrDenied
	}
	if closed {
		return r, ErrSession
	}
	r.draining = r.cutoff != nil
	return r, nil
}

// admitClaim applies the Runtime rules before the lease rules. A legacy
// caller has no session and is held to the pool's state only.
func admitClaim(ctx context.Context, tx pgx.Tx, p Principal, s *RuntimeRef) error {
	if s == nil {
		d, err := desired(ctx, tx, p, "", 0)
		if err == nil && d.State == "DISABLED" {
			err = ErrDisabled
		} else if err == nil && d.State != "ACTIVE" {
			err = ErrPaused
		}
		return err
	}
	d, err := desired(ctx, tx, p, s.Instance, 0)
	if err != nil {
		return err
	}
	row, err := session(ctx, tx, p, *s, "UPDATE")
	if err != nil {
		return err
	}
	if d.State == "DISABLED" {
		return ErrDisabled
	}
	if d.State != "ACTIVE" || row.draining {
		return ErrPaused
	}
	if !row.fresh {
		return ErrUnobserved
	}
	slots := row.slots
	if d.Slots > 0 && d.Slots < slots {
		slots = d.Slots
	}
	var held int
	// The count starts from the pool's running tasks, which are as many as
	// the work in hand. A session's holds are as many as the tasks that it
	// ever claimed: a count that starts there grows with the session's age,
	// and every claim pays for it.
	err = tx.QueryRow(ctx, `WITH running AS MATERIALIZED (SELECT id,epoch FROM wf.tasks
 WHERE tenant=$1 AND ns=$2 AND state='RUNNING' AND pool=$4)
 SELECT count(*) FROM running t
 JOIN wf.runtime_hold h ON h.tenant=$1 AND h.ns=$2 AND h.task_id=t.id AND h.epoch=t.epoch
 JOIN wf.attempts a ON a.tenant=$1 AND a.ns=$2 AND a.task_id=t.id AND a.epoch=t.epoch
 WHERE h.session=$3 AND a.disposition IS NULL AND a.expires_at>clock_timestamp()`, p.Tenant, p.Namespace, s.Session, p.Pool).Scan(&held)
	if err != nil {
		return err
	}
	if held >= slots {
		return ErrFull
	}
	return nil
}

// admitRenew lets work in hand continue while a pool is paused or a session
// drains, and stops it once the session is closed or the pool disabled. A
// disabled session still syncs and reports, so that it learns when the pool
// is enabled again.
func admitRenew(ctx context.Context, tx pgx.Tx, p Principal, s *RuntimeRef) error {
	instance := ""
	if s != nil {
		instance = s.Instance
	}
	d, err := desired(ctx, tx, p, instance, 0)
	if err != nil {
		return err
	}
	if s != nil {
		if _, err = session(ctx, tx, p, *s, "SHARE"); err != nil {
			return err
		}
	}
	if d.State == "DISABLED" {
		return ErrDisabled
	}
	return nil
}

// held proves that the session claimed the attempt it wants to renew. Every
// Runtime of a pool has the same broker identity, so the attempt ID alone
// would let one instance renew for another.
func held(ctx context.Context, tx pgx.Tx, p Principal, s *RuntimeRef, task string, epoch int) error {
	if s == nil {
		return nil
	}
	var found bool
	err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.runtime_hold WHERE tenant=$1 AND ns=$2 AND task_id=$3 AND epoch=$4 AND session=$5)", p.Tenant, p.Namespace, task, epoch, s.Session).Scan(&found)
	if err == nil && !found {
		err = ErrStale
	}
	return err
}

func hold(ctx context.Context, tx pgx.Tx, p Principal, s *RuntimeRef, task string, epoch int) error {
	if s == nil {
		return nil
	}
	_, err := tx.Exec(ctx, "INSERT INTO wf.runtime_hold(tenant,ns,task_id,epoch,session) VALUES($1,$2,$3,$4,$5)", p.Tenant, p.Namespace, task, epoch, s.Session)
	return err
}

// takeover gives a restarted Runtime instance the attempt that its previous
// session claimed for this dispatch, with a new lease term. The previous
// session is closed and can no longer renew, the caller's session was
// admitted as for any claim, and only one session of an instance is open, so
// the attempt has one holder before and after. The dispatch, the attempt
// and its epoch stay as they were, so the task is not counted twice. Anything
// else is a stale claim.
func takeover(ctx context.Context, tx pgx.Tx, p Principal, s RuntimeRef, task, dispatch string, lease time.Duration) (Lease, error) {
	var l Lease
	err := tx.QueryRow(ctx, `UPDATE wf.attempts a SET expires_at=clock_timestamp()+$8::interval
 FROM wf.tasks t, wf.runtime_hold h, wf.runtime_session o
 WHERE (t.tenant,t.ns,t.id,t.epoch)=(a.tenant,a.ns,a.task_id,a.epoch)
 AND (h.tenant,h.ns,h.task_id,h.epoch)=(a.tenant,a.ns,a.task_id,a.epoch)
 AND (o.tenant,o.ns,o.id)=(h.tenant,h.ns,h.session)
 AND a.tenant=$1 AND a.ns=$2 AND a.task_id=$3 AND t.dispatch_id=$4 AND t.pool=$5 AND t.state='RUNNING'
 AND a.worker_id=$6 AND a.disposition IS NULL AND a.expires_at>clock_timestamp()
 AND o.pool=$5 AND o.instance=$7 AND o.closed_at IS NOT NULL
 RETURNING a.id,a.epoch,a.grant_id,a.expires_at`, p.Tenant, p.Namespace, task, dispatch, p.Pool, p.Actor, s.Instance, lease).Scan(&l.Attempt, &l.Epoch, &l.Grant, &l.Expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return Lease{}, ErrStale
	}
	if err != nil {
		return Lease{}, err
	}
	if err = workerGrant(ctx, tx, p, task, l.Attempt, l.Epoch); err != nil {
		return Lease{}, err
	}
	if _, err = tx.Exec(ctx, "UPDATE wf.grants SET expiry=$4 WHERE tenant=$1 AND ns=$2 AND attempt=$3 AND action='dispatch'", p.Tenant, p.Namespace, l.Attempt, l.Expires); err != nil {
		return Lease{}, err
	}
	if _, err = tx.Exec(ctx, "UPDATE wf.tasks SET due_at=$4 WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, task, l.Expires); err != nil {
		return Lease{}, err
	}
	_, err = tx.Exec(ctx, "UPDATE wf.runtime_hold SET session=$5 WHERE tenant=$1 AND ns=$2 AND task_id=$3 AND epoch=$4", p.Tenant, p.Namespace, task, l.Epoch, s.Session)
	l.Expires = l.Expires.UTC()
	return l, err
}

// RuntimeClaim is Claim for a registered Runtime session.
func (db Store) RuntimeClaim(ctx context.Context, p Principal, s RuntimeRef, key, id, dispatch string) (Lease, error) {
	return db.claim(ctx, p, &s, key, id, dispatch)
}

// RuntimeRenew is Renew for a registered Runtime session.
func (db Store) RuntimeRenew(ctx context.Context, p Principal, s RuntimeRef, key, id, attempt string, epoch int) (time.Time, error) {
	return db.renew(ctx, p, &s, key, id, attempt, epoch)
}

// RegisterRuntime opens a session for one Runtime process. It closes every
// older session of the same instance. Repeating key returns the first answer.
func (db Store) RegisterRuntime(ctx context.Context, p Principal, key string, r RuntimeRegistration, sidecarOnly bool) (RuntimeSession, error) {
	if !db.runtimePool(p) {
		return RuntimeSession{}, ErrDenied
	}
	if !runtimeInstance.MatchString(r.Instance) || !runtimeVersion.MatchString(r.Version) || r.Slots < 1 || r.Slots > 1024 || r.Mode != "sidecar" && r.Mode != "embedded" {
		return RuntimeSession{}, kernel.ErrInput
	}
	if sidecarOnly && r.Mode != "sidecar" {
		return RuntimeSession{}, ErrSidecarOnly
	}
	return command(ctx, db, p, "runtime.register", r.Instance, key, r, func(tx pgx.Tx) (RuntimeSession, error) {
		_, err := tx.Exec(ctx, `UPDATE wf.runtime_session SET closed_at=clock_timestamp(),
 closed_reason=CASE WHEN instance=$4 THEN 'replaced' ELSE 'silent' END
 WHERE tenant=$1 AND ns=$2 AND pool=$3 AND closed_at IS NULL
 AND (instance=$4 OR seen_at<clock_timestamp()-$5::interval)`, p.Tenant, p.Namespace, p.Pool, r.Instance, runtimeRetire)
		if err != nil {
			return RuntimeSession{}, err
		}
		out := RuntimeSession{Session: sessionID(db.ID())}
		_, err = tx.Exec(ctx, "INSERT INTO wf.runtime_session(tenant,ns,id,pool,instance,mode,version,slots) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", p.Tenant, p.Namespace, out.Session, p.Pool, r.Instance, r.Mode, r.Version, r.Slots)
		if err != nil {
			return RuntimeSession{}, err
		}
		out.Desired, err = desired(ctx, tx, p, r.Instance, r.Slots)
		return out, err
	})
}

// A session is one subject token that starts with a letter and is never boot.
func sessionID(id string) string {
	var b strings.Builder
	b.WriteByte('s')
	for _, c := range strings.ToLower(id) {
		if (c >= 'a' && c <= 'z' || c >= '0' && c <= '9') && b.Len() < 63 {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// SyncRuntime returns the desired state and records that the session spoke.
func (db Store) SyncRuntime(ctx context.Context, p Principal, s RuntimeRef) (Desired, error) {
	return db.observe(ctx, p, s, 0, nil)
}

// ObserveRuntime stores a report that is newer than the last one, and returns
// the desired state. An older report changes nothing. A report has no
// authority: the lease tables say what a session holds.
func (db Store) ObserveRuntime(ctx context.Context, p Principal, s RuntimeRef, sequence int64, report Object) (Desired, error) {
	if sequence < 1 || report == nil {
		return Desired{}, kernel.ErrInput
	}
	return db.observe(ctx, p, s, sequence, report)
}

func (db Store) observe(ctx context.Context, p Principal, s RuntimeRef, sequence int64, report Object) (Desired, error) {
	var d Desired
	if !db.runtimePool(p) {
		return d, ErrDenied
	}
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		var err error
		if d, err = desired(ctx, tx, p, s.Instance, 0); err != nil {
			return err
		}
		row, err := session(ctx, tx, p, s, "UPDATE")
		if err != nil {
			return err
		}
		if d.Slots == 0 || row.slots < d.Slots {
			d.Slots = row.slots
		}
		if row.draining && rank(d.State) < rank("DRAINING") {
			d.State = "DRAINING"
		}
		_, err = tx.Exec(ctx, `UPDATE wf.runtime_session SET seen_at=clock_timestamp(),
 sequence=CASE WHEN $4>sequence THEN $4 ELSE sequence END,report=CASE WHEN $4>sequence THEN $5 ELSE report END
 WHERE tenant=$1 AND ns=$2 AND id=$3`, p.Tenant, p.Namespace, s.Session, sequence, report)
		return err
	})
	return d, err
}

// DrainRuntime starts the drain that a Runtime asks for when it shuts down.
// The first cutoff stands.
func (db Store) DrainRuntime(ctx context.Context, p Principal, s RuntimeRef) (time.Time, error) {
	var cutoff time.Time
	if !db.runtimePool(p) {
		return cutoff, ErrDenied
	}
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		if _, err := session(ctx, tx, p, s, "UPDATE"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `UPDATE wf.runtime_session SET seen_at=clock_timestamp(),
 drain_cutoff=coalesce(drain_cutoff,clock_timestamp()+$4::interval)
 WHERE tenant=$1 AND ns=$2 AND id=$3 RETURNING drain_cutoff`, p.Tenant, p.Namespace, s.Session, DrainTime).Scan(&cutoff)
	})
	return cutoff.UTC(), err
}

// RuntimeChange is one operator request on a pool, or on one instance of it.
type RuntimeChange struct {
	Pool, Instance, State, Reason string
	// Slots caps every session of the pool. Zero leaves the cap as it is.
	Slots int
}

// SetRuntime records a new desired state under the pool's next generation.
// Only a provisioned operator principal may call it, never a worker. An
// instance that is set to DRAINING has its open session closed at the drain
// cutoff.
func (db Store) SetRuntime(ctx context.Context, p Principal, key string, c RuntimeChange) (Desired, error) {
	var d Desired
	if !p.Valid() || p.Pool != "" || p.Role != "workflow-operator" {
		return d, ErrDenied
	}
	if !slices.Contains(db.Pack.Pools(), c.Pool) || rank(c.State) < 0 || c.Instance != "" && !runtimeInstance.MatchString(c.Instance) ||
		c.Slots < 0 || c.Slots > 1024 || c.Slots > 0 && c.Instance != "" || c.State == "DRAINING" && c.Instance == "" || len(c.Reason) > 256 {
		return d, kernel.ErrInput
	}
	return command(ctx, db, p, "runtime.set", c.Pool, key, c, func(tx pgx.Tx) (Desired, error) {
		return setRuntime(ctx, tx, p, c)
	})
}

// setRuntime writes one checked change for the operator p.
func setRuntime(ctx context.Context, tx pgx.Tx, p Principal, c RuntimeChange) (Desired, error) {
	var d Desired
	// One writer for each pool, so that generations have no gaps.
	if err := lockOps(ctx, tx, p, "runtime/"+c.Pool, true); err != nil {
		return d, err
	}
	var generation int64
	err := tx.QueryRow(ctx, "SELECT coalesce(max(generation),0)+1 FROM wf.runtime_change WHERE tenant=$1 AND ns=$2 AND pool=$3", p.Tenant, p.Namespace, c.Pool).Scan(&generation)
	if err != nil {
		return d, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wf.runtime_change(tenant,ns,pool,generation,instance,state,slots,actor,reason)
 VALUES($1,$2,$3,$4,$5,$6,nullif($7,0),$8,$9)`, p.Tenant, p.Namespace, c.Pool, generation, c.Instance, c.State, c.Slots, p.Actor, c.Reason)
	if err != nil {
		return d, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wf.runtime_desired AS d(tenant,ns,pool,instance,state,slots,generation,actor)
 VALUES($1,$2,$3,$4,$5,nullif($6,0),$7,$8) ON CONFLICT(tenant,ns,pool,instance) DO UPDATE
 SET state=excluded.state,slots=coalesce(excluded.slots,d.slots),generation=excluded.generation,actor=excluded.actor,at=clock_timestamp()`,
		p.Tenant, p.Namespace, c.Pool, c.Instance, c.State, c.Slots, generation, p.Actor)
	if err != nil {
		return d, err
	}
	if c.State == "DRAINING" {
		_, err = tx.Exec(ctx, `UPDATE wf.runtime_session SET drain_cutoff=coalesce(drain_cutoff,clock_timestamp()+$5::interval)
 WHERE tenant=$1 AND ns=$2 AND pool=$3 AND instance=$4 AND closed_at IS NULL`, p.Tenant, p.Namespace, c.Pool, c.Instance, DrainTime)
		if err != nil {
			return d, err
		}
	}
	worker := p
	worker.Pool = c.Pool
	return desired(ctx, tx, worker, c.Instance, 0)
}
