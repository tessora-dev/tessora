package transport

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/telemetry"
)

type Broker struct {
	JS            jetstream.JetStream
	DB            store.Store
	Service       store.Principal
	Workers       map[string]store.Principal
	RedeliverEcho bool
	// StreamReplicas selects single-node lab streams (zero or one) or R3.
	StreamReplicas int
}

// WorkPending is how many dispatches of a pool the broker hands out before
// a Runtime has claimed or returned them: twice the pool's slots, as the
// specification sizes a work consumer. A Runtime acknowledges a dispatch as
// soon as its claim is granted, so this does not limit the tasks in hand.
func WorkPending(slots int) int { return 2 * max(1, slots) }

func (b Broker) Setup(ctx context.Context) (jetstream.Consumer, error) {
	return b.setup(ctx, false)
}

// SetupHost is an explicit startup operation. Provision JetStream before
// activating a staged reader. Rebuild requires the new reader fence.
func (b Broker) SetupHost(ctx context.Context) (jetstream.Consumer, error) {
	return b.setup(ctx, true)
}

func (b Broker) setup(ctx context.Context, host bool) (jetstream.Consumer, error) {
	replicas := b.StreamReplicas
	if replicas == 0 {
		replicas = 1
	}
	if replicas != 1 && replicas != 3 {
		return nil, errors.New("unsupported stream replication")
	}
	for _, cfg := range []jetstream.StreamConfig{
		{Name: "AGENTS", Subjects: []string{"agent.v1.*.*"}, Retention: jetstream.WorkQueuePolicy, MaxMsgSize: 65536},
		{Name: "NOTIFICATIONS", Subjects: []string{"notify.v1.*.human"}, MaxAge: 7 * 24 * time.Hour},
		{Name: "WORK", MaxMsgsPerSubject: 32, Discard: jetstream.DiscardNew, DiscardNewPerSubject: true, Subjects: []string{"cmd.v1.*.*.pure"}, Retention: jetstream.WorkQueuePolicy, MaxMsgSize: 65536},
		{Name: "RESULTS", Subjects: []string{"evt.v1.*.*.result"}, Retention: jetstream.LimitsPolicy, MaxAge: 24 * time.Hour, MaxMsgSize: 65536},
	} {
		// Create is idempotent for matching streams. Setup must never
		// reconfigure an existing quorum or lower its replication factor.
		cfg.Replicas = replicas
		if err := b.createStream(ctx, cfg); err != nil {
			return nil, err
		}
	}
	for pool := range b.Workers {
		_, err := b.JS.CreateOrUpdateConsumer(ctx, "WORK", jetstream.ConsumerConfig{Durable: "work-" + b.Service.Tenant + "-" + pool, FilterSubject: "cmd.v1." + b.Service.Tenant + "." + pool + ".pure", AckPolicy: jetstream.AckExplicitPolicy, AckWait: 90 * time.Second, MaxDeliver: 10, MaxAckPending: WorkPending(b.DB.PoolSlots(pool))})
		if err != nil {
			return nil, err
		}
	}
	c, err := b.JS.CreateOrUpdateConsumer(ctx, "RESULTS", jetstream.ConsumerConfig{Durable: "kernel-" + b.Service.Tenant, FilterSubject: "evt.v1." + b.Service.Tenant + ".*.result", AckPolicy: jetstream.AckExplicitPolicy, AckWait: 90 * time.Second, MaxDeliver: 10, MaxAckPending: 4})
	if err != nil {
		return nil, err
	}
	if host && b.DB.PackCatalog != nil {
		if err := b.DB.AdoptPack(ctx, b.Service); err != nil {
			return nil, err
		}
	}
	if err := b.DB.Rebuild(ctx, b.Service); err != nil {
		return nil, err
	}
	return c, nil
}

// Creating an R3 stream can race cluster formation. Retry only the
// idempotent stream create, never adoption, dispatches or effects.
func (b Broker) createStream(ctx context.Context, cfg jetstream.StreamConfig) error {
	if cfg.Replicas == 3 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
	}
	for {
		stream, err := b.JS.CreateStream(ctx, cfg)
		if err == nil {
			if stream.CachedInfo().Config.Replicas != cfg.Replicas {
				return errors.New("stream replication mismatch")
			}
			return nil
		}
		var api *jetstream.APIError
		// JetStream 10005: no suitable peers yet for placement.
		if cfg.Replicas != 3 || !errors.As(err, &api) || api.ErrorCode != 10005 {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (b Broker) Relay(ctx context.Context, afterAck func()) error {
	d, err := b.DB.Take(ctx, b.Service)
	if err != nil || d.ID == "" {
		return err
	}
	return b.publish(ctx, d, afterAck)
}
func (b Broker) publish(ctx context.Context, d store.Delivery, afterAck func()) error {
	h := http.Header{}
	h.Set("traceparent", d.Traceparent)
	h.Set("tracestate", d.Tracestate)
	ctx, span := telemetry.Receive(ctx, h, "outbox.publish")
	defer span.End()
	if _, err := b.JS.PublishMsg(ctx, &nats.Msg{Subject: d.Subject, Data: d.Data, Header: nats.Header(telemetry.Headers(ctx))}, jetstream.WithMsgID(d.ID)); err != nil {
		return err
	}
	if afterAck != nil {
		afterAck()
	}
	// A worker can claim the dispatch while PostgreSQL is failing over.
	// Once claimed, Take cannot select it again. Retain the real PubAck
	// across a short outage and retry only the owner-guarded SQL mark.
	markCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for delay := 100 * time.Millisecond; ; delay = min(2*delay, time.Second) {
		err := b.DB.Published(markCtx, b.Service, d)
		if err == nil || errors.Is(err, store.ErrStale) || errors.Is(err, store.ErrDenied) || errors.Is(err, store.ErrHidden) {
			return err
		}
		select {
		case <-markCtx.Done():
			return errors.Join(err, markCtx.Err())
		case <-time.After(delay):
		}
	}
}

type result struct {
	ID, Tenant, Namespace, Kind, ExecutionID, TaskID, DispatchID, Pool, AttemptID, Status string
	Epoch                                                                                 int
	Payload                                                                               store.Object
	Retryable                                                                             bool
}

// NextResult keeps retired readers from draining a shared durable consumer's
// delivery budget. Apply still checks under the database lock after the pull.
func (b Broker) NextResult(ctx context.Context, c jetstream.Consumer) (jetstream.Msg, error) {
	if err := b.DB.CheckPack(ctx, b.Service); err != nil {
		return nil, err
	}
	return c.Next(jetstream.FetchMaxWait(time.Second))
}

// RunResults bounds the number of deliveries held across a reader switch
// to one. Report only acknowledged results as handled.
func (b Broker) RunResults(ctx context.Context, c jetstream.Consumer, report func(jetstream.Msg, error)) {
	for ctx.Err() == nil {
		m, err := b.NextResult(ctx, c)
		if errors.Is(err, jetstream.ErrNoMessages) || errors.Is(err, nats.ErrTimeout) {
			continue
		}
		if err == nil {
			err = b.Receive(ctx, m)
		}
		if ctx.Err() != nil {
			return
		}
		report(m, err)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}

func (b Broker) Receive(ctx context.Context, msg jetstream.Msg) error {
	ctx, span := telemetry.Receive(ctx, http.Header(msg.Headers()), "result.commit")
	defer span.End()
	var f result
	if !registry.Decode("message", msg.Data(), &f) || f.Kind != "result" {
		return msg.Term()
	}
	p, ok := b.Workers[f.Pool]
	if !ok || p.Tenant != f.Tenant || p.Namespace != f.Namespace || p.Pool != f.Pool || msg.Subject() != "evt.v1."+p.Tenant+"."+p.Pool+".result" || msg.Headers().Get("Nats-Msg-Id") != f.ID {
		return msg.Term()
	}
	err := b.DB.Apply(ctx, p, f.ID, store.Result{Run: f.ExecutionID, Task: f.TaskID, Dispatch: f.DispatchID, Attempt: f.AttemptID, Epoch: f.Epoch, Status: f.Status, Payload: f.Payload, Retryable: f.Retryable && f.Status == "failure"})
	if err != nil && !errors.Is(err, store.ErrStale) && !errors.Is(err, store.ErrReused) && !errors.Is(err, store.ErrHidden) {
		return errors.Join(err, msg.NakWithDelay(time.Second))
	}
	// Exercise inbox idempotency independently of publisher deduplication.
	if b.RedeliverEcho && f.Pool == "echo" && err == nil {
		meta, e := msg.Metadata()
		if e != nil {
			return e
		}
		if meta.NumDelivered == 1 {
			return msg.Nak()
		}
	}
	return msg.DoubleAck(ctx)
}

// ReconcileDispatch is for offline recovery under a committed namespace fence.
// Leave the message untouched for independent review, including on conflicts.
func (b Broker) ReconcileDispatch(ctx context.Context, p store.Principal, epoch string, msg jetstream.Msg) error {
	if !p.Valid() || p.Tenant != b.Service.Tenant || p.Namespace != b.Service.Namespace || p.Role != "recovery" || p.Pool != "" {
		return store.ErrDenied
	}
	meta, err := msg.Metadata()
	if err != nil || meta.Stream != "WORK" {
		return store.ErrEvidence
	}
	var f struct{ ID, Kind, Tenant, Namespace, Pool, DispatchID string }
	ids := msg.Headers().Values(jetstream.MsgIDHeader)
	if !registry.Decode("message", msg.Data(), &f) || f.Kind != "dispatch" ||
		f.Tenant != p.Tenant || f.Namespace != p.Namespace ||
		f.DispatchID != f.ID || len(ids) != 1 || ids[0] != f.ID {
		return store.ErrEvidence
	}
	return b.DB.ReconcileDispatch(ctx, p, epoch, meta.Sequence.Stream, store.Delivery{ID: f.ID, Pool: f.Pool, Subject: msg.Subject(), Data: msg.Data()})
}

// Ready checks the configured data plane, including the result durable.
// Cluster metadata is a readiness signal only. A write still requires its ACK.
func (b Broker) Ready(ctx context.Context) bool {
	if b.StreamReplicas != 3 && b.StreamReplicas != 1 && b.StreamReplicas != 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for _, name := range []string{"WORK", "RESULTS"} {
		if name == "RESULTS" && b.StreamReplicas != 3 {
			break
		}
		st, err := b.JS.Stream(ctx, name)
		if err != nil {
			return false
		}
		if b.StreamReplicas == 3 {
			info := st.CachedInfo()
			cfg := info.Config
			if cfg.Replicas != 3 || cfg.Storage != jetstream.FileStorage || !quorum(info.Cluster) {
				return false
			}
			if name == "WORK" && (cfg.MaxMsgsPerSubject < 1 || cfg.MaxMsgsPerSubject > 32 || !cfg.DiscardNewPerSubject || cfg.Discard != jetstream.DiscardNew || cfg.Retention != jetstream.WorkQueuePolicy) {
				return false
			}
		}
	}
	con, err := b.JS.Consumer(ctx, "RESULTS", "kernel-"+b.Service.Tenant)
	return err == nil && (b.StreamReplicas != 3 || quorum(con.CachedInfo().Cluster))
}

func quorum(c *jetstream.ClusterInfo) bool {
	if c == nil || c.Leader == "" || len(c.Replicas) != 2 {
		return false
	}
	for _, peer := range c.Replicas {
		if peer != nil && peer.Name != "" && peer.Name != c.Leader && !peer.Offline && peer.Current {
			return true
		}
	}
	return false
}
