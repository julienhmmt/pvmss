package store_test

import (
	"pvmss/server/internal/store"
	"testing"
)

func TestOnDemandJournal(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := openClusterStore(t)

	cfg := store.PreparedNetworks{Zone: "private", Node: "pve1", Enabled: true, OnDemand: true}
	if err := s.SavePreparedNetworks(ctx, testStoreCluster, cfg); err != nil {
		t.Fatal(err)
	}

	claim := store.PrivateNetwork{Pool: testPool, Name: "lab", Subnet: store.DefaultPrivateSubnet}

	op, err := s.BeginSDN(ctx, testStoreCluster, claim, false)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.BeginSDN(ctx, testStoreCluster, claim, false); err == nil {
		t.Fatal("parallel change accepted")
	}

	cfg, err = s.PreparedNetworks(ctx, testStoreCluster)
	if err != nil || !cfg.Pending || cfg.PendingVNet != op.VNet || !cfg.Reserved(op.VNet) || cfg.ForPool(testPool).VNet != "" {
		t.Fatal("staged VNet exposed or unreserved")
	}

	checkSDNRecovery(t, s, op)
}

func checkSDNRecovery(t *testing.T, s *store.Store, op store.SDNOperation) {
	t.Helper()
	ctx := t.Context()

	var (
		err error
		cfg store.PreparedNetworks
	)

	op.Lock = "test-lock"
	if err = s.SaveSDN(ctx, op); err != nil {
		t.Fatal(err)
	}

	pending, err := s.PendingSDN(ctx, testStoreCluster)
	if err != nil || pending.Lock != op.Lock {
		t.Fatal("lost lock after reload")
	}
	if err = s.FinishSDN(ctx, pending, true); err != nil {
		t.Fatal(err)
	}

	cfg, err = s.PreparedNetworks(ctx, testStoreCluster)
	if err != nil || cfg.Pending || cfg.Markers[op.VNet] != op.Marker || cfg.ForPool(testPool).VNet != op.VNet {
		t.Fatal("claim not published")
	}

	removal, err := s.BeginSDN(ctx, testStoreCluster, cfg.ForPool(testPool), true)
	if err != nil {
		t.Fatal(err)
	}

	if err = s.FinishSDN(ctx, removal, false); err != nil {
		t.Fatal(err)
	}

	cfg, err = s.PreparedNetworks(ctx, testStoreCluster)
	if err != nil || cfg.ForPool(testPool).VNet != op.VNet {
		t.Fatal("release rollback lost ownership")
	}
}
