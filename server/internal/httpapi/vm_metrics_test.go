//nolint:noctx // test scaffolding uses in-memory requests
package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"strings"
	"testing"
	"time"
)

type metricsHistoryResponse struct {
	Range   string `json:"range"`
	Samples []struct {
		Timestamp        string  `json:"timestamp"`
		CPUPercent       float64 `json:"cpuPercent"`
		MemoryUsedBytes  int64   `json:"memoryUsedBytes"`
		MemoryMaxBytes   int64   `json:"memoryMaxBytes"`
		DiskReadBytesPS  float64 `json:"diskReadBytesPerSec"`
		DiskWriteBytesPS float64 `json:"diskWriteBytesPerSec"`
		NetInBytesPS     float64 `json:"netInBytesPerSec"`
		NetOutBytesPS    float64 `json:"netOutBytesPerSec"`
	} `json:"samples"`
}

func newVMMetricsHandler(t *testing.T) (*httpapi.VMMetrics, *httpapi.Auth) {
	t.Helper()
	clustertest.New(t)

	snapshot, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndex(snapshot)
	index.RefreshedAt = time.Now()
	projection := inventory.NewProjectionFromIndex(&index)
	authHandler := newAuthHandler(t)
	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))

	return httpapi.NewVMMetricsWithRegistry(projectionRegistry(projection), authHandler, singleClientProvider(clustertest.For(t)), openMetricsStore(t), logger), authHandler
}

func openMetricsStore(t *testing.T) *store.Store {
	t.Helper()

	st, err := store.Open(config.Configuration{DBPath: filepath.Join(t.TempDir(), "metrics.db")})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })

	return st
}

func metricsRequest(path string, cookie *http.Cookie) *http.Request {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	if cookie != nil {
		request.AddCookie(cookie)
	}

	request.SetPathValue("cluster", "default")
	request.SetPathValue("vmid", pathVmid(path))

	return request
}

//nolint:paralleltest // serial: shared fake fixtures
func TestVMMetrics_History_OwnerContract(t *testing.T) {
	handler, authHandler := newVMMetricsHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, metricsRequest("/api/v1/vms/default/100/metrics/history?range=hour", cookie))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	var body metricsHistoryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if body.Range != "hour" {
		t.Errorf("range = %q, want hour", body.Range)
	}

	if len(body.Samples) == 0 {
		t.Fatal("expected at least one sample")
	}

	for _, s := range body.Samples {
		if s.MemoryUsedBytes > s.MemoryMaxBytes {
			t.Errorf("sample memoryUsedBytes %d > memoryMaxBytes %d", s.MemoryUsedBytes, s.MemoryMaxBytes)
		}
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestVMMetrics_History_NonOwnerForbidden(t *testing.T) {
	handler, authHandler := newVMMetricsHandler(t)
	cookie := bobCookie(t, authHandler)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, metricsRequest("/api/v1/vms/default/100/metrics/history?range=hour", cookie))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestVMMetrics_History_InvalidRange(t *testing.T) {
	handler, authHandler := newVMMetricsHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, metricsRequest("/api/v1/vms/default/100/metrics/history?range=month", cookie))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestVMMetrics_History_VMNotFound(t *testing.T) {
	handler, authHandler := newVMMetricsHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, metricsRequest("/api/v1/vms/default/999999/metrics/history?range=hour", cookie))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestVMMetrics_Stream_OwnerContract(t *testing.T) {
	handler, authHandler := newVMMetricsHandler(t)
	cookie := aliceCookie(t, authHandler)

	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	req := metricsRequest("/api/v1/vms/default/100/metrics/stream", cookie).Clone(ctx)
	rec := httptest.NewRecorder()

	done := make(chan struct{})

	go func() {
		handler.ServeHTTP(rec, req)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return after context expiry")
	}

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	contentType := rec.Header().Get("Content-Type")
	if !strings.HasPrefix(contentType, "text/event-stream") {
		t.Fatalf("content-type = %q, want text/event-stream", contentType)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "retry:") {
		t.Errorf("response missing retry header")
	}

	if !strings.Contains(body, "data:") {
		t.Errorf("response missing data event")
	}

	// The fake's counters are around 1e15, its rates around 1e6: the stream
	// must send the difference between readings, never the counter.
	var tick struct {
		DiskReadBytesPS float64 `json:"diskReadBytesPerSec"`
	}

	_, data, _ := strings.Cut(body, "data: ")
	line, _, _ := strings.Cut(data, "\n")

	if err := json.Unmarshal([]byte(line), &tick); err != nil {
		t.Fatalf("decode tick %q: %v", line, err)
	}

	if tick.DiskReadBytesPS <= 0 || tick.DiskReadBytesPS > 1e9 {
		t.Errorf("diskReadBytesPerSec = %v, want a rate near 1e6", tick.DiskReadBytesPS)
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestVMMetrics_Stream_NonOwnerForbidden(t *testing.T) {
	handler, authHandler := newVMMetricsHandler(t)
	cookie := bobCookie(t, authHandler)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, metricsRequest("/api/v1/vms/default/100/metrics/stream", cookie))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestVMMetrics_Stream_StoppedVMRejected(t *testing.T) {
	handler, authHandler := newVMMetricsHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, metricsRequest("/api/v1/vms/default/101/metrics/stream", cookie))

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestVMMetrics_Stream_VMNotFound(t *testing.T) {
	handler, authHandler := newVMMetricsHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, metricsRequest("/api/v1/vms/default/999999/metrics/stream", cookie))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

func TestSizingAccess(t *testing.T) {
	t.Parallel()
	handler, authHandler := newVMMetricsHandler(t)
	cookie := aliceCookie(t, authHandler)

	for id, want := range map[string]int{"100": http.StatusOK, "103": http.StatusForbidden} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, metricsRequest("/api/v1/vms/default/"+id+"/sizing", cookie))

		if rec.Code != want {
			t.Errorf("sizing %s: got %d, want %d", id, rec.Code, want)
		}
	}
}
