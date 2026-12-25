package httpapi_test

import (
	"encoding/json"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"slices"
	"testing"
)

//nolint:paralleltest // serial: shared fake dataset + global var mutation
func TestVMDetail_BootCDROM_OwnerBootsStoppedVM(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	originalPoll := vm.BootPollInterval
	vm.BootPollInterval = 1

	t.Cleanup(func() { vm.BootPollInterval = originalPoll })

	rec, _ := serveDetail(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/101/boot-cdrom", "", cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if resp.Status != "accepted" {
		t.Errorf("status = %q, want accepted", resp.Status)
	}

	assertBootSequence(t)
	assertVMBootedFromCDROM(t)
}

// assertBootSequence checks the mock call trail: CD-first boot order, start,
// then the original order restored.
func assertBootSequence(t *testing.T) {
	t.Helper()

	calls := clustertest.For(t).WritesTo(101)

	steps := clustertest.Steps(calls)
	if want := []string{"config boot", "start", "config boot"}; !slices.Equal(steps, want) {
		t.Fatalf("steps = %q, want %q", steps, want)
	}

	if first, last := calls[0].Form.Get("boot"), calls[2].Form.Get("boot"); first != "order=ide2;scsi0" || last != "order=scsi0" {
		t.Errorf("boot orders = %q then %q, want CD-first then the original", first, last)
	}
}

// assertVMBootedFromCDROM checks the VM ended up running with its original
// boot order restored.
func assertVMBootedFromCDROM(t *testing.T) {
	t.Helper()

	snap, err := clustertest.For(t).Snapshot(t.Context())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	for _, testVM := range snap.VMs {
		if testVM.VMID != 101 {
			continue
		}

		if testVM.Status != "running" {
			t.Errorf("status = %q, want running", testVM.Status)
		}

		if !slices.Equal(testVM.BootOrder, []string{"scsi0"}) {
			t.Errorf("BootOrder = %v, want restored to scsi0", testVM.BootOrder)
		}
	}
}

//nolint:paralleltest // serial: shared fake dataset
func TestVMDetail_BootCDROM_RunningRejected(t *testing.T) {
	// Mount an ISO on running VM 100 before the handler snapshots the dataset,
	// so the status guard is what rejects (not the CD-ROM check).
	clustertest.New(t)

	if err := clustertest.For(t).SetCDROM(t.Context(), pvemock.Node01, 100, cluster.CDROMState{State: cluster.CDROMMounted, ISOVolID: "local:iso/debian-12-generic-amd64.iso"}); err != nil {
		t.Fatalf("SetCDROM: %v", err)
	}

	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/100/boot-cdrom", "", cookie))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusConflict, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), "vm_running")
}

//nolint:paralleltest // serial: shared fake dataset
func TestVMDetail_BootCDROM_NoISORejected(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/124/boot-cdrom", "", cookie))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusConflict, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), "no_cdrom")
}

//nolint:paralleltest // serial: shared fake dataset
func TestVMDetail_BootCDROM_NonOwnerRejected(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := bobCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/101/boot-cdrom", "", cookie))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusForbidden, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeForbidden)
}
