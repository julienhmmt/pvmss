package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/vm"
	"time"
)

// resolveCapability resolves a per-cluster client capability (Writer,
// SnapshotReader, ConsoleRelay, ...) keyed on the request's own :cluster
// path/query value. A handler never keeps a client of its own: one bound at
// startup would serve every cluster's requests - a cross-cluster data leak
// when node names or vmids collide.
func resolveCapability[T any](clients cluster.ClientProvider, clusterName, capability string) (T, error) {
	if clients == nil {
		var zero T

		return zero, cluster.ErrClusterNotFound
	}

	if clusterName == "" {
		names := clients.List()
		if len(names) == 0 {
			var zero T

			return zero, cluster.ErrClusterNotFound
		}

		clusterName = names[0]
	}

	client, err := clients.Client(clusterName)
	if err != nil {
		var zero T
		return zero, err
	}

	value, ok := client.(T)
	if !ok {
		var zero T
		return zero, fmt.Errorf("cluster %q client does not implement %s", clusterName, capability)
	}

	return value, nil
}

// ClusterRefresherResolver resolves the IndexRefresher for a named cluster -
// the write-side sibling of registryResolver, so a write refreshes the index
// of the cluster it targeted.
type ClusterRefresherResolver interface {
	RefresherFor(cluster string) (vm.IndexRefresher, error)
}

type registryRefresherResolver struct {
	registry *inventory.Registry
}

func (r registryRefresherResolver) RefresherFor(clusterName string) (vm.IndexRefresher, error) {
	if r.registry == nil {
		return nil, inventory.ErrClusterNotFound
	}

	return r.registry.Worker(clusterName)
}

// NewRegistryRefresherResolver adapts an inventory Registry to
// ClusterRefresherResolver: each cluster name resolves to its own worker.
func NewRegistryRefresherResolver(registry *inventory.Registry) ClusterRefresherResolver {
	return registryRefresherResolver{registry: registry}
}

// missingRefresher stands in for a cluster that left the registry while a
// write on it was running: the write is done, there is no index to refresh.
type missingRefresher struct{ err error }

func (m missingRefresher) Refresh(context.Context) (time.Time, error) {
	return time.Time{}, m.err
}

// refresherOrMissing never returns nil: for a cluster that left the registry,
// the refresh itself reports the error.
func refresherOrMissing(refreshers ClusterRefresherResolver, clusterName string) vm.IndexRefresher {
	if refreshers == nil {
		return missingRefresher{err: inventory.ErrClusterNotFound}
	}

	refresher, err := refreshers.RefresherFor(clusterName)
	if err != nil {
		return missingRefresher{err: err}
	}

	return refresher
}

// loadClusterIndex resolves the current Index for clusterName via resolver,
// writing the appropriate error response and returning ok=false on any
// failure: an unknown cluster name (404 cluster_not_found) or a known
// cluster whose inventory has not been populated yet (503
// inventory_not_ready).
func loadClusterIndex(w http.ResponseWriter, resolver vm.ClusterIndexResolver, clusterName string) (*inventory.Index, bool) {
	index, err := resolver.IndexFor(clusterName)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return nil, false
	}

	if index == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "inventory_not_ready", msgInventoryNotReady)
		return nil, false
	}

	return index, true
}

// clusterCapabilities is every interface resolveCapability is asked for, so a
// client that misses one fails the build instead of a request.
type clusterCapabilities interface {
	cluster.Writer
	cluster.Creator
	cluster.CloudInitReader
	cluster.SnapshotReader
	cluster.SnapshotConfigReader
	cluster.SnapshotFeatureReader
	cluster.SnapshotWriter
	cluster.Migrator
	cluster.ConsoleRelay
	cluster.TerminalRelay
	cluster.MetricsHistoryReader
	cluster.MetricsCurrentReader
	cluster.VMStatusReader
	cluster.GuestNetworkReader
	vm.ISOLister
}

var _ clusterCapabilities = cluster.Proxmox{}
