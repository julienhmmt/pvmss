package catalog

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/store"
)

// nameNodeKey is a composite map key for resources approved by (name, node)
// - storages and bridges - avoiding string-concat collisions when a name
// contains "@".
type nameNodeKey struct {
	Name string
	Node string
}

// fileKey is a composite map key for ISO approvals
// keyed by (node, storage, file), avoiding string-concat collisions when a
// storage or file contains ":".
type fileKey struct {
	Node    string
	Storage string
	File    string
}

// orphanRow flattens one stored approval row to the two fields the orphan
// sweep needs: its discovery key and its enabled flag.
type orphanRow[Key comparable] struct {
	key     Key
	enabled bool
}

// toOrphanRows flattens stored approval rows for sweepOrphans via toRow.
func toOrphanRows[Row any, Key comparable](rows []Row, toRow func(Row) orphanRow[Key]) []orphanRow[Key] {
	out := make([]orphanRow[Key], 0, len(rows))
	for _, row := range rows {
		out = append(out, toRow(row))
	}

	return out
}

// orphanSweep carries the inputs of sweepOrphans: the flattened stored rows,
// the keys discovery still reports, the remove/missing functions, and the
// output disabled orphans append to.
type orphanSweep[Key comparable, A any] struct {
	rows       []orphanRow[Key]
	discovered map[Key]bool
	remove     func(context.Context, *store.Store, string, orphanRow[Key]) error
	missing    func(orphanRow[Key]) A
	out        *[]A
}

// sweepOrphans applies the orphan rule shared by every AdminList* function:
// a stored approval whose key discovery no longer reports is an orphan - an
// enabled orphan is auto-removed via remove (it would otherwise be offered
// to users on a resource that no longer exists), a disabled orphan is
// appended to out via missing (surfaced as Missing=true) so the admin can
// remove it.
func sweepOrphans[Key comparable, A any](
	ctx context.Context,
	st *store.Store,
	clusterName string,
	s orphanSweep[Key, A],
) error {
	if s.discovered == nil {
		return errors.New("sweepOrphans: discovered map must not be nil")
	}

	for _, row := range s.rows {
		if s.discovered[row.key] {
			continue
		}

		if row.enabled {
			if err := s.remove(ctx, st, clusterName, row); err != nil {
				return err
			}

			continue
		}

		*s.out = append(*s.out, s.missing(row))
	}

	return nil
}

func nodeOrphanRow(row store.CatalogNodeEnabled) orphanRow[string] {
	return orphanRow[string]{key: row.Name, enabled: row.Enabled}
}

func storageOrphanRow(row store.CatalogStorageEnabled) orphanRow[nameNodeKey] {
	return orphanRow[nameNodeKey]{key: nameNodeKey{Name: row.Name, Node: row.Node}, enabled: row.Enabled}
}

func bridgeOrphanRow(row store.CatalogBridgeEnabled) orphanRow[nameNodeKey] {
	return orphanRow[nameNodeKey]{key: nameNodeKey{Name: row.Name, Node: row.Node}, enabled: row.Enabled}
}

func isoOrphanRow(row store.CatalogISOEnabled) orphanRow[fileKey] {
	return orphanRow[fileKey]{key: fileKey{Node: row.Node, Storage: row.Storage, File: row.File}, enabled: row.Enabled}
}

func removeNodeOrphan(ctx context.Context, st *store.Store, clusterName string, row orphanRow[string]) error {
	if err := st.DeleteNode(ctx, clusterName, row.key); err != nil {
		return fmt.Errorf("auto-remove orphan node %q: %w", row.key, err)
	}

	return nil
}

func removeStorageOrphan(ctx context.Context, st *store.Store, clusterName string, row orphanRow[nameNodeKey]) error {
	if err := st.DeleteStorage(ctx, clusterName, row.key.Name, row.key.Node); err != nil {
		return fmt.Errorf("auto-remove orphan storage %q on %q: %w", row.key.Name, row.key.Node, err)
	}

	return nil
}

func removeBridgeOrphan(ctx context.Context, st *store.Store, clusterName string, row orphanRow[nameNodeKey]) error {
	if err := st.DeleteBridge(ctx, clusterName, row.key.Node, row.key.Name); err != nil {
		return fmt.Errorf("auto-remove orphan bridge %q on %q: %w", row.key.Name, row.key.Node, err)
	}

	return nil
}

func removeISOOrphan(ctx context.Context, st *store.Store, clusterName string, row orphanRow[fileKey]) error {
	if err := st.DeleteISO(ctx, clusterName, row.key.Node, row.key.Storage, row.key.File); err != nil {
		return fmt.Errorf("auto-remove orphan iso %q on %q: %w", row.key.File, row.key.Node, err)
	}

	return nil
}

func missingNodeApproval(row orphanRow[string]) NodeApproval {
	return NodeApproval{Name: row.key, Missing: true}
}

func missingStorageApproval(row orphanRow[nameNodeKey]) StorageApproval {
	return StorageApproval{Name: row.key.Name, Node: row.key.Node, Missing: true}
}

func missingBridgeApproval(row orphanRow[nameNodeKey]) BridgeApproval {
	return BridgeApproval{Name: row.key.Name, Node: row.key.Node, Missing: true}
}

func missingISOApproval(row orphanRow[fileKey]) ISOApproval {
	return ISOApproval{Storage: row.key.Storage, Node: row.key.Node, File: row.key.File, Missing: true}
}
