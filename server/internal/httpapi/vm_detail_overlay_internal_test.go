package httpapi

import (
	"context"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"testing"
	"time"
)

//nolint:paralleltest // serial: shared fake dataset
func TestPatchVM_EmptyDescriptionClearsIt(t *testing.T) {
	clustertest.New(t)

	ctx := context.Background()
	_ = clustertest.For(t).Patch(ctx, pvemock.Node01, 101, "", "old text")

	snapshot, _ := clustertest.For(t).Snapshot(ctx)
	index := inventory.BuildIndex(snapshot)
	actor := auth.Identity{Username: "alice@pve", Pool: "pvmss-alice"}
	empty := ""

	err := patchVM(ctx, vm.WriteDeps{Index: &index, Actor: actor, ClusterName: "default", VMID: 101, Writer: clustertest.For(t), Audit: nopAudit{}, Refresher: nopRefresh{}}, patchRequest{Description: &empty})
	if err != nil {
		t.Fatalf("patchVM: %v", err)
	}

	snapshot, _ = clustertest.For(t).Snapshot(ctx)
	for _, v := range snapshot.VMs {
		if v.VMID == 101 && v.Description != "" {
			t.Errorf("description = %q, want cleared", v.Description)
		}
	}
}

type nopAudit struct{}

func (nopAudit) RecordAction(context.Context, string, string, int, string) {}

type nopRefresh struct{}

func (nopRefresh) Refresh(context.Context) (time.Time, error) { return time.Time{}, nil }
