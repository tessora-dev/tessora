package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// Require a real quorum, including the durable consumer. During election a
// server can report cluster metadata before it has a current follower.
func resultsLeader(ctx context.Context, b transport.Broker, followers int) string {
	for ctx.Err() == nil {
		probe, cancel := context.WithTimeout(ctx, time.Second)
		st, e := b.JS.Stream(probe, "RESULTS")
		if e == nil {
			info := st.CachedInfo()
			if info.Config.Replicas == 3 && info.State.Msgs == 1 && info.State.LastSeq == 1 && current(info.Cluster, followers) {
				consumer, err := b.JS.Consumer(probe, "RESULTS", "kernel-acme")
				if err == nil && current(consumer.CachedInfo().Cluster, followers) {
					cancel()
					return info.Cluster.Leader
				}
			}
		}
		cancel()
		time.Sleep(150 * time.Millisecond)
	}
	require(false, "no current RESULTS quorum")
	return ""
}
func current(c *jetstream.ClusterInfo, n int) bool {
	if c == nil || c.Leader == "" || len(c.Replicas) != 2 {
		return false
	}
	for _, r := range c.Replicas {
		if r.Current && !r.Offline && r.Lag == 0 {
			n--
		}
	}
	return n <= 0
}

func haPhase(ctx context.Context, c config, b transport.Broker, stage func(string, int64)) {
	b.StreamReplicas = 3
	db, p := b.DB, b.Service
	switch c.Phase {
	case "ha-start":
		consumer, err := b.SetupHost(ctx)
		check(err)
		wrong := b
		wrong.StreamReplicas = 1
		if _, err = wrong.SetupHost(ctx); !errors.Is(err, jetstream.ErrStreamNameAlreadyInUse) {
			require(false, "expected stream configuration rejection")
		}
		consumer, err = b.SetupHost(ctx)
		check(err)
		for _, name := range []string{"AGENTS", "NOTIFICATIONS", "WORK", "RESULTS"} {
			st, e := b.JS.Stream(ctx, name)
			check(e)
			require(st.CachedInfo().Config.Replicas == 3, "stream downgraded")
		}
		settings := consumer.CachedInfo().Config
		// Force a real second delivery while the first handler waits in SQL.
		settings.AckWait = 4 * time.Second
		_, err = b.JS.UpdateConsumer(ctx, "RESULTS", settings)
		check(err)
		plan, err := db.Pack.Compile([]byte(graph))
		check(err)
		rel, err := db.Publish(ctx, p, rand.Text(), []byte(graph), plan.LockDigest())
		check(err)
		r, err := db.Start(ctx, p, rand.Text(), rel.ID, "handoff", store.Object{"defect": false})
		check(err)
		require(r.Status == "WAITING", "missing parent")
		stage(next, 1)
		check(b.Relay(ctx, nil))
		check(runDispatch(ctx, b, c, 1))
		fmt.Println(resultsLeader(ctx, b, 2))
	case "ha-standby", "ha-readonly":
		require(errors.Is(db.CheckPack(ctx, p), store.ErrReadOnly), "read-only scheduler ready")
		con, e := b.JS.Consumer(ctx, "RESULTS", "kernel-acme")
		check(e)
		_, e = b.NextResult(ctx, con)
		require(errors.Is(e, store.ErrReadOnly), "standby attempted pull")
		fmt.Println("read-only blocked")
	case "ha-activate":
		check(db.AdoptPack(ctx, p))
		check(db.CheckPack(ctx, p))
		fmt.Println(resultsLeader(ctx, b, 2))
	case "ha-promoted":
		check(db.CheckPack(ctx, p))
		leader := resultsLeader(ctx, b, 1)
		st, err := b.JS.Stream(ctx, "RESULTS")
		check(err)
		raw, err := st.GetMsg(ctx, 1)
		check(err)
		var fact struct {
			TaskID, AttemptID string
			Epoch             int
		}
		check(json.Unmarshal(raw.Data, &fact))
		require(fact.Epoch == 1 && fact.AttemptID != "" && fact.TaskID != "", "missing original attempt")
		// Act as the original worker under the upgraded reader. Retry
		// the same renewal to check the durable receipt after promotion.
		key := rand.Text()
		renew := func() time.Time {
			until, e := db.Renew(ctx, b.Workers["echo"], key, fact.TaskID, fact.AttemptID, fact.Epoch)
			check(e)
			return until
		}
		until := renew()
		require(!until.IsZero() && until.Equal(renew()), "renewal receipt drift")
		fmt.Println(leader)
	case "ha-a", "ha-b":
		consumer, err := b.JS.Consumer(ctx, "RESULTS", "kernel-acme")
		check(err)
		for {
			m, e := b.NextResult(ctx, consumer)
			if ctx.Err() != nil {
				check(ctx.Err())
			}
			if errors.Is(e, nats.ErrTimeout) || errors.Is(e, jetstream.ErrNoMessages) {
				continue
			}
			check(e)
			delivery := uint64(1)
			if c.Phase == "ha-a" {
				delivery = 2
			}
			checkDelivery(m, 1, delivery)
			check(b.Receive(ctx, m))
			fmt.Println(c.Phase, "acked", delivery)
			return
		}
	case "ha-finish":
		consumer, err := b.JS.Consumer(ctx, "RESULTS", "kernel-acme")
		check(err)
		info, err := consumer.Info(ctx)
		check(err)
		require(info.NumPending == 0 && info.NumAckPending == 0 && info.AckFloor.Stream == 1 && info.Delivered.Consumer == 2, "unexpected ACK state")
		check(db.Tick(ctx, p))
		check(db.Tick(ctx, p))
		fmt.Println("settled")
	default:
		panic("unknown HA phase")
	}
}
