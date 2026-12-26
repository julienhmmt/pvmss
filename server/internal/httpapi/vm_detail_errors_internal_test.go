//nolint:goconst // table rows repeat mapper names, codes and a malformed-body literal
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/vm"
	"testing"
)

// vmErrorWriter answers with one operation's table, as its handler does.
func vmErrorWriter(known errorTable) func(http.ResponseWriter, error) {
	return func(w http.ResponseWriter, err error) { writeVMError(w, err, known, "test") }
}

// The VM error mappers are the contract between domain errors and the status
// and machine code the SPA switches on; each row pins one mapping.
func TestVMDetailErrorMappers(t *testing.T) {
	t.Parallel()

	unknown := errors.New("boom")

	cases := []struct {
		mapper string
		fn     func(http.ResponseWriter, error)
		err    error
		status int
		code   string
	}{
		{"retrofit", writeRetrofitError, vm.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"retrofit", writeRetrofitError, vm.ErrNotFound, http.StatusNotFound, "not_found"},
		{"retrofit", writeRetrofitError, vm.ErrRetrofitRefused, http.StatusConflict, "retrofit_refused"},
		{"retrofit", writeRetrofitError, vm.ErrRetrofitRequiresConfirmation, http.StatusConflict, "retrofit_confirm_required"},
		{"retrofit", writeRetrofitError, vm.ErrRetrofitRestartFailed, http.StatusInternalServerError, "retrofit_restart_failed"},
		{"retrofit", writeRetrofitError, unknown, http.StatusInternalServerError, "internal_error"},
		{"hardware", vmErrorWriter(hardwareErrors), vm.ErrEmptyHardwarePatch, http.StatusBadRequest, "empty_patch"},
		{"hardware", vmErrorWriter(hardwareErrors), vm.ErrNotApproved, http.StatusBadRequest, "not_approved"},
		{"hardware", vmErrorWriter(hardwareErrors), policy.ErrNodeCapacityExceeded, http.StatusBadRequest, "capacity_exceeded"},
		{"hardware", vmErrorWriter(hardwareErrors), policy.ErrUnavailable, http.StatusServiceUnavailable, "policy_unavailable"},
		{"hardware", vmErrorWriter(hardwareErrors), vm.ErrHardwareExceedsLimit, http.StatusBadRequest, "hardware_exceeds_limit"},
		{"hardware", vmErrorWriter(hardwareErrors), unknown, http.StatusInternalServerError, "internal_error"},
		{"network", vmErrorWriter(networkErrors), vm.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"network", vmErrorWriter(networkErrors), vm.ErrNotFound, http.StatusNotFound, "not_found"},
		{"network", vmErrorWriter(networkErrors), vm.ErrBridgeNotApproved, http.StatusBadRequest, "bridge_not_approved"},
		{"network", vmErrorWriter(networkErrors), vm.ErrNetworkCardsExceedLimit, http.StatusBadRequest, "network_cards_exceed_limit"},
		{"network", vmErrorWriter(networkErrors), policy.ErrUnavailable, http.StatusServiceUnavailable, "policy_unavailable"},
		{"network", vmErrorWriter(networkErrors), vm.ErrInvalidNetworkModel, http.StatusBadRequest, "invalid_request"},
		{"network", vmErrorWriter(networkErrors), vm.ErrInvalidNetworkIndex, http.StatusBadRequest, "invalid_request"},
		{"network", vmErrorWriter(networkErrors), vm.ErrDuplicateNetworkIndex, http.StatusBadRequest, "invalid_request"},
		{"network", vmErrorWriter(networkErrors), &cluster.RejectionError{Status: http.StatusBadRequest, Message: "bad bridge"}, http.StatusBadGateway, ""},
		{"network", vmErrorWriter(networkErrors), unknown, http.StatusInternalServerError, "internal_error"},
		{"cdrom", vmErrorWriter(cdromErrors), vm.ErrInvalidCDROMAction, http.StatusBadRequest, "invalid_action"},
		{"cdrom", vmErrorWriter(cdromErrors), vm.ErrISOVolumeNotApproved, http.StatusBadRequest, "iso_not_approved"},
		{"cdrom", vmErrorWriter(cdromErrors), unknown, http.StatusInternalServerError, "internal_error"},
		{"disk", vmErrorWriter(diskErrors), policy.ErrNodeCapacityExceeded, http.StatusBadRequest, "capacity_exceeded"},
		{"disk", vmErrorWriter(diskErrors), vm.ErrInsufficientDiskSpace, http.StatusBadRequest, "insufficient_disk_space"},
		{"disk", vmErrorWriter(diskErrors), vm.ErrClusterCreate, http.StatusBadGateway, testClusterErrorCode},
		{"disk", vmErrorWriter(diskErrors), vm.ErrDiskNotFound, http.StatusNotFound, "disk_not_found"},
		{"disk", vmErrorWriter(diskErrors), vm.ErrBootDiskProtected, http.StatusBadRequest, "boot_disk_protected"},
		{"disk", vmErrorWriter(diskErrors), vm.ErrVMNotStopped, http.StatusBadRequest, "vm_not_stopped"},
		{"disk", vmErrorWriter(diskErrors), vm.ErrDiskStorageNotApproved, http.StatusBadRequest, "storage_not_approved"},
		{"disk", vmErrorWriter(diskErrors), policy.ErrUnavailable, http.StatusServiceUnavailable, "policy_unavailable"},
		{"disk", vmErrorWriter(diskErrors), vm.ErrDiskSizeExceedsLimit, http.StatusBadRequest, "disk_size_exceeds_limit"},
		{"disk", vmErrorWriter(diskErrors), vm.ErrDiskSizeNotGreater, http.StatusBadRequest, "disk_size_not_greater"},
		{"disk", vmErrorWriter(diskErrors), vm.ErrBusFull, http.StatusBadRequest, "bus_full"},
		{"resolve", writeResolveError, vm.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"resolve", writeResolveError, vm.ErrNotFound, http.StatusNotFound, "not_found"},
		{"resolve", writeResolveError, unknown, http.StatusInternalServerError, "internal_error"},
		{"action", vmErrorWriter(actionErrors), vm.ErrActionRejected, http.StatusBadRequest, "invalid_action"},
	}

	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s/%v", tc.mapper, tc.err), func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			tc.fn(rec, fmt.Errorf("wrapped: %w", tc.err))

			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}

			var body struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode body %q: %v", rec.Body.String(), err)
			}

			if tc.code != "" && body.Code != tc.code {
				t.Fatalf("code = %q, want %q", body.Code, tc.code)
			}
		})
	}
}
