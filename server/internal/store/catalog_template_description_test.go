package store_test

import (
	"context"
	"pvmss/server/internal/store"
	"testing"
)

// TestCatalogTemplateDescription_RoundTrip verifies pinned and empty descriptions round-trip through NULL storage.
func TestCatalogTemplateDescription_RoundTrip(t *testing.T) {
	t.Parallel()

	st := openClusterStore(t)
	ctx := context.Background()

	const vmid = 9100

	base := store.TemplateValues{Node: catalogTestNode, Name: "tmpl", DiskStorage: "local-lvm", DiskSizeGB: 8, DiskBus: "scsi"}
	if err := st.InsertTemplate(ctx, catalogTestCluster, vmid, base, true); err != nil {
		t.Fatalf("InsertTemplate: %v", err)
	}

	pinned := base
	pinned.Description = "pinned by admin"

	if err := st.UpdateTemplate(ctx, catalogTestCluster, vmid, pinned); err != nil {
		t.Fatalf("UpdateTemplate pinned: %v", err)
	}

	rows, err := st.CatalogTemplatesEnabled(ctx, catalogTestCluster)
	if err != nil {
		t.Fatalf("CatalogTemplatesEnabled: %v", err)
	}

	if len(rows) != 1 || rows[0].Description != "pinned by admin" {
		t.Fatalf("after pin rows = %+v, want description %q", rows, "pinned by admin")
	}

	cleared := base
	cleared.Description = ""

	if err := st.UpdateTemplate(ctx, catalogTestCluster, vmid, cleared); err != nil {
		t.Fatalf("UpdateTemplate cleared: %v", err)
	}

	rows, err = st.CatalogTemplatesEnabled(ctx, catalogTestCluster)
	if err != nil {
		t.Fatalf("CatalogTemplatesEnabled: %v", err)
	}

	if len(rows) != 1 || rows[0].Description != "" {
		t.Fatalf("after clear rows = %+v, want empty description", rows)
	}
}
