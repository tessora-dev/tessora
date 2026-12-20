package native

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

type Mapping struct {
	Name, Hash string
	Preimage   any
}

func mapping(letter string, v any) Mapping {
	c, _ := Canonical(v)
	h := sha256.Sum256(c)
	name := letter + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(h[:16]))
	return Mapping{name, Digest(v), v}
}

type Channel struct {
	Stream, Consumer Mapping
	Subjects, Filter string
}

func (b Binding) Channels(pool, class string) ([]Channel, error) {
	if !b.valid() || !token.MatchString(pool) || !token.MatchString(class) {
		return nil, Denied
	}
	p := b.Prefix() + "."
	var out []Channel
	for _, f := range []struct{ family, s, c, all, filter string }{
		{"work", "w", "c", p + "work.*.*", p + "work." + pool + "." + class},
		{"result", "r", "d", p + "result.*.*.*", p + "result.*.*.*"},
		{"effect", "e", "f", p + "effect.*", p + "effect.*"},
		{"cancel", "x", "k", p + "runtime.*.*.*.cancel", b.Runtime() + ".cancel"},
	} {
		out = append(out, Channel{mapping(f.s, []string{b.Tenant, b.Namespace, f.family}), mapping(f.c, f.filter), f.all, f.filter})
	}
	return out, nil
}

// Provision is controller-only. Existing configurations must match. Never
// edit an active consumer or reset its delivery cursor during recovery.
func (c Channel) Provision(ctx context.Context, js jetstream.JetStream, slots int, record func(Mapping) error) (jetstream.Consumer, error) {
	if slots < 1 || slots > 1<<20 {
		return nil, Denied
	}
	for _, m := range []Mapping{c.Stream, c.Consumer} {
		if e := record(m); e != nil {
			return nil, e
		}
	}
	stream, e := js.CreateStream(ctx, jetstream.StreamConfig{Name: c.Stream.Name, Subjects: []string{c.Subjects}, Storage: jetstream.FileStorage, Replicas: 3, Discard: jetstream.DiscardNew, Retention: jetstream.WorkQueuePolicy})
	if e != nil {
		return nil, e
	}
	return stream.CreateConsumer(ctx, jetstream.ConsumerConfig{Durable: c.Consumer.Name, FilterSubject: c.Filter, AckPolicy: jetstream.AckExplicitPolicy, AckWait: 90 * time.Second, MaxAckPending: 2 * slots})
}
func (c Channel) Next() string {
	return "$JS.API.CONSUMER.MSG.NEXT." + c.Stream.Name + "." + c.Consumer.Name
}
func (c Channel) AckPrefix() string { return "$JS.ACK." + c.Stream.Name + "." + c.Consumer.Name + "." }

// Pull one delivery using only NEXT, a private subscription and filtered
// ACK rights. Runtime credentials require no consumer management permissions.
func (c Channel) Pull(ctx context.Context, nc *nats.Conn, inbox string) (*nats.Msg, error) {
	sub, e := nc.SubscribeSync(inbox)
	if e != nil {
		return nil, e
	}
	defer sub.Unsubscribe()
	if e = nc.PublishRequest(c.Next(), inbox, []byte(`{"batch":1,"expires":2000000000}`)); e != nil {
		return nil, e
	}
	msg, e := sub.NextMsgWithContext(ctx)
	if e != nil {
		return nil, e
	}
	if msg.Subject != c.Filter || !strings.HasPrefix(msg.Reply, c.AckPrefix()) {
		return nil, fmt.Errorf("unexpected delivery on %s", c.Consumer.Name)
	}
	return msg, nil
}
func (c Channel) Publish(ctx context.Context, js jetstream.JetStream, subject, id string, data []byte) error {
	if len(c.Stream.Name) != 27 || !token.MatchString(id) {
		return Denied
	}
	prefix := map[byte]string{'w': "work", 'r': "result", 'x': "cancel"}[c.Stream.Name[0]]
	if prefix == "" {
		return Denied
	}
	if prefix == "result" {
		parts := strings.Split(subject, ".")
		if len(parts) != 8 || !token.MatchString(parts[5]) {
			return Denied
		}
		prefix += "." + parts[5]
	}
	ack, e := js.Publish(ctx, subject, data, jetstream.WithMsgID(prefix+"."+id), jetstream.WithExpectStream(c.Stream.Name))
	if e != nil {
		return e
	}
	if ack.Stream != c.Stream.Name || ack.Sequence == 0 {
		return Denied
	}
	return nil
}
