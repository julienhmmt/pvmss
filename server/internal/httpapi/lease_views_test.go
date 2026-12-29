//nolint:noctx // test scaffolding does not need real context
package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"slices"
	"testing"
	"time"
)

type leaseBody struct {
	ExpiresAt string `json:"expiresAt"`
	Stage     string `json:"stage"`
	Since     string `json:"since"`
	DeletesAt string `json:"deletesAt"`
}

// seedLeaseStages gives alice one VM in each stage and bob one that expires
// within the day, on a cluster with 30-day leases.
func seedLeaseStages(t *testing.T, st *store.Store, now time.Time) {
	t.Helper()

	ctx := context.Background()

	seedLeasePolicy(t, st, 30)

	row, err := st.PolicyRow(ctx, auditTestCluster)
	if err != nil {
		t.Fatalf("PolicyRow: %v", err)
	}

	row.LeaseWarningDays, row.LeaseGraceDays = 7, 5
	if err := st.UpsertPolicyRow(ctx, row); err != nil {
		t.Fatalf("UpsertPolicyRow: %v", err)
	}

	day := 24 * time.Hour

	for _, lease := range []store.VMLease{
		{VMID: 100, ExpiresAt: now.Add(20 * day), Pool: pvemock.PoolAlice},
		{VMID: 101, ExpiresAt: now.Add(5 * day), Pool: pvemock.PoolAlice},
		{VMID: 102, ExpiresAt: now.Add(-3 * day), Pool: pvemock.PoolAlice},
		// The lease of an earlier VM with this number.
		{VMID: 114, ExpiresAt: now.Add(day / 2), Pool: "pvmss-gone"},
		{VMID: bobVMID(t), ExpiresAt: now.Add(day / 2), Pool: pvemock.PoolBob},
	} {
		lease.Cluster = auditTestCluster
		if err := st.SetVMLease(ctx, lease); err != nil {
			t.Fatalf("SetVMLease(%d): %v", lease.VMID, err)
		}
	}

	stopped, err := st.GetVMLease(ctx, auditTestCluster, 102)
	if err != nil {
		t.Fatalf("GetVMLease: %v", err)
	}

	if ok, err := st.StartLeaseGrace(ctx, stopped, now.Add(-2*day)); err != nil || !ok {
		t.Fatalf("StartLeaseGrace = %v, %v", ok, err)
	}
}

// bobVMID is one of bob's managed VMs in the mock dataset.
func bobVMID(t *testing.T) int {
	t.Helper()

	snap, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	for _, machine := range snap.VMs {
		if machine.Pool == pvemock.PoolBob && machine.IsManaged() {
			return machine.VMID
		}
	}

	t.Fatal("bob owns no managed VM")

	return 0
}

func newLeaseList(t *testing.T, now time.Time) (*httpapi.VMs, *httpapi.Auth) {
	t.Helper()

	st := newAdminStore(t)
	seedLeaseStages(t, st, now)

	snap, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndexForCluster(auditTestCluster, snap)
	authHandler := newAuthHandler(t)

	return httpapi.NewVMsWithRegistry(singleIndexRegistry(&index), authHandler, testMaxListPageSize, testDefaultQuota, slog.New(slog.DiscardHandler), st, nil), authHandler
}

// listLeases returns the listed VMIDs in order and the lease of each.
func listLeases(t *testing.T, handler *httpapi.VMs, cookie *http.Cookie, query string) ([]int, map[int]*leaseBody) {
	t.Helper()

	response, _ := getVMList(t, handler, cookie, query)
	if response.Code != http.StatusOK {
		t.Fatalf("%s: status = %d: %s", query, response.Code, response.Body.String())
	}

	var body struct {
		Items []struct {
			VMID  int        `json:"vmid"`
			Lease *leaseBody `json:"lease"`
		} `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	ids := make([]int, 0, len(body.Items))
	leases := make(map[int]*leaseBody, len(body.Items))

	for _, item := range body.Items {
		ids = append(ids, item.VMID)
		leases[item.VMID] = item.Lease
	}

	return ids, leases
}

//nolint:paralleltest // serial: shared fake dataset
func TestVMs_LeaseFilter(t *testing.T) {
	handler, authHandler := newLeaseList(t, time.Now())
	alice := aliceCookie(t, authHandler)

	if ids, _ := listLeases(t, handler, alice, "lease=expiring&sortBy=expiry"); !slices.Equal(ids, []int{102, 101}) {
		t.Errorf("alice's expiring VMs = %v, want her own, soonest first", ids)
	}

	if ids, _ := listLeases(t, handler, alice, "sortBy=expiry&sortDir=desc"); len(ids) < 4 || !slices.Equal(ids[:3], []int{100, 101, 102}) {
		t.Errorf("order = %v, want leased VMs first", ids)
	}

	if ids, _ := listLeases(t, handler, adminCookie(t, authHandler), "scope=all&lease=expiring&sortBy=expiry"); !slices.Equal(ids, []int{102, bobVMID(t), 101}) {
		t.Errorf("admin's expiring VMs = %v, want every owner's", ids)
	}

	if response, _ := getVMList(t, handler, alice, "lease=soon"); response.Code != http.StatusBadRequest {
		t.Errorf("unknown lease filter = %d, want 400", response.Code)
	}
}

//nolint:paralleltest // serial: shared fake dataset
func TestVMs_LeaseStages(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	handler, authHandler := newLeaseList(t, now)
	_, leases := listLeases(t, handler, aliceCookie(t, authHandler), "")

	at := func(days int) string { return now.Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339) }

	for vmid, want := range map[int]leaseBody{
		100: {ExpiresAt: at(20), Stage: "active"},
		101: {ExpiresAt: at(5), Stage: "soon", Since: at(-2)},
		102: {ExpiresAt: at(-3), Stage: "grace", Since: at(-2), DeletesAt: at(3)},
	} {
		if got := leases[vmid]; got == nil || *got != want {
			t.Errorf("lease of %d = %+v, want %+v", vmid, got, want)
		}
	}

	if got := leases[114]; got != nil {
		t.Errorf("lease of 114 = %+v, want none: it belongs to another pool", got)
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestVMDetail_Lease(t *testing.T) {
	handler, authHandler, st := newLeaseDetail(t)
	now := time.Now().UTC().Truncate(time.Second)
	seedLeaseStages(t, st, now)

	alice := aliceCookie(t, authHandler)

	detail := func(vmid string) (body struct {
		Lease          *leaseBody `json:"lease"`
		LeaseDays      int        `json:"leaseDays"`
		LeaseGraceDays int        `json:"leaseGraceDays"`
	},
	) {
		t.Helper()

		req := httptest.NewRequest(http.MethodGet, "/api/v1/vms/default/"+vmid, nil)
		req.SetPathValue("cluster", "default")
		req.SetPathValue("vmid", vmid)
		req.AddCookie(alice)

		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)

		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusOK {
			t.Fatalf("detail = %d %s, err = %v", recorder.Code, recorder.Body.String(), err)
		}

		return body
	}

	if got := detail("102"); got.Lease == nil || got.Lease.Stage != "grace" || got.LeaseDays != 30 || got.LeaseGraceDays != 5 {
		t.Errorf("detail = %+v, want the grace period and the policy", got)
	}

	var extended struct {
		Lease leaseBody `json:"lease"`
	}

	response := doLease(t, handler, http.MethodPut, "102", `{"days":30}`, alice)
	if err := json.Unmarshal(response.Body.Bytes(), &extended); err != nil || extended.Lease.Stage != "active" {
		t.Errorf("extension = %d %s, err = %v, want an active lease", response.Code, response.Body.String(), err)
	}

	// With leases off nothing expires, so nothing warns.
	seedLeasePolicy(t, st, 0)

	if got := detail("101"); got.Lease != nil || got.LeaseDays != 0 {
		t.Errorf("detail = %+v, want no lease on a cluster with leases off", got)
	}
}

//nolint:paralleltest // serial: shared fake dataset
func TestAdminDashboard_LeaseAlert(t *testing.T) {
	st := newAdminStore(t)
	seedLeaseStages(t, st, time.Now())

	snap, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndex(snap)
	authHandler := newAuthHandler(t)
	ops := httpapi.NewAdminOps(authHandler, st, inventory.NewProjection(), "test", slog.New(slog.DiscardHandler))
	ops.SetInventorySource(inventory.NewRegistryFromIndexes(map[string]*inventory.Index{auditTestCluster: &index}), 0)

	var dash attentionDashboardDTO
	if err := json.Unmarshal(opsGet(t, ops, authHandler, adminCookie(t, authHandler), "/api/v1/admin/dashboard").Body.Bytes(), &dash); err != nil {
		t.Fatalf("decode: %v", err)
	}

	for _, alert := range dash.Alerts {
		if alert.Kind == "leases_expiring" {
			if alert.Used != 3 || alert.ClusterKey != auditTestCluster {
				t.Errorf("alert = %+v, want 3 VMs", alert)
			}

			return
		}
	}

	t.Error("no leases_expiring alert")
}
