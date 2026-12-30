package httpapi

import (
	"context"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"slices"
	"time"
)

type demandClient interface {
	OnDemandZone(context.Context, string) (cluster.PreparedZone, error)
	ChangeSDN(context.Context, *store.SDNOperation, func(context.Context, store.SDNOperation) error) error
}

type zoneInput struct {
	Enabled        *bool  `json:"enabled"`
	Zone           string `json:"zone"`
	Confirmed      bool   `json:"confirmed"`
	OnDemand       bool   `json:"onDemand"`
	GuardConfirmed bool   `json:"guardConfirmed"`
	Recover        bool   `json:"recover"`
}

func (i zoneInput) valid() bool {
	if i.Recover {
		return i.Confirmed && i.Enabled == nil
	}

	if i.Enabled == nil {
		return false
	}

	return !*i.Enabled || i.Confirmed && i.Zone != "" && (!i.OnDemand || i.GuardConfirmed)
}

func (h *AdminCatalog) configurePrivate(w http.ResponseWriter, r *http.Request, name string, cfg store.PreparedNetworks) bool {
	var input zoneInput
	if decodeJSON(w, r, &input) != nil || !input.valid() {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return false
	}

	var err error

	action := "admin.private_networks.configure"
	if input.Recover {
		action = "admin.private_networks.recover"
		err = h.reconcileSDN(r.Context(), name)
	} else {
		cfg.OnDemand = input.OnDemand
		err = h.savePrepared(r.Context(), name, cfg, *input.Enabled, input.Zone)
	}

	if err != nil {
		privateFailure(w, err)
		return false
	}

	h.auth.recordAdminAction(r, h.store, action, "cluster", name, "updated private networks", []any{map[string]any{auditKeyEnabled: input.Enabled, "onDemand": input.OnDemand}})

	return true
}

func readPrivateZone(ctx context.Context, reader preparedReader, zone string, demand bool) (cluster.PreparedZone, error) {
	if !demand {
		return reader.PreparedZone(ctx, zone)
	}

	writer, ok := reader.(demandClient)
	if !ok {
		return cluster.PreparedZone{}, cluster.ErrUnsafeZone
	}

	return writer.OnDemandZone(ctx, zone)
}

func (h *AdminCatalog) changeDemand(ctx context.Context, name string, cfg store.PreparedNetworks, own store.PrivateNetwork, live cluster.PreparedZone, remove bool, reader preparedReader) error {
	client, ok := reader.(demandClient)
	if !ok {
		return cluster.ErrUnsafeZone
	}

	if remove {
		if !slices.Contains(live.VNets, own.VNet) || live.Used[own.VNet] {
			return store.ErrNetworkUnavailable
		}

		if err := h.clearUnused(ctx, name, cfg.Node, own); err != nil {
			return err
		}
	}

	op, err := h.store.BeginSDN(ctx, name, own, remove)
	if err != nil {
		return err
	}

	return h.executeSDN(ctx, client, op)
}

func (h *AdminCatalog) reconcileSDN(ctx context.Context, name string) error {
	reader, err := h.preparedReader(name)
	if err != nil {
		return err
	}

	client, ok := reader.(demandClient)
	if !ok {
		return cluster.ErrUnsafeZone
	}

	op, err := h.store.PendingSDN(ctx, name)
	if err != nil {
		return err
	}

	if op.Phase == "" {
		return h.store.FinishSDN(ctx, op, false)
	}

	err = h.executeSDN(ctx, client, op)
	if err != nil {
		// A verified return to the original state also completes reconciliation.
		if cfg, readErr := h.store.PreparedNetworks(ctx, name); readErr == nil && !cfg.Pending {
			return nil
		}
	}

	return err
}

// Once journalled, finish or checkpoint the operation even if the browser disconnects.
func (h *AdminCatalog) executeSDN(parent context.Context, client demandClient, op store.SDNOperation) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 90*time.Second)
	defer cancel()

	err := client.ChangeSDN(ctx, &op, h.store.SaveSDN)
	if err != nil && op.Phase != "" {
		return store.ErrNetworkUnavailable
	}

	if saveErr := h.store.FinishSDN(ctx, op, err == nil); saveErr != nil {
		return saveErr
	}

	return err
}
