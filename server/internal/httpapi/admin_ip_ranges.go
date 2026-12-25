package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"strconv"
)

// ipRangeDTO is the block of addresses PVMSS gives to new VMs on one network.
// VLAN 0 means untagged.
type ipRangeDTO struct {
	Bridge  string `json:"bridge"`
	VLAN    int    `json:"vlan"`
	FirstIP string `json:"firstIp"`
	LastIP  string `json:"lastIp"`
	Prefix  int    `json:"prefix"`
	Gateway string `json:"gateway"`
	DNS     string `json:"dns"`
	Total   int    `json:"total"`
	Used    int    `json:"used"`
}

type ipRangeUpdate struct {
	FirstIP string `json:"firstIp"`
	LastIP  string `json:"lastIp"`
	Prefix  int    `json:"prefix"`
	Gateway string `json:"gateway"`
	DNS     string `json:"dns"`
}

func (h *AdminCatalog) ipRangeDTO(ctx context.Context, index *inventory.Index, row store.IPRange) (ipRangeDTO, error) {
	total, used, err := vm.IPRangeUsage(ctx, h.store, index, row)
	if err != nil {
		return ipRangeDTO{}, err
	}

	return ipRangeDTO{
		Bridge: row.Bridge, VLAN: row.VLAN, FirstIP: row.FirstIP, LastIP: row.LastIP, Prefix: row.Prefix,
		Gateway: row.Gateway, DNS: row.DNS, Total: total, Used: used,
	}, nil
}

// clusterIndex returns the cluster's cached inventory, or nil before its first refresh.
func (h *AdminCatalog) clusterIndex(clusterName string) *inventory.Index {
	projection := h.tagProjection(clusterName)
	if projection == nil {
		return nil
	}

	return projection.Load()
}

// ServeIPRanges handles GET /api/v1/admin/ip-ranges?cluster=<name>.
func (h *AdminCatalog) ServeIPRanges(w http.ResponseWriter, r *http.Request) {
	clusterName, clusterErr := ResolveClusterParam(r, h.clusters)
	if clusterErr != nil {
		status, code, message := clusterParamError(clusterErr)
		writeAdminError(w, status, code, message)

		return
	}

	rows, err := h.store.ListIPRanges(r.Context(), clusterName)
	if err != nil {
		writeAdminFailure(w, "admin list ip ranges failed", err)
		return
	}

	index := h.clusterIndex(clusterName)
	items := make([]ipRangeDTO, 0, len(rows))

	for _, row := range rows {
		item, err := h.ipRangeDTO(r.Context(), index, row)
		if err != nil {
			writeAdminFailure(w, "admin read ip range usage failed", err)
			return
		}

		items = append(items, item)
	}

	writeAdminJSON(w, http.StatusOK, items)
}

// ipNetworkFromPath reads the {cluster}/{bridge}/{vlan} target and writes the
// error response itself.
func (h *AdminCatalog) ipNetworkFromPath(w http.ResponseWriter, r *http.Request) (store.IPNetwork, bool) {
	clusterName, clusterErr := ResolveClusterValue(r.PathValue("cluster"), h.clusters)
	if clusterErr != nil {
		status, code, message := clusterParamError(clusterErr)
		writeAdminError(w, status, code, message)

		return store.IPNetwork{}, false
	}

	vlan, err := strconv.Atoi(r.PathValue("vlan"))
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "vlan must be a number (0 = untagged)")
		return store.IPNetwork{}, false
	}

	return store.IPNetwork{Cluster: clusterName, Bridge: r.PathValue("bridge"), VLAN: vlan}, true
}

// ServeIPRangeUpsert handles PUT /api/v1/admin/ip-ranges/{cluster}/{bridge}/{vlan}.
// VMs that already have an address keep it.
func (h *AdminCatalog) ServeIPRangeUpsert(w http.ResponseWriter, r *http.Request) {
	network, ok := h.ipNetworkFromPath(w, r)
	if !ok {
		return
	}

	var body ipRangeUpdate
	if err := decodeJSON(w, r, &body); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	row, err := vm.CheckIPRange(store.IPRange{
		IPNetwork: network, FirstIP: body.FirstIP, LastIP: body.LastIP, Prefix: body.Prefix, Gateway: body.Gateway, DNS: body.DNS,
	})
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_ip_range", err.Error())
		return
	}

	if err := h.store.UpsertIPRange(r.Context(), row); err != nil {
		writeAdminFailure(w, "admin save ip range failed", err)
		return
	}

	h.recordAdminAction(r, "admin.ip_ranges.update", "ip_range", ipRangeTarget(network),
		fmt.Sprintf("set IP range %s-%s/%d on %s of cluster %s", row.FirstIP, row.LastIP, row.Prefix, ipRangeTarget(network), network.Cluster),
		[]any{map[string]any{auditKeyCluster: network.Cluster, auditKeyName: ipRangeTarget(network), "gateway": row.Gateway, "dns": row.DNS}})

	item, err := h.ipRangeDTO(r.Context(), h.clusterIndex(network.Cluster), row)
	if err != nil {
		writeAdminFailure(w, "admin read ip range usage failed", err)
		return
	}

	writeAdminJSON(w, http.StatusOK, item)
}

// ServeIPRangeDelete handles DELETE /api/v1/admin/ip-ranges/{cluster}/{bridge}/{vlan}.
// New VMs on the network use DHCP again; existing VMs keep their address.
func (h *AdminCatalog) ServeIPRangeDelete(w http.ResponseWriter, r *http.Request) {
	network, ok := h.ipNetworkFromPath(w, r)
	if !ok {
		return
	}

	err := h.store.DeleteIPRange(r.Context(), network)
	if errors.Is(err, sql.ErrNoRows) {
		writeAdminError(w, http.StatusNotFound, "not_found", "no IP range on this network")
		return
	}

	if err != nil {
		writeAdminFailure(w, "admin delete ip range failed", err)
		return
	}

	h.recordAdminAction(r, "admin.ip_ranges.delete", "ip_range", ipRangeTarget(network),
		fmt.Sprintf("removed the IP range on %s of cluster %s", ipRangeTarget(network), network.Cluster),
		[]any{map[string]any{auditKeyCluster: network.Cluster, auditKeyName: ipRangeTarget(network)}})
	w.WriteHeader(http.StatusNoContent)
}

// ipRangeTarget names a network the way Proxmox does: vmbr0, or vmbr0.20 when tagged.
func ipRangeTarget(network store.IPNetwork) string {
	if network.VLAN == 0 {
		return network.Bridge
	}

	return fmt.Sprintf("%s.%d", network.Bridge, network.VLAN)
}
