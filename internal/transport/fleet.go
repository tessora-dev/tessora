package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"time"

	"example.com/tessora/internal/store"
	"github.com/gowebpki/jcs"
)

type fleetHost struct {
	base, target *triggerHost
	plan         store.Fleet
	session      store.Replica
}

func (b Broker) prepareFleet(ctx context.Context, name string, f store.Fleet, read func(string) ([]byte, error)) (*fleetHost, error) {
	p := b.Service
	p.Role, p.Actor = "trigger", "trigger-"+f.Current.ID
	keys, err := b.DB.TriggerKeySet(ctx, p, f.Current)
	if err != nil {
		return nil, err
	}
	f.Current.KeyHash = keys.Anchor
	if keys.Anchor == "" {
		f.Current.KeyHash = f.CurrentKey
	}
	f.Next.KeyHash = f.NextKey
	r, e := f.Bind(p, name, b.DB.ID())
	if e != nil {
		return nil, e
	}
	a, d := f.Bound(r)
	// Both mounted files are verified independently on each replica. Never let
	// the transport load a different key through the legacy fallback.
	base := &triggerHost{db: b.DB, scope: p, def: a, read: read}
	state, e := b.DB.FleetStatus(ctx, p, a.ID)
	if e != nil {
		return nil, e
	}
	key, e := base.material(f.NextKey)
	if e != nil {
		return nil, e
	}
	retired := state.Step == 3 && state.Plan == r.Plan
	var old []byte
	var h *triggerHost
	if retired {
		h, e = b.configureTrigger(ctx, d, func(string) ([]byte, error) { return key, nil })
	} else {
		old, e = base.material(f.CurrentKey)
		if e != nil {
			return nil, e
		}
		h, e = b.configureTrigger(ctx, a, func(string) ([]byte, error) { return old, nil })
	}
	if e != nil {
		return nil, e
	}
	h.def = a
	h.key = append([]byte(nil), old...)
	n := *h
	n.key = append([]byte(nil), key...)
	n.def = d
	n.read = read
	h.read = read
	host := &fleetHost{h, &n, f, r}
	h.successor = &n
	_, e = host.tick(ctx, true, nil)
	return host, e
}
func (f *fleetHost) tick(ctx context.Context, join bool, proof *store.DrainProof) (store.Transition, error) {
	h := f.base
	if proof == nil {
		for _, host := range []*triggerHost{h, f.target} {
			if len(host.key) == 0 {
				continue
			}
			pin := keyFingerprint(host.key)
			raw, e := host.read("trigger-" + host.def.ID + "." + pin)
			if e != nil || keyFingerprint(raw) != pin {
				state, err := h.db.FleetStatus(ctx, h.scope, h.def.ID)
				if host != h || err != nil || state.Step != 3 || state.Plan != f.session.Plan {
					return store.Transition{}, store.ErrEvidence
				}
			}
		}
	}
	return h.db.Coordinate(ctx, h.scope, f.plan, f.session, join, proof, func(floor bool) (int64, error) {
		if floor {
			i, e := h.consumer.Info(ctx)
			if e != nil {
				return 0, e
			}
			return int64(i.AckFloor.Stream), nil
		}
		i, e := h.stream.Info(ctx)
		if e != nil {
			return 0, e
		}
		return int64(i.State.LastSeq), nil
	})
}
func (f *fleetHost) heartbeat(ctx context.Context) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			if _, e := f.tick(c, false, nil); e != nil {
				log.Printf("trigger %s coordination delayed", f.base.def.ID)
			}
			cancel()
		}
	}
}

// The challenge is public. Only the configured source keys can advance it.
func (f *fleetHost) drain(w http.ResponseWriter, r *http.Request) {
	var proof store.DrainProof
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if _, x := jcs.Transform(body); e != nil || x != nil || dec.Decode(&proof) != nil || dec.Decode(new(any)) != io.EOF {
		w.WriteHeader(400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	_, e = f.tick(ctx, false, &proof)
	if e != nil {
		w.WriteHeader(403)
		return
	}
	w.WriteHeader(204)

}
func (b Broker) MountFleets(ctx context.Context, mux *http.ServeMux, name string, plans []store.Fleet, read func(string) ([]byte, error)) error {
	if len(plans) == 0 || len(plans) > 64 {
		return store.ErrDenied
	}
	ids := map[string]bool{}
	for _, p := range plans {
		if ids[p.Current.ID] {
			return store.ErrDenied
		}
		ids[p.Current.ID] = true
	}
	ingress := make(chan struct{}, maxTriggerRequests)
	var hosts []*fleetHost
	for _, p := range plans {
		f, e := b.prepareFleet(ctx, name, p, read)
		if e != nil {
			return e
		}
		hosts = append(hosts, f)
	}
	for _, f := range hosts {
		h := f.base
		h.ingress = ingress
		f.target.ingress = ingress
		path := "/trigger-drain/v1/" + h.def.ID
		mux.HandleFunc("POST "+path, f.drain)
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			t, e := h.db.FleetStatus(r.Context(), h.scope, h.def.ID)
			if e != nil || t.Plan != f.session.Plan {
				w.WriteHeader(503)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(t)
		})
		mux.HandleFunc("POST /trigger-control/v1/"+h.def.ID, func(w http.ResponseWriter, r *http.Request) {
			if h.db.CheckReceiver(r.Context(), h.scope, f.target.def) == nil {
				f.target.control(w, r)
				return
			}
			h.control(w, r)
		})
		if h.consumer == nil {
			mux.Handle("POST "+h.def.Address(h.scope).Path(), h)
		} else {
			go h.loop(ctx)
		}
		go f.heartbeat(ctx)
	}
	return nil
}

// Verify against the two loaded versions before selecting the rule. A valid
// signature is not an admission decision. FireVerified always rechecks SQL.
func (h *triggerHost) selectHost(ctx context.Context, raw []byte, headers http.Header, at time.Time) *triggerHost {
	if n := h.successor; n != nil {
		if _, err := n.def.Address(n.scope).Decode(raw, headers, n.key, at); err == nil {
			return n
		}
		// Once retired, even a correctly MACed old frame must go through
		// the active version's rejection and durable quarantine.
		state, e := h.db.FleetStatus(ctx, h.scope, h.def.ID)
		if e == nil && state.Step == 3 && state.Version == n.def.Version {
			return n
		}
		if _, err := h.def.Address(h.scope).Decode(raw, headers, h.key, at); err != nil {
			return n
		}
	}
	return h
}
func (h *triggerHost) canPull(ctx context.Context) bool {
	if h.successor != nil && h.db.CheckReceiver(ctx, h.scope, h.successor.def) == nil {
		return true
	}
	return h.db.CheckReceiver(ctx, h.scope, h.def) == nil
}
