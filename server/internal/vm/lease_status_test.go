package vm_test

import (
	"context"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"testing"
	"time"
)

func TestLeaseStatusOf(t *testing.T) {
	t.Parallel()

	now := time.Date(2030, 1, 10, 12, 0, 0, 0, time.UTC)
	in := func(days float64) time.Time { return now.Add(time.Duration(days * float64(leaseDayDuration))) }
	policy := store.Gabarit{LeaseDays: 30, LeaseWarningDays: 7, LeaseGraceDays: 5}

	cases := []struct {
		name    string
		policy  store.Gabarit
		expires time.Time
		grace   time.Time
		stage   vm.LeaseStage
		since   time.Time
		deletes time.Time
	}{
		{name: "far", policy: policy, expires: in(8), stage: vm.LeaseActive},
		{name: "first warning", policy: policy, expires: in(7), stage: vm.LeaseExpiringSoon, since: now},
		{name: "last day", policy: policy, expires: in(1), stage: vm.LeaseLastDay, since: now},
		{name: "expired, not stopped yet", policy: policy, expires: in(-0.5), stage: vm.LeaseExpired, since: in(-0.5)},
		{name: "grace", policy: policy, expires: in(-3), grace: in(-2), stage: vm.LeaseGrace, since: in(-2), deletes: in(3)},
		{name: "longer warning", policy: store.Gabarit{LeaseDays: 30, LeaseWarningDays: 14}, expires: in(10), stage: vm.LeaseExpiringSoon, since: in(-4)},
		{name: "no first warning", policy: store.Gabarit{LeaseDays: 30}, expires: in(2), stage: vm.LeaseActive},
		{name: "no first warning, last day", policy: store.Gabarit{LeaseDays: 30}, expires: in(0.5), stage: vm.LeaseLastDay, since: in(-0.5)},
		// A warning as long as the lease would show from the creation on.
		{name: "short lease", policy: store.Gabarit{LeaseDays: 7, LeaseWarningDays: 7}, expires: in(6), stage: vm.LeaseActive},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := vm.LeaseStatusOf(store.VMLease{ExpiresAt: tc.expires, GraceStartedAt: tc.grace}, tc.policy, now)
			if got.Stage != tc.stage || !got.Since.Equal(tc.since) || !got.DeletesAt.Equal(tc.deletes) || !got.ExpiresAt.Equal(tc.expires) {
				t.Errorf("status = %+v, want stage %q since %v deletes %v", got, tc.stage, tc.since, tc.deletes)
			}
		})
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestLoadLeases(t *testing.T) {
	ctx := context.Background()
	st := bulkTestStore(t)
	now := time.Now().UTC()

	setLease(t, st, 101, now.Add(leaseDayDuration/2))

	machine, _ := buildResolveIndex(t).Lookup(testClusterName, 101)

	book, err := vm.LoadLeases(ctx, st, testClusterName, now)
	if err != nil {
		t.Fatalf("LoadLeases without a policy: %v", err)
	}

	if _, ok := book.Status(101, machine.Pool); ok {
		t.Error("a cluster with leases off must report no lease")
	}

	enableGrace(t, st)

	if book, err = vm.LoadLeases(ctx, st, testClusterName, now); err != nil {
		t.Fatalf("LoadLeases: %v", err)
	}

	if got, ok := book.Status(101, machine.Pool); !ok || got.Stage != vm.LeaseLastDay {
		t.Errorf("status = %+v, %v, want the last day", got, ok)
	}

	if _, ok := book.Status(101, "pool-other"); ok {
		t.Error("the lease of another pool must not show on this VM")
	}

	if _, ok := book.Status(102, machine.Pool); ok {
		t.Error("VM 102 has no lease")
	}
}
