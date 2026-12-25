package httpapi

import (
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
)

// clusterScope resolves the client and projection of the cluster an admin
// request names. Without a name the first registered cluster answers.
type clusterScope struct {
	clients  cluster.ClientProvider
	registry *inventory.Registry
}

func newClusterScope(clients cluster.ClientProvider, source inventory.LookupSource) clusterScope {
	return clusterScope{clients: clients, registry: depsSourceRegistry(source)}
}

func (s clusterScope) nameOrFirst(name string) (string, error) {
	if s.clients == nil {
		return "", cluster.ErrClusterNotFound
	}

	if name != "" {
		return name, nil
	}

	names := s.clients.List()
	if len(names) == 0 {
		return "", cluster.ErrClusterNotFound
	}

	return names[0], nil
}

func (s clusterScope) clientFor(name string) (cluster.Client, error) {
	name, err := s.nameOrFirst(name)
	if err != nil {
		return nil, err
	}

	return s.clients.Client(name)
}

func (s clusterScope) projectionFor(name string) (*inventory.Projection, error) {
	name, err := s.nameOrFirst(name)
	if err != nil {
		return nil, err
	}

	if s.registry == nil {
		return nil, inventory.ErrClusterNotFound
	}

	return s.registry.Projection(name)
}

// resolveClusterName returns the ?cluster= query parameter or, without it, the
// first registered cluster.
func (s clusterScope) resolveClusterName(r *http.Request) (string, error) {
	return s.nameOrFirst(queryCluster(r))
}
