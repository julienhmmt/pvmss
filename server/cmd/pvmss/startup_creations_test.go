package main

import (
	"context"
	"log/slog"
	"path/filepath"
	"pvmss/server/internal/config"
	"pvmss/server/internal/store"
	"testing"
)

// Opening the store keeps a clone cut short by the last stop: the router resumes it.
func TestOpenStore_KeepsLeftoverCreations(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := config.Configuration{DBPath: filepath.Join(t.TempDir(), "pvmss.db")}
	logger := slog.New(slog.DiscardHandler)

	before, err := openStore(cfg, logger)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := before.StartVMCreation(ctx, store.VMCreation{Actor: "alice@pve", Cluster: "default", VMID: 130, Name: "web", UPID: "UPID", Kind: "vm_create"}); err != nil {
		t.Fatal(err)
	}

	if err := before.Close(); err != nil {
		t.Fatal(err)
	}

	after, err := openStore(cfg, logger)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = after.Close() }()

	rows, err := after.ListVMCreations(ctx, "alice@pve", "default")
	if err != nil || len(rows) != 1 || rows[0].Status != store.CreationRunning {
		t.Fatalf("creations = %+v, %v, want one still running", rows, err)
	}
}
