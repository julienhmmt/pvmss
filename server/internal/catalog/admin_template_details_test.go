package catalog_test

import (
	"context"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"slices"
	"testing"
)

const (
	detailsVMIDPlain  = 9201
	detailsVMIDPinned = 9202
	detailsVMIDNoPool = 9203
)

// detailsTemplate is a discovered template carrying every admin-facing field.
func detailsTemplate(vmid int, storage string) cluster.TemplateVM {
	return cluster.TemplateVM{
		VMID: vmid, Node: node01, Name: "tmpl", DiskStorage: storage, DiskSizeGB: 8, DiskBus: testProfileBus,
		Description: "from proxmox", OSType: "l26", Tags: []string{"golden"}, Agent: true,
		Sockets: 2, Cores: 4, MemoryTotal: 4096 << 20, DiskCount: 2, DiskTotal: 16 << 30,
		NetworkInterfaces: []cluster.NetworkInterface{{Bridge: bridgeVMbr0}},
	}
}

func findDetailsApproval(t *testing.T, approvals []catalog.TemplateApproval, vmid int) catalog.TemplateApproval {
	t.Helper()

	for _, a := range approvals {
		if a.VMID == vmid {
			return a
		}
	}

	t.Fatalf("no approval for vmid %d in %+v", vmid, approvals)

	return catalog.TemplateApproval{}
}

// TestAdminListTemplates_CarriesHardwareAndDetails - the list exposes the
// config-level fields the admin view shows, and copies them from discovery.
//
//nolint:paralleltest // serial: shared database fixture
func TestAdminListTemplates_CarriesHardwareAndDetails(t *testing.T) {
	st := openAdminStore(t)
	client := templateSetClient{Fake: cluster.Fake{}, templates: []cluster.TemplateVM{detailsTemplate(detailsVMIDPlain, storageLocalLVM)}}

	approvals, err := catalog.AdminListTemplates(context.Background(), st, client, "default")
	if err != nil {
		t.Fatalf("AdminListTemplates: %v", err)
	}

	got := findDetailsApproval(t, approvals, detailsVMIDPlain)
	if got.Sockets != 2 || got.Cores != 4 || got.MemoryTotal != 4096<<20 || got.DiskCount != 2 || got.DiskTotal != 16<<30 {
		t.Errorf("hardware = %+v", got)
	}

	if got.Description != "from proxmox" || got.OSType != "l26" || !got.Agent || !slices.Equal(got.Tags, []string{"golden"}) {
		t.Errorf("details = %+v", got)
	}

	if len(got.NetworkInterfaces) != 1 || got.NetworkInterfaces[0].Bridge != bridgeVMbr0 {
		t.Errorf("NetworkInterfaces = %+v", got.NetworkInterfaces)
	}
}

// TestAdminListTemplates_DescriptionPinWins - the Proxmox description shows
// until an admin pins one; a pinned row shows the stored description.
//
//nolint:paralleltest // serial: shared database fixture
func TestAdminListTemplates_DescriptionPinWins(t *testing.T) {
	st := openAdminStore(t)
	ctx := context.Background()

	if err := st.InsertTemplate(ctx, "default", detailsVMIDPinned, store.TemplateValues{
		Node: node01, Name: "tmpl", DiskStorage: storageLocalLVM, DiskSizeGB: 8, DiskBus: testProfileBus,
	}, true); err != nil {
		t.Fatalf("InsertTemplate: %v", err)
	}

	pin := store.TemplateValues{Node: node01, Name: "tmpl", DiskStorage: storageLocalLVM, DiskSizeGB: 8, DiskBus: testProfileBus, Description: "admin text"}
	if err := catalog.UpdateTemplate(ctx, st, "default", detailsVMIDPinned, pin); err != nil {
		t.Fatalf("UpdateTemplate: %v", err)
	}

	client := templateSetClient{Fake: cluster.Fake{}, templates: []cluster.TemplateVM{
		detailsTemplate(detailsVMIDPinned, storageLocalLVM),
		detailsTemplate(detailsVMIDNoPool, storageLocalLVM),
	}}

	approvals, err := catalog.AdminListTemplates(ctx, st, client, "default")
	if err != nil {
		t.Fatalf("AdminListTemplates: %v", err)
	}

	if got := findDetailsApproval(t, approvals, detailsVMIDPinned).Description; got != "admin text" {
		t.Errorf("pinned description = %q, want %q", got, "admin text")
	}

	if got := findDetailsApproval(t, approvals, detailsVMIDNoPool).Description; got != "from proxmox" {
		t.Errorf("unpinned description = %q, want %q", got, "from proxmox")
	}
}

// TestAdminListTemplates_DiskStorageApproved - the flag mirrors the clone-time
// check: an enabled (name, node) storage row is approved, anything else is not.
//
//nolint:paralleltest // serial: shared database fixture
func TestAdminListTemplates_DiskStorageApproved(t *testing.T) {
	st := openAdminStore(t)
	ctx := context.Background()

	if err := st.SetStorageEnabled(ctx, "default", storageLocalLVM, node01, true); err != nil {
		t.Fatalf("SetStorageEnabled: %v", err)
	}

	client := templateSetClient{Fake: cluster.Fake{}, templates: []cluster.TemplateVM{
		detailsTemplate(detailsVMIDPlain, storageLocalLVM),
		detailsTemplate(detailsVMIDNoPool, "unapproved-storage"),
	}}

	approvals, err := catalog.AdminListTemplates(ctx, st, client, "default")
	if err != nil {
		t.Fatalf("AdminListTemplates: %v", err)
	}

	if !findDetailsApproval(t, approvals, detailsVMIDPlain).DiskStorageApproved {
		t.Error("local-lvm on node01 is approved, DiskStorageApproved = false")
	}

	if findDetailsApproval(t, approvals, detailsVMIDNoPool).DiskStorageApproved {
		t.Error("unapproved storage reported as approved")
	}
}
