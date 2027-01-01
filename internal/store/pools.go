package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

// PoolLimits are the settings of one worker pool that an operator chooses
// for a cell: work item 12. Zero keeps the default of a field.
type PoolLimits struct {
	// LeaseSeconds is the length of a claim and of each renewal. Default 60.
	LeaseSeconds int `json:"leaseSeconds,omitempty"`
	// TaskSeconds is how long a Runtime keeps renewing a task whose worker
	// sends no heartbeat, which is how long such a task may run. Default 45.
	TaskSeconds int `json:"taskSeconds,omitempty"`
	// Slots is how many tasks the pool's Runtimes are meant to hold at
	// once, all together. The broker hands out at most twice as many
	// dispatches that no Runtime has claimed yet. Default 1.
	Slots int `json:"slots,omitempty"`
}

// The bounds of a pool's settings. A lease shorter than 15 seconds leaves a
// Runtime less than three renewals of 5 seconds before it ends.
const (
	MinLeaseSeconds = 15
	MaxLeaseSeconds = 3600
	MaxTaskSeconds  = 86400
	MaxPoolSlots    = 512
)

// ErrPoolLimits refuses a setting that cannot be read in full. A cell does
// not start with part of it.
var ErrPoolLimits = errors.New("invalid pool limits")

var limitedPool = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,95}$")

// ParsePoolLimits reads the deployment setting TESSORA_POOL_LIMITS: a JSON
// object with one entry for each pool that departs from the defaults, such
// as {"echo":{"leaseSeconds":120,"taskSeconds":600,"slots":8}}. An unknown
// field, a value out of range and an entry that sets nothing are refused,
// so that a misspelt limit is not taken for the default. The caller checks
// that every name is a pool of its cell.
func ParsePoolLimits(raw string) (map[string]PoolLimits, error) {
	if raw == "" {
		return nil, nil
	}
	d := json.NewDecoder(bytes.NewReader([]byte(raw)))
	d.DisallowUnknownFields()
	var out map[string]PoolLimits
	if err := d.Decode(&out); err != nil || d.More() || out == nil {
		return nil, ErrPoolLimits
	}
	// A pool named twice would keep only its last entry.
	if duplicateKeys([]byte(raw)) {
		return nil, ErrPoolLimits
	}
	for name, l := range out {
		if !limitedPool.MatchString(name) || l == (PoolLimits{}) ||
			l.LeaseSeconds != 0 && (l.LeaseSeconds < MinLeaseSeconds || l.LeaseSeconds > MaxLeaseSeconds) ||
			l.TaskSeconds < 0 || l.TaskSeconds > MaxTaskSeconds || l.Slots < 0 || l.Slots > MaxPoolSlots {
			return nil, ErrPoolLimits
		}
	}
	return out, nil
}

// duplicateKeys says whether the outer object names a key twice.
func duplicateKeys(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return true
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		name, ok := t.(string)
		if err != nil || !ok || seen[name] {
			return true
		}
		seen[name] = true
		var skip json.RawMessage
		if d.Decode(&skip) != nil {
			return true
		}
	}
	return false
}

// Lease is the length of a claim and of each renewal in pool.
func (db Store) Lease(pool string) time.Duration {
	if s := db.PoolLimits[pool].LeaseSeconds; s > 0 {
		return time.Duration(s) * time.Second
	}
	return LeaseTime
}

// TaskTime is how long a Runtime renews a task of pool that sends no
// heartbeat.
func (db Store) TaskTime(pool string) time.Duration {
	if s := db.PoolLimits[pool].TaskSeconds; s > 0 {
		return time.Duration(s) * time.Second
	}
	return TaskLimit
}

// RenewTime is the period at which a Runtime renews a lease of pool: a
// third of the lease, so that two renewals may be lost before it ends.
func (db Store) RenewTime(pool string) time.Duration {
	return db.Lease(pool) / 3
}

// PoolSlots is how many tasks the pool's Runtimes are meant to hold at once.
func (db Store) PoolSlots(pool string) int {
	return max(1, db.PoolLimits[pool].Slots)
}
