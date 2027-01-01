package store_test

import (
	"context"
	"database/sql"
	"errors"
	"pvmss/server/internal/store"
	"testing"
)

func TestIPRanges(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st := openClusterStore(t)
	network := store.IPNetwork{Cluster: testStoreCluster, Bridge: catalogTestBridgeName, VLAN: 20}
	row := store.IPRange{IPNetwork: network, FirstIP: "10.0.0.10", LastIP: "10.0.0.20", Prefix: 24, Gateway: "10.0.0.1"}

	for _, last := range []string{"10.0.0.20", "10.0.0.30"} {
		row.LastIP = last
		if err := st.UpsertIPRange(ctx, row); err != nil {
			t.Fatal(err)
		}
	}

	if rows, err := st.ListIPRanges(ctx, testStoreCluster); err != nil || len(rows) != 1 || rows[0] != row {
		t.Fatalf("ranges = %+v, %v, want only %+v", rows, err, row)
	}

	if err := st.DeleteIPRange(ctx, network); err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteIPRange(ctx, network); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second delete = %v, want ErrNoRows", err)
	}
}

func TestIPAllocations(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st := openClusterStore(t)
	network := store.IPNetwork{Cluster: testStoreCluster, Bridge: catalogTestBridgeName, VLAN: 20}

	for _, want := range []bool{true, false} {
		if got, err := st.ReserveIPAddress(ctx, network, "10.0.0.10"); err != nil || got != want {
			t.Fatalf("reserve = %v, %v, want %v", got, err, want)
		}
	}

	// The same address on another VLAN is another machine.
	if got, err := st.ReserveIPAddress(ctx, store.IPNetwork{Cluster: testStoreCluster, Bridge: catalogTestBridgeName}, "10.0.0.10"); err != nil || !got {
		t.Fatalf("reserve on another VLAN = %v, %v, want true", got, err)
	}
}

func TestBindIPAddress(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st := openClusterStore(t)
	network := store.IPNetwork{Cluster: testStoreCluster, Bridge: catalogTestBridgeName, VLAN: 20}

	// VMID 100 is reused: the address of its former VM is free again.
	for _, address := range []string{"10.0.0.11", "10.0.0.10"} {
		if _, err := st.ReserveIPAddress(ctx, network, address); err != nil {
			t.Fatal(err)
		}

		if err := st.BindIPAddress(ctx, network, address, 100); err != nil {
			t.Fatal(err)
		}
	}

	if rows, err := st.ListIPAllocations(ctx, network); err != nil || len(rows) != 1 || rows[0].Address != "10.0.0.10" || rows[0].VMID != 100 {
		t.Fatalf("allocations = %+v, %v, want only 10.0.0.10 for VM 100", rows, err)
	}

	if err := st.ReleaseVMIPAddresses(ctx, testStoreCluster, 100); err != nil {
		t.Fatal(err)
	}

	if rows, err := st.ListIPAllocations(ctx, network); err != nil || len(rows) != 0 {
		t.Fatalf("allocations = %+v, %v, want none", rows, err)
	}
}

// A restart repeats the binding of an address: it must stay with its VM, and
// never move to another one.
func TestHoldIPAddress(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st := openClusterStore(t)
	network := store.IPNetwork{Cluster: testStoreCluster, Bridge: catalogTestBridgeName}

	if _, err := st.ReserveIPAddress(ctx, network, "10.0.0.10"); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := st.BindIPAddress(ctx, network, "10.0.0.10", 100); err != nil {
			t.Fatal(err)
		}
	}

	// A held address is recreated if it was released meanwhile.
	if err := st.HoldIPAddress(ctx, network, "10.0.0.11", 101); err != nil {
		t.Fatal(err)
	}

	if err := st.HoldIPAddress(ctx, network, "10.0.0.10", 101); !errors.Is(err, store.ErrIPAddressTaken) {
		t.Errorf("hold the address of another VM = %v, want ErrIPAddressTaken", err)
	}

	rows, err := st.ListIPAllocations(ctx, network)
	if err != nil || len(rows) != 2 || rows[0].VMID != 100 || rows[1].VMID != 101 {
		t.Fatalf("allocations = %+v, %v, want one per VM", rows, err)
	}
}
