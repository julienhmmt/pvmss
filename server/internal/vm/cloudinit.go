package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
)

// ErrCloudInitUnsupported reports a VM whose login cannot be changed: no
// cloud-init drive, a Windows guest, or custom user-data.
var ErrCloudInitUnsupported = errors.New("this VM does not support changing the login")

// CloudInitReadWriter is what a login change needs from the cluster.
type CloudInitReadWriter interface {
	cluster.CloudInitReader
	cluster.CloudInitWriter
}

// CloudInitDependencies contains the resolved dependencies of a login change.
type CloudInitDependencies struct {
	Index       *inventory.Index
	Actor       auth.Identity
	ClusterName string
	VMID        int
	Client      CloudInitReadWriter
	Audit       AuditRecorder
}

// UpdateCloudInitLogin changes the account cloud-init sets up on the next
// start. No inventory refresh follows: the index holds no cloud-init data.
func UpdateCloudInitLogin(ctx context.Context, deps CloudInitDependencies, req CloudInitRequest) error {
	entity, err := resolveCloudInitTarget(deps.Index, deps.Actor, deps.ClusterName, deps.VMID)
	if err != nil {
		return err
	}

	current, err := deps.Client.GetCloudInitConfig(ctx, entity.Node, entity.VMID)
	if err != nil {
		return err
	}

	if !current.LoginEditable {
		return ErrCloudInitUnsupported
	}

	login, err := checkCloudInitLogin(req, current)
	if err != nil {
		return err
	}

	if err := deps.Client.UpdateCloudInitLogin(ctx, entity.Node, entity.VMID, *login); err != nil {
		return fmt.Errorf("update cloud-init login: %w", err)
	}

	if err := deps.Audit.RecordAction(ctx, deps.Actor.Username, deps.ClusterName, deps.VMID, "cloudinit_login_update"); err != nil {
		return fmt.Errorf("record cloud-init login audit: %w", err)
	}

	return nil
}

// GetCloudInitConfig reads live structured state after the shared ownership gate.
func GetCloudInitConfig(ctx context.Context, index *inventory.Index, actor auth.Identity, clusterName string, vmid int, reader cluster.CloudInitReader) (cluster.CloudInitConfig, error) {
	entity, err := resolveCloudInitTarget(index, actor, clusterName, vmid)
	if err != nil {
		return cluster.CloudInitConfig{}, err
	}

	config, err := reader.GetCloudInitConfig(ctx, entity.Node, entity.VMID)
	if err != nil {
		return cluster.CloudInitConfig{}, err
	}

	return config, nil
}

func resolveCloudInitTarget(index *inventory.Index, actor auth.Identity, clusterName string, vmid int) (Entity, error) {
	if index == nil {
		return Entity{}, ErrNotFound
	}

	return Resolve(index, actor, clusterName, vmid)
}
