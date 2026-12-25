package vm

import (
	"context"
	"fmt"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
)

// Target names the VM an operation acts on and who asks for it. The
// dependencies of every single-VM operation embed it.
type Target struct {
	Index       *inventory.Index
	Actor       auth.Identity
	ClusterName string
	VMID        int
}

// resolve runs the ownership check of Resolve on the target.
func (t Target) resolve(auditors ...adminActionRecorder) (Entity, error) {
	if t.Index == nil {
		return Entity{}, ErrNotFound
	}

	return Resolve(t.Index, t.Actor, t.ClusterName, t.VMID, auditors...)
}

// WriteTarget is a Target with what a configuration write needs: the cluster
// writer, the audit log and the inventory to refresh afterwards.
type WriteTarget struct {
	Target

	Writer    cluster.Writer
	Audit     AuditRecorder
	Refresher IndexRefresher
}

func (t WriteTarget) record(ctx context.Context, action string) {
	t.Audit.RecordAction(ctx, t.Actor.Username, t.ClusterName, t.VMID, action)
}

// refresh rebuilds the inventory so the next read shows the write. The step
// names the write in the error.
func (t WriteTarget) refresh(ctx context.Context, step string) error {
	if _, err := t.Refresher.Refresh(ctx); err != nil {
		return fmt.Errorf("refresh inventory after %s: %w", step, err)
	}

	return nil
}
