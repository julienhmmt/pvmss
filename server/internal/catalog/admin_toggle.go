package catalog

import (
	"context"
	"database/sql"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
)

// SetNodeEnabled toggles the enabled flag on a catalog node approval.
// It returns cluster.ErrNotFound if the node is not in the current discovery
// set (never a delete, but toggling an undiscovered resource is a 404). A cluster discovery
// error is surfaced verbatim so the caller can map
// it to 5xx instead of mistaking it for a 404.
func SetNodeEnabled(ctx context.Context, st *store.Store, client cluster.Client, clusterName, name string, enabled bool) error {
	discovered, err := nodeDiscovered(ctx, client, name)
	if err != nil {
		return err
	}

	if !discovered {
		return cluster.ErrNotFound
	}

	return st.SetNodeEnabled(ctx, clusterName, name, enabled)
}

// SetStorageEnabled upserts the enabled state for a storage. A local storage
// is addressed by (name, node). A shared storage is one cluster-wide approval:
// node is ignored and every node that reports it is written. See
// SetNodeEnabled for the discovery-error contract.
func SetStorageEnabled(ctx context.Context, st *store.Store, client cluster.Client, clusterName, name, node string, enabled bool) error {
	snap, err := cluster.ReadTopology(ctx, client)
	if err != nil {
		return err
	}

	var targets []string

	shared := false

	for _, s := range snap.Storages {
		if s.Name != name || !cluster.IsVMCapableStorage(s) {
			continue
		}

		if cluster.IsSharedStorage(s) {
			shared = true

			targets = append(targets, s.Node)
		} else if s.Node == node {
			targets = append(targets, s.Node)
		}
	}

	if len(targets) == 0 {
		return cluster.ErrNotFound
	}

	// A shared revoke must also cover rows for nodes absent from this snapshot,
	// otherwise the list path's OR merge would re-approve the storage.
	if shared && !enabled {
		return st.DisableStorageAllNodes(ctx, clusterName, name)
	}

	for _, n := range targets {
		if err := st.SetStorageEnabled(ctx, clusterName, name, n, enabled); err != nil {
			return err
		}
	}

	return nil
}

// SetBridgeEnabled upserts the enabled state for one (node, name) pair.
// See SetNodeEnabled for the discovery-error contract.
func SetBridgeEnabled(ctx context.Context, st *store.Store, client cluster.Client, clusterName, node, name string, enabled bool) error {
	private, err := st.PreparedNetworks(ctx, clusterName)
	if err != nil {
		return err
	}

	if private.Reserved(name) {
		return cluster.ErrNotFound
	}

	discovered, err := bridgeDiscovered(ctx, client, node, name)
	if err != nil {
		return err
	}

	if !discovered {
		return cluster.ErrNotFound
	}

	return st.SetBridgeEnabled(ctx, clusterName, node, name, enabled)
}

// ISORef identifies one discovered ISO by its (node, storage, file) triple -
// the same key the enabled-state store and discovery check use internally.
type ISORef struct {
	Node    string
	Storage string
	File    string
}

// SetISOEnabled upserts the enabled state for one ISO identified by ref. An
// ISO on shared storage is one cluster-wide approval: ref.Node is ignored and
// every node that reports the file is written. See SetNodeEnabled for the
// discovery-error contract.
func SetISOEnabled(ctx context.Context, st *store.Store, client cluster.Client, clusterName string, ref ISORef, enabled bool) error {
	shared, err := isSharedStorageName(ctx, client, ref.Storage)
	if err != nil {
		return err
	}

	if !shared {
		return setLocalISOEnabled(ctx, st, client, clusterName, ref, enabled)
	}

	nodes, err := isoNodes(ctx, client, ref.Storage, ref.File)
	if err != nil {
		return err
	}

	if len(nodes) == 0 {
		return cluster.ErrNotFound
	}

	// A shared revoke must also cover rows for nodes absent from this snapshot,
	// otherwise the list path's OR merge would re-approve the ISO.
	if !enabled {
		return st.DisableISOAllNodes(ctx, clusterName, ref.Storage, ref.File)
	}

	for _, node := range nodes {
		if err := st.SetISOEnabled(ctx, clusterName, node, ref.Storage, ref.File, true); err != nil {
			return err
		}
	}

	return nil
}

func setLocalISOEnabled(ctx context.Context, st *store.Store, client cluster.Client, clusterName string, ref ISORef, enabled bool) error {
	discovered, err := isoDiscovered(ctx, client, ref.Node, ref.Storage, ref.File)
	if err != nil {
		return err
	}

	if !discovered {
		return cluster.ErrNotFound
	}

	return st.SetISOEnabled(ctx, clusterName, ref.Node, ref.Storage, ref.File, enabled)
}

// ErrNodeNotFound is returned when a node approval row does not exist for the
// cluster (removing an orphan approval whose node was deleted in Proxmox).
var ErrNodeNotFound = errors.New("node not found")

// ErrStorageNotFound is returned when a storage approval row does not exist.
var ErrStorageNotFound = errors.New("storage not found")

// ErrBridgeNotFound is returned when a bridge approval row does not exist.
var ErrBridgeNotFound = errors.New("bridge not found")

// ErrISONotFound is returned when an ISO approval row does not exist.
var ErrISONotFound = errors.New("iso not found")

// DeleteNode removes a node approval row. Returns ErrNodeNotFound when the
// cluster has no approval for the node - the admin UI offers Remove only on
// missing (orphaned) rows, but the API deletes any approval row.
func DeleteNode(ctx context.Context, st *store.Store, cluster, name string) error {
	err := st.DeleteNode(ctx, cluster, name)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNodeNotFound
	}

	return err
}

// DeleteStorage removes a storage approval row. Returns ErrStorageNotFound when
// the cluster has no approval for the (name, node) pair.
func DeleteStorage(ctx context.Context, st *store.Store, cluster, name, node string) error {
	err := st.DeleteStorage(ctx, cluster, name, node)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrStorageNotFound
	}

	return err
}

// DeleteBridge removes a bridge approval row. Returns ErrBridgeNotFound when
// the cluster has no approval for the (node, name) pair.
func DeleteBridge(ctx context.Context, st *store.Store, cluster, node, name string) error {
	err := st.DeleteBridge(ctx, cluster, node, name)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrBridgeNotFound
	}

	return err
}

// DeleteISO removes an ISO approval row. An ISO on shared storage is one
// cluster-wide approval, so every node row of (storage, file) goes. Returns
// ErrISONotFound when the cluster has no matching approval.
func DeleteISO(ctx context.Context, st *store.Store, client cluster.Client, clusterName string, ref ISORef) error {
	shared, err := isSharedStorageName(ctx, client, ref.Storage)
	if err != nil {
		return err
	}

	if shared {
		err = st.DeleteISOAllNodes(ctx, clusterName, ref.Storage, ref.File)
	} else {
		err = st.DeleteISO(ctx, clusterName, ref.Node, ref.Storage, ref.File)
	}

	if errors.Is(err, sql.ErrNoRows) {
		return ErrISONotFound
	}

	return err
}
