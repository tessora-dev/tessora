package transport

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"example.com/tessora/internal/store"
)

func apply048(t *testing.T, virtual *int64, lanes []GrantLane048) int {
	t.Helper()
	index, nextVirtual, nextFinish, err := Choose048(*virtual, lanes)
	if err != nil || index < 0 {
		t.Fatalf("Choose048(%d, %+v) = %d, %d, %d, %v", *virtual, lanes, index, nextVirtual, nextFinish, err)
	}
	*virtual = nextVirtual
	lanes[index].Finish = nextFinish
	return index
}

func TestChoose048Differential045(t *testing.T) {
	rng := rand.New(rand.NewPCG(48, 45))
	for round := range 5000 {
		count := 1 + rng.IntN(64)
		virtual := rng.Int64N(65)
		lanes := make([]GrantLane048, count)
		shares := make(map[string]Share, count)
		names := make([]string, count)
		for i := range lanes {
			lanes[i] = GrantLane048{Weight: 1 + rng.IntN(64), Finish: rng.Int64N(65), Eligible: rng.IntN(4) != 0}
			names[i] = fmt.Sprintf("%02d", i)
			shares[names[i]] = Share{Weight: lanes[i].Weight, Rate: 10000}
		}
		before := slices.Clone(lanes)
		g, err := NewFairGate(10000, shares)
		if err != nil {
			t.Fatal(err)
		}
		g.virtual = virtual
		for i, name := range names {
			g.lanes[name].finish = lanes[i].Finish
			if lanes[i].Eligible {
				g.lanes[name].waiter = make(chan struct{})
			}
		}

		index, nextVirtual, nextFinish, err := Choose048(virtual, lanes)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if !slices.Equal(lanes, before) {
			t.Fatalf("round %d mutated its input", round)
		}
		name, ok := g.grant(time.Time{})
		want := -1
		for i, candidate := range names {
			if candidate == name {
				want = i
			}
		}
		if ok != (index != -1) || index != want || nextVirtual != g.virtual {
			t.Fatalf("round %d: Choose048=(%d,%d,%d), grant=(%d,%q,%d), virtual=%d, lanes=%+v", round, index, nextVirtual, nextFinish, want, name, g.virtual, virtual, lanes)
		}
		if index == -1 {
			if nextVirtual != virtual || nextFinish != 0 {
				t.Fatalf("round %d idle result=(%d,%d)", round, nextVirtual, nextFinish)
			}
			continue
		}
		if got := g.lanes[name].finish; nextFinish != got {
			t.Fatalf("round %d: finish=%d, grant finish=%d", round, nextFinish, got)
		}
	}
}

func TestChoose048Starvation(t *testing.T) {
	lanes := make([]GrantLane048, 64)
	for i := range lanes {
		lanes[i] = GrantLane048{Weight: 64, Eligible: true}
	}
	lanes[0].Weight = 1
	var virtual int64
	last, seen, largestGap := -1, 0, 0
	for turn := range 4033 * 4 {
		if apply048(t, &virtual, lanes) == 0 {
			gap := turn - last
			largestGap = max(largestGap, gap)
			last, seen = turn, seen+1
		}
	}
	if seen < 4 || seen > 5 || largestGap > 4033+64 {
		t.Fatalf("small lane served %d times, largest gap %d", seen, largestGap)
	}
}

func TestChoose048Borrowing(t *testing.T) {
	lanes := []GrantLane048{{Weight: 1, Eligible: true}, {Weight: 9}}
	var virtual int64
	for range 10 {
		if index := apply048(t, &virtual, lanes); index != 0 {
			t.Fatalf("idle heavy lane still received a grant: %d", index)
		}
	}
	if virtual != 9*tagUnit || lanes[0].Finish != 10*tagUnit {
		t.Fatalf("unexpected borrowing state: virtual=%d finish=%d", virtual, lanes[0].Finish)
	}

	lanes[1].Eligible = true
	counts, early := [2]int{}, [2]int{}
	for turn := range 1000 {
		index := apply048(t, &virtual, lanes)
		if turn == 0 && (index != 1 || virtual != 9*tagUnit) {
			t.Fatalf("returning lane banked idle time: index=%d virtual=%d", index, virtual)
		}
		counts[index]++
		if turn < 20 {
			early[index]++
		}
	}
	if counts[0] < 99 || counts[0] > 101 || early[0] < 1 || early[0] > 3 {
		t.Fatalf("shares after borrowing: total=%v first20=%v", counts, early)
	}
}

func TestChoose048TieAndIdle(t *testing.T) {
	lanes := []GrantLane048{{Weight: 1, Finish: 4}, {Weight: 64, Finish: 9, Eligible: true}, {Weight: 1, Finish: 5, Eligible: true}}
	index, virtual, finish, err := Choose048(9, lanes)
	if err != nil || index != 1 || virtual != 9 || finish != 9+tagUnit/64 {
		t.Fatalf("tie or eligibility mismatch: %d, %d, %d, %v", index, virtual, finish, err)
	}

	lanes = []GrantLane048{{Weight: 64}, {Weight: 1, Finish: math.MaxInt64}}
	index, virtual, finish, err = Choose048(math.MaxInt64, lanes)
	if err != nil || index != -1 || virtual != math.MaxInt64 || finish != 0 {
		t.Fatalf("idle mismatch: %d, %d, %d, %v", index, virtual, finish, err)
	}
}

func TestChoose048OverflowBoundary(t *testing.T) {
	virtual := int64(math.MaxInt64 - tagUnit)
	index, nextVirtual, nextFinish, err := Choose048(virtual, []GrantLane048{{Weight: 1, Eligible: true}})
	if err != nil || index != 0 || nextVirtual != virtual || nextFinish != math.MaxInt64 {
		t.Fatalf("exact boundary: %d, %d, %d, %v", index, nextVirtual, nextFinish, err)
	}
	for _, lanes := range [][]GrantLane048{
		{{Weight: 1, Eligible: true}},
		{{Weight: 1, Finish: math.MaxInt64, Eligible: true}},
	} {
		index, nextVirtual, nextFinish, err = Choose048(math.MaxInt64, lanes)
		if !errors.Is(err, store.ErrDenied) || index != -1 || nextVirtual != math.MaxInt64 || nextFinish != 0 {
			t.Fatalf("overflow accepted: %d, %d, %d, %v", index, nextVirtual, nextFinish, err)
		}
	}
}

func TestChoose048InvalidAndImmutable(t *testing.T) {
	tooMany := make([]GrantLane048, 65)
	for i := range tooMany {
		tooMany[i].Weight = 1
	}
	tests := []struct {
		name    string
		virtual int64
		lanes   []GrantLane048
	}{
		{"nil", 0, nil},
		{"empty", 0, []GrantLane048{}},
		{"too many", 0, tooMany},
		{"negative virtual", -1, []GrantLane048{{Weight: 1}}},
		{"zero weight", 0, []GrantLane048{{}}},
		{"negative weight", 0, []GrantLane048{{Weight: -1}}},
		{"large weight", 0, []GrantLane048{{Weight: 65}}},
		{"ineligible weight", 0, []GrantLane048{{Weight: 1}, {Weight: 65}}},
		{"negative finish", 0, []GrantLane048{{Weight: 1, Finish: -1}}},
		{"ineligible finish", 0, []GrantLane048{{Weight: 1}, {Weight: 1, Finish: -1}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			before := slices.Clone(test.lanes)
			index, virtual, finish, err := Choose048(test.virtual, test.lanes)
			if !errors.Is(err, store.ErrDenied) || index != -1 || virtual != test.virtual || finish != 0 {
				t.Fatalf("result=(%d,%d,%d,%v)", index, virtual, finish, err)
			}
			if !slices.Equal(test.lanes, before) {
				t.Fatal("input mutated")
			}
		})
	}
}
