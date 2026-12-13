package httpapi_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/telemetry"
	"strings"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func tracedRouter(t *testing.T) (http.Handler, *tracetest.InMemoryExporter, *bytes.Buffer) {
	t.Helper()

	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(exp)))

	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	var buf bytes.Buffer

	logger := slog.New(telemetry.LogHandler(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	health := httpapi.NewHealth(fakeHealthPinger{}, logger, nil, 60*time.Second)
	vms := httpapi.NewVMsWithRegistry(emptyRegistry(), newAuthHandler(t), 100, -1, logger, nil, nil)
	vmDetail := httpapi.NewVMDetailWithRegistry(httpapi.VMDetailDeps{Source: emptyRegistry(), Projection: inventory.NewProjection(), Auth: newAuthHandler(t), Writer: cluster.Fake{}, Store: nil, Refresher: nil, Log: logger}, nil)

	router := httpapi.NewRouter(httpapi.RouterConfig{
		Health: health, VMs: vms, VMDetail: vmDetail, Auth: newAuthHandler(t), Log: logger, TracerProvider: tp,
	})

	return router, exp, &buf
}

func serve(router http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), method, path, nil))

	return rec
}

//nolint:paralleltest // serial: shared auth fixtures
func TestTracing_OneServerSpanPerAPIRequestNamedByRoute(t *testing.T) {
	router, exp, buf := tracedRouter(t)

	serve(router, http.MethodGet, "/api/v1/vms?token=SEKRET")

	spans := exp.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("want 1 span, got %d", len(spans))
	}

	if spans[0].Name != "GET /api/v1/vms" {
		t.Errorf("span name = %q, want the route pattern", spans[0].Name)
	}

	// The access log line is written inside the span, so it carries the same ids.
	if !strings.Contains(buf.String(), `"traceId":"`+spans[0].SpanContext.TraceID().String()+`"`) {
		t.Errorf("access log missing matching traceId: %s", buf.String())
	}
}

//nolint:paralleltest // serial: shared auth fixtures
func TestTracing_HealthAndStaticAreNotTraced(t *testing.T) {
	router, exp, _ := tracedRouter(t)

	serve(router, http.MethodGet, "/health")
	serve(router, http.MethodGet, "/some/spa/route")

	if n := len(exp.GetSpans()); n != 0 {
		t.Fatalf("want 0 spans for /health and non-API paths, got %d", n)
	}
}

//nolint:paralleltest // serial: shared auth fixtures
func TestTracing_HonoursInboundTraceparent(t *testing.T) {
	router, exp, _ := tracedRouter(t)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/vms", nil)
	req.Header.Set("Traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	router.ServeHTTP(httptest.NewRecorder(), req)

	spans := exp.GetSpans()
	if len(spans) != 1 || spans[0].SpanContext.TraceID().String() != "0af7651916cd43dd8448eb211c80319c" {
		t.Fatalf("server span must join the inbound trace, got %v", spans)
	}

	if got := spans[0].Parent.SpanID().String(); got != "b7ad6b7169203331" {
		t.Fatalf("server span parent = %q, want the inbound span id b7ad6b7169203331", got)
	}
}

//nolint:paralleltest // serial: shared auth fixtures
func TestTracing_TracesExportRouteIsNotTraced(t *testing.T) {
	router, exp, _ := tracedRouter(t)

	serve(router, http.MethodPost, "/api/v1/traces")

	if n := len(exp.GetSpans()); n != 0 {
		t.Fatalf("the export route must not trace its own export, got %d spans", n)
	}
}

// gatedTraceparentLog serves an API request carrying an inbound traceparent
// through a router with no TracerProvider and returns the access log.
func gatedTraceparentLog(t *testing.T, withTelemetry bool) string {
	t.Helper()

	var buf bytes.Buffer

	logger := slog.New(telemetry.LogHandler(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	health := httpapi.NewHealth(fakeHealthPinger{}, logger, nil, 60*time.Second)
	vms := httpapi.NewVMsWithRegistry(emptyRegistry(), newAuthHandler(t), 100, -1, logger, nil, nil)
	vmDetail := httpapi.NewVMDetailWithRegistry(httpapi.VMDetailDeps{Source: emptyRegistry(), Projection: inventory.NewProjection(), Auth: newAuthHandler(t), Writer: cluster.Fake{}, Store: nil, Refresher: nil, Log: logger}, nil)

	router := httpapi.NewRouter(httpapi.RouterConfig{
		Health: health, VMs: vms, VMDetail: vmDetail, Auth: newAuthHandler(t), Log: logger, Telemetry: withTelemetry,
	})

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/vms", nil)
	req.Header.Set("Traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	router.ServeHTTP(httptest.NewRecorder(), req)

	return buf.String()
}

// Without telemetry the inbound traceparent must not be parsed: no traceId
// reaches the log. With telemetry on, the same request does carry it.
//
//nolint:paralleltest // serial: shared auth fixtures
func TestTracing_InboundTraceparentIgnoredWithoutTelemetry(t *testing.T) {
	if out := gatedTraceparentLog(t, false); strings.Contains(out, "traceId") {
		t.Fatalf("telemetry off: inbound traceparent must not be read, log has traceId: %s", out)
	}

	if out := gatedTraceparentLog(t, true); !strings.Contains(out, `"traceId":"0af7651916cd43dd8448eb211c80319c"`) {
		t.Fatalf("telemetry on: control failed, log lacks the inbound traceId: %s", out)
	}
}
