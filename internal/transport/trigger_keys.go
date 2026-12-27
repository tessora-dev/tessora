package transport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/trigger"
)

func keyFingerprint(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

// The key directory is trusted host storage. A control command supplies
// only a fingerprint. Neither JSON nor a broker envelope contains a key.
func (h *triggerHost) material(fingerprint string) ([]byte, error) {
	if len(fingerprint) != 64 {
		return nil, store.ErrDenied
	}
	if _, err := hex.DecodeString(fingerprint); err != nil {
		return nil, store.ErrDenied
	}
	if len(h.key) == 32 && keyFingerprint(h.key) == fingerprint {
		return h.key, nil
	}
	raw, err := h.read("trigger-" + h.def.ID + "." + fingerprint)
	if err != nil || len(raw) != 32 || keyFingerprint(raw) != fingerprint {
		return nil, store.ErrEvidence
	}
	return raw, nil
}

func (h *triggerHost) loadKeys(ctx context.Context) error {
	k, err := h.db.TriggerKeySet(ctx, h.scope, h.def)
	if err != nil {
		return err
	}
	if k.Generation == 0 {
		raw, err := h.read("trigger-" + h.def.ID)
		if err != nil || len(raw) != 32 {
			return store.ErrDenied
		}
		h.key = append([]byte(nil), raw...)
		h.def.KeyHash = keyFingerprint(raw)
		return nil
	}
	h.def.KeyHash = k.Anchor
	if k.Previous == k.Anchor {
		raw, err := h.read("trigger-" + h.def.ID)
		if err != nil || keyFingerprint(raw) != k.Anchor {
			return store.ErrEvidence
		}
		h.key = append([]byte(nil), raw...)
	}
	for _, f := range []string{k.Current, k.Previous} {
		if f != "" {
			if _, err = h.material(f); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *triggerHost) decode(ctx context.Context, raw []byte, hdr http.Header, at time.Time) (trigger.Event, string, int64, error) {
	var zero trigger.Event
	k, err := h.db.TriggerKeySet(ctx, h.scope, h.def)
	if err != nil {
		return zero, "", 0, err
	}
	missing := false
	for _, f := range []string{k.Current, k.Previous} {
		if f == "" {
			continue
		}
		key, err := h.material(f)
		if err != nil {
			// A partially provisioned replica may still verify the other
			// allowed key. It cannot quarantine without checking both.
			missing = true
			continue
		}
		e, err := h.def.Address(h.scope).Decode(raw, hdr, key, at)
		if err == nil {
			return e, f, k.Generation, nil
		}
	}
	if missing {
		return zero, "", k.Generation, store.ErrEvidence
	}
	return zero, "", k.Generation, trigger.ErrEvent
}

// After old producers have switched, freeze a stream high-water mark.
// New traffic can continue while the durable consumer drains that prefix.
func (h *triggerHost) probe(action string) func(context.Context, string) (int64, error) {
	return func(ctx context.Context, f string) (int64, error) {
		if _, err := h.material(f); err != nil {
			return 0, err
		}
		if h.consumer == nil || action == "stageKey" {
			return 0, nil
		}
		if action == "cutoverKey" {
			info, err := h.stream.Info(ctx)
			if err != nil {
				return 0, err
			}
			return int64(info.State.LastSeq), nil
		}
		info, err := h.consumer.Info(ctx)
		if err != nil {
			return 0, err
		}
		return int64(info.AckFloor.Stream), nil
	}
}
