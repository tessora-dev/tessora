package trigger

import (
	"bytes"
	"testing"
	"time"
)

func TestEventBinding(t *testing.T) {
	now := time.Unix(123456, 0)
	a := Address{"tenant", "lab", "sensor", "webhook"}
	key := bytes.Repeat([]byte{4}, 32)
	e := Event{"e1", map[string]any{"text": "sensor"}}
	body, h, err := a.Encode(e, key, now)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := a.Decode(body, h, key, now); err != nil || out.ID != "e1" {
		t.Fatal(out, err)
	}
	for _, b := range []Address{{"other", "lab", "sensor", "webhook"}, {"tenant", "qa", "sensor", "webhook"}, {"tenant", "lab", "b", "webhook"}, {"tenant", "lab", "sensor", "custom"}, {"tenant", "*", "sensor", "webhook"}} {
		if _, err := b.Decode(body, h, key, now); err == nil {
			t.Fatal("cross route", b)
		}
	}
	for _, drift := range []time.Duration{-301 * time.Second, 301 * time.Second} {
		if _, err := a.Decode(body, h, key, now.Add(drift)); err == nil {
			t.Fatal("clock")
		}
	}
	if _, err := a.Decode(bytes.ReplaceAll(body, []byte("e1"), []byte("e2")), h, key, now); err == nil {
		t.Fatal("id tamper")
	}
	h.Add(Signature, h.Get(Signature))
	if _, err := a.Decode(body, h, key, now); err == nil {
		t.Fatal("two signatures")
	}
	for _, invalid := range []any{"s\x00", int64(9007199254740993), struct{ Z, A string }{"z", "a"}} {
		e.Input["text"] = invalid
		if _, _, err := a.Encode(e, key, now); err == nil {
			t.Fatal("nonportable event")
		}
	}
}

func TestReceiptNumericRoundTrip(t *testing.T) {
	a := Address{"tenant", "lab", "sensor", "jetstream"}.Versioned(1)
	key := bytes.Repeat([]byte{4}, 32)
	at := time.Unix(100, 0)
	ev := Event{"event-1", map[string]any{"count": 42, "metrics": []any{3.75, int64(9007199254740991), 1.1e-8}}}
	data, h, err := a.Encode(ev, key, at)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := a.Decode(data, h, key, at)
	if err != nil {
		t.Fatal(err)
	}
	original, err := ev.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if receipt, err := decoded.Receipt(); err != nil || original != receipt || len(receipt.Digest) != 64 {
		t.Fatal("numeric receipt drift", err)
	}
	ev.Input["count"] = 43
	if changed, err := ev.Receipt(); err != nil || changed.Digest == original.Digest {
		t.Fatal("mutation missed", err)
	}
	if _, err := (Event{}).Receipt(); err == nil {
		t.Fatal("invalid event accepted")
	}
}
