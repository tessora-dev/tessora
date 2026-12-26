package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"os"
	"strings"
	"time"

	"example.com/tessora/internal/transport"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// The diagnostic client is pinned to the minority's still-running server.
// It has no fallback and uses a separate test-only path.
func minorityProbe(ctx context.Context, c config) jetstream.JetStream {
	nc, err := nats.Connect(c.Probe, nats.NoReconnect(), nats.RootCAs("roots"), nats.UserInfo("control", c.Control))
	check(err)
	require(nc.ConnectedServerName() == "js3", "wrong minority target")
	js, err := jetstream.New(nc)
	check(err)
	ack, err := js.Publish(ctx, "fixture.probe", []byte("before"), jetstream.WithMsgID(rand.Text()))
	check(err)
	require(ack.Sequence == 1 && ack.Stream == "HOSTCHECK", "no baseline ACK")
	return js
}

func majorityOnly(ctx context.Context, b transport.Broker, minor jetstream.JetStream) {
	majorityWrite(ctx, b)
	probe, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	ack, err := minor.Publish(probe, "fixture.probe", []byte("minority"), jetstream.WithMsgID(rand.Text()))
	require(err != nil && ack == nil && minor.Conn().ConnectedServerName() == "js3" && minor.Conn().FlushTimeout(time.Second) == nil, "minority ACK or disconnected probe")
}

func majorityWrite(ctx context.Context, b transport.Broker) {
	// The canary elects independently of WORK and RESULTS. Wait for its
	// own live leader before issuing the single publication.
	waitFor(ctx, func() bool {
		if !survived(b.JS.Conn()) || !b.Ready(ctx) {
			return false
		}
		probe, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		st, err := b.JS.Stream(probe, "HOSTCHECK")
		if err != nil {
			return false
		}
		cluster := st.CachedInfo().Cluster
		return current(cluster, 1) && (cluster.Leader == "js1" || cluster.Leader == "js2")
	}, "no majority")
	fmt.Fprintln(os.Stderr, "canary quorum ready")
	leader := resultsLeader(ctx, b, 1)
	require(leader == "js1" || leader == "js2", "wrong leader")
	ack, err := b.JS.Publish(ctx, "fixture.probe", []byte("majority"), jetstream.WithMsgID(rand.Text()))
	check(err)
	require(ack.Sequence == 2 && ack.Stream == "HOSTCHECK", "majority missing write")
}

// Target only the original endpoint. A fallback to the new primary
// would hide a stale writer or a standby that never came back.
func rebuiltEndpoint(ctx context.Context, dsn string) {
	cfg, err := pgx.ParseConfig(dsn)
	check(err)
	require(len(cfg.Fallbacks) == 1 && cfg.ValidateConnect != nil, "unexpected endpoints")
	cfg.Fallbacks = nil
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err == nil {
		conn.Close(ctx)
	}
	var ce *pgconn.ConnectError
	require(errors.As(err, &ce) && strings.Contains(err.Error(), "read only connection"), "original endpoint not fenced after rebuild")
}

// Inspect both streams and both durables. All configured members must
// have rejoined the same group and applied every pending entry.
func restored(ctx context.Context, b transport.Broker) bool {
	probe, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	full := func(cluster *jetstream.ClusterInfo) bool {
		if !current(cluster, 2) {
			return false
		}
		names := map[string]bool{cluster.Leader: true}
		for _, peer := range cluster.Replicas {
			names[peer.Name] = true
		}
		return names["js1"] && names["js2"] && names["js3"]
	}
	for _, name := range []string{"HOSTCHECK", "WORK", "RESULTS"} {
		st, e := b.JS.Stream(probe, name)
		if e != nil || !full(st.CachedInfo().Cluster) {
			return false
		}
		if name == "HOSTCHECK" {
			if st.CachedInfo().State.Msgs != 3 {
				return false
			}
			continue
		}
		durable := "work-acme-echo"
		if name == "RESULTS" {
			durable = "kernel-acme"
		}
		con, e := b.JS.Consumer(probe, name, durable)
		if e != nil || !full(con.CachedInfo().Cluster) {
			return false
		}
		info := con.CachedInfo()
		if info.NumAckPending != 0 || info.NumPending != 0 || info.AckFloor.Stream != 2 {
			return false
		}
	}
	fmt.Println(`{"restored":true}`)
	return true
}
