package telemetry

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdk "go.opentelemetry.io/otel/sdk/trace"
)

type item struct {
	span    sdk.ReadOnlySpan
	barrier chan struct{}
}
type Queue struct {
	exporter           sdk.SpanExporter
	Dropped, Delivered atomic.Uint64
	queue              chan item
	done               chan struct{}
	mu                 sync.RWMutex
	closed             bool
}

func Install(ctx context.Context, service string, capacity int) (*Queue, *sdk.TracerProvider, error) {
	if capacity < 1 || capacity > 8192 {
		return nil, nil, fmt.Errorf("invalid span capacity")
	}
	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithTimeout(time.Second), otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))
	if err != nil {
		return nil, nil, err
	}
	q := &Queue{exporter: exporter, queue: make(chan item, capacity), done: make(chan struct{})}
	go q.run()
	tp := sdk.NewTracerProvider(sdk.WithSpanProcessor(q), sdk.WithResource(resource.NewSchemaless(attribute.String("service.name", service))))
	otel.SetTracerProvider(tp)
	return q, tp, nil
}
func (q *Queue) OnStart(context.Context, sdk.ReadWriteSpan) {}
func (q *Queue) OnEnd(s sdk.ReadOnlySpan) {
	q.mu.RLock()
	defer q.mu.RUnlock()
	if !q.closed {
		select {
		case q.queue <- item{span: s}:
			return
		default:
		}
	}
	q.Dropped.Add(1)
}
func (q *Queue) run() {
	defer close(q.done)
	for first := range q.queue {
		if first.barrier != nil {
			close(first.barrier)
			continue
		}
		batch := []sdk.ReadOnlySpan{first.span}
		var barrier chan struct{}
		for len(batch) < 64 && len(q.queue) > 0 {
			next := <-q.queue
			if next.barrier != nil {
				barrier = next.barrier
				break
			}
			batch = append(batch, next.span)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := q.exporter.ExportSpans(ctx, batch)
		cancel()
		if err != nil {
			q.Dropped.Add(uint64(len(batch)))
		} else {
			q.Delivered.Add(uint64(len(batch)))
		}
		if barrier != nil {
			close(barrier)
		}
	}
}
func (q *Queue) ForceFlush(ctx context.Context) error {
	q.mu.RLock()
	if q.closed {
		q.mu.RUnlock()
		return nil
	}
	done := make(chan struct{})
	select {
	case q.queue <- item{barrier: done}:
		q.mu.RUnlock()
	case <-ctx.Done():
		q.mu.RUnlock()
		return ctx.Err()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (q *Queue) Shutdown(ctx context.Context) error {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.queue)
	}
	q.mu.Unlock()
	select {
	case <-q.done:
		return q.exporter.Shutdown(ctx)
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (q *Queue) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "tessora_spans_dropped_total %d\ntessora_spans_delivered_total %d\ntessora_span_queue_depth %d\n", q.Dropped.Load(), q.Delivered.Load(), len(q.queue))
}
