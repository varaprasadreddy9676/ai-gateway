package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestExtractTraceparentAndTraceIDs(t *testing.T) {
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	_ = Init(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/v1/tasks", nil)
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	ctx := ExtractHTTP(req)
	ctx, span := tp.Tracer("test").Start(ctx, "span")
	defer span.End()

	traceID, spanID := TraceIDs(ctx)
	if traceID != "4bf92f3577b34da6a3ce929d0e0e4736" || spanID == "" {
		t.Fatalf("expected traceparent propagation, got traceID=%q spanID=%q", traceID, spanID)
	}
}
