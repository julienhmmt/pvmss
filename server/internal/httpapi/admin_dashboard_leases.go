package httpapi

import (
	"context"
	"log/slog"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"time"
)

// leaseAlerts raises one warning for the cluster's VMs whose lease expires
// soon or has expired; Used carries the count. A read failure is logged and
// drops only this alert.
func leaseAlerts(ctx context.Context, st *store.Store, log *slog.Logger, clusterName, label string, idx *inventory.Index) []dashboardAlertDTO {
	leases, err := vm.LoadLeases(ctx, st, clusterName, time.Now())
	if err != nil {
		logctx.FromOr(ctx, log).WarnContext(ctx, "dashboard lease read failed", "component", "httpapi", "cluster", clusterName, "error", err)
		return nil
	}

	count := 0

	for _, machine := range idx.ByVMID {
		if !machine.IsManaged() {
			continue
		}

		if status, leased := leases.Status(machine.VMID, machine.Pool); leased && status.NeedsAttention() {
			count++
		}
	}

	if count == 0 {
		return nil
	}

	return []dashboardAlertDTO{{Kind: "leases_expiring", Severity: alertWarning, Cluster: label, ClusterKey: clusterName, Used: count}}
}
