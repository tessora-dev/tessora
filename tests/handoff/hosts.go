package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func survived(nc *nats.Conn) bool {
	name := nc.ConnectedServerName()
	return nc.Stats().Reconnects > 0 && (name == "js1" || name == "js2")
}

func waitFor(ctx context.Context, condition func() bool, msg string) {
	for ctx.Err() == nil {
		if condition() {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	require(false, msg)
}

// Put the RESULTS leader on the host to be lost, before admitting work.
// Step down only the empty test stream. Never change membership or replicas.
func place(ctx context.Context, b transport.Broker) {
	end, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	waitFor(end, func() bool {
		probe, stop := context.WithTimeout(end, time.Second)
		defer stop()
		st, err := b.JS.Stream(probe, "RESULTS")
		if err != nil || !current(st.CachedInfo().Cluster, 2) || !b.Ready(end) {
			return false
		}
		if st.CachedInfo().Cluster.Leader == "js3" {
			return true
		}
		_, err = b.JS.Conn().Request("$JS.API.STREAM.LEADER.STEPDOWN.RESULTS", []byte("{}"), time.Second)
		check(err)
		time.Sleep(850 * time.Millisecond)
		return false
	}, "RESULTS not on js3")
}

func split(ctx context.Context, c config, b transport.Broker) {
	b.StreamReplicas = 3
	db, p, nc := b.DB, b.Service, b.JS.Conn()
	signal := func(data any, step string) {
		check(json.NewEncoder(os.Stdout).Encode(data))
		var actual string
		_, e := fmt.Fscanln(os.Stdin, &actual)
		require(e == nil && actual == step, "invalid phase")
	}
	primary := func(name string) bool {
		probe, stop := context.WithTimeout(ctx, 2*time.Second)
		defer stop()
		var ok bool
		return db.Pool.QueryRow(probe, "SELECT current_setting('cluster_name')=$1 AND NOT pg_is_in_recovery() AND NOT current_setting('transaction_read_only')::boolean", name).Scan(&ok) == nil && ok && db.CheckPack(probe, p) == nil
	}
	bootstrap(ctx, b)
	con, err := b.SetupHost(ctx)
	check(err)
	require(primary("original"), "not on original primary")
	place(ctx, b)
	fmt.Fprintln(os.Stderr, "R3 leader placed")
	plan, err := db.Pack.Compile([]byte(graph))
	check(err)
	rel, err := db.Publish(ctx, p, rand.Text(), []byte(graph), plan.LockDigest())
	check(err)
	start := func(key string) {
		r, e := db.Start(ctx, p, rand.Text(), rel.ID, key, store.Object{"defect": false})
		check(e)
		require(r.Status == "WAITING", "no waiting parent")
		check(b.Relay(ctx, nil))
		fmt.Fprintln(os.Stderr, "relay", key)
	}
	apply := func(seq uint64) {
		m, e := b.NextResult(ctx, con)
		check(e)
		meta, e := m.Metadata()
		check(e)
		var fact struct {
			Epoch         int
			ID, AttemptID string
		}
		check(json.Unmarshal(m.Data(), &fact))
		require(meta.Sequence.Stream == seq && meta.NumDelivered == 1 && fact.Epoch == 1 && fact.ID != "" && fact.ID == fact.AttemptID, "unexpected delivery")
		check(b.Receive(ctx, m))
		check(db.Tick(ctx, p))
		check(db.Tick(ctx, p))
	}
	var minority jetstream.JetStream
	expected := uint64(1)
	if c.Guest {
		ack, e := b.JS.Publish(ctx, "fixture.probe", []byte("guest baseline"), jetstream.WithMsgID(rand.Text()))
		check(e)
		require(ack.Stream == "HOSTCHECK" && ack.Sequence == 1, "guest missing baseline")
		expected = 3
	} else if c.Probe != "" {
		minority = minorityProbe(ctx, c)
		defer minority.Conn().Close()
		expected = 3
	}
	if c.Guest {
		printPlacement(ctx, b)
	}
	start("handoff")
	check(dispatchUntil(ctx, b, c, 1, func(pid int) {
		require(resultsLeader(ctx, b, 2) == "js3" && nc.ConnectedServerName() == "js3" && nc.Stats().Reconnects == 0, "initial leader or connection moved")
		signal(map[string]any{"prepared": os.Getpid(), "worker": pid, "postgres": "original", "leader": "js3"}, "gap")
		if minority != nil || c.Guest {
			if c.Guest {
				majorityWrite(ctx, b)
			} else {
				majorityOnly(ctx, b, minority)
			}
			signal(map[string]bool{"majority": true}, "fenced")
		}
		if c.Guest && c.KeepWriter {
			require(primary("original"), "unexpected loss of writer")
			signal(map[string]bool{"retained": true}, "promoted")
			require(primary("original") && survived(nc) && b.Ready(ctx), "retained service unavailable")
		} else {
			// Flush stale sockets, then require an actual read-only rejection from
			// pgx. A timeout or an unreachable database cannot pass this check.
			gap, stop := context.WithTimeout(ctx, 9*time.Second)
			defer stop()
			waitFor(gap, func() bool {
				err := db.CheckPack(gap, p)
				require(err != nil, "no-writer interval accepted")
				var ce *pgconn.ConnectError
				return errors.As(err, &ce) && strings.Contains(err.Error(), "read only connection")
			}, "no read-only refusal from standby")
			signal(map[string]bool{"blocked": true}, "promoted")
			waitFor(ctx, func() bool { return survived(nc) && primary("survivor") && b.Ready(ctx) }, "service unavailable after promotion")
		}
		leader := resultsLeader(ctx, b, 1)
		require(leader == "js1" || leader == "js2", "election failed")
		if minority != nil {
			rebuiltEndpoint(ctx, c.DSN)
		}
		apply(1)
		start("after")
	}))
	apply(2)
	info, err := con.Info(ctx)
	check(err)
	require(info.AckFloor.Stream == 2 && info.NumPending == 0 && info.NumAckPending == 0 && info.Delivered.Consumer == 2, "durable drift")
	st, err := b.JS.Stream(ctx, "RESULTS")
	check(err)
	if c.Guest {
		printPlacement(ctx, b)
	}
	positive, e := b.JS.Publish(ctx, "fixture.probe", []byte("quorum probe"), jetstream.WithMsgID(rand.Text()))
	check(e)
	require(positive.Stream == "HOSTCHECK" && positive.Sequence == expected, "missing probe ACK")
	signal(map[string]any{"recovered": os.Getpid(), "broker": nc.ConnectedServerName(), "leader": st.CachedInfo().Cluster.Leader, "reconnects": nc.Stats().Reconnects, "ack": info.AckFloor.Stream}, "minority")
	if minority != nil || c.Guest {
		waitFor(ctx, func() bool { return restored(ctx, b) }, "incomplete rejoin")
		return
	}
	waitFor(ctx, func() bool { return nc.ConnectedServerName() == "js1" && !b.Ready(ctx) }, "minority ready")
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ack, err := b.JS.Publish(probe, "fixture.probe", []byte("quorum probe"), jetstream.WithMsgID(rand.Text()))
	require(ack == nil && err != nil && nc.IsConnected() && !b.Ready(ctx), "minority acknowledged")
	check(json.NewEncoder(os.Stdout).Encode(map[string]bool{"minority": true}))
}

// Wait for placement on an isolated canary before installing real streams.
// Only an idempotent, identical test stream can be retried here.
func bootstrap(ctx context.Context, b transport.Broker) {
	boot, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cfg := jetstream.StreamConfig{Name: "HOSTCHECK", Subjects: []string{"fixture.probe"}, Replicas: 3}
	created := false
	waitFor(boot, func() bool {
		probe, stop := context.WithTimeout(boot, 3*time.Second)
		defer stop()
		if !created {
			if _, err := b.JS.CreateStream(probe, cfg); err != nil {
				return false
			}
			created = true
		}
		st, err := b.JS.Stream(probe, cfg.Name)
		return err == nil && current(st.CachedInfo().Cluster, 2)
	}, "no R3 placement")
}

// Log actual placements instead of inferring every leader from RESULTS.
func printPlacement(ctx context.Context, b transport.Broker) {
	for _, item := range []struct{ stream, durable string }{{"WORK", "work-acme-echo"}, {"RESULTS", "kernel-acme"}} {
		st, e := b.JS.Stream(ctx, item.stream)
		check(e)
		co, e := b.JS.Consumer(ctx, item.stream, item.durable)
		check(e)
		s, d := st.CachedInfo().Cluster, co.CachedInfo().Cluster
		require(current(s, 1) && current(d, 1), "no current stream or durable quorum")
		fmt.Fprintf(os.Stderr, "%s=%s %s=%s\n", item.stream, s.Leader, item.durable, d.Leader)
	}
}
