package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/nats-io/nats.go"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/runtime"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/telemetry"
)

// RuntimeService is the Controller's side of the worker Runtime protocol in
// design/runtime-contract.md. It answers the requests of one namespace.
type RuntimeService struct {
	NC      *nats.Conn
	DB      store.Store
	Service store.Principal
	Workers map[string]store.Principal
	// SidecarOnly names the pools that refuse an embedded Runtime.
	SidecarOnly []string
	// Agents names the agent workers whose relay this host answers, each by
	// its broker identity. Desk hands out their turns.
	Agents []string
	Desk   *AgentDesk
	Now    func() time.Time
}

// Start subscribes in a queue group, so that each request reaches one
// replica. A request that reaches two is answered once by its request ID.
func (s RuntimeService) Start(ctx context.Context) (*nats.Subscription, error) {
	slots := make(chan struct{}, 32)
	sub, err := s.NC.QueueSubscribe(runtime.Requests(s.Service.Tenant, s.Service.Namespace), "runtime-controller", func(m *nats.Msg) {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		go func() {
			defer func() { <-slots }()
			c, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			s.Serve(c, m.Subject, m.Data)
		}()
	})
	if err != nil {
		return nil, err
	}
	return sub, s.NC.Flush()
}

// Run listens for as long as ready says that this host may answer, and
// until ctx ends. A host that is not ready leaves the queue group, so that
// its share of the requests goes to a peer that is. A Runtime whose claim
// nobody answers stops pulling work until somebody does.
func (s RuntimeService) Run(ctx context.Context, ready func(context.Context) bool) error {
	var sub *nats.Subscription
	defer func() {
		if sub != nil {
			_ = sub.Unsubscribe()
		}
	}()
	for {
		ok := ready == nil
		if !ok {
			c, cancel := context.WithTimeout(ctx, 2*time.Second)
			ok = ready(c)
			cancel()
		}
		switch {
		case ok && sub == nil:
			if started, err := s.Start(ctx); err == nil {
				sub = started
			}
		case !ok && sub != nil:
			// Requests already taken are still answered.
			_ = sub.Unsubscribe()
			sub = nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Hint tells every Runtime of a pool that its desired state changed. It is a
// hint only. A Runtime that misses it learns the state at its next report.
func (s RuntimeService) Hint(pool string, generation int64) error {
	if _, ok := s.Workers[pool]; !ok {
		return store.ErrDenied
	}
	data, err := json.Marshal(store.Object{"generation": generation})
	if err != nil {
		return err
	}
	return s.NC.Publish(runtime.Hint(s.Service.Tenant, s.Service.Namespace, pool), data)
}

func (s RuntimeService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Serve answers one request on the reply subject computed from the
// request's own subject, and never on a subject that the message names.
// Start calls it for every request. A host that routes requests itself
// calls it directly.
func (s RuntimeService) Serve(ctx context.Context, subject string, data []byte) {
	r, a, refusal := runtime.Decode(subject, data, s.now())
	if !a.Valid() || r.RequestID == "" {
		return
	}
	var body any
	if refusal == nil {
		h := http.Header{}
		h.Set("traceparent", r.Traceparent)
		c, span := telemetry.Receive(ctx, h, "runtime."+r.Operation)
		var err error
		if body, err = s.call(c, a, r); err != nil {
			refusal = refused(err)
		}
		span.End()
	}
	out, err := runtime.Answer(data, r.RequestID, s.now(), body, refusal)
	if err == nil {
		_ = s.NC.Publish(a.Reply(r.RequestID), out)
	}
}

func strict(raw []byte, v any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && !d.More()
}

func (s RuntimeService) call(ctx context.Context, a runtime.Address, r runtime.Request) (any, error) {
	if r.Operation == "agent_claim" || r.Operation == "agent_complete" {
		return s.agent(ctx, a, r)
	}
	// The pool is the subject's worker token, which the broker lets only that
	// pool's identity publish. Nothing in the body selects it.
	p, ok := s.Workers[a.Worker]
	if !ok || p.Tenant != a.Tenant || p.Namespace != a.Namespace || p.Pool != a.Worker || p.Tenant != s.Service.Tenant || p.Namespace != s.Service.Namespace {
		return nil, store.ErrDenied
	}
	ref := store.RuntimeRef{Instance: a.Instance, Session: a.Session}
	task := r.Path["task"]
	switch r.Operation {
	case "claim", "renew":
		if len(r.Path) != 1 || task == "" {
			return nil, kernel.ErrInput
		}
	case "input":
		if len(r.Path) != 2 || task == "" || r.Path["port"] == "" {
			return nil, kernel.ErrInput
		}
	default:
		if len(r.Path) != 0 {
			return nil, kernel.ErrInput
		}
	}
	if (r.Operation == "register") != (a.Session == "") {
		return nil, store.ErrDenied
	}
	switch r.Operation {
	case "register":
		var in struct {
			Mode    string `json:"mode"`
			Version string `json:"version"`
			Slots   int    `json:"slots"`
		}
		if !strict(r.Body, &in) {
			return nil, kernel.ErrInput
		}
		out, err := s.DB.RegisterRuntime(ctx, p, r.RequestID, store.RuntimeRegistration{Instance: a.Instance, Mode: in.Mode, Version: in.Version, Slots: in.Slots}, slices.Contains(s.SidecarOnly, p.Pool))
		if err != nil {
			return nil, err
		}
		// The lease and the renewal period are the pool's, by deployment
		// configuration. A Runtime learns them here and nowhere else.
		return store.Object{"session": out.Session, "desired": out.Desired, "observeSeconds": 15,
			"leaseSeconds": int(s.DB.Lease(p.Pool) / time.Second), "renewSeconds": int(s.DB.RenewTime(p.Pool) / time.Second)}, nil
	case "sync":
		var in struct{}
		if !strict(r.Body, &in) {
			return nil, kernel.ErrInput
		}
		d, err := s.DB.SyncRuntime(ctx, p, ref)
		return store.Object{"desired": d}, err
	case "observe":
		var in struct {
			Sequence          int64          `json:"sequence"`
			State             string         `json:"state"`
			Slots             int            `json:"slots"`
			Tasks             []store.Object `json:"tasks"`
			WorkerHeartbeatAt *time.Time     `json:"workerHeartbeatAt,omitempty"`
			ObservedAt        time.Time      `json:"observedAt"`
			Version           string         `json:"version"`
		}
		var report store.Object
		if !strict(r.Body, &in) || json.Unmarshal(r.Body, &report) != nil || in.Slots < 0 || in.Tasks == nil || in.ObservedAt.IsZero() ||
			!slices.Contains([]string{"STARTING", "READY", "PAUSED", "DRAINING", "STOPPED"}, in.State) {
			return nil, kernel.ErrInput
		}
		d, err := s.DB.ObserveRuntime(ctx, p, ref, in.Sequence, report)
		return store.Object{"desired": d}, err
	case "claim":
		var in struct {
			Dispatch string `json:"dispatch"`
		}
		if !strict(r.Body, &in) || in.Dispatch == "" {
			return nil, kernel.ErrInput
		}
		l, err := s.DB.RuntimeClaim(ctx, p, ref, r.RequestID, task, in.Dispatch)
		if err != nil {
			return nil, err
		}
		// The lease starts at the claim. A repeated request reads the same
		// lease, so the deadline does not move.
		return store.Object{"attemptId": l.Attempt, "epoch": l.Epoch, "expiresAt": l.Expires,
			"deadline": l.Expires.Add(s.DB.TaskTime(p.Pool) - s.DB.Lease(p.Pool))}, nil
	case "renew":
		var in struct {
			Attempt string `json:"attemptId"`
			Epoch   int    `json:"epoch"`
		}
		if !strict(r.Body, &in) || in.Attempt == "" || in.Epoch < 1 {
			return nil, kernel.ErrInput
		}
		until, err := s.DB.RuntimeRenew(ctx, p, ref, r.RequestID, task, in.Attempt, in.Epoch)
		return store.Object{"expiresAt": until}, err
	case "input":
		var in struct {
			Attempt string `json:"attemptId"`
			Epoch   int    `json:"epoch"`
			Offset  *int   `json:"offset"`
		}
		if !strict(r.Body, &in) || in.Attempt == "" || in.Epoch < 1 || in.Offset == nil || *in.Offset < 0 {
			return nil, kernel.ErrInput
		}
		// Every piece is a read of its own: the session, the lease, the
		// grant and the object's digest are checked again, and it is audited.
		data, err := s.DB.RuntimeInput(ctx, p, ref, task, in.Attempt, in.Epoch, r.Path["port"], *in.Offset)
		if err != nil {
			return nil, err
		}
		piece := data[*in.Offset:min(len(data), *in.Offset+runtime.InputPiece)]
		return store.Object{"size": len(data), "offset": *in.Offset, "data": piece}, nil
	case "drain":
		var in struct {
			Reason string `json:"reason"`
		}
		if !strict(r.Body, &in) || len(in.Reason) > 256 {
			return nil, kernel.ErrInput
		}
		cutoff, err := s.DB.DrainRuntime(ctx, p, ref)
		return store.Object{"cutoff": cutoff}, err
	}
	return nil, kernel.ErrInput
}

// refused maps a store error to the status table of the contract. Anything
// else is 503 and proves nothing about what was committed.
func refused(err error) *runtime.Error {
	var made *runtime.Error
	if errors.As(err, &made) {
		return made
	}
	status := 503
	switch {
	case errors.Is(err, store.ErrDenied):
		status = 403
	case errors.Is(err, store.ErrHidden):
		// A task of another pool, tenant or namespace reads as absent.
		status = 404
	case errors.Is(err, store.ErrStale), errors.Is(err, store.ErrReused), errors.Is(err, store.ErrPaused), errors.Is(err, store.ErrSession), errors.Is(err, store.ErrDisabled),
		errors.Is(err, store.ErrUnobserved), errors.Is(err, store.ErrFull), errors.Is(err, store.ErrSidecarOnly):
		status = 409
	case errors.Is(err, kernel.ErrInput), errors.Is(err, store.ErrLimit):
		status = 422
	}
	if status == 503 {
		return &runtime.Error{Status: 503, Code: "UNAVAILABLE", Message: http.StatusText(503)}
	}
	code := err.Error()
	for _, known := range []error{store.ErrDenied, store.ErrHidden, store.ErrStale, store.ErrReused, store.ErrPaused, store.ErrSession, store.ErrDisabled, store.ErrUnobserved,
		store.ErrFull, store.ErrSidecarOnly, kernel.ErrInput, store.ErrLimit} {
		if errors.Is(err, known) {
			code = known.Error()
			break
		}
	}
	return &runtime.Error{Status: status, Code: code, Message: http.StatusText(status)}
}
