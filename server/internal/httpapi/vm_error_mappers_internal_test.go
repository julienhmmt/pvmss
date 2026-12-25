//nolint:goconst // table rows repeat mapper names and machine codes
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

type mapperCase struct {
	mapper string
	fn     func(http.ResponseWriter, error)
	err    error
	status int
	code   string
}

func runMapperCases(t *testing.T, cases []mapperCase) {
	t.Helper()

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

			if body.Code != tc.code {
				t.Fatalf("code = %q, want %q", body.Code, tc.code)
			}
		})
	}
}

func TestVMSnapshotsErrorMapper(t *testing.T) {
	t.Parallel()

	unknown := errors.New("boom")

	runMapperCases(t, []mapperCase{
		{"snapshot", writeSnapshotError, vm.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"snapshot", writeSnapshotError, vm.ErrNotFound, http.StatusNotFound, "not_found"},
		{"snapshot", writeSnapshotError, vm.ErrInvalidSnapshotName, http.StatusBadRequest, "invalid_name"},
		{"snapshot", writeSnapshotError, vm.ErrDuplicateSnapshotName, http.StatusBadRequest, "duplicate_name"},
		{"snapshot", writeSnapshotError, vm.ErrMaxSnapshotsReached, http.StatusBadRequest, "max_snapshots_reached"},
		{"snapshot", writeSnapshotError, vm.ErrVMStateRequiresRunning, http.StatusBadRequest, "vmstate_requires_running"},
		{"snapshot", writeSnapshotError, vm.ErrVMStateUnsupportedStorage, http.StatusBadRequest, "vmstate_unsupported_storage"},
		{"snapshot", writeSnapshotError, vm.ErrSnapshotUnsupportedStorage, http.StatusBadRequest, "snapshot_storage_unsupported"},
		{"snapshot", writeSnapshotError, vm.ErrSnapshotNotFound, http.StatusNotFound, "snapshot_not_found"},
		{"snapshot", writeSnapshotError, policy.ErrUnavailable, http.StatusServiceUnavailable, "policy_unavailable"},
		{"snapshot", writeSnapshotError, cluster.ErrNotFound, http.StatusBadGateway, testClusterErrorCode},
		{"snapshot", writeSnapshotError, unknown, http.StatusInternalServerError, "internal_error"},
	})
}

func TestVMCloudInitErrorMapper(t *testing.T) {
	t.Parallel()

	unknown := errors.New("boom")

	runMapperCases(t, []mapperCase{
		{"cloudinit", vmErrorWriter(cloudInitErrors), vm.ErrNotApproved, http.StatusBadRequest, "not_approved"},
		{"cloudinit", vmErrorWriter(cloudInitErrors), policy.ErrUnavailable, http.StatusServiceUnavailable, "policy_unavailable"},
		{"cloudinit", vmErrorWriter(cloudInitErrors), vm.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"cloudinit", vmErrorWriter(cloudInitErrors), vm.ErrNotFound, http.StatusNotFound, "not_found"},
		{"cloudinit", vmErrorWriter(cloudInitErrors), cluster.ErrUnreachable, http.StatusBadGateway, testClusterErrorCode},
		{"cloudinit", vmErrorWriter(cloudInitErrors), unknown, http.StatusInternalServerError, "internal_error"},
	})
}
