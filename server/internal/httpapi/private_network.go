package httpapi

import (
	"context"
	"errors"
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type preparedReader interface {
	PrivateNICReferenced(context.Context, string, int, string) (bool, error)
	PreparedZone(context.Context, string) (cluster.PreparedZone, error)
	CheckPrivateNetworkFirewall(context.Context, string) error
}

func (h *AdminCatalog) preparedReader(name string) (preparedReader, error) {
	client, err := h.clientFor(name)
	if err != nil {
		return nil, err
	}

	reader, ok := client.(preparedReader)
	if !ok {
		return nil, cluster.ErrUnsafeZone
	}

	return reader, nil
}

func privateFailure(w http.ResponseWriter, err error) {
	SetError(w, err)
	writeAPIError(w, http.StatusConflict, "private_network_unavailable", "Check firewall, zone, bridge approvals and guest usage")
}

// ServePreparedNetworks reads or enables a dedicated zone without modifying Proxmox.
func (h *AdminCatalog) ServePreparedNetworks(w http.ResponseWriter, r *http.Request) {
	name, ok := requireCluster(w, queryCluster(r), h.clusters)
	if !ok {
		return
	}

	ctx := r.Context()
	if r.Method == http.MethodPut {
		defer h.store.LockPrivateNetworks()()
	}

	cfg, err := h.store.PreparedNetworks(ctx, name)
	if err != nil {
		writeAdminFailure(w, "read prepared networks failed", err)
		return
	}

	if r.Method == http.MethodPut {
		var input struct {
			Enabled   *bool  `json:"enabled"`
			Zone      string `json:"zone"`
			Confirmed bool   `json:"confirmed"`
		}
		if decodeJSON(w, r, &input) != nil || input.Enabled == nil || (*input.Enabled && (!input.Confirmed || input.Zone == "")) {
			writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
			return
		}

		if err := h.savePrepared(ctx, name, cfg, *input.Enabled, input.Zone); err != nil {
			privateFailure(w, err)
			return
		}

		h.auth.recordAdminAction(r, h.store, "admin.private_networks.configure", "cluster", name, "updated prepared networks", []any{map[string]any{auditKeyEnabled: *input.Enabled}})

		cfg, err = h.store.PreparedNetworks(ctx, name)
		if err != nil {
			writeAdminFailure(w, "reload prepared networks failed", err)
			return
		}
	}

	writeJSON(w, http.StatusOK, struct {
		store.PreparedNetworks
		Blocked bool `json:"blocked"`
	}{cfg, cfg.Enabled && h.privateFirewallBlocked(ctx, name, cfg.Node)})
}

func (h *AdminCatalog) privateFirewallBlocked(ctx context.Context, name, node string) bool {
	reader, err := h.preparedReader(name)

	return err != nil || reader.CheckPrivateNetworkFirewall(ctx, node) != nil
}

func (h *AdminCatalog) savePrepared(ctx context.Context, name string, cfg store.PreparedNetworks, enabled bool, zone string) error {
	cfg.Enabled = enabled
	if !enabled {
		return h.store.SavePreparedNetworks(ctx, name, cfg)
	}

	reader, err := h.preparedReader(name)
	if err != nil {
		return err
	}

	live, err := reader.PreparedZone(ctx, zone)
	if err != nil {
		return err
	}

	for _, vnet := range live.VNets {
		if live.Used[vnet] && !cfg.Reserved(vnet) {
			return store.ErrNetworkUnavailable
		}
	}

	cfg.Node, cfg.Zone, cfg.VNets = live.Node, zone, live.VNets

	return h.store.SavePreparedNetworks(ctx, name, cfg)
}

type poolNetwork struct {
	VNet      string         `json:"vnet,omitempty"`
	Subnet    string         `json:"subnet,omitempty"`
	Addresses map[int]string `json:"addresses,omitempty"`
	Enabled   bool           `json:"enabled"`
	Name      string         `json:"name"`
}

// ServePrivateNetworks limits ownership to the session cluster and pool.
func (h *AdminCatalog) ServePrivateNetworks(w http.ResponseWriter, r *http.Request) {
	id, err := h.auth.Principal(r)
	if err != nil || id.IsAdmin || id.Pool == "" || id.Cluster == "" || (r.Method == http.MethodPost && id.CreationBlocked) {
		writeAPIError(w, http.StatusForbidden, "forbidden", "Pool membership required")
		return
	}

	if r.Method != http.MethodGet {
		defer h.store.LockPrivateNetworks()()
	}

	cfg, err := h.store.PreparedNetworks(r.Context(), id.Cluster)
	if err != nil {
		writeAdminFailure(w, "read private networks failed", err)
		return
	}

	own := cfg.ForPool(id.Pool)

	if r.Method == http.MethodGet {
		h.writePoolNetwork(w, r, id.Cluster, cfg.Enabled, own)
		return
	}

	h.modifyPoolNetwork(w, r, id, cfg, own)
}

func (h *AdminCatalog) modifyPoolNetwork(w http.ResponseWriter, r *http.Request, id auth.Identity, cfg store.PreparedNetworks, own store.PrivateNetwork) {
	if r.Method == http.MethodPost {
		if !readNetworkName(w, r, &own) {
			return
		}
	}

	release := r.Method == http.MethodDelete
	if err := h.changeClaim(r.Context(), id.Cluster, cfg, own, release); err != nil {
		privateFailure(w, err)
		return
	}

	if !release {
		latest, err := h.store.PreparedNetworks(r.Context(), id.Cluster)
		if err != nil {
			privateFailure(w, err)
			return
		}

		own = latest.ForPool(id.Pool)
	}

	action := "private_network.claim"

	if release {
		own = store.PrivateNetwork{}
		action = "private_network.release"
	}

	h.auth.recordAdminAction(r, h.store, action, "pool", id.Pool, "updated private network", []any{map[string]any{auditKeyCluster: id.Cluster}})
	h.writePoolNetwork(w, r, id.Cluster, cfg.Enabled, own)
}

func (h *AdminCatalog) changeClaim(ctx context.Context, name string, cfg store.PreparedNetworks, own store.PrivateNetwork, release bool) error {
	if release != (own.VNet != "") || (!release && !cfg.Enabled) {
		return store.ErrNetworkUnavailable
	}

	reader, err := h.preparedReader(name)
	if err != nil {
		return err
	}

	live, err := reader.PreparedZone(ctx, cfg.Zone)
	if err != nil {
		return err
	}

	if live.Node != cfg.Node {
		return cluster.ErrUnsafeZone
	}

	return h.assignVNet(ctx, name, cfg, own, live, release)
}

func (h *AdminCatalog) assignVNet(ctx context.Context, name string, cfg store.PreparedNetworks, own store.PrivateNetwork, live cluster.PreparedZone, release bool) error {
	var err error

	for _, vnet := range live.VNets {
		if !cfg.Reserved(vnet) || live.Used[vnet] {
			continue
		}

		if release {
			if vnet == own.VNet {
				return h.releaseUnused(ctx, name, cfg.Node, own)
			}

			continue
		}

		if slices.ContainsFunc(cfg.Claims, func(c store.PrivateNetwork) bool { return c.VNet == vnet }) {
			continue
		}

		own.VNet = vnet

		err = h.store.ClaimNetwork(ctx, name, own)
		if !errors.Is(err, store.ErrNetworkUnavailable) {
			return err
		}
	}

	return store.ErrNetworkUnavailable
}

func readNetworkName(w http.ResponseWriter, r *http.Request, own *store.PrivateNetwork) bool {
	var input struct {
		Name   string `json:"name"`
		Subnet string `json:"subnet"`
	}
	if decodeJSON(w, r, &input) != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return false
	}

	own.Subnet = strings.TrimSpace(input.Subnet)
	if own.Subnet == "" {
		own.Subnet = store.DefaultPrivateSubnet
	}

	if !store.ValidPrivateSubnet(own.Subnet) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return false
	}

	own.Name = strings.TrimSpace(input.Name)
	if own.Name == "" || utf8.RuneCountInString(own.Name) > 64 || strings.IndexFunc(own.Name, unicode.IsControl) >= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return false
	}

	return true
}

func (h *AdminCatalog) writePoolNetwork(w http.ResponseWriter, r *http.Request, name string, enabled bool, own store.PrivateNetwork) {
	result := poolNetwork{Enabled: enabled, Name: own.Name, VNet: own.VNet, Subnet: own.Subnet}
	if own.VNet != "" {
		addresses, err := h.store.PrivateAddresses(r.Context(), name, own)
		if err != nil {
			privateFailure(w, err)
			return
		}

		result.Addresses = addresses
	}

	writeJSON(w, http.StatusOK, result)
}

// releaseUnused runs under the private write lock after a full live scan.
// The last snapshot holding a detached card may have been deleted meanwhile.
func (h *AdminCatalog) releaseUnused(ctx context.Context, name, node string, claim store.PrivateNetwork) error {
	addresses, err := h.store.PrivateAddresses(ctx, name, claim)
	if err != nil {
		return err
	}

	reader, err := h.preparedReader(name)
	if err != nil {
		return err
	}

	// Inventory may lag behind a VM creation. Verify every lease before dropping any.
	for id := range addresses {
		used, err := reader.PrivateNICReferenced(ctx, node, id, claim.VNet)
		if err != nil {
			return err
		}

		if used {
			return store.ErrNetworkUnavailable
		}
	}

	for id := range addresses {
		if err := h.store.DropPrivateAddress(ctx, name, claim, id); err != nil {
			return err
		}
	}

	return h.store.ReleaseNetwork(ctx, name, claim.Pool, claim.VNet)
}
