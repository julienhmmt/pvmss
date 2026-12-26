package vm_test

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"strconv"
	"testing"
	"time"
)

type fakeMetricsHistoryReader struct {
	samples []cluster.MetricsSample
	err     error
	gotNode string
	gotVMID int
	gotTF   cluster.MetricsTimeframe
}

func (f *fakeMetricsHistoryReader) GetMetricsHistory(_ context.Context, node string, vmid int, tf cluster.MetricsTimeframe) ([]cluster.MetricsSample, error) {
	f.gotNode = node
	f.gotVMID = vmid
	f.gotTF = tf

	return f.samples, f.err
}

func TestGetMetricsHistory_HappyPath(t *testing.T) {
	t.Parallel()

	idx := buildResolveIndex(t)
	alice := auth.Identity{Username: pvemock.UserAlice, Pool: pvemock.PoolAlice}

	want := []cluster.MetricsSample{
		{Timestamp: time.Now(), CPUPercent: 12.5, MemoryUsed: 1024, MemoryMax: 4096},
		{Timestamp: time.Now().Add(time.Minute), CPUPercent: 25.0, MemoryUsed: 2048, MemoryMax: 4096},
	}

	reader := &fakeMetricsHistoryReader{samples: want}

	got, err := vm.GetMetricsHistory(context.Background(), vm.MetricsDependencies{
		Index: idx, Actor: alice, ClusterName: testClusterName, VMID: 100, Reader: reader, Config: fakeConfigReader{}, Status: fakeStatus{}, Audit: fakeIncarnation{},
	}, cluster.MetricsTimeframeHour)
	if err != nil {
		t.Fatalf("GetMetricsHistory: %v", err)
	}

	if len(got) != len(want) {
		t.Fatalf("samples count = %d, want %d", len(got), len(want))
	}

	if reader.gotNode != pvemock.Node01 {
		t.Fatalf("reader node = %q, want %q", reader.gotNode, pvemock.Node01)
	}

	if reader.gotVMID != 100 {
		t.Fatalf("reader vmid = %d, want 100", reader.gotVMID)
	}

	if reader.gotTF != cluster.MetricsTimeframeHour {
		t.Fatalf("reader timeframe = %q, want %q", reader.gotTF, cluster.MetricsTimeframeHour)
	}
}

func assertGetMetricsHistoryError(t *testing.T, actor auth.Identity, vmid int, tf cluster.MetricsTimeframe, wantErr error) {
	t.Helper()

	idx := buildResolveIndex(t)
	reader := &fakeMetricsHistoryReader{samples: []cluster.MetricsSample{{}}}

	_, err := vm.GetMetricsHistory(context.Background(), vm.MetricsDependencies{
		Index: idx, Actor: actor, ClusterName: testClusterName, VMID: vmid, Reader: reader, Config: fakeConfigReader{}, Status: fakeStatus{}, Audit: fakeIncarnation{},
	}, tf)
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}

	if reader.gotNode != "" || reader.gotVMID != 0 {
		t.Fatalf("reader was called despite Resolve failure: %+v", reader)
	}
}

func TestGetMetricsHistory_NonOwnerForbidden(t *testing.T) {
	t.Parallel()

	bob := auth.Identity{Username: pvemock.UserBob, Pool: pvemock.PoolBob}
	assertGetMetricsHistoryError(t, bob, 100, cluster.MetricsTimeframeHour, vm.ErrForbidden)
}

func TestGetMetricsHistory_VMNotFound(t *testing.T) {
	t.Parallel()

	alice := auth.Identity{Username: pvemock.UserAlice, Pool: pvemock.PoolAlice}
	assertGetMetricsHistoryError(t, alice, 999, cluster.MetricsTimeframeDay, vm.ErrNotFound)
}

func TestGetMetricsHistory_NilIndexReturnsNotFound(t *testing.T) {
	t.Parallel()

	alice := auth.Identity{Username: pvemock.UserAlice, Pool: pvemock.PoolAlice}

	reader := &fakeMetricsHistoryReader{samples: []cluster.MetricsSample{{}}}

	_, err := vm.GetMetricsHistory(context.Background(), vm.MetricsDependencies{
		Index: nil, Actor: alice, ClusterName: testClusterName, VMID: 100, Reader: reader, Config: fakeConfigReader{}, Status: fakeStatus{}, Audit: fakeIncarnation{},
	}, cluster.MetricsTimeframeWeek)
	if !errors.Is(err, vm.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestGetMetricsHistory_ReaderErrorWraps(t *testing.T) {
	t.Parallel()

	idx := buildResolveIndex(t)
	alice := auth.Identity{Username: pvemock.UserAlice, Pool: pvemock.PoolAlice}

	readerErr := errors.New("proxmox timeout")
	reader := &fakeMetricsHistoryReader{err: readerErr}

	_, err := vm.GetMetricsHistory(context.Background(), vm.MetricsDependencies{
		Index: idx, Actor: alice, ClusterName: testClusterName, VMID: 100, Reader: reader, Config: fakeConfigReader{}, Status: fakeStatus{}, Audit: fakeIncarnation{},
	}, cluster.MetricsTimeframeHour)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	if !errors.Is(err, readerErr) {
		t.Fatalf("err = %v, want it to wrap %v", err, readerErr)
	}
}

func TestGetMetricsHistory_TableDriven(t *testing.T) {
	t.Parallel()

	idx := buildResolveIndex(t)
	alice := auth.Identity{Username: pvemock.UserAlice, Pool: pvemock.PoolAlice}

	bob := auth.Identity{Username: pvemock.UserBob, Pool: pvemock.PoolBob}

	cases := []struct {
		name      string
		actor     auth.Identity
		vmid      int
		timeframe cluster.MetricsTimeframe
		wantErr   error
	}{
		{"owner hour", alice, 100, cluster.MetricsTimeframeHour, nil},
		{"owner day", alice, 100, cluster.MetricsTimeframeDay, nil},
		{"owner week", alice, 100, cluster.MetricsTimeframeWeek, nil},
		{"non-owner forbidden", bob, 100, cluster.MetricsTimeframeHour, vm.ErrForbidden},
		{"not found", alice, 999, cluster.MetricsTimeframeHour, vm.ErrNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			reader := &fakeMetricsHistoryReader{samples: []cluster.MetricsSample{{CPUPercent: 1}}}

			_, err := vm.GetMetricsHistory(context.Background(), vm.MetricsDependencies{
				Index: idx, Actor: tc.actor, ClusterName: testClusterName, VMID: tc.vmid, Reader: reader, Config: fakeConfigReader{}, Status: fakeStatus{}, Audit: fakeIncarnation{},
			}, tc.timeframe)

			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}

			if reader.gotTF != tc.timeframe {
				t.Fatalf("timeframe = %q, want %q", reader.gotTF, tc.timeframe)
			}
		})
	}
}

type fakeConfigReader struct {
	meta string
	err  error
}

func (f fakeConfigReader) SnapshotConfig(context.Context, string, int, string) (map[string]string, error) {
	return map[string]string{metaKey: f.meta}, f.err
}

type fakeStatus struct {
	uptime time.Duration
	err    error
}

func (f fakeStatus) VMStatus(context.Context, string, int) (cluster.VMLiveStatus, error) {
	return cluster.VMLiveStatus{Uptime: f.uptime}, f.err
}

type fakeIncarnation struct{ start time.Time }

func (f fakeIncarnation) VMIncarnationStart(context.Context, string, int) (time.Time, error) {
	return f.start, nil
}

// Proxmox keeps metrics by VMID: a VM must not show those of the VM that had
// its number before.
func TestGetMetricsHistory_DropsPreviousVM(t *testing.T) {
	t.Parallel()

	created := time.Now().Add(-6 * time.Hour).Truncate(time.Second)
	old := created.Add(-24 * time.Hour)
	rtime := func(at time.Time) string { return ",rtime=" + strconv.FormatInt(at.UnixMilli(), 10) }
	meta := func(at time.Time) string { return "creation-qemu=9.0.2,ctime=" + strconv.FormatInt(at.Unix(), 10) }

	cases := map[string]struct {
		config fakeConfigReader
		status fakeStatus
		audit  fakeIncarnation
	}{
		"created outside PVMSS":            {config: fakeConfigReader{meta: meta(created)}},
		"clone with its source's creation": {config: fakeConfigReader{meta: meta(created.Add(-24 * time.Hour))}, audit: fakeIncarnation{start: created}},
		"cloned outside PVMSS":             {config: fakeConfigReader{meta: meta(old) + rtime(created)}},
		"cloned outside PVMSS and running": {config: fakeConfigReader{meta: meta(old) + rtime(created)}, status: fakeStatus{uptime: 6*time.Hour - time.Minute}},
		"registered before its creation":   {config: fakeConfigReader{meta: meta(created) + rtime(old)}},
		"unreadable registration":          {config: fakeConfigReader{meta: meta(created) + ",rtime=soon"}},
		"config without a creation time":   {audit: fakeIncarnation{start: created}},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// The point 10 minutes after the creation averages 30 minutes, so
			// 20 of them belong to the previous VM.
			reader := &fakeMetricsHistoryReader{}
			for _, minutes := range []int{-50, -20, 10, 40, 70} {
				reader.samples = append(reader.samples, cluster.MetricsSample{Timestamp: created.Add(time.Duration(minutes) * time.Minute)})
			}

			got, err := vm.GetMetricsHistory(context.Background(), vm.MetricsDependencies{
				Index: buildResolveIndex(t), Actor: aliceIdentity(), ClusterName: testClusterName, VMID: 100,
				Reader: reader, Config: tc.config, Status: tc.status, Audit: tc.audit,
			}, cluster.MetricsTimeframeDay)
			if err != nil {
				t.Fatalf("GetMetricsHistory: %v", err)
			}

			if len(got) != 2 || !got[0].Timestamp.Equal(created.Add(40*time.Minute)) {
				t.Fatalf("samples = %+v, want the 2 points from 40 minutes on", got)
			}
		})
	}
}

// Without the creation time, old points could belong to someone else.
func TestGetMetricsHistory_ConfigErrorHidesHistory(t *testing.T) {
	t.Parallel()

	configErr := errors.New("config unreadable")

	got, err := vm.GetMetricsHistory(context.Background(), vm.MetricsDependencies{
		Index: buildResolveIndex(t), Actor: aliceIdentity(), ClusterName: testClusterName, VMID: 100,
		Reader: &fakeMetricsHistoryReader{samples: []cluster.MetricsSample{{}}}, Config: fakeConfigReader{err: configErr}, Status: fakeStatus{}, Audit: fakeIncarnation{},
	}, cluster.MetricsTimeframeHour)
	if !errors.Is(err, configErr) || got != nil {
		t.Fatalf("got %v, %v, want the config error", got, err)
	}
}

// After a Proxmox upgrade, a VM gets its first rtime with any config write. A
// VM that has been running since before that write is not a new one.
func TestGetMetricsHistory_KeepsHistoryOfRunningVMRegisteredLate(t *testing.T) {
	t.Parallel()

	now := time.Now()
	meta := fmt.Sprintf("ctime=%d,rtime=%d", now.Add(-90*24*time.Hour).Unix(), now.Add(-time.Hour).UnixMilli())
	samples := []cluster.MetricsSample{{Timestamp: now.Add(-3 * time.Hour)}, {Timestamp: now.Add(-2 * time.Hour)}, {Timestamp: now}}

	got, err := vm.GetMetricsHistory(context.Background(), vm.MetricsDependencies{
		Index: buildResolveIndex(t), Actor: aliceIdentity(), ClusterName: testClusterName, VMID: 100,
		Reader: &fakeMetricsHistoryReader{samples: samples}, Config: fakeConfigReader{meta: meta}, Status: fakeStatus{uptime: 48 * time.Hour}, Audit: fakeIncarnation{},
	}, cluster.MetricsTimeframeDay)
	if err != nil || len(got) != len(samples) {
		t.Fatalf("got %d samples, %v, want all %d", len(got), err, len(samples))
	}
}

func TestGetMetricsHistory_StatusErrorHidesHistory(t *testing.T) {
	t.Parallel()

	statusErr := errors.New("status unreadable")
	meta := fmt.Sprintf("ctime=1700000000,rtime=%d", time.Now().UnixMilli())

	got, err := vm.GetMetricsHistory(context.Background(), vm.MetricsDependencies{
		Index: buildResolveIndex(t), Actor: aliceIdentity(), ClusterName: testClusterName, VMID: 100,
		Reader: &fakeMetricsHistoryReader{samples: []cluster.MetricsSample{{}}}, Config: fakeConfigReader{meta: meta}, Status: fakeStatus{err: statusErr}, Audit: fakeIncarnation{},
	}, cluster.MetricsTimeframeHour)
	if !errors.Is(err, statusErr) || got != nil {
		t.Fatalf("got %v, %v, want the status error", got, err)
	}
}

// Nothing in PVMSS knows of a VM replaced directly in Proxmox by a clone, whose
// creation time is that of its source.
func TestGetMetricsHistory_DropsPreviousVMClonedInProxmox(t *testing.T) {
	t.Parallel()

	client := clustertest.For(t)
	ctx := t.Context()

	if err := client.Delete(ctx, pvemock.Node01, 104); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	upid, err := client.CloneVM(ctx, cluster.CloneSpec{SourceNode: pvemock.Node01, SourceVMID: 100, NewVMID: 104, Name: "reused", Pool: pvemock.PoolBob, Full: true})
	if err != nil {
		t.Fatalf("CloneVM: %v", err)
	}

	if status, err := client.TaskStatus(ctx, upid); err != nil || status.State != cluster.TaskOK {
		t.Fatalf("clone task = %+v, %v", status, err)
	}

	raw, err := client.GetMetricsHistory(ctx, pvemock.Node01, 104, cluster.MetricsTimeframeDay)
	if err != nil || len(raw) == 0 {
		t.Fatalf("Proxmox returns %d points, %v, want those of the destroyed VM", len(raw), err)
	}

	snap, err := client.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndex(snap)

	got, err := vm.GetMetricsHistory(ctx, vm.MetricsDependencies{
		Index: &index, Actor: auth.Identity{Username: testAdminUser, IsAdmin: true}, ClusterName: testClusterName, VMID: 104,
		Reader: client, Config: client, Status: client, Audit: fakeIncarnation{},
	}, cluster.MetricsTimeframeDay)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %d points, %v, want none", len(got), err)
	}
}
