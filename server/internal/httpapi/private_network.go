package httpapi

import (
	"context"
	"errors"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type preparedReader interface {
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

	blocked := false

	if cfg.Enabled {
		reader, err := h.preparedReader(name)
		blocked = err != nil || reader.CheckPrivateNetworkFirewall(ctx, cfg.Node) != nil
	}

	writeJSON(w, http.StatusOK, struct {
		store.PreparedNetworks
		Blocked bool `json:"blocked"`
	}{cfg, blocked})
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
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`
}

// ServePrivateNetworks limits ownership to the session cluster and pool.
func (h *AdminCatalog) ServePrivateNetworks(w http.ResponseWriter, r *http.Request) {
	id, err := h.auth.Principal(r)
	if err != nil || id.IsAdmin || id.Pool == "" || id.Cluster == "" || (r.Method == http.MethodPost && id.CreationBlocked) {
		writeAPIError(w, http.StatusForbidden, "forbidden", "Pool membership required")
		return
	}

	cfg, err := h.store.PreparedNetworks(r.Context(), id.Cluster)
	if err != nil {
		writeAdminFailure(w, "read private networks failed", err)
		return
	}

	own := poolClaim(cfg, id.Pool)

	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, poolNetwork{cfg.Enabled, own.Name})
		return
	}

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

	action := "private_network.claim"

	if release {
		own.Name = ""
		action = "private_network.release"
	}

	h.auth.recordAdminAction(r, h.store, action, "pool", id.Pool, "updated private network", []any{map[string]any{auditKeyCluster: id.Cluster}})
	writeJSON(w, http.StatusOK, poolNetwork{cfg.Enabled, own.Name})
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
				return h.store.ReleaseNetwork(ctx, name, own.Pool, vnet)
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
		Name string `json:"name"`
	}
	if decodeJSON(w, r, &input) != nil {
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

func poolClaim(cfg store.PreparedNetworks, pool string) store.PrivateNetwork {
	for _, claim := range cfg.Claims {
		if claim.Pool == pool {
			return claim
		}
	}

	return store.PrivateNetwork{Pool: pool}
}
