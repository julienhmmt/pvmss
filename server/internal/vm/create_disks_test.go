package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/vm"
	"testing"
	"time"
)

// resolvedDisks resolves the freshly created VM back from the fake snapshot,
// so the test sees the disk layout the cluster actually materialized.
func resolvedDisks(t *testing.T, vmid int) []cluster.Disk {
	t.Helper()

	snap, err := (cluster.Fake{}).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	idx := inventory.BuildIndex(snap)
	idx.RefreshedAt = time.Now()

	entity, err := vm.Resolve(&idx, aliceIdentity(), testClusterName, vmid)
	if err != nil {
		t.Fatalf("Resolve created VM %d: %v", vmid, err)
	}

	return entity.Disks
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_DiskLayout_Refusals(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*vm.CreateRequest)
		wantErr error
	}{
		{
			name:    "unknown boot bus",
			mutate:  func(r *vm.CreateRequest) { r.Disk.Bus = "usb" },
			wantErr: vm.ErrInvalidRequest,
		},
		{
			name: "unknown extra bus",
			mutate: func(r *vm.CreateRequest) {
				r.Disks = []vm.DiskRequest{{Bus: "usb", Storage: cluster.FakeStorageLocalLVM, SizeGB: 5}}
			},
			wantErr: vm.ErrInvalidRequest,
		},
		{
			name: "extra without storage",
			mutate: func(r *vm.CreateRequest) {
				r.Disks = []vm.DiskRequest{{Bus: string(cluster.DiskBusSCSI), SizeGB: 5}}
			},
			wantErr: vm.ErrInvalidRequest,
		},
		{
			name: "extra size out of range",
			mutate: func(r *vm.CreateRequest) {
				r.Disks = []vm.DiskRequest{{Bus: string(cluster.DiskBusSCSI), Storage: cluster.FakeStorageLocalLVM, SizeGB: 0}}
			},
			wantErr: vm.ErrOutOfRange,
		},
		{
			name: "ide slot overflow",
			mutate: func(r *vm.CreateRequest) {
				r.Disk.Bus = string(cluster.DiskBusIDE)
				r.Disks = []vm.DiskRequest{
					{Bus: string(cluster.DiskBusIDE), Storage: cluster.FakeStorageLocalLVM, SizeGB: 5},
					{Bus: string(cluster.DiskBusIDE), Storage: cluster.FakeStorageLocalLVM, SizeGB: 5},
				}
			},
			wantErr: vm.ErrBusFull,
		},
		{
			name: "extra storage not approved on node",
			mutate: func(r *vm.CreateRequest) {
				r.Disks = []vm.DiskRequest{{Bus: string(cluster.DiskBusSCSI), Storage: "nowhere", SizeGB: 5}}
			},
			wantErr: vm.ErrNotApproved,
		},
		{
			name: "profile rejects extras",
			mutate: func(r *vm.CreateRequest) {
				r.ProfileID = testProfileIDSmall
				r.Disks = []vm.DiskRequest{{Bus: string(cluster.DiskBusSCSI), Storage: cluster.FakeStorageLocalLVM, SizeGB: 5}}
			},
			wantErr: vm.ErrInvalidRequest,
		},
		{
			name: "profile rejects boot bus",
			mutate: func(r *vm.CreateRequest) {
				r.ProfileID = testProfileIDSmall
				r.Disk.Bus = string(cluster.DiskBusVirtio)
			},
			wantErr: vm.ErrInvalidRequest,
		},
		{
			name: "template rejects extras",
			mutate: func(r *vm.CreateRequest) {
				r.TemplateID = 9000
				r.Disks = []vm.DiskRequest{{Bus: string(cluster.DiskBusSCSI), Storage: cluster.FakeStorageLocalLVM, SizeGB: 5}}
			},
			wantErr: vm.ErrInvalidRequest,
		},
		{
			name: "template rejects boot bus",
			mutate: func(r *vm.CreateRequest) {
				r.TemplateID = 9000
				r.Disk.Bus = string(cluster.DiskBusSATA)
			},
			wantErr: vm.ErrInvalidRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCreateFixture(t)

			req := detailedRequest()
			tt.mutate(&req)

			_, err := fixture.create(t, aliceIdentity(), req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}

			if calls := cluster.FakeCalls(); len(calls) != 0 {
				t.Fatalf("refused create reached the cluster: %+v", calls)
			}
		})
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_DiskLayout_HappyPath(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*vm.CreateRequest)
		wantBuses []cluster.DiskBus
	}{
		{
			name:      "default stays scsi",
			mutate:    func(_ *vm.CreateRequest) {},
			wantBuses: []cluster.DiskBus{cluster.DiskBusSCSI},
		},
		{
			name:   "boot bus honored",
			mutate: func(r *vm.CreateRequest) { r.Disk.Bus = string(cluster.DiskBusVirtio) },
			wantBuses: []cluster.DiskBus{
				cluster.DiskBusVirtio,
			},
		},
		{
			name: "extras materialize in order",
			mutate: func(r *vm.CreateRequest) {
				r.Disks = []vm.DiskRequest{
					{Bus: string(cluster.DiskBusVirtio), Storage: cluster.FakeStorageLocalLVM, SizeGB: 5},
					{Bus: string(cluster.DiskBusSATA), Storage: cluster.FakeStorageLocalLVM, SizeGB: 7},
				}
			},
			wantBuses: []cluster.DiskBus{cluster.DiskBusSCSI, cluster.DiskBusVirtio, cluster.DiskBusSATA},
		},
		{
			name: "windows install pins every disk to sata",
			mutate: func(r *vm.CreateRequest) {
				r.OSType = "win11"
				r.Disk.Bus = string(cluster.DiskBusVirtio)
				r.Disks = []vm.DiskRequest{
					{Bus: string(cluster.DiskBusSCSI), Storage: cluster.FakeStorageLocalLVM, SizeGB: 5},
				}
			},
			wantBuses: []cluster.DiskBus{cluster.DiskBusSATA, cluster.DiskBusSATA},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCreateFixture(t)

			req := detailedRequest()
			tt.mutate(&req)

			result, err := fixture.create(t, aliceIdentity(), req)
			if err != nil {
				t.Fatalf("create: %v", err)
			}

			disks := resolvedDisks(t, result.VMID)
			if len(disks) != len(tt.wantBuses) {
				t.Fatalf("disks = %+v, want %d disks", disks, len(tt.wantBuses))
			}

			for index, want := range tt.wantBuses {
				if disks[index].Bus != want {
					t.Errorf("disk %d bus = %q, want %q", index, disks[index].Bus, want)
				}
			}
		})
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_DiskLayout_Gabarit(t *testing.T) {
	tests := []struct {
		name    string
		tweak   func(*policy.Gabarit)
		mutate  func(*vm.CreateRequest)
		wantErr error
	}{
		{
			name:  "disk count at cap refused",
			tweak: func(g *policy.Gabarit) { g.MaxDisksPerVM = 1 },
			mutate: func(r *vm.CreateRequest) {
				r.Disks = []vm.DiskRequest{{Bus: "sata", Storage: cluster.FakeStorageLocalLVM, SizeGB: 5}}
			},
			wantErr: policy.ErrGabaritExceeded,
		},
		{
			name:  "total GB across disks refused",
			tweak: func(g *policy.Gabarit) { g.MaxDiskPerVMGB = 42 },
			mutate: func(r *vm.CreateRequest) {
				r.Disks = []vm.DiskRequest{{Bus: "sata", Storage: cluster.FakeStorageLocalLVM, SizeGB: 5}}
			},
			wantErr: policy.ErrGabaritExceeded,
		},
		{
			name:  "count under cap allowed",
			tweak: func(g *policy.Gabarit) { g.MaxDisksPerVM = 2 },
			mutate: func(r *vm.CreateRequest) {
				r.Disks = []vm.DiskRequest{{Bus: "sata", Storage: cluster.FakeStorageLocalLVM, SizeGB: 5}}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCreateFixture(t)

			gabarit := policy.DefaultGabarit()
			tt.tweak(&gabarit)

			if err := mustPolicyService(fixture.store).SetPolicy(context.Background(), testClusterName, gabarit, -1); err != nil {
				t.Fatalf("SetPolicy: %v", err)
			}

			req := detailedRequest()
			tt.mutate(&req)

			_, err := fixture.create(t, aliceIdentity(), req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
