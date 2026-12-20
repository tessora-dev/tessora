package native

import (
	"strconv"
	"testing"
	"time"
)

func TestWeightedAdmissions(t *testing.T) {
	now := time.Unix(1800000000, 0)
	tenants := []Tenant{{Weight: 1, Slices: []Slice{{Weight: 1}}}, {Weight: 2, Slices: []Slice{{Weight: 2}}}}
	counts := [2]int{}
	cursor := 0
	for r := range 1000 {
		for i := range tenants {
			tenants[i].Slices[0].Eligible = []Demand{{ID: "a" + strconv.Itoa(r), Slots: 1, Ready: now}, {ID: "b" + strconv.Itoa(r), Slots: 1, Ready: now}, {ID: "c" + strconv.Itoa(r), Slots: 1, Ready: now}}
		}
		var e error
		cursor, e = Round(now, tenants, cursor, func(i, j int, d Demand) bool { counts[i]++; return true })
		if e != nil {
			t.Fatal(e)
		}
	}
	if counts != [2]int{1000, 2000} {
		t.Fatal(counts)
	}
	t.Log("C72 synthetic unit-cost admissions", counts)
}
func TestAgeAndBlocked(t *testing.T) {
	now := time.Unix(1800000000, 0)
	s := Slice{Weight: 1, Eligible: []Demand{{ID: "new", Rank: 6, Ready: now, Slots: 1}, {ID: "old", Rank: 1, Ready: now.Add(-6 * time.Minute), Slots: 1}, {ID: "blocked", Rank: 7, Ready: now.Add(-8 * time.Minute), Slots: 1}}}
	tenants := []Tenant{{Weight: 1, Slices: []Slice{s, {Weight: 2, Credit: 1}}}}
	var seen string
	_, e := Round(now, tenants, 0, func(i, j int, d Demand) bool { seen += d.ID; return d.ID != "blocked" })
	if e != nil || seen != "blockedold" || tenants[0].Slices[1].Credit != 1 {
		t.Fatal(seen, e)
	}
}
