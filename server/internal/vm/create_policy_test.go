package vm_test

import (
	"context"
	"errors"
	"log/slog"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"strings"
	"testing"
)

func TestCreate_PolicyGuardsRejectBeforeAllocation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		prepare func(*policy.Policy, context.Context) error
		wantErr error
	}{
		{
			name: "pool memory",
			prepare: func(service *policy.Policy, ctx context.Context) error {
				_, err := service.UpdatePolicy(ctx, testClusterName, func(v policy.Settings) policy.Settings {
					v.MaxPoolMemoryMB = 1
					return v
				})

				return err
			},
			wantErr: policy.ErrResourceQuota,
		},
		{
			name: "quota",
			prepare: func(service *policy.Policy, ctx context.Context) error {
				return service.SetPolicy(ctx, testClusterName, policy.DefaultGabarit(), 0)
			},
			wantErr: policy.ErrQuotaExceeded,
		},
		{
			name: "gabarit disk",
			prepare: func(service *policy.Policy, ctx context.Context) error {
				gabarit, err := service.Gabarit(ctx, testClusterName)
				if err != nil {
					return err
				}

				gabarit.MaxDiskPerVMGB = 10

				return service.SetPolicy(ctx, testClusterName, gabarit, -1)
			},
			wantErr: policy.ErrGabaritExceeded,
		},
		{
			name: "node capacity",
			prepare: func(service *policy.Policy, ctx context.Context) error {
				capacity, err := service.NodeCapacity(ctx, testClusterName, pvemock.Node02)
				if err != nil {
					return err
				}

				capacity.MaxVCPUs = capacity.UsedVCPUs

				return service.SetNodeCapacity(ctx, testClusterName, pvemock.Node02, capacity)
			},
			wantErr: policy.ErrNodeCapacityExceeded,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			runPolicyCase(t, testCase.name, testCase.prepare, testCase.wantErr)
		})
	}
}

// runPolicyCase builds a fixture, applies the policy preparation, issues a
// Create request, and asserts that the expected policy error is returned
// before any cluster call is made. Extracted from
// TestCreate_PolicyGuardsRejectBeforeAllocation to keep its Cognitive
// Complexity under the SonarQube go:S3776 threshold.
func runPolicyCase(
	t *testing.T,
	name string,
	prepare func(*policy.Policy, context.Context) error,
	wantErr error,
) {
	t.Helper()

	fixture := newCreateFixture(t)

	snapshot, err := fixture.fake.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndex(snapshot)

	service := policyWithStaticProjection(fixture.store, inventory.NewProjectionFromIndex(&index), fixture.fake)
	if err := prepare(service, context.Background()); err != nil {
		t.Fatalf("prepare policy: %v", err)
	}

	req := detailedRequest()

	req.Name = "policy-" + strings.ReplaceAll(name, " ", "-")
	if name == "gabarit disk" {
		req.Disk.SizeGB = 20
	}

	if name == "node capacity" {
		req.Node = pvemock.Node02
		req.Disk.Storage = "ceph-data"
		req.CPUCores = 1
		req.MemoryMB = 128
	}

	_, err = vm.Create(context.Background(), aliceIdentity(), req.Cluster, req, vm.CreateDeps{
		Store:   fixture.store,
		Creator: fixture.fake,
		Audit:   fixture.store,
		Log:     slog.New(slog.DiscardHandler),
		Policy:  service,
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("Create error = %v, want %v", err, wantErr)
	}

	if calls := clustertest.For(t).Writes(); len(calls) != 0 {
		t.Fatalf("policy rejection reached cluster: %+v", calls)
	}
}
