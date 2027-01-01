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

	claim := store.PrivateNetwork{Pool: testPool, Name: privateLabel, VNet: name}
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

	if err := st.ReleaseNetwork(ctx, testStoreCluster, testPool, name); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateAddresses(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st := openClusterStore(t)

	claim := store.PrivateNetwork{Pool: testPool, Name: "backend", VNet: "priv1", Subnet: "10.42.0.0/24"}
	if err := st.SavePreparedNetworks(ctx, testStoreCluster, store.PreparedNetworks{Enabled: true, Zone: "private", Node: "node1", VNets: []string{claim.VNet}}); err != nil {
		t.Fatal(err)
	}

	if err := st.ClaimNetwork(ctx, testStoreCluster, claim); err != nil {
		t.Fatal(err)
	}

	for _, item := range []struct {
		id   int
		want string
	}{{101, "10.42.0.1/24"}, {102, "10.42.0.2/24"}, {101, "10.42.0.1/24"}} {
		got, err := st.PrivateAddress(ctx, testStoreCluster, claim, item.id)
		if err != nil || got != item.want {
			t.Fatalf("address %q, %v", got, err)
		}
	}

	other := claim

	other.Pool = "another-pool"
	if _, err := st.PrivateAddress(ctx, testStoreCluster, other, 101); err == nil {
		t.Fatal("cross-pool reservation")
	}

	if err := st.ReleaseNetwork(ctx, testStoreCluster, claim.Pool, claim.VNet); err == nil {
		t.Fatal("released with attached cards")
	}

	if err := st.ReleaseVMIPAddresses(ctx, testStoreCluster, 101); err != nil {
		t.Fatal(err)
	}

	if err := st.DropPrivateAddress(ctx, testStoreCluster, claim, 102); err != nil {
		t.Fatal(err)
	}

	if err := st.ReleaseNetwork(ctx, testStoreCluster, claim.Pool, claim.VNet); err != nil {
		t.Fatal(err)
	}
}
