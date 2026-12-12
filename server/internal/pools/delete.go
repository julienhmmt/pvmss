//nolint:wsl_v5 // cascade steps are intentionally adjacent and ordered
package pools

import (
	"context"
	"fmt"
	"log/slog"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"time"
)

const (
	deletePoll   = 50 * time.Millisecond
	cascadePause = 100 * time.Millisecond
)

var maxDeleteWait = 15 * time.Second

// DeleteResult is the stable response for a completed pool cascade.
type DeleteResult struct {
	Status       string
	UserDeleted  bool
	UserRetained bool
	Username     string
}

// poolUsername is the cluster account PVMSS provisions for a pool.
func poolUsername(name string) string {
	return name + "@pve"
}

// CascadeDeps groups the shared dependencies and context for a pool cascade
// (Delete / stopMembers / deleteMembers). It collapses the eight positional
// parameters those functions used to take (SonarQube go:S107).
type CascadeDeps struct {
	Actor       auth.Identity
	Client      cluster.Client
	Projection  *inventory.Projection
	ClusterName string
	Writer      cluster.Writer
	Audit       vm.AuditRecorder
	Refresher   vm.IndexRefresher
	Managed     *store.Store
}

// Delete stops and purges pool members through VM write paths, then
// removes the pool and makes a best-effort user deletion. When deps.Managed is
// non-nil, the pool must be recorded as PVMSS-managed or deletion is refused
// with ErrNotManaged before any cluster write.
func Delete(ctx context.Context, deps CascadeDeps, name string) (DeleteResult, error) {
	actor := deps.Actor
	client := deps.Client
	projection := deps.Projection
	if !actor.IsAdmin {
		return DeleteResult{}, ErrForbidden
	}
	if err := ensurePoolExists(ctx, client, name); err != nil {
		return DeleteResult{}, err
	}
	ssoUser, err := requireManaged(ctx, deps.Managed, deps.ClusterName, name)
	if err != nil {
		return DeleteResult{}, err
	}
	index := projection.Load()
	if index == nil {
		return DeleteResult{}, ErrProjectionNotReady
	}
	members := append([]cluster.VM(nil), index.ByPool[name]...)
	stopMembers(ctx, deps, members)
	pauseCascade(ctx, len(members) > 0)
	deleteMembers(ctx, deps, members)
	if !waitForEmpty(ctx, projection, name, len(members) > 0) {
		return DeleteResult{}, fmt.Errorf("%w: %v", ErrMembersRemain, remainingVMIDs(projection, name))
	}
	if err := client.DeletePool(ctx, name); err != nil {
		return DeleteResult{}, err
	}
	if deps.Managed != nil && deps.ClusterName != "" {
		if err := deps.Managed.UnregisterManagedPool(ctx, deps.ClusterName, name); err != nil {
			slog.Default().WarnContext(ctx, "managed pool marker removal failed", "cluster", deps.ClusterName, "pool", name, "error", err)
		}
	}
	if ssoUser != "" {
		return DeleteResult{Status: "deleted", Username: ssoUser, UserRetained: true}, nil
	}
	userDeleted := deletePoolUser(ctx, client, name)
	return DeleteResult{Status: "deleted", UserDeleted: userDeleted, Username: poolUsername(name)}, nil
}

// requireManaged returns the SSO owner, if any, before the marker is removed.
func requireManaged(ctx context.Context, registry *store.Store, clusterName, name string) (string, error) {
	if registry == nil || clusterName == "" {
		return "", nil
	}
	user, managed, err := registry.ManagedPoolSSOUser(ctx, clusterName, name)
	if err != nil {
		return "", err
	}
	if !managed {
		return "", ErrNotManaged
	}
	return user, nil
}

func ensurePoolExists(ctx context.Context, client cluster.Client, name string) error {
	pools, err := client.ListPools(ctx)
	if err != nil {
		return err
	}
	for _, pool := range pools {
		if pool.Name == name {
			return nil
		}
	}
	return ErrNotFound
}

func stopMembers(ctx context.Context, deps CascadeDeps, members []cluster.VM) {
	actor := deps.Actor
	projection := deps.Projection
	clusterName := deps.ClusterName
	writer := deps.Writer
	audit := deps.Audit
	refresher := deps.Refresher
	for _, member := range members {
		if member.Status != cluster.VMRunning {
			continue
		}
		index := projection.Load()
		if index == nil {
			logCascadeError("stop", member, ErrProjectionNotReady)
			continue
		}
		if err := vm.Action(ctx, vm.BulkDeps{
			Actor:     actor,
			Writer:    writer,
			Audit:     audit,
			Refresher: refresher,
		}, index, clusterName, member.VMID, "stop"); err != nil {
			logCascadeError("stop", member, err)
		}
	}
}

func pauseCascade(ctx context.Context, needed bool) {
	if !needed {
		return
	}
	timer := time.NewTimer(cascadePause)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

func deleteMembers(ctx context.Context, deps CascadeDeps, members []cluster.VM) {
	actor := deps.Actor
	projection := deps.Projection
	clusterName := deps.ClusterName
	writer := deps.Writer
	audit := deps.Audit
	refresher := deps.Refresher
	for _, member := range members {
		index := projection.Load()
		if index == nil {
			logCascadeError("delete", member, ErrProjectionNotReady)
			continue
		}
		if err := vm.Delete(ctx, vm.WriteDeps{Index: index, Actor: actor, ClusterName: clusterName, VMID: member.VMID, Force: true, Writer: writer, Audit: audit, Refresher: refresher, Store: deps.Managed}); err != nil {
			logCascadeError("delete", member, err)
		}
	}
}

func waitForEmpty(ctx context.Context, projection *inventory.Projection, name string, needed bool) bool {
	if !needed || poolEmpty(projection, name) {
		return true
	}
	deadline := time.NewTimer(maxDeleteWait)
	defer deadline.Stop()
	ticker := time.NewTicker(deletePoll)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if poolEmpty(projection, name) {
				return true
			}
		case <-deadline.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

func poolEmpty(projection *inventory.Projection, name string) bool {
	index := projection.Load()
	return index != nil && len(index.ByPool[name]) == 0
}

func remainingVMIDs(projection *inventory.Projection, name string) []int {
	index := projection.Load()
	if index == nil {
		return nil
	}
	vmids := make([]int, 0, len(index.ByPool[name]))
	for _, member := range index.ByPool[name] {
		vmids = append(vmids, member.VMID)
	}
	return vmids
}

func deletePoolUser(ctx context.Context, client cluster.Client, name string) bool {
	username := poolUsername(name)
	if err := client.DeleteUser(ctx, username); err != nil {
		slog.Default().ErrorContext(ctx, "pool user deletion failed", "pool", name, "username", username, "error", err)
		return false
	}
	return true
}

func logCascadeError(action string, member cluster.VM, err error) {
	slog.Default().Error("pool cascade VM operation failed", "action", action, "vmid", member.VMID, "pool", member.Pool, "error", err)
}
