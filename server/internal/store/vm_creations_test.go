package store_test

import (
	"context"
	"pvmss/server/internal/store"
	"slices"
	"testing"
)

func startCreation(t *testing.T, st *store.Store, actor, name string) int64 {
	t.Helper()

	id, err := st.StartVMCreation(context.Background(), store.VMCreation{
		Actor: actor, Cluster: testStoreCluster, VMID: 130, Name: name, UPID: "UPID:" + name, Kind: "vm_clone",
	})
	if err != nil {
		t.Fatalf("StartVMCreation: %v", err)
	}

	return id
}

func listCreations(t *testing.T, st *store.Store, actor string) []store.VMCreation {
	t.Helper()

	rows, err := st.ListVMCreations(context.Background(), actor, testStoreCluster)
	if err != nil {
		t.Fatalf("ListVMCreations: %v", err)
	}

	return rows
}

func TestVMCreations_Lifecycle(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st := openClusterStore(t)

	first := startCreation(t, st, "alice@pve", "first")
	startCreation(t, st, "alice@pve", "second")
	startCreation(t, st, "bob@pve", "other")

	warnings := []string{"the disk could not be resized"}
	if err := st.FinishVMCreation(ctx, first, store.CreationDone, warnings, ""); err != nil {
		t.Fatal(err)
	}

	// The outcome is final: a late write cannot change it.
	if err := st.FinishVMCreation(ctx, first, store.CreationFailed, nil, "late"); err != nil {
		t.Fatal(err)
	}

	rows := listCreations(t, st, "alice@pve")
	if len(rows) != 2 || rows[0].Name != "second" || rows[0].Status != store.CreationRunning || rows[0].FinishedAt != "" {
		t.Fatalf("rows = %+v, want the running creation first and only alice's", rows)
	}

	if done := rows[1]; done.Status != store.CreationDone || !slices.Equal(done.Warnings, warnings) || done.Error != "" || done.FinishedAt == "" {
		t.Errorf("finished row = %+v", done)
	}
}

// A creation left running by a previous process can be read back with its plan. A
// finished one keeps neither plan nor progress.
func TestVMCreations_Resume(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st := openClusterStore(t)

	first, err := st.StartVMCreation(ctx, store.VMCreation{Actor: "alice@pve", Cluster: testStoreCluster, VMID: 130, Name: "first", UPID: "UPID", Plan: `{"node":"n1"}`})
	if err != nil {
		t.Fatal(err)
	}

	startCreation(t, st, "bob@pve", "unplanned")

	if err := st.SaveVMCreationProgress(ctx, first, `{"step":"clone"}`); err != nil {
		t.Fatal(err)
	}

	left, err := st.RunningVMCreations(ctx)
	if err != nil || len(left) != 2 || left[0].Plan != `{"node":"n1"}` || left[0].Progress != `{"step":"clone"}` {
		t.Fatalf("RunningVMCreations = %+v, %v, want both, the first with its plan", left, err)
	}

	assertPlanForgotten(t, st, first)
}

// assertPlanForgotten finishes a creation and checks that its plan is gone, even
// if a checkpoint comes late.
func assertPlanForgotten(t *testing.T, st *store.Store, id int64) {
	t.Helper()

	ctx := context.Background()

	if err := st.FinishVMCreation(ctx, id, store.CreationDone, nil, ""); err != nil {
		t.Fatal(err)
	}

	if err := st.SaveVMCreationProgress(ctx, id, `{"step":"late"}`); err != nil {
		t.Fatal(err)
	}

	if left, err := st.RunningVMCreations(ctx); err != nil || len(left) != 1 || left[0].ID == id {
		t.Errorf("RunningVMCreations = %+v, %v, want only the other one", left, err)
	}

	if done := listCreations(t, st, "alice@pve"); len(done) != 1 || done[0].Plan != "" || done[0].Progress != "" {
		t.Errorf("finished row = %+v, want no plan and no progress", done)
	}
}

func TestVMCreations_ForgetsOldOnes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st := openClusterStore(t)

	old := startCreation(t, st, "alice@pve", "old")
	if err := st.FinishVMCreation(ctx, old, store.CreationDone, nil, ""); err != nil {
		t.Fatal(err)
	}

	if _, err := st.DB().ExecContext(ctx, `UPDATE vm_creations SET finished_at = '2020-01-01T00:00:00Z' WHERE id = ?`, old); err != nil {
		t.Fatal(err)
	}

	startCreation(t, st, "alice@pve", "new")

	if rows := listCreations(t, st, "alice@pve"); len(rows) != 1 || rows[0].Name != "new" {
		t.Errorf("rows = %+v, want only the new one", rows)
	}
}
