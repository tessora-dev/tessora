package native

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// Demand contains only opaque scheduling metadata from a trusted scope scan.
// A round is single-leader. Its caller owns durable reservation and recovery.
type Demand struct {
	ID          string
	Rank, Slots int
	Ready       time.Time
}
type Slice struct {
	Weight, Credit int
	Eligible       []Demand
}
type Tenant struct {
	Weight, Credit, Cursor int
	Slices                 []Slice
}

func rank(d Demand, now time.Time) int {
	return min(7, d.Rank+int(max(0, now.Sub(d.Ready))/time.Minute))
}
func refill(weight, credit, largest int) int {
	if largest == 0 {
		return credit
	}
	return min(credit+weight, largest*2)
}

// Round skips blocked candidates without charging. Reserve must commit the
// scoped dispatch before reporting success. The caller refreshes demand
// after each round and recovers credits from committed charges on failover.
func Round(now time.Time, tenants []Tenant, cursor int, reserve func(int, int, Demand) bool) (int, error) {
	if cursor < 0 || cursor >= len(tenants) || reserve == nil {
		return cursor, Denied
	}
	valid := func(weight, credit int) bool { return weight >= 1 && weight <= 100 && credit >= 0 && credit <= 2048 }
	for _, t := range tenants {
		if !valid(t.Weight, t.Credit) || t.Cursor < 0 || t.Cursor >= len(t.Slices) {
			return cursor, Denied
		}
		for _, s := range t.Slices {
			if !valid(s.Weight, s.Credit) {
				return cursor, Denied
			}
			for _, d := range s.Eligible {
				if d.Slots < 1 || d.Slots > 1024 || d.Rank < 0 || d.Rank > 7 || d.Ready.After(now) || d.ID == "" {
					return cursor, Denied
				}
			}
		}
	}
	for i := range tenants {
		ti := (i + cursor) % len(tenants)
		t := &tenants[ti]
		peak := 0
		for j := range t.Slices {
			s := &t.Slices[j]
			largest := 0
			for _, d := range s.Eligible {
				largest = max(largest, d.Slots)
			}
			s.Credit = refill(s.Weight, s.Credit, largest)
			peak = max(peak, largest)
			slices.SortFunc(s.Eligible, func(a, b Demand) int {
				return cmp.Or(cmp.Compare(rank(b, now), rank(a, now)), a.Ready.Compare(b.Ready), strings.Compare(a.ID, b.ID))
			})
		}
		t.Credit = refill(t.Weight, t.Credit, peak)
		// Each visit examines at most one feasible request per slice. Demand
		// is a snapshot and each candidate can be offered only once per round.
		for more := true; more && t.Credit > 0; {
			more = false
			for j := range t.Slices {
				si := (j + t.Cursor) % len(t.Slices)
				s := &t.Slices[si]
				for len(s.Eligible) > 0 {
					d := s.Eligible[0]
					s.Eligible = s.Eligible[1:]
					if d.Slots > min(s.Credit, t.Credit) || !reserve(ti, si, d) {
						continue
					}
					s.Credit -= d.Slots
					t.Credit -= d.Slots
					more = true
					break
				}
			}
		}
		t.Cursor = (t.Cursor + 1) % len(t.Slices)
	}
	return (cursor + 1) % len(tenants), nil
}
