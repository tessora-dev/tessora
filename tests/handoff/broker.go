package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync/atomic"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"example.com/tessora/internal/workload"
	sdk "example.com/tessora/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

type config struct {
	DSN, Phase, Bus, Control, Echo, Probe string
	Guest, KeepWriter                     bool
}
type workerConfig struct{ Bus, Echo, API, Session string }

func connect(url, user, password string) jetstream.JetStream {
	var nc *nats.Conn
	var err error
	if strings.Contains(url, ",") {
		nc, err = workload.ConnectBroker(url, nats.UserInfo(user, password), nats.RootCAs("roots"), nats.CustomInboxPrefix("_INBOX."+user), nats.DontRandomize())
		require(err == nil && nc.ConnectedServerName() == "js3", "not on B at startup")
	} else {
		nc, err = nats.Connect(url, nats.UserInfo(user, password), nats.RootCAs("cert"), nats.CustomInboxPrefix("_INBOX."+user), nats.NoReconnect())
	}
	require(err == nil, "JetStream connection failed")
	js, err := jetstream.New(nc)
	check(err)
	return js
}

// This runs in a separate executable invocation. Only worker-scoped
// credentials cross stdin. The database and scheduler login stay in the parent.
func runWorker() {
	var c workerConfig
	check(json.NewDecoder(os.Stdin).Decode(&c))
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	js := connect(c.Bus, "echo", c.Echo)
	defer js.Conn().Close()
	w := sdk.Worker{JS: js, API: c.API, Session: c.Session, Tenant: "acme", Namespace: "lab", Pool: "echo", Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 100, MemoryMiB: 64, Slots: 1}}}
	require(errors.Is(w.RunWhenReady(ctx, w.ControlReady), context.Canceled), "worker stopped unexpectedly")
	if strings.Contains(c.Bus, ",") {
		require(survived(js.Conn()), "worker failed to move")
		fmt.Fprintf(os.Stderr, "worker pid=%d js3 -> %s reconnects=%d\n", os.Getpid(), js.Conn().ConnectedServerName(), js.Conn().Stats().Reconnects)
	}
}

func runDispatch(ctx context.Context, b transport.Broker, c config, epoch uint64) error {
	return dispatchUntil(ctx, b, c, epoch, nil)
}
func dispatchUntil(ctx context.Context, b transport.Broker, c config, epoch uint64, cut func(int)) error {
	token := rand.Text()
	var denied, claims atomic.Int32
	var firstProbe atomic.Bool
	current := b.DB
	if c.Phase == "claim-race" {
		active, err := b.DB.PackCatalog.Load(next)
		if err != nil {
			return err
		}
		current.Pack = active
		firstProbe.Store(true)
	}
	handler := transport.Handler(b.DB, map[string]store.Principal{token: b.Workers["echo"]})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.Phase == "claim-race" && strings.HasSuffix(r.URL.Path, "/claim") {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			if rec.Code == http.StatusServiceUnavailable && rec.Header().Get("Retry-After") != "" {
				claims.Add(1)
			}
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
			return
		}
		if r.URL.Path != "/ready" {
			handler.ServeHTTP(w, r)
			return
		}
		// Route one probe to the active reader, then the claim to the retired one.
		reader := b.DB
		if firstProbe.Swap(false) {
			reader = current
		}
		if err := reader.CheckPack(r.Context(), b.Service); err != nil {
			if errors.Is(err, kernel.ErrConflict) {
				denied.Add(1)
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer api.Close()
	body, err := json.Marshal(workerConfig{c.Bus, c.Echo, api.URL, token})
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "./driver", "work")
	cmd.Stdin = bytes.NewReader(body)
	cmd.Env = []string{"TESSORA_HANDOFF=ephemeral"}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		return err
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	results, err := b.JS.Stream(ctx, "RESULTS")
	if err != nil {
		return err
	}
	work, err := b.JS.Stream(ctx, "WORK")
	if err != nil {
		return err
	}
	status := time.Now()
	for ctx.Err() == nil {
		r, err := results.Info(ctx)
		if err != nil {
			return err
		}
		d, err := work.Info(ctx)
		if err != nil {
			return err
		}
		if c.Phase == "hosts" && time.Since(status) > 4*time.Second {
			fmt.Fprintf(os.Stderr, "waiting WORK=%d RESULTS=%d expected=%d\n", d.State.Msgs, r.State.Msgs, epoch)
			con, e := b.JS.Consumer(ctx, "WORK", "work-acme-echo")
			if e == nil && d.Cluster != nil && con.CachedInfo().Cluster != nil {
				i := con.CachedInfo()
				fmt.Fprintf(os.Stderr, "work leader=%s durable=%s pending=%d floor=%d\n", d.Cluster.Leader, i.Cluster.Leader, i.NumAckPending, i.AckFloor.Stream)
			}
			status = time.Now()
		}
		if c.Phase == "blocked-pull" || c.Phase == "claim-race" {
			if denied.Load() < 2 {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			consumer, err := b.JS.Consumer(ctx, "WORK", "work-acme-echo")
			if err != nil {
				return err
			}
			info, err := consumer.Info(ctx)
			if err != nil {
				return err
			}
			if c.Phase == "claim-race" {
				if claims.Load() != 1 || info.Delivered.Consumer != 2 || info.NumAckPending != 1 || d.State.Msgs != 1 || r.State.Msgs != 1 {
					return errors.New("expected one retryable 503 and one unacknowledged dispatch")
				}
				fmt.Println("claim 503 after readiness, dispatch outstanding")
			} else if info.NumPending != 1 || info.NumAckPending != 0 || info.Delivered.Consumer != 1 {
				return errors.New("stale worker consumed a delivery")
			}
		} else if r.State.Msgs != epoch || d.State.Msgs != 0 {
			time.Sleep(100 * time.Millisecond)
			continue
		}

		if cut != nil {
			cut(cmd.Process.Pid)
			cut = nil
			epoch++
			continue
		}
		if err = cmd.Process.Signal(os.Interrupt); err != nil {
			return err
		}
		return cmd.Wait()
	}
	return ctx.Err()
}

// Simulate scheduler death exactly at the real acknowledgement boundary.
type crashBeforeAck struct{ jetstream.Msg }

func (crashBeforeAck) DoubleAck(context.Context) error { os.Exit(75); return nil }

func checkDelivery(m jetstream.Msg, epoch int, delivery uint64) {
	var msg struct {
		Epoch         int
		AttemptID, ID string
	}
	check(json.Unmarshal(m.Data(), &msg))
	meta, err := m.Metadata()
	check(err)
	require(meta.Stream == "RESULTS" && meta.NumDelivered == delivery && meta.Sequence.Stream == uint64(epoch) && msg.Epoch == epoch && msg.ID != "" && msg.ID == msg.AttemptID, "unexpected result delivery")
}

func brokerPhase(ctx context.Context, c config, db store.Store, p store.Principal, stage func(string, int64)) {
	worker := p
	worker.Pool, worker.Actor = "echo", "worker-echo"
	js := connect(c.Bus, "control", c.Control)
	defer js.Conn().Close()
	b := transport.Broker{DB: db, JS: js, Service: p, Workers: map[string]store.Principal{"echo": worker}}
	if c.Phase == "hosts" {
		split(ctx, c, b)
		return
	}
	if strings.HasPrefix(c.Phase, "ha-") {
		haPhase(ctx, c, b, stage)
		return
	}
	if c.Phase == "blocked-pull" || c.Phase == "claim-race" {
		consumer, err := js.Consumer(ctx, "RESULTS", "kernel-acme")
		check(err)
		_, err = b.NextResult(ctx, consumer)
		require(errors.Is(err, kernel.ErrConflict), "old reader pulled a delivery")
		check(runDispatch(ctx, b, c, 1))
		return
	}
	consumer, err := b.SetupHost(ctx)
	check(err)
	switch c.Phase {
	case "publisher-exit":
		plan, err := db.Pack.Compile([]byte(graph))
		check(err)
		rel, err := db.Publish(ctx, p, rand.Text(), []byte(graph), plan.LockDigest())
		check(err)
		r, err := db.Start(ctx, p, rand.Text(), rel.ID, "handoff", store.Object{"defect": false})
		check(err)
		require(r.Status == "WAITING", "no waiting parent")
		stage(next, 1)
		check(b.Relay(ctx, func() { os.Exit(73) }))
		require(false, "missing PubAck")
	case "first-worker":
		work, err := js.Stream(ctx, "WORK")
		check(err)
		msg, err := work.GetMsg(ctx, 1)
		check(err)
		var envelope struct{ ID, DispatchID string }
		check(json.Unmarshal(msg.Data, &envelope))
		require(envelope.ID != "" && envelope.DispatchID == envelope.ID && msg.Header.Get("Nats-Msg-Id") == envelope.ID, "wrong dispatch after relay exit")
		check(pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			if _, e := tx.Exec(ctx, "SELECT set_config('wf.tenant',$1,true),set_config('wf.ns',$2,true)", p.Tenant, p.Namespace); e != nil {
				return e
			}
			var ok bool
			e := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM wf.outbox WHERE tenant=$1 AND ns=$2 AND id=$3
 AND subject=$4 AND published_at IS NULL AND envelope=$5::jsonb AND owner_id IS NOT NULL)`, p.Tenant, p.Namespace, envelope.ID, msg.Subject, string(msg.Data)).Scan(&ok)
			if e != nil {
				return e
			}
			if !ok {
				return errors.New("no matching unmarked relay row")
			}
			return nil
		}))
		fmt.Println("WORK sequence 1 matches owned unmarked outbox")
		// Retry the exact dispatch after the dead relay's outbox lease.
		published := false
		for !published {
			check(b.Relay(ctx, func() { published = true }))
			if !published {
				time.Sleep(150 * time.Millisecond)
			}
		}
		check(runDispatch(ctx, b, c, 1))
		// The result is durable but no scheduler has consumed it.
		os.Exit(74)
	case "activate":
		check(db.CheckPack(ctx, p))
	case "redrive":
		check(db.Expire(ctx, p))
		check(b.Relay(ctx, nil))
	case "replacement":
		check(b.Relay(ctx, nil))
		check(runDispatch(ctx, b, c, 2))
		work, err := js.Consumer(ctx, "WORK", "work-acme-echo")
		check(err)
		info, err := work.Info(ctx)
		check(err)
		require(info.Delivered.Stream == 2 && info.Delivered.Consumer == 3 && info.NumAckPending == 0 && info.NumPending == 0, "lost or replaced dispatch after claim 503")
	case "late-result":
		m, err := b.NextResult(ctx, consumer)
		check(err)
		checkDelivery(m, 1, 1)
		var f struct{ TaskID, AttemptID string }
		check(json.Unmarshal(m.Data(), &f))
		_, err = db.Renew(ctx, worker, rand.Text(), f.TaskID, f.AttemptID, 1)
		require(errors.Is(err, store.ErrStale), "old lease renewed")
		check(b.Receive(ctx, m))
	case "commit-exit":
		// Shorten only the test consumer ACK deadline. The real worker lease
		// remains 60 seconds. Do not publish a second copy of the result.
		info, err := consumer.Info(ctx)
		check(err)
		settings := info.Config
		settings.AckWait = 3 * time.Second
		consumer, err = js.UpdateConsumer(ctx, "RESULTS", settings)
		check(err)
		m, err := b.NextResult(ctx, consumer)
		check(err)
		checkDelivery(m, 2, 1)
		check(b.Receive(ctx, crashBeforeAck{m}))
		require(false, "did not reach ACK boundary")
	case "replay":
		run, cancel := context.WithCancel(ctx)
		defer cancel()
		handled := false
		b.RunResults(run, consumer, func(m jetstream.Msg, err error) {
			check(err)
			checkDelivery(m, 2, 2)
			handled = true
			cancel()
		})
		require(handled, "no redelivery")
		info, err := consumer.Info(ctx)
		check(err)
		require(info.NumAckPending == 0 && info.NumPending == 0 && info.AckFloor.Stream == 2, "consumer not settled")
	case "resume":
		check(db.Tick(ctx, p))
		check(db.Tick(ctx, p))
		stage(old, 3)
	case "back":
		check(db.Tick(ctx, p))
	default:
		require(false, "unknown broker phase")
	}
	fmt.Println(c.Phase)
}
