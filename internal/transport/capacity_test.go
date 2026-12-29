package transport

import (
	"os"
	"runtime"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Only for a dedicated Linux PostgreSQL fixture. Attribute the kernel RSS
// high-water mark to fresh scheduler backends, never the seeding admin.
// Scope temp bytes to the disposable database. No application role is
// granted permission to inspect processes.
func capacityPhase(l *lab, label string, more ...*pgxpool.Pool) func() {
	if os.Getenv("TESSORA_CAPACITY") != "1" {
		return func() {}
	}
	t, ctx := l.t, l.t.Context()
	pools := append([]*pgxpool.Pool{l.db.Pool}, more...)
	for _, pool := range pools {
		pool.Reset()
		check(t, pool.Ping(ctx))
	}
	temp := func() int64 {
		var n int64
		check(t, l.admin.QueryRow(ctx, "SELECT temp_bytes FROM pg_stat_database WHERE datname=current_database()").Scan(&n))
		return n
	}
	// Publish seeding statistics before opening the measurement window.
	_, err := l.admin.Exec(ctx, "SELECT pg_stat_force_next_flush()")
	check(t, err)
	before := temp()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	peak := m.HeapAlloc
	stop, done := make(chan struct{}), make(chan struct{})
	var sampled, waiting int
	var sampleErr error
	tick := 10 * time.Millisecond
	if label == "mixed" {
		tick = 250 * time.Millisecond
	}
	go func() {
		defer close(done)
		timer := time.NewTicker(tick)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-timer.C:
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapAlloc)
				var blocked bool
				sampleErr = l.admin.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND usename='scheduler' AND wait_event_type='Lock')").Scan(&blocked)
				if sampleErr != nil {
					return
				}
				sampled++
				if blocked {
					waiting++
				}
			}
		}
	}()
	finished := false
	t.Cleanup(func() {
		if !finished {
			close(stop)
			<-done
		}
	})
	start := time.Now()
	return func() {
		elapsed := time.Since(start)
		close(stop)
		<-done
		finished = true
		check(t, sampleErr)
		runtime.ReadMemStats(&m)
		peak = max(peak, m.HeapAlloc)
		var high int64
		// Capture every still-connected backend from these pools, including
		// the second connection used in the lock contention exercise.
		var ids []int64
		for _, pool := range pools {
			idle := pool.AcquireAllIdle(ctx)
			for _, c := range idle {
				ids = append(ids, int64(c.Conn().PgConn().PID()))
				_, e := c.Exec(ctx, "SELECT pg_stat_force_next_flush()")
				c.Release()
				check(t, e)
			}
		}
		check(t, l.admin.QueryRow(ctx, `SELECT max(substring(pg_read_file('/proc/'||pid||'/status',0,8192) FROM 'VmHWM:[[:space:]]+([0-9]+)')::bigint)
 FROM pg_stat_activity WHERE datname=current_database() AND usename='scheduler' AND pid=ANY($1::bigint[])`, ids).Scan(&high))
		delta := temp() - before
		if high <= 0 || delta < 0 {
			t.Fatal("invalid capacity sample")
		}
		t.Logf("capacity phase=%s pg_hwm_kib=%d heap_bytes=%d temp_bytes=%d lock_samples=%d samples=%d elapsed_us=%d backends=%d", label, high, peak, delta, waiting, sampled, elapsed.Microseconds(), len(ids))
	}
}
