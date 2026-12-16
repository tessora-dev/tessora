// Package telemetry keeps trace delivery off the execution path.
package telemetry

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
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

func Linked(ctx context.Context, name string, prior []string) (context.Context, trace.Span) {
	links := []trace.Link{}
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		links = append(links, trace.Link{SpanContext: sc})
	}
	for _, parent := range prior {
		sc := trace.SpanContextFromContext(carrier.Extract(context.Background(), propagation.MapCarrier{"traceparent": parent}))
		if sc.IsValid() {
			links = append(links, trace.Link{SpanContext: sc})
		}
	}
	return otel.Tracer("tessora").Start(ctx, name, trace.WithNewRoot(), trace.WithLinks(links...))
}
