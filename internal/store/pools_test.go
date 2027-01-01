package store

import (
	"testing"
	"time"
)

func TestParsePoolLimits(t *testing.T) {
	if got, err := ParsePoolLimits(""); err != nil || got != nil {
		t.Fatal("an empty setting is the defaults", got, err)
	}
	got, err := ParsePoolLimits(`{"echo":{"leaseSeconds":120,"taskSeconds":600,"slots":8},"dp_0a1b":{"taskSeconds":86400}}`)
	if err != nil || len(got) != 2 || got["echo"] != (PoolLimits{120, 600, 8}) || got["dp_0a1b"] != (PoolLimits{TaskSeconds: 86400}) {
		t.Fatal(got, err)
	}
	db := Store{PoolLimits: got}
	if db.Lease("echo") != 2*time.Minute || db.RenewTime("echo") != 40*time.Second || db.TaskTime("echo") != 10*time.Minute || db.PoolSlots("echo") != 8 {
		t.Fatal("the settings of echo are not applied")
	}
	// A field that a pool leaves out, and a pool that is not named, keep
	// the defaults.
	for _, pool := range []string{"dp_0a1b", "length"} {
		if db.Lease(pool) != LeaseTime || db.RenewTime(pool) != 20*time.Second || db.PoolSlots(pool) != 1 {
			t.Fatal("defaults changed for", pool)
		}
	}
	if db.TaskTime("dp_0a1b") != 24*time.Hour || db.TaskTime("length") != TaskLimit {
		t.Fatal("task time")
	}
	for name, raw := range map[string]string{
		"not an object":   `[{"echo":{"slots":2}}]`,
		"null":            `null`,
		"text after":      `{"echo":{"slots":2}} {}`,
		"unknown field":   `{"echo":{"lease":120}}`,
		"unknown beside":  `{"echo":{"slots":2,"lease":120}}`,
		"misspelt field":  `{"echo":{"LeaseSeconds ":120}}`,
		"empty entry":     `{"echo":{}}`,
		"zero only":       `{"echo":{"slots":0}}`,
		"pool name":       `{"Echo":{"slots":2}}`,
		"empty pool":      `{"":{"slots":2}}`,
		"pool twice":      `{"echo":{"slots":2},"echo":{"slots":4}}`,
		"lease too short": `{"echo":{"leaseSeconds":14}}`,
		"lease too long":  `{"echo":{"leaseSeconds":3601}}`,
		"negative lease":  `{"echo":{"leaseSeconds":-60}}`,
		"task too long":   `{"echo":{"taskSeconds":86401}}`,
		"negative task":   `{"echo":{"taskSeconds":-1}}`,
		"too many slots":  `{"echo":{"slots":513}}`,
		"negative slots":  `{"echo":{"slots":-1}}`,
		"fraction":        `{"echo":{"slots":2.5}}`,
		"text for number": `{"echo":{"slots":"2"}}`,
	} {
		if got, err := ParsePoolLimits(raw); err == nil {
			t.Fatal("accepted", name, got)
		}
	}
}
