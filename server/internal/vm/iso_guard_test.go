package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"testing"
)

const guardISOFile = "debian-12-generic-amd64.iso"

type stubISOLister struct{ images []cluster.ISOImage }

func (s stubISOLister) ListISOs(context.Context) ([]cluster.ISOImage, error) { return s.images, nil }

type failingCDROMWriter struct{ *clustertest.Cluster }

func (failingCDROMWriter) SetCDROM(context.Context, string, int, cluster.CDROMState) error {
	return errors.New("vm locked")
}

type recordingAudit struct{ actions []string }

func (r *recordingAudit) RecordAction(_ context.Context, _, _ string, _ int, action string) {
	r.actions = append(r.actions, action)
}

func cdromOf(t *testing.T, vmid int) cluster.CDROMState {
	t.Helper()

	snap, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	for _, machine := range snap.VMs {
		if machine.VMID == vmid {
			return machine.CDROM
		}
	}

	t.Fatalf("vm %d not in snapshot", vmid)

	return cluster.CDROMState{}
}

//nolint:paralleltest // serial: shared fake VM fixture
func TestActionOutcome_StartEjectsUnavailableISO(t *testing.T) {
	approved := []catalog.ISO{{Storage: pvemock.StorageLocal, File: guardISOFile}}

	tests := []struct {
		name       string
		approved   []catalog.ISO
		present    bool
		wantReason string
	}{
		{name: "missing on storage", approved: approved, present: false, wantReason: vm.ISOReasonMissing},
		{name: "disabled in catalog", approved: nil, present: true, wantReason: vm.ISOReasonDisabled},
		{name: "approved and present", approved: approved, present: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := actionsIndex(t)
			idx := buildResolveIndex(t)

			entity, err := vm.Resolve(idx, aliceIdentity(), testClusterName, 101)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}

			var images []cluster.ISOImage
			if test.present {
				images = []cluster.ISOImage{{Storage: pvemock.StorageLocal, Node: entity.Node, File: guardISOFile}}
			}

			audit := &recordingAudit{}

			outcome, err := vm.ActionOutcome(context.Background(), vm.BulkDeps{
				Actor: aliceIdentity(), Writer: fake, Audit: audit, Refresher: noopRefresher{},
				ISOGuard: &vm.ISOGuard{Approved: test.approved, Lister: stubISOLister{images: images}},
			}, idx, testClusterName, 101, actionStart)
			if err != nil {
				t.Fatalf("ActionOutcome: %v", err)
			}

			assertEjection(t, outcome.EjectedISO, test.wantReason, audit.actions)
		})
	}
}

func assertEjection(t *testing.T, ejected *vm.EjectedISO, wantReason string, actions []string) {
	t.Helper()

	if wantReason == "" {
		if ejected != nil || cdromOf(t, 101).State != cluster.CDROMMounted {
			t.Fatalf("ejected = %+v, want ISO untouched", ejected)
		}

		return
	}

	if ejected == nil || ejected.Reason != wantReason || ejected.File != guardISOFile {
		t.Fatalf("ejected = %+v, want %s %s", ejected, guardISOFile, wantReason)
	}

	if state := cdromOf(t, 101).State; state != cluster.CDROMEmpty {
		t.Errorf("cdrom state = %q, want empty", state)
	}

	if len(actions) != 2 || actions[0] != "cdrom_eject_iso_"+wantReason || actions[1] != actionStart {
		t.Errorf("audit = %v, want eject then start", actions)
	}
}

//nolint:paralleltest // serial: shared fake VM fixture
func TestActionOutcome_EjectFailureAbortsStart(t *testing.T) {
	fake := actionsIndex(t)
	idx := buildResolveIndex(t)
	audit := &recordingAudit{}

	_, err := vm.ActionOutcome(context.Background(), vm.BulkDeps{
		Actor: aliceIdentity(), Writer: failingCDROMWriter{fake}, Audit: audit, Refresher: noopRefresher{},
		ISOGuard: &vm.ISOGuard{Lister: stubISOLister{}},
	}, idx, testClusterName, 101, actionStart)
	if !errors.Is(err, vm.ErrISOEjectFailed) {
		t.Fatalf("err = %v, want ErrISOEjectFailed", err)
	}

	if len(audit.actions) != 0 {
		t.Errorf("audit = %v, want nothing recorded", audit.actions)
	}
}

//nolint:paralleltest // serial: shared fake dataset
func TestBulkAction_StartEjectsDisabledISOPerCluster(t *testing.T) {
	resolver := bulkTestResolver(t)

	var guardedClusters []string

	results := vm.BulkAction(context.Background(), vm.BulkDeps{
		Resolver: resolver, Actor: aliceIdentity(), Writer: clustertest.For(t),
		Audit: noopAudit{}, Refresher: noopRefresher{},
		ISOGuardFor: func(_ context.Context, clusterName string) (*vm.ISOGuard, error) {
			guardedClusters = append(guardedClusters, clusterName)

			return &vm.ISOGuard{}, nil
		},
	}, []vm.BulkTarget{{Cluster: testClusterName, VMID: 101}}, actionStart)

	if len(results) != 1 || results[0].Status == "error" {
		t.Fatalf("results = %+v, want one success", results)
	}

	if ejected := results[0].EjectedISO; ejected == nil || ejected.Reason != vm.ISOReasonDisabled {
		t.Fatalf("ejectedIso = %+v, want disabled", ejected)
	}

	if len(guardedClusters) != 1 || guardedClusters[0] != testClusterName {
		t.Errorf("guard built for %v, want [%s]", guardedClusters, testClusterName)
	}
}
