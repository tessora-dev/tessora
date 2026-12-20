package m2

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
)

// Health belongs to one authenticated scope. Scope IDs and evidence are
// never promoted to metric labels. Supply observations from the owning ports.
type health struct {
	QueueSeconds, ReconcileSeconds, ExpiredGrants, UnresolvedHolds, QuotaRefusals, OrphanPreparations, StaleResults, RejectedSignatures, SchedulerSkips, DuplicateEffects uint64
	Headroom                                                                                                                                                              int64
}

type storageDay struct{ Rows, Bytes, Free int64 }
type forecast struct {
	BytesPerRow, InsertsPerSecond, DailyGrowth, Days float64
	Level                                            string
}

// Eight consecutive, UTC end-of-day samples give seven deltas. A shrinking
// file never earns admission credit. Keep a full day of space in reserve.
func capacity(days [8]storageDay) (forecast, error) {
	var f forecast
	for i, d := range days {
		if d.Rows < 0 || d.Bytes < 0 || d.Free < 0 || i > 0 && d.Rows < days[i-1].Rows {
			return f, errors.New("invalid nonce inventory")
		}
		if i > 0 {
			f.DailyGrowth = max(f.DailyGrowth, float64(d.Bytes-days[i-1].Bytes))
		}
	}
	d := days[7]
	if d.Rows > 0 {
		f.BytesPerRow = float64(d.Bytes) / float64(d.Rows)
	}
	f.InsertsPerSecond = float64(d.Rows-days[6].Rows) / 86400
	f.DailyGrowth = max(f.DailyGrowth, float64(d.Bytes-days[0].Bytes)/7)
	f.Days = math.Inf(1)
	if f.DailyGrowth > 0 {
		f.Days = float64(d.Free) / f.DailyGrowth
	}
	switch {
	case d.Free == 0 || f.Days <= 1:
		f.Level = "shed"
	case f.Days < 7:
		f.Level = "critical"
	case f.Days < 30:
		f.Level = "warning"
	default:
		f.Level = "normal"
	}
	return f, nil
}

func (h health) dispatchable() bool { return h.Headroom >= 0 && h.DuplicateEffects == 0 }

func (h health) export(w io.Writer) error {
	for _, g := range []struct {
		name  string
		value uint64
	}{
		{"queue_age_seconds", h.QueueSeconds}, {"reconciliation_age_seconds", h.ReconcileSeconds},
		{"expired_grants", h.ExpiredGrants}, {"unresolved_holds", h.UnresolvedHolds}, {"quota_refusals", h.QuotaRefusals},
		{"orphan_preparations", h.OrphanPreparations}, {"stale_results", h.StaleResults},
		{"rejected_signatures", h.RejectedSignatures}, {"scheduler_skips", h.SchedulerSkips}, {"duplicate_effects", h.DuplicateEffects},
	} {
		if _, err := fmt.Fprintf(w, "tessora_%s %d\n", g.name, g.value); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "tessora_headroom %d\n", h.Headroom)
	return err
}

// Aggregate over committed, scoped audit rows only. No identifiers or
// attacker-controlled column values can become a label.
func (s store) sendMetrics(ctx context.Context, w io.Writer) error {
	if s.role != "audit" {
		return denied
	}
	var allow, fence int64
	err := s.with(ctx, func(tx *transaction) error {
		return tx.row(`select count(*) filter(where outcome='allow'),count(*) filter(where outcome='fence') from audit where action='send'`).Scan(&allow, &fence)
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "tessora_decisions_total{action=\"send\",outcome=\"allow\"} %d\ntessora_decisions_total{action=\"send\",outcome=\"fence\"} %d\n", allow, fence)
	return err
}
