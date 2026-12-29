package store_test

import (
	"pvmss/server/internal/store"
	"testing"
)

func TestPreparedNetworks(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st := openClusterStore(t)

	const (
		privateLabel = "pool network"
		name         = "priv0001"
	)

	settings, err := st.PreparedNetworks(ctx, testStoreCluster)
	if err != nil || settings.Enabled {
		t.Fatalf("default settings = %+v", settings)
	}

	if err := st.SetBridgeEnabled(ctx, testStoreCluster, "pve1", name, true); err != nil {
		t.Fatal(err)
	}

	input := store.PreparedNetworks{Enabled: true, Zone: "private", Node: "pve1", VNets: []string{name, "priv0002"}}
	if err := st.SavePreparedNetworks(ctx, testStoreCluster, input); err == nil {
		t.Fatal("reserved an approved bridge")
	}

	if err := st.SetBridgeEnabled(ctx, testStoreCluster, "pve1", name, false); err != nil {
		t.Fatal(err)
	}

	if err := st.SavePreparedNetworks(ctx, testStoreCluster, input); err != nil {
		t.Fatal(err)
	}

	if err := st.SetBridgeEnabled(ctx, testStoreCluster, "pve1", name, true); err == nil {
		t.Fatal("approved a private VNet")
	}

	checkPoolClaims(t, st, name, privateLabel)
}

func checkPoolClaims(t *testing.T, st *store.Store, name, privateLabel string) {
	t.Helper()
	ctx := t.Context()

	claim := store.PrivateNetwork{Pool: "alice", Name: privateLabel, VNet: name}
	if err := st.ClaimNetwork(ctx, testStoreCluster, claim); err != nil {
		t.Fatal(err)
	}

	if err := st.ClaimNetwork(ctx, testStoreCluster, store.PrivateNetwork{Pool: "bob", Name: privateLabel, VNet: name}); err == nil {
		t.Fatal("double claim")
	}

	if err := st.ReleaseNetwork(ctx, testStoreCluster, "bob", name); err == nil {
		t.Fatal("cross-pool release")
	}

	if err := st.SavePreparedNetworks(ctx, testStoreCluster, store.PreparedNetworks{}); err != nil {
		t.Fatal(err)
	}

	if err := st.ClaimNetwork(ctx, testStoreCluster, store.PrivateNetwork{Pool: "bob", Name: privateLabel, VNet: "priv0002"}); err == nil {
		t.Fatal("claimed while disabled")
	}

	if err := st.ReleaseNetwork(ctx, testStoreCluster, "alice", name); err != nil {
		t.Fatal(err)
	}
}
