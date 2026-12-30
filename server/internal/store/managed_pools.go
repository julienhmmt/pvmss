package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ManagedPool is one managed_pools row: a pool PVMSS provisioned and may delete.
type ManagedPool struct {
	Cluster   string
	Name      string
	CreatedAt string
	// SSOUser stores the exact linked owner (including SSO). Empty means generated local.
	SSOUser string
	// ApprovedGeneration is compared with the realm's ReviewGeneration.
	ApprovedGeneration int
}

// RegisterManagedPool records that PVMSS created the named pool on the cluster.
// Idempotent: re-registering an already-managed pool refreshes created_at.
func (s *Store) RegisterManagedPool(ctx context.Context, cluster, name string) error {
	return execWrite(ctx, s.db,
		`INSERT INTO managed_pools (cluster, name, created_at) VALUES (?, ?, ?)
		 ON CONFLICT(cluster, name) DO UPDATE SET created_at = excluded.created_at`,
		[]any{cluster, name, time.Now().UTC().Format(time.RFC3339)},
	)
}

// RegisterSSOPool records a managed pool created at a first SSO login, with
// the realm user that owns it (it has no @pve user and no password).
func (s *Store) RegisterSSOPool(ctx context.Context, cluster, name, user string) error {
	// A new grant needs no review of its own.
	policy, err := s.RealmPolicy(ctx, cluster)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	return execWrite(ctx, s.db,
		`INSERT INTO managed_pools (cluster, name, created_at, sso_user, approved_generation) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(cluster, name) DO UPDATE SET created_at = excluded.created_at, sso_user = excluded.sso_user, approved_generation = excluded.approved_generation`,
		[]any{cluster, name, time.Now().UTC().Format(time.RFC3339), user, policy.Realms[RealmOf(user)].ReviewGeneration},
	)
}

// ApproveGrant records an administrator's review of one grant. Nothing else
// about the grant changes.
func (s *Store) ApproveGrant(ctx context.Context, cluster, pool string, generation int) error {
	return execWrite(ctx, s.db, "UPDATE managed_pools SET approved_generation = ? WHERE cluster = ? AND name = ?",
		[]any{generation, cluster, pool})
}

// UnregisterManagedPool removes the managed marker and the pool's quota
// override in one transaction. Returns sql.ErrNoRows if the pool was not
// managed - guards against a delete between the managed check and this DELETE.
func (s *Store) UnregisterManagedPool(ctx context.Context, cluster, name string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin unregister managed pool: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, `DELETE FROM managed_pools WHERE cluster = ? AND name = ?`, cluster, name)
	if err != nil {
		return fmt.Errorf("exec managed pool delete: %w", err)
	}

	if n, _ := result.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM pool_quota_overrides WHERE cluster = ? AND pool = ?`, cluster, name); err != nil {
		return fmt.Errorf("exec pool quota override delete: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM email_preferences WHERE cluster=? AND pool=?`, cluster, name); err != nil {
		return fmt.Errorf("delete pool email preferences: %w", err)
	}

	// Pending requests die with the pool: approving one later would write an
	// override that a future pool of the same name would inherit.
	if _, err := tx.ExecContext(ctx, `UPDATE quota_requests SET status = ?, decided_by = ?, decided_at = ?
		WHERE cluster = ? AND pool = ? AND status = ?`,
		QuotaRequestDenied, "system", time.Now().UTC().Format(time.RFC3339), cluster, name, QuotaRequestPending); err != nil {
		return fmt.Errorf("exec pending quota request deny: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit unregister managed pool: %w", err)
	}

	return nil
}

// IsPoolManaged reports whether PVMSS recorded the named pool on the cluster.
func (s *Store) IsPoolManaged(ctx context.Context, cluster, name string) (bool, error) {
	_, managed, err := s.ManagedPoolSSOUser(ctx, cluster, name)
	return managed, err
}

// ManagedPoolSSOUser reports the realm account and whether the pool is managed.
// A managed local pool has an empty realm account.
func (s *Store) ManagedPoolSSOUser(ctx context.Context, cluster, name string) (string, bool, error) {
	var user string

	err := s.db.QueryRowContext(ctx,
		`SELECT sso_user FROM managed_pools WHERE cluster = ? AND name = ?`,
		cluster, name).Scan(&user)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}

	if err != nil {
		return "", false, fmt.Errorf("query managed pool: %w", err)
	}

	return user, true, nil
}

// ManagedPools returns all managed pool names for the cluster.
func (s *Store) ManagedPools(ctx context.Context, cluster string) ([]ManagedPool, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT cluster, name, created_at, sso_user, approved_generation FROM managed_pools WHERE cluster = ? ORDER BY name`,
		cluster)
	if err != nil {
		return nil, fmt.Errorf("query managed pools: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []ManagedPool

	for rows.Next() {
		var row ManagedPool
		if err := rows.Scan(&row.Cluster, &row.Name, &row.CreatedAt, &row.SSOUser, &row.ApprovedGeneration); err != nil {
			return nil, fmt.Errorf("scan managed pool: %w", err)
		}

		out = append(out, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate managed pools: %w", err)
	}

	return out, nil
}

// ManagedPoolNames returns the set of managed pool names for the cluster as a
// map for O(1) membership checks during list projection.
func (s *Store) ManagedPoolNames(ctx context.Context, cluster string) (map[string]struct{}, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT name FROM managed_pools WHERE cluster = ?`,
		cluster)
	if err != nil {
		return nil, fmt.Errorf("query managed pool names: %w", err)
	}
	defer func() { _ = rows.Close() }()

	names := make(map[string]struct{})

	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan managed pool name: %w", err)
		}

		names[name] = struct{}{}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate managed pool names: %w", err)
	}

	return names, nil
}
