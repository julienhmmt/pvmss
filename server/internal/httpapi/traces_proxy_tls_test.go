package httpapi_test

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/telemetry"
	"testing"
)

// TestTracesProxy_TrustsConfiguredCollectorCA - a collector behind a private
// CA named in OTEL_EXPORTER_OTLP_CERTIFICATE is reachable through the browser
// trace proxy, as it is for the SDK exporter.
//
//nolint:paralleltest // serial: shared auth fixtures
func TestTracesProxy_TrustsConfiguredCollectorCA(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	caFile := filepath.Join(t.TempDir(), "collector-ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw}), 0o600); err != nil {
		t.Fatalf("write CA: %v", err)
	}

	tlsCfg, err := telemetry.TraceTLSConfig(func(k string) string {
		if k == "OTEL_EXPORTER_OTLP_CERTIFICATE" {
			return caFile
		}

		return ""
	})
	if err != nil || tlsCfg == nil {
		t.Fatalf("TraceTLSConfig = %v, %v; want a config", tlsCfg, err)
	}

	proxy := httpapi.NewTracesProxy(upstream.URL, nil)
	if rec := postTraces(t, tracesRouter(t, proxy), `{"resourceSpans":[]}`); rec.Code != http.StatusBadGateway {
		t.Fatalf("default transport status = %d, want 502 (private CA unknown)", rec.Code)
	}

	proxy.SetTLSConfig(tlsCfg)

	if rec := postTraces(t, tracesRouter(t, proxy), `{"resourceSpans":[]}`); rec.Code != http.StatusNoContent {
		t.Fatalf("configured CA status = %d, want 204", rec.Code)
	}
}
