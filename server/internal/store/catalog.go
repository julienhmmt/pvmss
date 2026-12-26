package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
)

func queryCatalog[T any](ctx context.Context, db *sql.DB, label, query string, args []any, scan func(*sql.Rows) (T, error)) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", label, err)
	}

	defer func() { _ = rows.Close() }()

	var out []T

	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", label, err)
		}

		out = append(out, item)
	}

	return out, rows.Err()
}

// approvedOnly keeps the enabled rows of an admin listing, in the same order.
func approvedOnly[T any](rows []T, err error, enabled func(T) bool) ([]T, error) {
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(rows, func(row T) bool { return !enabled(row) }), nil
}

// CatalogNodes returns approved nodes ordered by name for deterministic auto-selection.
func (s *Store) CatalogNodes(ctx context.Context, cluster string) ([]CatalogNodeEnabled, error) {
	rows, err := s.CatalogNodesEnabled(ctx, cluster)

	return approvedOnly(rows, err, func(row CatalogNodeEnabled) bool { return row.Enabled })
}

// CatalogStorages returns approved storages ordered by node then name for deterministic auto-selection.
func (s *Store) CatalogStorages(ctx context.Context, cluster string) ([]CatalogStorageEnabled, error) {
	rows, err := s.CatalogStoragesEnabled(ctx, cluster)

	return approvedOnly(rows, err, func(row CatalogStorageEnabled) bool { return row.Enabled })
}

// CatalogBridges returns the approved bridges for a cluster, ordered by node then name.
func (s *Store) CatalogBridges(ctx context.Context, cluster string) ([]CatalogBridgeEnabled, error) {
	rows, err := s.CatalogBridgesEnabled(ctx, cluster)

	return approvedOnly(rows, err, func(row CatalogBridgeEnabled) bool { return row.Enabled })
}

// CatalogISOs returns approved ISO rows ordered by node then file, with one row per node so shared-storage locality stays explicit.
func (s *Store) CatalogISOs(ctx context.Context, cluster string) ([]CatalogISOEnabled, error) {
	rows, err := s.CatalogISOsEnabled(ctx, cluster)

	return approvedOnly(rows, err, func(row CatalogISOEnabled) bool { return row.Enabled })
}

// CatalogProfiles returns the approved VM profiles for a cluster, ordered by admin position, then id.
func (s *Store) CatalogProfiles(ctx context.Context, cluster string) ([]CatalogProfileEnabled, error) {
	rows, err := s.CatalogProfilesEnabled(ctx, cluster)

	return approvedOnly(rows, err, func(row CatalogProfileEnabled) bool { return row.Enabled })
}

// CatalogTemplates returns the approved Proxmox templates for a cluster, ordered by VMID.
func (s *Store) CatalogTemplates(ctx context.Context, cluster string) ([]CatalogTemplateEnabled, error) {
	rows, err := s.CatalogTemplatesEnabled(ctx, cluster)

	return approvedOnly(rows, err, func(row CatalogTemplateEnabled) bool { return row.Enabled })
}
