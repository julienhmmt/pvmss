//nolint:wsl_v5 // parallel catalog handlers keep validation and contract mapping adjacent
package httpapi

import (
	"errors"
	"net/http"
	"pvmss/server/internal/cluster"
)

func (h *AdminCatalog) clientFor(name string) (cluster.Client, error) {
	if h.clients == nil {
		if h.client == nil {
			return nil, cluster.ErrClusterNotFound
		}
		return h.client, nil
	}
	return h.clients.Client(name)
}

func queryCluster(r *http.Request) string {
	return r.URL.Query().Get("cluster")
}

// writeAdminFailure answers an admin catalog failure: an unreachable or
// TLS-failing cluster is 503 cluster_unavailable (the admin can act on it),
// anything else 500. The cause goes to the access log either way.
func writeAdminFailure(w http.ResponseWriter, message string, err error) {
	SetErrorMsg(w, message, err)

	if errors.Is(err, cluster.ErrUnreachable) || errors.Is(err, cluster.ErrTLSVerify) {
		writeAPIError(w, http.StatusServiceUnavailable, "cluster_unavailable", msgClusterUnavailable)
		return
	}

	writeAPIError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
}

func nodeNotFoundMsg(name string) string {
	return "node \"" + name + "\"" + msgNotReportedByCluster
}

func storageNotFoundMsg(name, node string) string {
	return "storage \"" + name + msgOnNode + node + "\"" + msgNotReportedByCluster
}

func bridgeNotFoundMsg(node, name string) string {
	return "bridge \"" + name + msgOnNode + node + "\"" + msgNotReportedByCluster
}

func isoNotFoundMsg(node, storage, file string) string {
	return "iso \"" + file + "\" on storage \"" + storage + msgOnNode + node + "\"" + msgNotReportedByCluster
}
