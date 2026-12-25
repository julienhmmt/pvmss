package httpapi_test

import (
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"testing"
)

// staticProjectionSource answers every cluster name with the same projection.
type staticProjectionSource struct{ projection *inventory.Projection }

func (s staticProjectionSource) Projection(string) (*inventory.Projection, error) {
	return s.projection, nil
}

// policyWithStaticProjection builds a policy service whose projection reads
// all hit the one test projection regardless of cluster name.
func policyWithStaticProjection(st *store.Store, projection *inventory.Projection, client policy.Snapshotter) *policy.Policy {
	svc := policy.New(st, client)
	if projection != nil {
		svc.SetProjectionSource(staticProjectionSource{projection: projection})
	}

	return svc
}

func testPolicyService(st *store.Store, projection *inventory.Projection) *policy.Policy {
	return policyWithStaticProjection(st, projection, nil)
}

// projectionRegistry shares the test's live projection under the "default"
// cluster name so mid-test store calls stay visible.
func projectionRegistry(projection *inventory.Projection) *inventory.Registry {
	return inventory.NewRegistryFromProjections(map[string]*inventory.Projection{auditTestCluster: projection})
}

// singleIndexRegistry registers one index under the "default" cluster name;
// nil keeps the entry unpopulated, so reads answer inventory_not_ready.
func singleIndexRegistry(index *inventory.Index) *inventory.Registry {
	return inventory.NewRegistryFromIndexes(map[string]*inventory.Index{auditTestCluster: index})
}

// emptyRegistry leaves the default entry unpopulated so reads answer inventory_not_ready.
func emptyRegistry() *inventory.Registry {
	return singleIndexRegistry(nil)
}

// singleClientProvider wraps one cluster client so the registry constructors
// get a ClientProvider that serves every request for "default". A nil client
// leaves the map empty, so resolution fails with cluster_not_found - what the
// nil-client error tests expect.
func singleClientProvider(client cluster.Client) cluster.ClientProvider {
	clients := map[string]cluster.Client{}
	if client != nil {
		clients[auditTestCluster] = client
	}

	return vmCreateClientProvider{clients: clients}
}

// refreshRegistryFor shares the test's projection under "default" and binds
// its hand-built refresher to it.
func refreshRegistryFor(projection *inventory.Projection, refresher *inventory.Refresher) *inventory.Registry {
	registry := inventory.NewRegistryFromProjections(map[string]*inventory.Projection{auditTestCluster: projection})
	registry.SetRefresherForTest(auditTestCluster, refresher)

	return registry
}

// nodesTestAuth keeps a per-test auth handler so helper calls do not build a
// fresh session manager per constructor argument.
func nodesTestAuth(t *testing.T) *httpapi.Auth {
	t.Helper()
	return newAuthHandler(t)
}

// fixedRefresher answers every cluster name with the test's own refresher.
type fixedRefresher struct{ refresher vm.IndexRefresher }

func (f fixedRefresher) RefresherFor(string) (vm.IndexRefresher, error) {
	return f.refresher, nil
}
