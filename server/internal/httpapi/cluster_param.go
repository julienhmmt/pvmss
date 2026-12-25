package httpapi

import (
	"errors"
	"net/http"
	"pvmss/server/internal/cluster"
	"slices"
)

// ErrClusterRequired indicates that an ambiguous multi-cluster request omitted its choice.
var ErrClusterRequired = errors.New("cluster parameter is required when multiple clusters are configured")

// ClusterLister is the minimal runtime cluster registry needed by admin parameters.
type ClusterLister interface {
	List() []string
}

// ResolveClusterValue checks the cluster a query parameter or a JSON body names.
// An empty value means the only configured cluster; with several, it is an error.
func ResolveClusterValue(value string, lister ClusterLister) (string, error) {
	if lister == nil {
		if value == "" {
			return "", ErrClusterRequired
		}

		return value, nil
	}

	names := lister.List()

	switch {
	case value == "" && len(names) == 1:
		return names[0], nil
	case value == "":
		return "", ErrClusterRequired
	case !slices.Contains(names, value):
		return "", cluster.ErrClusterNotFound
	default:
		return value, nil
	}
}

// requireCluster resolves a cluster name from the query string or a JSON body.
// When it can't, it has already answered the request and returns false.
func requireCluster(w http.ResponseWriter, value string, lister ClusterLister) (string, bool) {
	name, err := ResolveClusterValue(value, lister)
	if err != nil {
		writeClusterParamError(w, err)
		return "", false
	}

	return name, true
}

// writeClusterParamError answers a resolution failure: an unknown cluster name
// is a 404, a missing-but-required choice stays a 400.
func writeClusterParamError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrClusterRequired):
		writeAPIError(w, http.StatusBadRequest, "cluster_required", "cluster parameter is required when multiple clusters are configured")
	case errors.Is(err, cluster.ErrClusterNotFound):
		writeAPIError(w, http.StatusNotFound, "cluster_not_found", "cluster not found")
	default:
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "invalid cluster parameter")
	}
}
