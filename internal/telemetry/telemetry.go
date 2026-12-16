// Package telemetry keeps trace delivery off the execution path.
package telemetry

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var carrier = propagation.TraceContext{}

func Headers(ctx context.Context) http.Header {
	h := http.Header{}
	carrier.Inject(ctx, propagation.HeaderCarrier(h))
	return h
}
func Receive(ctx context.Context, h http.Header, name string) (context.Context, trace.Span) {
	parent := carrier.Extract(ctx, propagation.HeaderCarrier(h))
	return Start(parent, name, trace.SpanContextFromContext(parent))
}
func Start(ctx context.Context, name string, parents ...trace.SpanContext) (context.Context, trace.Span) {
	var links []trace.Link
	for _, p := range parents {
		if p.IsValid() {
			links = append(links, trace.Link{SpanContext: p})
		}
	}
	return otel.Tracer("tessora").Start(ctx, name, trace.WithLinks(links...))
}
func HTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, s := Start(carrier.Extract(r.Context(), propagation.HeaderCarrier(r.Header)), "http.request")
		defer s.End()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type Queue struct {
	sdk.SpanExporter
	Dropped, Delivered atomic.Uint64
	queue              chan sdk.ReadOnlySpan
	stop, done         chan struct{}
	closed             atomic.Bool
}

func Install(ctx context.Context, service string, capacity int) (*Queue, *sdk.TracerProvider, error) {
	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithTimeout(time.Second), otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))
	if err != nil {
		return nil, nil, err
	}
	q := &Queue{SpanExporter: exporter, queue: make(chan sdk.ReadOnlySpan, capacity), stop: make(chan struct{}), done: make(chan struct{})}
	go q.run()
	tp := sdk.NewTracerProvider(sdk.WithSpanProcessor(q), sdk.WithResource(resource.NewSchemaless(attribute.String("service.name", service))))
	otel.SetTracerProvider(tp)
	return q, tp, nil
}
func (q *Queue) OnStart(context.Context, sdk.ReadWriteSpan) {}
func (q *Queue) OnEnd(s sdk.ReadOnlySpan) {
	if !q.closed.Load() {
		select {
		case q.queue <- s:
			return
		default:
		}
	}
	q.Dropped.Add(1)
}
func (q *Queue) run() {
	defer close(q.done)
	for {
		var batch []sdk.ReadOnlySpan
		select {
		case s := <-q.queue:
			batch = append(batch, s)
		case <-q.stop:
			q.Dropped.Add(uint64(len(q.queue)))
			return
		}
		for len(batch) < 64 && len(q.queue) > 0 {
			batch = append(batch, <-q.queue)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := q.ExportSpans(ctx, batch)
		cancel()
		if err != nil {
			q.Dropped.Add(uint64(len(batch)))
		} else {
			q.Delivered.Add(uint64(len(batch)))
		}
	}
}
func (q *Queue) Shutdown(ctx context.Context) error {
	if q.closed.CompareAndSwap(false, true) {
		close(q.stop)
	}
	select {
	case <-q.done:
		return q.SpanExporter.Shutdown(ctx)
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (q *Queue) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "tessora_spans_dropped_total %d\ntessora_spans_delivered_total %d\ntessora_span_queue_depth %d\n", q.Dropped.Load(), q.Delivered.Load(), len(q.queue))
}
func (q *Queue) ForceFlush(ctx context.Context) error {
	for len(q.queue) > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
	return nil
}
