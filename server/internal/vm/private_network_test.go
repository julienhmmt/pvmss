package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"strings"
	"testing"
)

const privateBridge = "isol01"

type privateClient struct {
	*clustertest.Cluster
	node    string
	blocked bool
}

func (p *privateClient) PreparedZone(context.Context, string) (cluster.PreparedZone, error) {
	if p.blocked {
		return cluster.PreparedZone{}, cluster.ErrUnsafeZone
	}

	return cluster.PreparedZone{Node: p.node, VNets: []string{privateBridge}}, nil
}

func prepareNetwork(t *testing.T, f createFixture, node string) *privateClient {
	t.Helper()

	cfg := store.PreparedNetworks{Enabled: true, Node: node, Zone: "private", VNets: []string{privateBridge}}
	if err := f.store.SavePreparedNetworks(t.Context(), testClusterName, cfg); err != nil {
		t.Fatal(err)
	}

	claim := store.PrivateNetwork{Pool: pvemock.PoolAlice, VNet: privateBridge, Name: "internal"}
	if err := f.store.ClaimNetwork(t.Context(), testClusterName, claim); err != nil {
		t.Fatal(err)
	}

	return &privateClient{Cluster: f.fake, node: node}
}

//nolint:paralleltest // shared demo VMs
func TestExistingPrivateNIC(t *testing.T) {
	f := newCloneFixture(t)
	client := prepareNetwork(t, f.createFixture, pvemock.Node01)
	deps := networkDependencies(t, f.index, aliceIdentity(), 101)
	deps.Writer = client
	deps.Store = f.store
	before := f.fake.Mock.Config(101)
	client.blocked = true

	if _, err := vm.ChangePrivateNIC(t.Context(), deps, true); err == nil {
		t.Fatal("unsafe attach")
	}

	client.blocked = false

	cidr, err := vm.ChangePrivateNIC(t.Context(), deps, true)
	if err != nil || cidr != "10.77.0.1/24" {
		t.Fatalf("attach: %q, %v", cidr, err)
	}

	after := f.fake.Mock.Config(101)
	if after["net0"] != before["net0"] || after["ipconfig0"] != before["ipconfig0"] || after["ipconfig1"] != "" || !strings.Contains(after["net1"], "bridge="+privateBridge) || strings.Contains(after["net1"], "tag=") {
		t.Fatal("unexpected NIC or cloud-init changes")
	}

	deps.Actor = bobIdentity()
	if _, err := vm.ChangePrivateNIC(t.Context(), deps, false); !errors.Is(err, vm.ErrForbidden) {
		t.Fatalf("foreign VM: %v", err)
	}

	deps.Actor = aliceIdentity()
	client.blocked = true

	if _, err := vm.ChangePrivateNIC(t.Context(), deps, false); err != nil {
		t.Fatal(err)
	}

	if f.fake.Mock.Config(101)["net1"] != "" {
		t.Fatal("private NIC remains")
	}
}
