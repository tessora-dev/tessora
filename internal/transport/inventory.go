package transport

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/trigger"
)

// RecoveryCapture inspects the frozen original stream without provisioning,
// claiming, acknowledging, deleting or republishing any message.
func RecoveryCapture(cuts []store.EventCut, js jetstream.JetStream, read func(string) ([]byte, error)) store.Capture {
	return store.Capture{Cuts: cuts, Inspect: func(ctx context.Context, a trigger.Address, cut store.EventCut, hash string, apply func(uint64, trigger.Event) error) (uint64, error) {
		if js == nil || read == nil {
			return 0, store.ErrEvidence
		}
		key, err := read("trigger-" + a.ID + "." + hash)
		if err != nil || keyFingerprint(key) != hash {
			return 0, store.ErrEvidence
		}
		subject := a.Subject()
		name := fmt.Sprintf("TR_%x", sha256.Sum256([]byte(subject)))
		stream, err := js.Stream(ctx, name)
		if err != nil {
			return 0, err
		}
		consumer, err := stream.Consumer(ctx, "start")
		if err != nil {
			return 0, err
		}
		sample := func() (uint64, error) {
			s, err := stream.Info(ctx)
			if err != nil {
				return 0, err
			}
			c, err := consumer.Info(ctx)
			if err != nil {
				return 0, err
			}
			if !s.Created.Equal(cut.Created) || len(s.Config.Subjects) != 1 || s.Config.Subjects[0] != subject || s.Config.Retention != jetstream.WorkQueuePolicy || s.State.LastSeq != uint64(len(cut.Events)) || c.Config.Durable != "start" || c.Config.FilterSubject != subject || c.Config.AckPolicy != jetstream.AckExplicitPolicy || c.AckFloor.Stream > s.State.LastSeq {
				return 0, store.ErrEvidence
			}
			return c.AckFloor.Stream, nil
		}
		floor, err := sample()
		if err != nil {
			return 0, err
		}
		for seq := floor + 1; seq <= uint64(len(cut.Events)); seq++ {
			m, e := stream.GetMsg(ctx, seq)
			if errors.Is(e, jetstream.ErrMsgNotFound) {
				continue
			} // out-of-order ACK requires SQL proof
			if e != nil {
				return 0, e
			}
			if m.Sequence != seq || m.Subject != subject {
				return 0, store.ErrEvidence
			}
			ev, e := a.Decode(m.Data, http.Header(m.Header), key, m.Time)
			if e != nil {
				return 0, store.ErrEvidence
			}
			if e = apply(seq, ev); e != nil {
				return 0, e
			}
		}
		if after, e := sample(); e != nil || after != floor {
			return 0, store.ErrEvidence
		}
		return floor, nil
	}}
}
