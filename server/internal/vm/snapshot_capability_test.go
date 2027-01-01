package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"slices"
	"testing"
)

const (
	testStorageSAN = "san"
	testPluginLVM  = "lvm"
)

// localRulesReader hides SnapshotAvailable, so the local storage rules decide alone.
type localRulesReader struct{ cluster.SnapshotReader }

// featureReader answers the Proxmox feature check with a fixed result.
type featureReader struct {
	cluster.SnapshotReader
	available bool
	err       error
}

func (r featureReader) SnapshotAvailable(context.Context, string, int) (bool, error) {
	return r.available, r.err
}

// sanVolume is a volume on the test storage named san.
func sanVolume(key, format string) cluster.Disk {
	return cluster.Disk{Key: key, Storage: testStorageSAN, Format: format}
}

// capabilityIndex gives VM 101 the volumes on a storage "san" of the given plugin and content.
func capabilityIndex(t *testing.T, plugin, content string, status cluster.VMStatus, volumes ...cluster.Disk) *inventory.Index {
	t.Helper()

	return testSnapshotIndex(t, func(snap *cluster.Snapshot) {
		snap.Storages = append(snap.Storages, cluster.Storage{Name: testStorageSAN, Node: pvemock.Node01, Type: plugin, PluginType: plugin, Content: content})

		for i := range snap.VMs {
			if snap.VMs[i].VMID == 101 {
				snap.VMs[i].Status = status
				snap.VMs[i].SnapshotVolumes = volumes
			}
		}
	})
}

func listCapability(t *testing.T, index *inventory.Index, wrap func(cluster.SnapshotReader) cluster.SnapshotReader) vm.SnapshotCapability {
	t.Helper()

	deps := snapshotDependencies(t, index, 101, policy.DefaultGabarit())
	deps.Reader = wrap(deps.Reader)

	_, _, capability, err := vm.ListSnapshots(context.Background(), deps)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}

	return capability
}

func localRules(reader cluster.SnapshotReader) cluster.SnapshotReader {
	return localRulesReader{reader}
}

//nolint:paralleltest // serial: shared fake snapshot registry
func TestSnapshotCapability_LocalRules(t *testing.T) {
	needsQCOW2 := func(disk string) vm.SnapshotReason {
		return vm.SnapshotReason{Code: vm.SnapshotReasonNeedsQCOW2, Disk: disk, Storage: testStorageSAN, Format: "raw"}
	}

	cases := []struct {
		name    string
		plugin  string
		volumes []cluster.Disk
		want    []vm.SnapshotReason
	}{
		{"lvm qcow2", testPluginLVM, []cluster.Disk{sanVolume(testBootDiskKey, "qcow2")}, nil},
		{"lvm raw", testPluginLVM, []cluster.Disk{sanVolume(testBootDiskKey, "")}, []vm.SnapshotReason{needsQCOW2(testBootDiskKey)}},
		{"lvm raw tpm", testPluginLVM, []cluster.Disk{sanVolume(testBootDiskKey, "qcow2"), sanVolume("tpmstate0", "")}, []vm.SnapshotReason{needsQCOW2("tpmstate0")}},
		{"nfs raw efi", "nfs", []cluster.Disk{sanVolume(testBootDiskKey, "qcow2"), sanVolume("efidisk0", "raw")}, []vm.SnapshotReason{needsQCOW2("efidisk0")}},
		{"zfs over iscsi", "zfs", []cluster.Disk{sanVolume(testBootDiskKey, "")}, nil},
		{"iscsi", "iscsi", []cluster.Disk{sanVolume(testBootDiskKey, "")}, []vm.SnapshotReason{{Code: vm.SnapshotReasonStorage, Disk: testBootDiskKey, Storage: testStorageSAN, Format: "raw"}}},
		{"third-party plugin", "acme", []cluster.Disk{sanVolume(testBootDiskKey, "")}, nil},
		{"storage not in inventory", testPluginLVM, []cluster.Disk{{Key: testBootDiskKey, Storage: "elsewhere"}}, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clustertest.New(t)

			capability := listCapability(t, capabilityIndex(t, tc.plugin, "images", cluster.VMRunning, tc.volumes...), localRules)

			if !slices.Equal(capability.Reasons, tc.want) {
				t.Errorf("reasons = %+v, want %+v", capability.Reasons, tc.want)
			}

			if want := len(tc.want) == 0; capability.CanSnapshot != want || capability.CanVMState != want {
				t.Errorf("canSnapshot = %t, canVMState = %t, want both %t", capability.CanSnapshot, capability.CanVMState, want)
			}
		})
	}
}

//nolint:paralleltest // serial: shared fake snapshot registry
func TestSnapshotCapability_ProxmoxHasTheLastWord(t *testing.T) {
	cases := []struct {
		name      string
		format    string
		available bool
		err       error
		wantCode  string
	}{
		{name: "yes overrides a stale raw disk", format: "", available: true},
		{name: "no names the disk at fault", format: "", wantCode: vm.SnapshotReasonNeedsQCOW2},
		{name: "no without a known cause", format: "qcow2", wantCode: vm.SnapshotReasonCluster},
		{name: "error falls back to a refusal", format: "", err: cluster.ErrUnreachable, wantCode: vm.SnapshotReasonNeedsQCOW2},
		{name: "error falls back to an approval", format: "qcow2", err: cluster.ErrUnreachable},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clustertest.New(t)

			index := capabilityIndex(t, testPluginLVM, "images", cluster.VMRunning, sanVolume(testBootDiskKey, tc.format))
			capability := listCapability(t, index, func(reader cluster.SnapshotReader) cluster.SnapshotReader {
				return featureReader{SnapshotReader: reader, available: tc.available, err: tc.err}
			})

			if capability.CanSnapshot != (tc.wantCode == "") {
				t.Fatalf("capability = %+v, want code %q", capability, tc.wantCode)
			}

			if tc.wantCode != "" && capability.Reasons[0].Code != tc.wantCode {
				t.Errorf("reason = %+v, want %q", capability.Reasons[0], tc.wantCode)
			}
		})
	}
}

//nolint:paralleltest // serial: shared fake snapshot registry
func TestSnapshotCapability_VMState(t *testing.T) {
	cases := []struct {
		name     string
		content  string
		status   cluster.VMStatus
		named    string
		wantCode string
	}{
		{name: "storage takes ram state", content: "images", status: cluster.VMRunning},
		{name: "falls back to local", content: "vm-vol", status: cluster.VMRunning},
		{name: "configured storage refuses", content: "vm-vol", status: cluster.VMRunning, named: testStorageSAN, wantCode: vm.SnapshotReasonVMStateStorage},
		{name: "stopped", content: "images", status: cluster.VMStopped, wantCode: vm.SnapshotReasonNotRunning},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clustertest.New(t)

			index := capabilityIndex(t, "lvmthin", tc.content, tc.status, sanVolume(testBootDiskKey, ""))
			machine := index.ByVMID[101]
			machine.VMStateStorage = tc.named
			index.ByVMID[101] = machine

			capability := listCapability(t, index, localRules)

			if !capability.CanSnapshot || capability.CanVMState != (tc.wantCode == "") {
				t.Fatalf("capability = %+v, want ram state code %q", capability, tc.wantCode)
			}

			if tc.wantCode != "" && capability.VMStateReasons[0].Code != tc.wantCode {
				t.Errorf("reason = %+v, want %q", capability.VMStateReasons[0], tc.wantCode)
			}
		})
	}
}

// A stopped VM on unsupported storage must report the storage, not the power state.
//
//nolint:paralleltest // serial: shared fake snapshot registry
func TestCreateSnapshot_RefusalNamesTheStorage(t *testing.T) {
	for _, vmstate := range []bool{false, true} {
		clustertest.New(t)

		deps := snapshotDependencies(t, capabilityIndex(t, testPluginLVM, "images", cluster.VMStopped, sanVolume(testBootDiskKey, "")), 101, policy.DefaultGabarit())
		deps.Reader = localRulesReader{deps.Reader}

		baseline := len(clustertest.For(t).WritesTo(101))

		_, err := vm.CreateSnapshot(context.Background(), deps, "refused", "", vmstate)
		if !errors.Is(err, vm.ErrSnapshotUnsupportedStorage) {
			t.Errorf("CreateSnapshot(vmstate=%t) error = %v, want ErrSnapshotUnsupportedStorage", vmstate, err)
		}

		if writes := clustertest.For(t).WritesTo(101); len(writes) != baseline {
			t.Errorf("cluster writes = %+v, want none", writes)
		}
	}
}
