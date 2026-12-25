//nolint:noctx // test scaffolding does not need real context
package httpapi_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"strings"
	"testing"
	"time"
)

// errUnexpected is a non-sentinel error used to exercise the default (500)
// branches of writeActionError and writePatchError - it matches no sentinel
// the handlers know, so it must fall through to internal_error.
var errUnexpected = errors.New("unexpected cluster failure")

// Shared error-code / tag constants for the extra httpapi VM tests. Centralising
// them keeps the goconst linter quiet (the literal forms otherwise cross the
// package-wide 4-occurrence threshold alongside pre-existing test files).
const (
	apiCodeInvalidRequest         = "invalid_request"
	apiCodeUnauthenticated        = "unauthenticated"
	apiCodeMethodNotAllowed       = "method_not_allowed"
	apiCodeInventoryNotReady      = "inventory_not_ready"
	apiCodeClusterNotFound        = "cluster_not_found"
	apiCodeClusterError           = "cluster_error"
	apiCodeClusterUnreachable     = "cluster_unreachable"
	apiCodeInvalidStateTransition = "invalid_state_transition"
	apiCodeInternalError          = "internal_error"
	apiCodeClusterRequired        = "cluster_required"
	apiCodeInvalidUpload          = "invalid_upload"
	apiCodeInvalidPoolName        = "invalid_pool_name"
	apiCodeInvalidRange           = "invalid_range"
	apiCodePageSizeTooLarge       = "page_size_too_large"
	extraPvmssTag                 = "pvmss"
)

// detailFailingWriter embeds *clustertest.Cluster (which already satisfies
// cluster.Writer) and overrides only Action / Delete / Patch so the
// cluster-write error-mapping branches of writeActionError / writePatchError
// are reachable without a live Proxmox. When the configured error is nil it
// delegates to the embedded Fake so success paths still mutate the dataset.
type detailFailingWriter struct {
	*clustertest.Cluster
	actionErr error
	deleteErr error
	patchErr  error
}

func (w detailFailingWriter) ActionTask(ctx context.Context, node string, vmid int, action string) (string, error) {
	if w.actionErr != nil {
		return "", w.actionErr
	}

	return w.Cluster.ActionTask(ctx, node, vmid, action)
}

func (w detailFailingWriter) Delete(ctx context.Context, node string, vmid int) error {
	if w.deleteErr != nil {
		return w.deleteErr
	}

	return w.Cluster.Delete(ctx, node, vmid)
}

func (w detailFailingWriter) Patch(ctx context.Context, node string, vmid int, name, description string) error {
	if w.patchErr != nil {
		return w.patchErr
	}

	return w.Cluster.Patch(ctx, node, vmid, name, description)
}

// newVMDetailHandlerWithWriter builds the detail handler over the fake dataset
// with a custom cluster.Writer, a real audit store, and a no-op refresher -
// used by the cluster-write error-mapping tests where the write must fail after
// Resolve succeeds.
func newVMDetailHandlerWithWriter(t *testing.T, writer cluster.Client) (*httpapi.VMDetail, *httpapi.Auth) {
	t.Helper()

	snap, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	projection := buildProjectionWithIndex(t, snap, time.Now())
	authHandler := newAuthHandler(t)
	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))

	st, err := store.Open(config.Configuration{
		Port:      50001,
		DBPath:    filepath.Join(t.TempDir(), "vm-detail-extra.db"),
		LogLevel:  snapshotTestLogLevel,
		LogFormat: snapshotTestLogFormat,
		LogOutput: snapshotTestLogOutput,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })

	handler := httpapi.NewVMDetailWithRegistry(httpapi.VMDetailDeps{Source: projectionRegistry(projection), Auth: authHandler, Clients: singleClientProvider(writer), Store: st, Refreshers: fixedRefresher{bulkNoopRefresher{}}, Log: logger}, testPolicyService(st, projection))

	return handler, authHandler
}

//nolint:paralleltest // serial: shared fake authentication state
func TestVMDetail_Get_RegistryClusterNotFound(t *testing.T) {
	secondaryIdx := inventory.BuildIndexForCluster(crossSecondaryCluster, cluster.Snapshot{
		VMs: []cluster.VM{{VMID: 101, Name: "secondary-web", Node: "secondary-node", Pool: pvemock.PoolAlice, Tags: []string{extraPvmssTag}}},
	})
	registry := inventory.NewRegistryFromIndexes(map[string]*inventory.Index{crossSecondaryCluster: &secondaryIdx})
	authHandler := newAuthHandler(t)
	handler := httpapi.NewVMDetailWithRegistry(httpapi.VMDetailDeps{Source: registry, Auth: authHandler, Clients: singleClientProvider(clustertest.For(t)), Log: slog.Default()}, nil)
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodGet, "/api/v1/vms/default/101", "", cookie))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusNotFound, rec.Body.String())
	}

	if env.Code != apiCodeClusterNotFound {
		t.Errorf("code = %q, want cluster_not_found", env.Code)
	}
}

// An unpopulated projection simulates requests arriving before the first refresh.
func detailNotReadyFixture(t *testing.T) (*httpapi.VMDetail, *http.Cookie) {
	t.Helper()

	authHandler := newAuthHandler(t)
	projection := inventory.NewProjection()
	handler := httpapi.NewVMDetailWithRegistry(httpapi.VMDetailDeps{Source: projectionRegistry(projection), Auth: authHandler, Clients: singleClientProvider(clustertest.For(t)), Refreshers: fixedRefresher{bulkNoopRefresher{}}, Log: slog.Default()}, nil)

	return handler, aliceCookie(t, authHandler)
}

//nolint:paralleltest // serial: shared fake authentication state
func TestVMDetail_Get_InventoryNotReady(t *testing.T) {
	handler, cookie := detailNotReadyFixture(t)

	rec, env := serveDetailError(handler, detailRequest(http.MethodGet, "/api/v1/vms/default/100", "", cookie))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}

	if env.Code != apiCodeInventoryNotReady {
		t.Errorf("code = %q, want inventory_not_ready", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Get_InvalidVMIDPath(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	for _, vmid := range []string{"abc", "0"} {
		t.Run(vmid, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/vms/default/"+vmid, nil)
			req.SetPathValue("cluster", "default")
			req.SetPathValue("vmid", vmid)
			req.AddCookie(cookie)

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}

			assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidRequest)
		})
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_MethodNotAllowed(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPut, "/api/v1/vms/default/100", "", cookie))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}

	if env.Code != apiCodeMethodNotAllowed {
		t.Errorf("code = %q, want method_not_allowed", env.Code)
	}

	if allow := rec.Header().Get("Allow"); !strings.Contains(allow, "GET") || !strings.Contains(allow, "POST") {
		t.Errorf("Allow header = %q, want it to list the accepted verbs", allow)
	}
}

//nolint:paralleltest // serial: shared fake authentication state
func TestVMDetail_Delete_InventoryNotReady(t *testing.T) {
	handler, cookie := detailNotReadyFixture(t)

	rec, env := serveDetailError(handler, detailRequest(http.MethodDelete, "/api/v1/vms/default/100", "", cookie))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}

	if env.Code != apiCodeInventoryNotReady {
		t.Errorf("code = %q, want inventory_not_ready", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Action_ClusterNotFoundMapped(t *testing.T) {
	handler, authHandler := newVMDetailHandlerWithWriter(t, detailFailingWriter{Cluster: clustertest.For(t), actionErr: cluster.ErrNotFound})
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/101/actions", `{"action":"start"}`, cookie))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}

	if env.Code != apiCodeClusterError {
		t.Errorf("code = %q, want cluster_error", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Action_ClusterUnreachableMapped(t *testing.T) {
	handler, authHandler := newVMDetailHandlerWithWriter(t, detailFailingWriter{Cluster: clustertest.For(t), actionErr: cluster.ErrUnreachable})
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/101/actions", `{"action":"start"}`, cookie))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}

	if env.Code != apiCodeClusterUnreachable {
		t.Errorf("code = %q, want cluster_unreachable", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Action_ProxmoxRefusalSurfaced(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/101/actions", `{"action":"reboot"}`, cookie))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}

	if env.Code != "cluster_rejected" || env.Message != "VM 101 not running" {
		t.Errorf("error = %+v, want cluster_rejected with the message of Proxmox", env)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Action_DefaultErrorMapped(t *testing.T) {
	handler, authHandler := newVMDetailHandlerWithWriter(t, detailFailingWriter{Cluster: clustertest.For(t), actionErr: errUnexpected})
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/101/actions", `{"action":"start"}`, cookie))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}

	if env.Code != apiCodeInternalError {
		t.Errorf("code = %q, want internal_error", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Delete_ClusterNotFoundMapped(t *testing.T) {
	handler, authHandler := newVMDetailHandlerWithWriter(t, detailFailingWriter{Cluster: clustertest.For(t), deleteErr: cluster.ErrNotFound})
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodDelete, "/api/v1/vms/default/101", "", cookie))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}

	if env.Code != apiCodeClusterError {
		t.Errorf("code = %q, want cluster_error", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Patch_DescriptionTooLong(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	long := strings.Repeat("a", 600)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100", `{"description":"`+long+`"}`, cookie))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}

	if env.Code != apiCodeInvalidRequest {
		t.Errorf("code = %q, want invalid_request", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Patch_InvalidBody(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100", `{not json`, cookie))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}

	if env.Code != apiCodeInvalidRequest {
		t.Errorf("code = %q, want invalid_request", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Patch_ClusterNotFoundMapped(t *testing.T) {
	handler, authHandler := newVMDetailHandlerWithWriter(t, detailFailingWriter{Cluster: clustertest.For(t), patchErr: cluster.ErrNotFound})
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100", `{"name":"web-new"}`, cookie))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}

	if env.Code != apiCodeClusterError {
		t.Errorf("code = %q, want cluster_error", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Patch_DefaultErrorMapped(t *testing.T) {
	handler, authHandler := newVMDetailHandlerWithWriter(t, detailFailingWriter{Cluster: clustertest.For(t), patchErr: errUnexpected})
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100", `{"name":"web-new"}`, cookie))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}

	if env.Code != apiCodeInternalError {
		t.Errorf("code = %q, want internal_error", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Patch_RenameOntoSiblingNameIs400(t *testing.T) {
	handler, authHandler := newVMDetailHandlerWithWriter(t, clustertest.For(t))
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100", `{"name":"web-02"}`, cookie))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}

	if env.Code != "name_taken" {
		t.Errorf("code = %q, want name_taken", env.Code)
	}
}
