package vm

import (
	"context"
	"errors"
	"path/filepath"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/config"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"testing"
	"time"
)

func testRange() store.IPRange {
	return store.IPRange{
		Cluster: "default", Bridge: "vmbr0",
		FirstIP: "10.0.0.10", LastIP: "10.0.0.12", Prefix: 24, Gateway: "10.0.0.1",
	}
}

func TestCheckIPRange(t *testing.T) {
	t.Parallel()

	row := testRange()
	row.FirstIP, row.DNS = " 10.0.0.10 ", "10.0.0.2, 10.0.0.3"

	got, err := CheckIPRange(row)
	if err != nil || got.FirstIP != "10.0.0.10" || got.DNS != "10.0.0.2 10.0.0.3" {
		t.Fatalf("CheckIPRange = %+v, %v", got, err)
	}

	for name, change := range map[string]func(*store.IPRange){
		"no bridge":               func(r *store.IPRange) { r.Bridge = "" },
		"VLAN too high":           func(r *store.IPRange) { r.VLAN = 4095 },
		"prefix too wide":         func(r *store.IPRange) { r.Prefix = 8 },
		"prefix too narrow":       func(r *store.IPRange) { r.Prefix = 31 },
		"not an address":          func(r *store.IPRange) { r.FirstIP = "10.0.0" },
		"IPv6":                    func(r *store.IPRange) { r.LastIP = "2001:db8::1" },
		"reversed":                func(r *store.IPRange) { r.FirstIP, r.LastIP = r.LastIP, r.FirstIP },
		"two networks":            func(r *store.IPRange) { r.LastIP = "10.0.1.12" },
		"network address":         func(r *store.IPRange) { r.FirstIP = "10.0.0.0" },
		"broadcast address":       func(r *store.IPRange) { r.LastIP = "10.0.0.255" },
		"gateway in the range":    func(r *store.IPRange) { r.Gateway = "10.0.0.11" },
		"gateway not in network":  func(r *store.IPRange) { r.Gateway = "10.0.1.1" },
		"gateway injects options": func(r *store.IPRange) { r.Gateway = "10.0.0.1,ip6=auto" },
		"bad DNS":                 func(r *store.IPRange) { r.DNS = "dns.example" },
		"too many DNS":            func(r *store.IPRange) { r.DNS = "10.0.0.2 10.0.0.3 10.0.0.4 10.0.0.5" },
	} {
		row := testRange()
		change(&row)

		if _, err := CheckIPRange(row); !errors.Is(err, ErrInvalidIPRange) {
			t.Errorf("%s: err = %v, want ErrInvalidIPRange", name, err)
		}
	}
}

func TestReleaseStaleAddresses(t *testing.T) {
	t.Parallel()

	const address = "10.0.0.10"

	later := time.Now().Add(2 * staleAllocationAge)
	online := []cluster.Node{{Name: "a", Status: cluster.NodeOnline}}

	for name, testCase := range map[string]struct {
		index inventory.Index
		now   time.Time
		kept  bool
	}{
		"deleted VM":        {index: inventory.Index{Nodes: online, RefreshedAt: later}, now: later},
		"VM still there":    {index: inventory.Index{Nodes: online, RefreshedAt: later, ByVMID: map[int]cluster.VM{100: {}}}, now: later, kept: true},
		"being created":     {index: inventory.Index{Nodes: online, RefreshedAt: time.Now()}, now: time.Now(), kept: true},
		"old inventory":     {index: inventory.Index{Nodes: online, RefreshedAt: time.Now()}, now: later, kept: true},
		"a node is offline": {index: inventory.Index{Nodes: append(online, cluster.Node{Status: cluster.NodeOffline}), RefreshedAt: later}, now: later, kept: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			network := testRange().IPNetwork

			st, err := store.Open(config.Configuration{DBPath: filepath.Join(t.TempDir(), "ip.db"), LogLevel: "error", LogFormat: "json", LogOutput: "stdout"})
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() { _ = st.Close() })

			if _, err := st.ReserveIPAddress(ctx, network, address); err != nil {
				t.Fatal(err)
			}

			if err := st.BindIPAddress(ctx, network, address, 100); err != nil {
				t.Fatal(err)
			}

			if err := releaseStaleAddresses(ctx, st, &testCase.index, network, testCase.now); err != nil {
				t.Fatal(err)
			}

			if rows, err := st.ListIPAllocations(ctx, network); err != nil || (len(rows) == 1) != testCase.kept {
				t.Errorf("allocations = %+v, %v, want kept = %v", rows, err, testCase.kept)
			}
		})
	}
}
