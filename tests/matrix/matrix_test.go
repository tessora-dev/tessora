// Package matrix exercises the durable handoff with synthetic workloads.
// All credentials and listeners are created by tests/matrix.sh.
package matrix

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/tessora/internal/verify"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
)

type config struct{ Seed, Clients, Workers, WarmupSeconds, MeasureSeconds, Repetitions, DuplicatePercent int }
type cell struct {
	Clients, Workers int
	Shared           bool
}
type window struct {
	cell
	Rep                                                                                  int
	ElapsedMS, DrainMS, P50us, P95us, P99us, QueueP95us, LockP95us                       int64
	Success, Retries, Failed, Timeouts, Effects, DistinctEffects, Decisions, Reads, Cost int
	PerSecond, MicroUSDPerSuccess                                                        float64
}

func (w window) valid(n int) bool {
	return n > 0 && w.Success == n && w.Failed == 0 && w.Timeouts == 0 && w.Effects == n/4 && w.DistinctEffects == w.Effects && w.Decisions == n/4 && w.Reads == n/4 && w.Cost == 95*n/4 && w.Retries >= n/20
}
func TestDuplicateEffect(t *testing.T) {
	w := window{Success: 80, Effects: 20, DistinctEffects: 20, Reads: 20, Decisions: 20, Cost: 1900, Retries: 4}
	if !w.valid(80) {
		t.Fatal("control")
	}
	w.Effects++
	w.PerSecond = 1e9
	if w.valid(80) {
		t.Fatal("duplicate effect")
	}
}

type job struct {
	Key, Root string
	Kind      int
	Start     int64
}
type sample struct {
	latency, queue, lock int64
	err                  error
}
type service struct {
	pool    *pgxpool.Pool
	pending sync.Map
}

func (s *service) dispose(ctx context.Context, j job) (int64, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback(ctx)
	start := time.Now()
	_, e = tx.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended($1,60))", j.Root)
	wait := time.Since(start).Microseconds()
	if e != nil {
		return wait, e
	}
	var cost int
	var evidence string
	switch j.Kind {
	case 0:
		evidence = fmt.Sprintf("%x", sha256.Sum256([]byte(j.Key)))
	case 1:
		cost = 95
		e = tx.QueryRow(ctx, "select value from matrix.lookup where id=1").Scan(&evidence)
		if e != nil {
			return wait, e
		}
	case 2:
		evidence = "synthetic-approval"
	case 3:
		evidence = "protected"
	default:
		return wait, errors.New("kind")
	}
	tag, e := tx.Exec(ctx, "insert into matrix.receipts values($1,$2,$3,$4,$5) on conflict do nothing", j.Key, j.Root, j.Kind, cost, evidence)
	if e != nil {
		return wait, e
	}
	if tag.RowsAffected() == 1 {
		if _, e = tx.Exec(ctx, "insert into matrix.usage values($1,$2) on conflict(root) do update set cost=matrix.usage.cost+excluded.cost", j.Root, cost); e != nil {
			return wait, e
		}
		switch j.Kind {
		case 2:
			_, e = tx.Exec(ctx, "insert into matrix.decisions values($1,'wait'),($1,'approve')", j.Key)
		case 3: // The simulator deliberately has no uniqueness constraint.
			_, e = tx.Exec(ctx, "insert into matrix.provider values($1)", j.Key)
		}
		if e != nil {
			return wait, e
		}
	}
	return wait, tx.Commit(ctx)
}
func (s *service) handle(m *nats.Msg) {
	var j job
	if json.Unmarshal(m.Data, &j) != nil {
		m.Term()
		return
	}
	q := time.Now().UnixMicro() - j.Start
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	wait, e := s.dispose(ctx, j)
	if e == nil {
		e = m.AckSync(nats.Context(ctx))
	}
	if ch, ok := s.pending.Load(j.Key); ok {
		select {
		case ch.(chan sample) <- sample{time.Now().UnixMicro() - j.Start, q, wait, e}:
		default:
		}
	}
}
func check(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func TestMatrix(t *testing.T) {
	dsn := os.Getenv("MATRIX_DSN")
	if dsn == "" {
		t.Skip("tests/matrix.sh")
	}
	f, e := verify.ProfileFiles(os.Getenv("TESSORA_VERIFY_ROOT"))
	check(t, e)
	raw := f["engineering/fixtures/benchmark.json"]
	var cfg config
	check(t, json.Unmarshal(raw, &cfg))
	if !verify.FixtureShape(raw, f["engineering/contracts/benchmark.schema.json"]) || cfg != (config{60, 64, 8, 60, 300, 5, 5}) {
		t.Fatal("reference")
	}
	mode := os.Getenv("MATRIX_MODE")
	if mode == "smoke" {
		cfg.MeasureSeconds = 1
		cfg.WarmupSeconds = 1
	}
	if mode == "restart" || mode == "database" || mode == "broker" {
		cfg.Repetitions = 1
	}
	ctx := t.Context()
	pc, e := pgxpool.ParseConfig(dsn)
	check(t, e)
	if pc.ConnConfig.Host != "127.0.0.1" || pc.ConnConfig.Database != "matrix" {
		t.Fatal("disposable local database required")
	}
	pc.MaxConns = 64
	pool, e := pgxpool.NewWithConfig(ctx, pc)
	check(t, e)
	t.Cleanup(pool.Close)
	_, e = pool.Exec(ctx, `create schema matrix;
 create table matrix.receipts(k text primary key,root text,kind int,cost int,evidence text);
 create table matrix.usage(root text primary key,cost int);
 create table matrix.lookup(id int,value text);
 insert into matrix.lookup values(1,'record');
 create table matrix.provider(k text);
 create table matrix.decisions(k text,action text);`)
	check(t, e)
	var db string
	check(t, pool.QueryRow(ctx, "select concat_ws('/',version(),current_setting('fsync'),current_setting('synchronous_commit'),current_setting('max_wal_size'))").Scan(&db))
	t.Log(db, mode, cfg)
	reconnected := make(chan struct{}, 1)
	opts := []nats.Option{nats.NoReconnect()}
	if mode == "broker" {
		opts = []nats.Option{nats.ReconnectWait(100 * time.Millisecond), nats.MaxReconnects(120), nats.ReconnectHandler(func(*nats.Conn) {
			select {
			case reconnected <- struct{}{}:
			default:
			}
		})}
	}
	nc, e := nats.Connect(os.Getenv("MATRIX_NATS"), opts...)
	check(t, e)
	t.Cleanup(nc.Close)
	js, e := nc.JetStream(nats.MaxWait(15 * time.Second))
	check(t, e)
	var cells []cell
	for _, shared := range []bool{false, true} {
		for _, clients := range []int{1, 16, cfg.Clients} {
			for _, workers := range []int{1, cfg.Workers} {
				cells = append(cells, cell{clients, workers, shared})
			}
		}
	}
	if mode == "restart" || mode == "database" || mode == "broker" {
		cells = cells[len(cells)-1:]
	}
	rng := rand.New(rand.NewPCG(uint64(cfg.Seed), 1))
	rng.Shuffle(len(cells), func(i, j int) { cells[i], cells[j] = cells[j], cells[i] })
	for idx, c := range cells {
		t.Run(fmt.Sprintf("cell%02d", idx), func(t *testing.T) {
			t.Parallel()
			sub := fmt.Sprintf("jobs%d", idx)
			_, e := js.AddStream(&nats.StreamConfig{Name: sub, Subjects: []string{sub}, Storage: nats.FileStorage, Retention: nats.WorkQueuePolicy, Replicas: 1, MaxBytes: 16 << 20, Discard: nats.DiscardNew})
			check(t, e)
			svc := service{pool: pool}
			start := func() []*nats.Subscription {
				var list []*nats.Subscription
				for range c.Workers {
					s, e := js.QueueSubscribe(sub, sub, svc.handle, nats.Durable(sub), nats.ManualAck(), nats.AckExplicit(), nats.AckWait(30*time.Second), nats.MaxAckPending(256))
					check(t, e)
					list = append(list, s)
				}
				return list
			}
			subs := start()
			for rep := 0; rep <= cfg.Repetitions; rep++ {
				seconds := cfg.MeasureSeconds
				if rep == 0 {
					seconds = cfg.WarmupSeconds
				}
				w := window{cell: c, Rep: rep}
				prefix := fmt.Sprintf("%s.%d.", sub, rep)
				var latency, queue, lock []int64
				r := rand.New(rand.NewPCG(60, uint64(rep)))
				begin := time.Now()
				total := 0
				for tick := 0; tick < seconds; tick += 5 {
					time.Sleep(time.Until(begin.Add(time.Duration(tick) * time.Second)))
					if rep == 1 && tick == seconds/2 {
						cut := time.Now()
						switch mode {
						case "database":
							conn, e := pool.Acquire(ctx)
							check(t, e)
							var killed bool
							check(t, pool.QueryRow(ctx, "select pg_terminate_backend($1)", int(conn.Conn().PgConn().PID())).Scan(&killed))
							if !killed || conn.Ping(ctx) == nil {
								t.Fatal("session survived")
							}
							conn.Release()
							check(t, pool.Ping(ctx))
						case "broker":
							check(t, os.WriteFile(os.Getenv("MATRIX_CUT"), nil, 0600))
							select {
							case <-reconnected:
							case <-time.After(15 * time.Second):
								t.Fatal("broker reconnect")
							}
							_, e := js.ConsumerInfo(sub, sub)
							check(t, e)
						case "restart":
							for _, s := range subs {
								check(t, s.Unsubscribe())
							}
							subs = start()
						}
						if mode != "smoke" && mode != "full" {
							t.Logf("cut=%s elapsed=%ds resumed=%s", mode, tick, time.Since(cut))
						}
					}
					order := r.Perm(80)
					duplicates := r.Perm(80)
					work := make(chan int, 80)
					results := make(chan sample, 80)
					for _, id := range order {
						work <- id
					}
					close(work)
					var wg sync.WaitGroup
					var retries atomic.Int64
					for range c.Clients {
						wg.Add(1)
						go func() {
							defer wg.Done()
							for id := range work {
								k := fmt.Sprintf("%s%d", prefix, tick*80+id)
								root := k
								if c.Shared {
									root = prefix + "shared"
								}
								ch := make(chan sample, 2)
								svc.pending.Store(k, ch)
								b, _ := json.Marshal(job{k, root, id % 4, time.Now().UnixMicro()})
								count := 1
								if duplicates[id] < 4 {
									count++
								}
								var v sample
								for attempt := range count {
									if _, v.err = js.Publish(sub, b); v.err != nil {
										break
									}
									select {
									case v = <-ch:
										if attempt > 0 && v.err == nil {
											retries.Add(1)
										}
									case <-time.After(20 * time.Second):
										v.err = context.DeadlineExceeded
									}
									if v.err != nil {
										break
									}
								}
								svc.pending.Delete(k)
								results <- v
							}
						}()
					}
					wg.Wait()
					close(results)
					for v := range results {
						if v.err != nil {
							if errors.Is(v.err, context.DeadlineExceeded) {
								w.Timeouts++
							} else {
								w.Failed++
							}
							t.Log(v.err)
							continue
						}
						latency = append(latency, v.latency)
						queue = append(queue, v.queue)
						lock = append(lock, v.lock)
					}
					total += 80
					w.Retries += int(retries.Load())
				}
				end := begin.Add(time.Duration(seconds) * time.Second)
				time.Sleep(time.Until(end))
				info, e := js.ConsumerInfo(sub, sub)
				check(t, e)
				if info.NumPending != 0 || info.NumAckPending != 0 {
					t.Fatal("not drained")
				}
				w.DrainMS = time.Since(end).Milliseconds()
				elapsed := time.Since(begin)
				w.ElapsedMS = elapsed.Milliseconds()
				w.Success = len(latency)
				w.PerSecond = float64(w.Success) / elapsed.Seconds()
				check(t, pool.QueryRow(ctx, `select count(*),count(distinct k) from matrix.provider where k like $1`, prefix+"%").Scan(&w.Effects, &w.DistinctEffects))
				check(t, pool.QueryRow(ctx, "select count(*) from matrix.decisions where action='approve' and k like $1", prefix+"%").Scan(&w.Decisions))
				var charged, committed int
				check(t, pool.QueryRow(ctx, "select count(*),coalesce(sum(cost),0),count(*) filter(where kind=1) from matrix.receipts where k like $1", prefix+"%").Scan(&committed, &w.Cost, &w.Reads))
				check(t, pool.QueryRow(ctx, "select coalesce(sum(cost),0) from matrix.usage where root like $1", prefix+"%").Scan(&charged))
				if charged != w.Cost || committed != total || !w.valid(total) {
					t.Fatalf("invariant %+v committed=%d charged=%d", w, committed, charged)
				}
				w.MicroUSDPerSuccess = float64(w.Cost) / float64(w.Success)
				pct := func(v []int64, p int) int64 { slices.Sort(v); return v[(len(v)*p-1)/100] }
				w.P50us = pct(latency, 50)
				w.P95us = pct(latency, 95)
				w.P99us = pct(latency, 99)
				w.QueueP95us = pct(queue, 95)
				w.LockP95us = pct(lock, 95)
				if rep > 0 {
					b, _ := json.Marshal(w)
					t.Log("WINDOW", string(b))
				}
			}
		})
	}
}
