package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	hashpkg "hash"

	"example.com/tessora/internal/kernel"
	"github.com/gowebpki/jcs"
)

// Match the wf/v1 JCS encoding of a complete State while streaming the
// only variable-length history field. Parse the top-level key, since user
// data can itself contain a member named Events.
type arrayHash struct {
	digest  hashpkg.Hash
	suffix  []byte
	started bool
}

func canonicalBytes(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, ErrEvidence
	}
	b, err := jcs.Transform(raw)
	if err != nil {
		return nil, ErrEvidence
	}
	return b, nil
}

func checkpointHash(s kernel.State) (*arrayHash, error) {
	s.Events = nil
	b, err := canonicalBytes(s)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if _, err = dec.Token(); err != nil {
		return nil, ErrEvidence
	}
	for dec.More() {
		key, e := dec.Token()
		if e != nil {
			return nil, ErrEvidence
		}
		var raw json.RawMessage
		if dec.Decode(&raw) != nil {
			return nil, ErrEvidence
		}
		if key == "Events" {
			if string(raw) != "null" {
				return nil, ErrEvidence
			}
			end := dec.InputOffset()
			d := &arrayHash{digest: sha256.New(), suffix: b[end:]}
			d.digest.Write(b[:end-4])
			d.digest.Write([]byte("["))
			return d, nil
		}
	}
	return nil, ErrEvidence
}

func legacyHash(run string) (*arrayHash, error) {
	b, err := canonicalBytes([]string{run})
	if err != nil {
		return nil, err
	}
	d := &arrayHash{digest: sha256.New(), suffix: []byte("]")}
	d.digest.Write(b[:len(b)-1])
	d.digest.Write([]byte(",["))
	return d, nil
}
func (d *arrayHash) add(ev kernel.Event) error {
	b, err := canonicalBytes(ev)
	if err != nil {
		return err
	}
	if d.started {
		d.digest.Write([]byte(","))
	}
	d.started = true
	d.digest.Write(b)
	return nil
}
func (d *arrayHash) finish() string {
	d.digest.Write([]byte("]"))
	d.digest.Write(d.suffix)
	return hex.EncodeToString(d.digest.Sum(nil))
}

// Build a private page while validating all rows in its span. Discard
// lookahead payloads. A pre-030 mark needs the old tuple proof as well.
type eventWindow struct {
	coldTail      *eventView
	head          chainHead
	start         pageMark
	end, limit    int
	list          []eventInfo
	more, matched bool
	legacy        *arrayHash
	fold, proof   string
}

func (w *eventWindow) observe(g int, run string, ev kernel.Event) error {
	if g < w.start.Gen || g > w.end {
		return nil
	}
	if len(w.list) >= w.limit {
		w.more = true
		return nil
	}
	var err error
	if ev.Sequence == 1 {
		w.fold = eventSeed(run)
		if g == w.start.Gen && w.start.Seq > 0 && w.start.Stamp == "" {
			w.legacy, err = legacyHash(run)
			if err != nil {
				return err
			}
		}
	}
	w.fold, err = w.head.foldEvents(w.fold, []kernel.Event{ev})
	if err != nil {
		return err
	}
	if g == w.start.Gen && ev.Sequence <= w.start.Seq {
		if w.legacy != nil {
			if err = w.legacy.add(ev); err != nil {
				return err
			}
		}
		if ev.Sequence == w.start.Seq {
			proof := w.fold
			if w.legacy != nil {
				proof = w.legacy.finish()
			}
			w.matched = proof == w.start.Proof
			w.proof = w.fold
		}
		return nil
	}
	w.list = append(w.list, eventInfo{g, run, ev.Sequence, ev.Type})
	w.proof = w.fold
	return nil
}

func (w *eventWindow) apply(out *chainPage, m *pageMark) error {
	if w.start.Seq > 0 && !w.matched {
		return kernel.ErrConflict
	}
	out.Events, out.More = w.list, w.more
	if n := len(w.list); n > 0 {
		last := w.list[n-1]
		m.Gen, m.Seq = last.Generation, last.Sequence
		m.Stamp = "span"
	}
	if w.proof != "" {
		m.Proof = w.proof
	}
	return nil
}
