// Package testfixture provides hermetic test fixtures shared across packages.
package testfixture

import (
	"context"
	"pvmss/server/internal/store"
	"testing"
)

// SeedDemoAssignments gives alice and bob the pool that carries their name, so
// that they can sign in.
func SeedDemoAssignments(tb testing.TB, st *store.Store) {
	tb.Helper()

	for _, cluster := range []string{"default", "secondary"} {
		for pool, user := range map[string]string{"pvmss-alice": "alice@pve", "pvmss-bob": "bob@pve"} {
			if err := st.RegisterSSOPool(context.Background(), cluster, pool, user); err != nil {
				tb.Fatalf("seed demo assignments: %v", err)
			}
		}
	}
}

// SeedDemoFixtures writes the demo catalog fixture rows (approved
// nodes/storages/profiles, vm_limits gabarit, pvmss tag)
// for cluster "default". The baseline migration seeds no demo data; tests
// that exercise the admin catalog or create paths call this explicitly to
// reproduce the state demo mode ships with.
func SeedDemoFixtures(tb testing.TB, st *store.Store) {
	tb.Helper()

	if err := st.SeedDemoCatalog(context.Background()); err != nil {
		tb.Fatalf("seed demo fixtures: %v", err)
	}
}
