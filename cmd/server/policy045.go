package main

import (
	"strconv"
	"strings"

	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
)

// The operator names every lane explicitly. A missing or repeated tenant
// cannot fall back to an unlimited dispatcher during a rolling restart.
type dispatchPolicy struct {
	gate    *transport.FairGate
	shared  *transport.DistributedGate
	pending uint64
}

func (p dispatchPolicy) lane(b transport.Broker) (*transport.TenantScheduler, error) {
	if p.shared != nil {
		return transport.NewDistributedLane(b, p.shared, p.pending)
	}
	if p.gate == nil {
		return transport.NewTenantScheduler([]transport.Broker{b})
	}
	return transport.NewFairLane(b, p.gate, p.pending)
}

func parseDispatchPolicy(raw string, names []string) (dispatchPolicy, error) {
	var off dispatchPolicy
	if raw == "" {
		return off, nil
	}
	if len(raw) > 4096 || len(names) < 2 || len(names) > 64 {
		return off, store.ErrDenied
	}
	parts := strings.Split(raw, ",")
	if len(parts) != len(names)+2 {
		return off, store.ErrDenied
	}
	number := func(s string) int {
		n, err := strconv.ParseUint(s, 10, 16)
		if err != nil || strconv.FormatUint(n, 10) != s {
			return 0
		}
		return int(n)
	}
	total, pending := number(parts[0]), number(parts[1])
	if pending < 1 || pending > 32 {
		return off, store.ErrDenied
	}
	expected := make(map[string]bool, len(names))
	for _, name := range names {
		expected[name] = true
	}
	shares := make(map[string]transport.Share, len(names))
	sum, lightest := 0, 64
	for _, field := range parts[2:] {
		items := strings.Split(field, ":")
		if len(items) != 3 || !expected[items[0]] {
			return off, store.ErrDenied
		}
		delete(expected, items[0])
		weight, rate := number(items[1]), number(items[2])
		if weight < 1 || weight > 64 || rate < 1 || rate > total {
			return off, store.ErrDenied
		}
		sum += weight
		lightest = min(lightest, weight)
		shares[items[0]] = transport.Share{Weight: weight, Rate: rate}
	}
	// Leave margin for the smallest share within the bounded grant wait.
	if total*lightest < 4*sum {
		return off, store.ErrDenied
	}
	gate, err := transport.NewFairGate(total, shares)
	if err != nil {
		return off, err
	}
	return dispatchPolicy{gate: gate, pending: uint64(pending)}, nil
}
