package store

import (
	"context"
	"fmt"
	"time"
)

// SetUserDisabled blocks (or unblocks) a cluster user in PVMSS only: the
// Proxmox account is untouched. Idempotent in both directions.
func (s *Store) SetUserDisabled(ctx context.Context, cluster, username string, disabled bool, by string) error {
	if !disabled {
		return execWrite(ctx, s.db, `DELETE FROM disabled_users WHERE cluster = ? AND username = ?`, []any{cluster, username})
	}

	return execWrite(ctx, s.db,
		`INSERT INTO disabled_users (cluster, username, disabled_by, disabled_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(cluster, username) DO NOTHING`,
		[]any{cluster, username, by, time.Now().UTC().Format(time.RFC3339)},
	)
}

// IsUserDisabled reports whether the cluster user is blocked in PVMSS.
func (s *Store) IsUserDisabled(ctx context.Context, cluster, username string) (bool, error) {
	var count int

	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM disabled_users WHERE cluster = ? AND username = ?`,
		cluster, username).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("query disabled user: %w", err)
	}

	return count > 0, nil
}
