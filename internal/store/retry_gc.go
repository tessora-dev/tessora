package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// RetryCursor is a paging hint only. Losing it just restarts a pass.
type RetryCursor struct {
	at         time.Time
	lane, item string
}

// PruneRetries examines at most 64 old rows. A live failure remains available
// even when its delay has elapsed. Never take a run or task lock during GC.
func (db Store) PruneRetries(ctx context.Context, p Principal, cursor *RetryCursor) (int, error) {
	if p.Pool != "" || p.Role != "" || cursor == nil {
		return 0, ErrDenied
	}
	var next RetryCursor
	var scanned, deleted int
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `WITH page AS MATERIALIZED (
 SELECT x.* FROM wf.sweep_retry x WHERE tenant=$1 AND ns=$2 AND retry_at < $3
 AND (retry_at,lane,item)>($4,$5,$6)
 ORDER BY retry_at,lane,item LIMIT 64
 ), obsolete AS MATERIALIZED (
 SELECT x.* FROM page q JOIN wf.sweep_retry x USING (tenant,ns,lane,item,generation,retry_at)
 WHERE (x.lane='timer' AND NOT EXISTS (
 SELECT FROM wf.timers t JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(t.tenant,t.ns,t.run_id)
 WHERE t.tenant=$1 AND t.ns=$2 AND t.id=x.item AND NOT t.cancelled AND t.fired_at IS NULL
 AND r.revision<=x.generation))
 OR (x.lane='lease' AND NOT EXISTS (
 SELECT FROM wf.tasks t WHERE t.tenant=$1 AND t.ns=$2 AND t.id=x.item
 AND t.state='RUNNING' AND t.epoch<=x.generation))
 FOR UPDATE OF x SKIP LOCKED
 ), removed AS (
 DELETE FROM wf.sweep_retry x USING obsolete o
 WHERE (x.tenant,x.ns,x.lane,x.item,x.generation,x.retry_at) =
 (o.tenant,o.ns,o.lane,o.item,o.generation,o.retry_at) RETURNING 1
 )
 SELECT (SELECT count(*) FROM removed),(SELECT count(*) FROM page),
 coalesce(t.retry_at,$4),coalesce(t.lane,''),coalesce(t.item,'')
 FROM (SELECT 1) seed LEFT JOIN (SELECT * FROM page ORDER BY retry_at DESC,lane DESC,item DESC LIMIT 1) t ON true`,
			p.Tenant, p.Namespace, db.now().Add(-24*time.Hour), cursor.at, cursor.lane, cursor.item).Scan(&deleted, &scanned, &next.at, &next.lane, &next.item)
	})
	if err != nil {
		return 0, err
	}
	if scanned < 64 {
		next = RetryCursor{}
	}
	*cursor = next
	return deleted, nil
}

// MaintainRetries runs separately from sweep and dispatch. A slow database
// neither blocks the next turn nor accumulates cleanup jobs.
func (db Store) MaintainRetries(ctx context.Context, p Principal, report func(int, error)) {
	var cursor RetryCursor
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for ctx.Err() == nil {
		slot, cancel := context.WithTimeout(ctx, 2*time.Second)
		n, err := db.PruneRetries(slot, p, &cursor)
		cancel()
		report(n, err)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
