package telemetry

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type stalled struct{ entered, release chan struct{} }

func (s stalled) ExportSpans(ctx context.Context, _ []sdk.ReadOnlySpan) error {
	select {
	case s.entered <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.release:
		return errors.New("offline")
	}
}
func (stalled) Shutdown(context.Context) error { return nil }

func TestBoundedLoss(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	e := stalled{make(chan struct{}, 1), make(chan struct{})}
	q := &Queue{exporter: e, queue: make(chan item, 2), done: make(chan struct{})}
	go q.run()
	tp := sdk.NewTracerProvider(sdk.WithSpanProcessor(q))
	send := func() { _, span := tp.Tracer("test").Start(ctx, "task"); span.End() }
	send()
	select {
	case <-e.entered:
	case <-ctx.Done():
		t.Fatal("export did not begin")
	}
	for range 100 {
		send()
	}
	if len(q.queue) != 2 || q.Dropped.Load() != 98 {
		t.Fatal("unbounded delivery")
	}
	close(e.release)
	if err := tp.ForceFlush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := tp.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	q.ServeHTTP(w, nil)
	if !strings.Contains(w.Body.String(), "tessora_spans_dropped_total 101\n") || q.Delivered.Load() != 0 {
		t.Fatal(w.Body.String())
	}
}

func TestCarrierAndWait(t *testing.T) {
	old := otel.GetTracerProvider()
	defer otel.SetTracerProvider(old)
	r := tracetest.NewSpanRecorder()
	tp := sdk.NewTracerProvider(sdk.WithSpanProcessor(r))
	otel.SetTracerProvider(tp)
	req := httptest.NewRequest("POST", "/secret", nil)
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Traceparent", "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01")
	req.Header.Set("Tracestate", "test=a")
	HTTP(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		ctx := req.Context()
		h := Headers(ctx)
		if len(h) != 2 || h.Get("tracestate") != "test=a" || h.Get("authorization") != "" {
			t.Fatal("unsafe carrier")
		}
		msg, span := Receive(context.Background(), h, "worker.task")
		defer span.End()
		_, resume := Linked(msg, "workflow.resume", []string{req.Header.Get("traceparent")})
		defer resume.End()
		if trace.SpanContextFromContext(ctx).TraceID() != span.SpanContext().TraceID() || resume.SpanContext().TraceID() == span.SpanContext().TraceID() {
			t.Fatal("invalid trace lineage")
		}
	})).ServeHTTP(httptest.NewRecorder(), req)
	spans := r.Ended()
	if len(spans) != 3 || len(spans[0].Links()) != 2 || len(spans[1].Links()) != 1 || len(spans[2].Attributes()) != 0 {
		t.Fatal("missing links or leaked attributes")
	}
}
