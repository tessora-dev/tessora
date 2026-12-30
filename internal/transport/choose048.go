package transport

import (
	"math"

	"example.com/tessora/internal/store"
)

// GrantLane048 is one lane's scheduling state for Choose048.
type GrantLane048 struct {
	Weight   int
	Finish   int64
	Eligible bool
}

// Choose048 selects the eligible lane with the lowest virtual start tag, using
// the same accounting as FairGate.grant. Ties retain the input order. The
// caller applies nextFinish to the selected lane; Choose048 does not mutate
// lanes. A zero nextFinish means that no lane was selected.
func Choose048(virtual int64, lanes []GrantLane048) (index int, nextVirtual, nextFinish int64, err error) {
	if virtual < 0 || len(lanes) < 1 || len(lanes) > 64 {
		return -1, virtual, 0, store.ErrDenied
	}
	for _, lane := range lanes {
		if lane.Weight < 1 || lane.Weight > 64 || lane.Finish < 0 {
			return -1, virtual, 0, store.ErrDenied
		}
	}

	index = -1
	start := virtual
	for i, lane := range lanes {
		if !lane.Eligible {
			continue
		}
		tag := max(virtual, lane.Finish)
		if index == -1 || tag < start {
			index, start = i, tag
		}
	}
	if index == -1 {
		return -1, virtual, 0, nil
	}
	cost := int64(tagUnit) / int64(lanes[index].Weight)
	if start > math.MaxInt64-cost {
		return -1, virtual, 0, store.ErrDenied
	}
	return index, start, start + cost, nil
}
