package store

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// PoolLimits are the settings of one worker pool that an operator chooses
// for a cell: work item 12. Zero is the default of a field.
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
// as {"echo":{"leaseSeconds":120,"taskSeconds":600,"slots":8}}. A field is
// either left out, which keeps its default, or a whole number in its range.
// An unknown field, a field or a pool named twice, a value that is zero,
// null or out of range, and an entry that sets nothing are refused, so that
// a misspelt or half-written limit is not taken for the default. The caller
// checks that every name is a pool of its cell.
func ParsePoolLimits(raw string) (map[string]PoolLimits, error) {
	if raw == "" {
		return nil, nil
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	out := map[string]PoolLimits{}
	if !delim(d, '{') {
		return nil, ErrPoolLimits
	}
	for d.More() {
		name, ok := word(d)
		if _, twice := out[name]; !ok || twice || !limitedPool.MatchString(name) || !delim(d, '{') {
			return nil, ErrPoolLimits
		}
		var l PoolLimits
		set := map[string]bool{}
		for d.More() {
			field, ok := word(d)
			if !ok || set[field] {
				return nil, ErrPoolLimits
			}
			var to *int
			lo, hi := 1, 0
			switch field {
			case "leaseSeconds":
				to, lo, hi = &l.LeaseSeconds, MinLeaseSeconds, MaxLeaseSeconds
			case "taskSeconds":
				to, hi = &l.TaskSeconds, MaxTaskSeconds
			case "slots":
				to, hi = &l.Slots, MaxPoolSlots
			default:
				return nil, ErrPoolLimits
			}
			t, err := d.Token()
			n, isNumber := t.(json.Number)
			v, e := strconv.Atoi(n.String())
			if err != nil || !isNumber || e != nil || v < lo || v > hi {
				return nil, ErrPoolLimits
			}
			*to, set[field] = v, true
		}
		if !delim(d, '}') || len(set) == 0 {
			return nil, ErrPoolLimits
		}
		out[name] = l
	}
	if !delim(d, '}') {
		return nil, ErrPoolLimits
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, ErrPoolLimits
	}
	return out, nil
}

func delim(d *json.Decoder, want json.Delim) bool {
	t, err := d.Token()
	return err == nil && t == want
}

func word(d *json.Decoder) (string, bool) {
	t, err := d.Token()
	s, ok := t.(string)
	return s, err == nil && ok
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
