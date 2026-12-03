package store_test

import (
	"context"
	"testing"
)

//nolint:paralleltest // serial: shared database fixture
func TestSetUserDisabled_RoundTrip(t *testing.T) {
	st := openClusterStore(t)
	ctx := context.Background()

	disabled, err := st.IsUserDisabled(ctx, testStoreCluster, "alice@pve")
	if err != nil || disabled {
		t.Fatalf("IsUserDisabled before = %v, %v; want false, nil", disabled, err)
	}

	for range 2 { // idempotent
		if err := st.SetUserDisabled(ctx, testStoreCluster, "alice@pve", true, "admin"); err != nil {
			t.Fatalf("SetUserDisabled(true): %v", err)
		}
	}

	if disabled, _ = st.IsUserDisabled(ctx, testStoreCluster, "alice@pve"); !disabled {
		t.Fatal("IsUserDisabled after disable = false, want true")
	}

	if disabled, _ = st.IsUserDisabled(ctx, "other-cluster", "alice@pve"); disabled {
		t.Fatal("disable leaked to another cluster")
	}

	if err := st.SetUserDisabled(ctx, testStoreCluster, "alice@pve", false, "admin"); err != nil {
		t.Fatalf("SetUserDisabled(false): %v", err)
	}

	if disabled, _ = st.IsUserDisabled(ctx, testStoreCluster, "alice@pve"); disabled {
		t.Fatal("IsUserDisabled after enable = true, want false")
	}
}
