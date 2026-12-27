package store

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"regexp"
	"strings"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/sdk/go/trigger"
	"github.com/jackc/pgx/v5"
)

// Trigger is installed only by the scheduler host. No event selects a target.
type Trigger struct {
	replica  Replica
	preload  bool
	ID       string            `json:"id"`
	Kind     string            `json:"kind"`
	Release  string            `json:"release"`
	Limit    int               `json:"limit"`
	From     time.Time         `json:"from,omitempty"`
	Batch    int               `json:"batch,omitempty"`
	Seconds  int               `json:"seconds,omitempty"`
	Cron     string            `json:"cron,omitempty"`
	Source   string            `json:"source,omitempty"`
	Input    Object            `json:"input"`
	Version  int               `json:"version,omitempty"`
	Previous string            `json:"previous,omitempty"`
	Quota    int               `json:"quota,omitempty"`
	Workflow bool              `json:"workflow,omitempty"`
	Case     bool              `json:"case,omitempty"`
	Chained  bool              `json:"chained,omitempty"`
	Match    Object            `json:"match,omitempty"`
	Map      map[string]string `json:"map,omitempty"`
	KeyHash  string            `json:"-"`
}

func (d Trigger) Address(p Principal) trigger.Address {
	return trigger.Address{Tenant: p.Tenant, Namespace: p.Namespace, ID: d.ID, Kind: d.Kind}.Versioned(d.Version)
}
func (d Trigger) pin(p Principal) (string, error) {
	if p.Pool != "" || p.Role != "trigger" || p.Actor != "trigger-"+d.ID || !d.Address(p).Valid() {
		return "", ErrDenied
	}
	return registry.Digest([]any{"trigger/v1", d, d.KeyHash})
}
func (d Trigger) first() (any, error) {
	if _, bound := d.Input["caseId"]; bound || d.Input != nil && !trigger.Portable(d.Input) {
		return nil, kernel.ErrInput
	}
	if d.Release == "" || d.Limit < 1 || d.Limit > 64 {
		return nil, kernel.ErrInput
	}
	switch d.Kind {
	case "custom", "webhook", "jetstream":
		if len(d.KeyHash) == 64 && d.Input == nil && d.Batch == 0 && d.From.IsZero() && d.Seconds == 0 && d.Cron == "" && d.Source == "" {
			return nil, nil
		}
	default:
		_, zone := d.From.Zone()
		if d.KeyHash != "" || zone != 0 || d.From.IsZero() || d.From.Nanosecond() != 0 || d.Batch < 1 || d.Batch > 64 || d.Input == nil {
			return nil, kernel.ErrInput
		}
		switch d.Kind {
		case "completion":
			if d.Source != "" && d.Source != d.Release && d.Seconds == 0 && d.Cron == "" {
				return nil, nil
			}
		case "interval":
			if d.Source == "" && d.Cron == "" && d.Seconds >= 1 && d.Seconds <= 31536000 {
				return d.From, nil
			}
		case "cron":
			if d.Source == "" && d.Seconds == 0 {
				return cronAt(d.Cron, d.From)
			}
		}
	}
	return nil, kernel.ErrInput
}

// A rule ID owns one delivery history across key and target revisions.
// Its clock and upstream source cannot be silently replaced.
func (d Trigger) capacity() int {
	if d.Quota == 0 {
		return 256
	}
	return d.Quota
}
func (d Trigger) external() bool {
	return d.Kind == "webhook" || d.Kind == "custom" || d.Kind == "jetstream"
}
func (d Trigger) validate() error {
	if d.Version < 0 || d.Version > 2147483647 || d.capacity() < 1 || d.capacity() > 4096 || len(d.Match) > 32 || len(d.Map) > 32 {
		return kernel.ErrInput
	}
	if d.Version == 0 && (d.Workflow || d.Case || d.Chained || len(d.Map)+len(d.Match) > 0 || d.Previous != "") {
		return kernel.ErrInput
	}
	if d.Case && (!d.Workflow || !d.external()) || d.Chained && d.Kind != "completion" {
		return kernel.ErrInput
	}
	if !d.external() && d.Kind != "completion" && len(d.Map)+len(d.Match) > 0 {
		return kernel.ErrInput
	}
	for field, path := range d.Map {
		if !fieldName.MatchString(field) || !validPath(path) || field == "caseId" || field == "revision" {
			return kernel.ErrInput
		}
	}
	for path, want := range d.Match {
		if !validPath(path) {
			return kernel.ErrInput
		}
		switch want.(type) {
		case string, float64, bool:
		default:
			return kernel.ErrInput
		}
	}
	return nil
}

var fieldName = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_-]{0,63}$")

func validPath(path string) bool {
	parts := strings.Split(path, ".")
	if len(parts) > 8 {
		return false
	}
	for _, part := range parts {
		if !fieldName.MatchString(part) {
			return false
		}
	}
	return true
}
func lookup(in Object, path string) (any, bool) {
	var v any = in
	for _, part := range strings.Split(path, ".") {
		m, ok := v.(Object)
		if !ok {
			return nil, false
		}
		v, ok = m[part]
		if !ok {
			return nil, false
		}
	}
	return v, true
}
func (d Trigger) project(in Object) (Object, error) {
	if _, ok := in["revision"]; ok && d.Case {
		return nil, ErrDead
	}
	if _, bound := in["caseId"]; d.external() && (bound || !trigger.Portable(in)) {
		return nil, ErrDead
	}
	for path, want := range d.Match {
		got, ok := lookup(in, path)
		if !ok || !reflect.DeepEqual(got, want) {
			return nil, ErrFiltered
		}
	}
	if len(d.Map) == 0 {
		if d.Kind == "completion" {
			return maps.Clone(d.Input), nil
		}
		out := maps.Clone(in)
		if d.Case {
			delete(out, "caseRef")
		}
		return out, nil
	}
	out := maps.Clone(d.Input)
	if out == nil {
		out = Object{}
	}
	for name, path := range d.Map {
		val, ok := lookup(in, path)
		if !ok {
			return nil, ErrDead
		}
		out[name] = val
	}
	if !trigger.Portable(out) {
		return nil, ErrDead
	}
	return out, nil
}

func (db Store) InstallTrigger(ctx context.Context, p Principal, d Trigger) error {
	return db.InstallTriggers(ctx, p, []Trigger{d})
}

// InstallTriggers advances all rule pins in a scope in one transaction.
// Validate the first service identity before deriving the remaining ones.
func (db Store) InstallTriggers(ctx context.Context, p Principal, defs []Trigger) error {
	if len(defs) == 0 || len(defs) > 64 {
		return kernel.ErrInput
	}
	if _, err := defs[0].pin(p); err != nil {
		return err
	}
	return db.scoped(ctx, p, func(tx pgx.Tx) error {
		if err := lockTriggers(ctx, tx, p); err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, d := range defs {
			if seen[d.ID] || d.Managed() {
				return kernel.ErrInput
			}
			seen[d.ID] = true
			p.Actor = "trigger-" + d.ID
			if err := db.installRule(ctx, tx, p, d); err != nil {
				return err
			}
			if d.external() {
				if err := d.recordAnchor(ctx, tx, p); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (db Store) installRule(ctx context.Context, tx pgx.Tx, p Principal, d Trigger) error {
	pin, err := d.pin(p)
	if err != nil {
		return err
	}
	if err = d.validate(); err != nil {
		return err
	}
	at, err := d.first()
	if err != nil {
		return err
	}
	source, err := registry.Digest([]any{d.Kind, d.From, d.Cron, d.Seconds, d.Source})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO wf.trigger_budget VALUES($1,$2,$3) ON CONFLICT DO NOTHING", p.Tenant, p.Namespace, d.capacity()); err != nil {
		return err
	}
	var capacity int
	if err := tx.QueryRow(ctx, "SELECT capacity FROM wf.trigger_budget WHERE tenant=$1 AND ns=$2", p.Tenant, p.Namespace).Scan(&capacity); err != nil {
		return err
	}
	if capacity != d.capacity() {
		return kernel.ErrConflict
	}
	tag, err := tx.Exec(ctx, `INSERT INTO wf.trigger_cursor(tenant,ns,id,definition,next_at)
   VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, d.ID, pin, at)
	if err != nil {
		return err
	}
	var original string
	if err = tx.QueryRow(ctx, "SELECT definition FROM wf.trigger_cursor WHERE tenant=$1 AND ns=$2 AND id=$3 FOR UPDATE", p.Tenant, p.Namespace, d.ID).Scan(&original); err != nil {
		return err
	}
	var last int
	var prev, origin string
	err = tx.QueryRow(ctx, `SELECT version,definition,source_pin FROM wf.trigger_version WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 ORDER BY version DESC LIMIT 1`, p.Tenant, p.Namespace, d.ID).Scan(&last, &prev, &origin)
	legacy := false
	switch {
	case err == nil:
		if d.external() && d.replica.Plan == "" {
			t, e := fleetTransition(ctx, tx, p, d.ID)
			if e != nil {
				return e
			}
			if t.Step > 0 {
				return kernel.ErrConflict
			}
		}
		if d.Version == last && pin == prev {
			return nil
		}
		if d.external() {
			old := d
			old.Version = last
			old.KeyHash = "" // never infer a missing predecessor's key from the new profile
			k, e := old.keys(ctx, tx, p)
			if e != nil {
				return e
			}
			if k.Current == "" || k.Phase != "single" {
				return kernel.ErrConflict
			}
			if k.Current != d.KeyHash {
				if e = d.freshKey(ctx, tx, p, d.KeyHash); e != nil {
					return e
				}
				// Keep the legacy offline webhook upgrade. Broker keys and
				// every rule using online rotation must change in place.
				var rotated bool
				if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.trigger_keys WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND generation>0)", p.Tenant, p.Namespace, d.ID).Scan(&rotated); e != nil {
					return e
				}
				if d.replica.Plan == "" && (rotated || d.Kind == "jetstream") {
					return kernel.ErrConflict
				}
			}
		}
		if d.Version != last+1 || d.Previous != prev || source != origin {
			return kernel.ErrConflict
		}
	case errors.Is(err, pgx.ErrNoRows):
		if d.Version > 1 || d.Previous != "" || original != pin {
			return kernel.ErrConflict
		}
		legacy = tag.RowsAffected() == 0
	default:
		return err
	}
	if !legacy {
		if err := activeRelease(ctx, tx, p, d.Release); err != nil {
			return err
		}
		plan, err := db.loadPlan(ctx, tx, p, d.Release)
		if err != nil {
			return err
		}
		if d.Case && !plan.Extended() || d.Input != nil && len(d.Map) == 0 && !plan.AcceptsStart(d.Input) {
			return kernel.ErrInput
		}
		if err = db.admitGraphs(ctx, tx, p, plan, &d); err != nil {
			return err
		}
		if d.Source != "" {
			if _, err = db.loadPlan(ctx, tx, p, d.Source); err != nil {
				return err
			}
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO wf.trigger_version(tenant,ns,trigger_id,version,definition,source_pin) VALUES($1,$2,$3,$4,$5,$6)`, p.Tenant, p.Namespace, d.ID, d.Version, pin, source)
	return err
}

// All rules in the same database login scope share a capacity lock. Take it
// before the cursor. Verify the newest committed pin after acquiring both.
func (d Trigger) lock(ctx context.Context, tx pgx.Tx, p Principal) (*time.Time, error) {
	pin, err := d.pin(p)
	if err != nil {
		return nil, err
	}
	if err = lockTriggers(ctx, tx, p); err != nil {
		return nil, err
	}
	old, e := d.fleetGuard(ctx, tx, p, pin)
	if e != nil {
		return nil, e
	}
	var next *time.Time
	err = tx.QueryRow(ctx, `SELECT next_at FROM wf.trigger_cursor WHERE tenant=$1 AND ns=$2 AND id=$3 AND enabled
 AND ($6 OR $4=(SELECT definition FROM wf.trigger_version WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 ORDER BY version DESC LIMIT 1))
 AND $5=(SELECT capacity FROM wf.trigger_budget WHERE tenant=$1 AND ns=$2) FOR UPDATE`, p.Tenant, p.Namespace, d.ID, pin, d.capacity(), old).Scan(&next)
	return next, err
}

const completionCandidates = ` FROM wf.runs r JOIN wf.history h ON (r.tenant,r.ns,r.id)=(h.tenant,h.ns,h.run_id)
 LEFT JOIN wf.trigger_firing f ON (f.tenant,f.ns,f.run_id)=(r.tenant,r.ns,r.id)
 WHERE r.tenant=$1 AND r.ns=$2 AND r.release_id=$3 AND r.state='COMPLETED'
 AND h.event_type='RUN_COMPLETED' AND h.created_at >= $4
 AND NOT EXISTS(SELECT FROM wf.children c WHERE (c.tenant,c.ns,c.child_id)=(r.tenant,r.ns,r.id))
 AND (f.run_id IS NULL OR ($6 AND cardinality(f.ancestry) BETWEEN 1 AND 7 AND NOT ($7=ANY(f.ancestry))))
 AND (($8<>'' AND r.id=$8) OR ($8='' AND NOT EXISTS(SELECT FROM wf.trigger_firing a WHERE (a.tenant,a.ns,a.trigger_id,a.event_id)=(r.tenant,r.ns,$5,r.id))
 AND NOT EXISTS(SELECT FROM wf.trigger_decision a WHERE (a.tenant,a.ns,a.trigger_id,a.event_id)=(r.tenant,r.ns,$5,r.id))
 ))`

// Every chain starts at a successful manual root or a tracked non-child
// firing. Pre-024 lineage is unknown and cannot safely continue.
func (d Trigger) completion(ctx context.Context, tx pgx.Tx, p Principal, wanted string) (trigger.Event, []string, error) {
	var e trigger.Event
	var path []string
	err := tx.QueryRow(ctx, `SELECT r.id,coalesce(r.snapshot->'Summary','{}'::jsonb),
 CASE WHEN f.run_id IS NULL THEN ARRAY[r.release_id] ELSE f.ancestry END
`+completionCandidates+` ORDER BY h.created_at,r.id LIMIT 1`, p.Tenant, p.Namespace, d.Source, d.From, d.ID, d.Chained, d.Release, wanted).Scan(&e.ID, &e.Input, &path)
	if errors.Is(err, pgx.ErrNoRows) {
		return trigger.Event{}, nil, nil
	}
	return e, path, err
}

var ErrFiltered = errors.New("TRIGGER_FILTERED")
var ErrDead = errors.New("TRIGGER_DEAD")

func (db Store) FireTrigger(ctx context.Context, p Principal, d Trigger, external *trigger.Event) (Run, error) {
	return db.FireVerified(ctx, p, d, external, d.KeyHash)
}
func (db Store) FireVerified(ctx context.Context, p Principal, d Trigger, external *trigger.Event, verified string) (Run, error) {
	var out Run
	var disposition error
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		var err error
		out, disposition, err = db.fire(ctx, tx, p, d, external, "", verified)
		return err
	})
	if err != nil {
		return Run{}, err
	}
	return out, disposition
}

// Return the committed disposition separately from a transaction error.
// Failures to acquire capacity, read the plan, or check permissions roll back.
func (db Store) fire(ctx context.Context, tx pgx.Tx, p Principal, d Trigger, external *trigger.Event, replay, verified string) (Run, error, error) {
	var empty Run
	next, err := d.lock(ctx, tx, p)
	if err != nil {
		return empty, nil, err
	}
	if d.external() && replay == "" {
		k, err := d.keys(ctx, tx, p)
		if err != nil {
			return empty, nil, err
		}
		if !k.Accepts(verified) {
			return empty, nil, ErrDenied
		}
	}
	var e trigger.Event
	var path []string
	switch d.Kind {
	case "completion":
		wanted := ""
		if external != nil {
			if replay == "" || external.ID == "" {
				return empty, nil, ErrDenied
			}
			wanted = external.ID
		}
		e, path, err = d.completion(ctx, tx, p, wanted)
		if wanted != "" && err == nil && e.ID == "" {
			return empty, nil, ErrDenied
		}
		if err != nil || e.ID == "" {
			return empty, nil, err
		}
	case "interval", "cron":
		if replay != "" && external != nil {
			if !reflect.DeepEqual(d.Input, external.Input) {
				return empty, nil, ErrDenied
			}
			e = *external
			break
		}
		if external != nil || next == nil {
			return empty, nil, ErrDenied
		}
		var now time.Time
		if err = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
			return empty, nil, err
		}
		if db.Now != nil {
			now = db.now()
		}
		if next.After(now) {
			return empty, nil, nil
		}
		due := next.UTC()
		e = trigger.Event{ID: due.Format(time.RFC3339), Input: d.Input}
		following := due.Add(time.Duration(d.Seconds) * time.Second)
		if d.Kind == "cron" {
			following, err = cronAt(d.Cron, due.Add(time.Minute))
			if err != nil {
				return empty, nil, err
			}
		}
		if _, err = tx.Exec(ctx, "UPDATE wf.trigger_cursor SET next_at=$4 WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, d.ID, following); err != nil {
			return empty, nil, err
		}
	default:
		if !d.external() || external == nil || external.ID == "" || external.Input == nil {
			return empty, nil, kernel.ErrInput
		}
		e = *external
	}
	digest, err := registry.Digest(e)
	if err != nil {
		return empty, nil, kernel.ErrInput
	}
	if replay != "" {
		var dead bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.trigger_decision WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND event_id=$4 AND digest=$5 AND disposition='DEAD')`, p.Tenant, p.Namespace, d.ID, e.ID, digest).Scan(&dead)
		if err != nil {
			return empty, nil, err
		}
		if !dead {
			return empty, nil, ErrDenied
		}
	}
	var prior, runID string
	var saved Run
	err = tx.QueryRow(ctx, `SELECT f.digest,f.run_id,coalesce(f.receipt,a.receipt) FROM wf.trigger_firing f LEFT JOIN wf.trigger_archive a USING(tenant,ns,trigger_id,event_id) WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND event_id=$4`, p.Tenant, p.Namespace, d.ID, e.ID).Scan(&prior, &runID, &saved)
	if err == nil && prior == digest {
		if saved.ID == "" || saved.ID != runID {
			return empty, nil, ErrEvidence
		}
		return saved, nil, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return empty, nil, err
	}
	var status string
	if err != nil {
		err = tx.QueryRow(ctx, `SELECT digest,disposition FROM wf.trigger_decision WHERE tenant=$1 AND ns=$2 AND trigger_id=$3 AND event_id=$4`, p.Tenant, p.Namespace, d.ID, e.ID).Scan(&prior, &status)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return empty, nil, err
		}
	}
	if prior != "" && prior != digest {
		_, err = tx.Exec(ctx, "INSERT INTO wf.quarantine(tenant,ns,source,id,digest) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", p.Tenant, p.Namespace, "trigger/"+d.ID, e.ID, digest)
		return empty, ErrReused, err
	}
	if replay != "" && status != "DEAD" {
		return empty, nil, ErrDenied
	}
	if status == "FILTERED" {
		return empty, ErrFiltered, nil
	}
	if status == "DEAD" && replay == "" {
		return empty, ErrDead, nil
	}
	record := func(why error) (Run, error, error) {
		if replay != "" {
			return empty, nil, ErrDenied
		}
		disposition := "DEAD"
		if why == ErrFiltered {
			disposition = "FILTERED"
		}
		_, err := tx.Exec(ctx, `INSERT INTO wf.trigger_decision(tenant,ns,trigger_id,event_id,digest,version,disposition) VALUES($1,$2,$3,$4,$5,$6,$7)`, p.Tenant, p.Namespace, d.ID, e.ID, digest, d.Version, disposition)
		return empty, why, err
	}
	input, err := d.project(e.Input)
	if err != nil {
		return record(err)
	}
	if d.Case {
		p, input, err = db.consent(ctx, tx, p, d, e.ID, digest, input)
		if errors.Is(err, pgx.ErrNoRows) {
			return record(ErrDead)
		}
		if err != nil {
			return empty, nil, err
		}
	}
	running, total, err := d.running(ctx, tx, p)
	if err != nil {
		return empty, nil, err
	}
	capacity, _, err := d.budget(ctx, tx, p)
	if err != nil {
		return empty, nil, err
	}
	if running >= d.Limit || total >= capacity {
		return empty, nil, ErrLimit
	}
	key, err := registry.Digest([]string{d.ID, e.ID})
	if err != nil {
		return empty, nil, err
	}
	var out Run
	err = pgx.BeginFunc(ctx, tx, func(work pgx.Tx) error {
		var problem error
		out, problem = db.startTx(ctx, work, p, d.Release, "trigger/"+key, input, &d)
		return problem
	})
	if errors.Is(err, kernel.ErrInput) {
		return record(ErrDead)
	}
	if err != nil {
		return empty, nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wf.trigger_firing(tenant,ns,trigger_id,event_id,digest,run_id,receipt,ancestry,version,replay_actor)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''))`, p.Tenant, p.Namespace, d.ID, e.ID, digest, out.ID, out, append(path, d.Release), d.Version, replay)
	return out, nil, err
}

func (d Trigger) running(ctx context.Context, tx pgx.Tx, p Principal) (running, total int, err error) {
	err = tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE f.trigger_id=$3),count(*) FROM wf.trigger_firing f JOIN wf.runs r
 ON (r.tenant,r.ns,r.id)=(f.tenant,f.ns,f.run_id)
 WHERE f.tenant=$1 AND f.ns=$2 AND f.receipt IS NOT NULL AND r.state IN ('RUNNING','WAITING','PAUSING','PAUSED','COMPENSATING')`, p.Tenant, p.Namespace, d.ID).Scan(&running, &total)
	return
}
