package policy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"pvmss/server/internal/store"
)

// validatePoolAllowance accepts -1 (unlimited) or a count up to the sanity
// bound. The same rule applies to the cluster default and to pool overrides.
func validatePoolAllowance(maxVMs int) error {
	if maxVMs < -1 || maxVMs > maxVMPerUserLimit {
		return fmt.Errorf("%w: maxVmPerUser must be between -1 and %d", ErrInvalidPolicy, maxVMPerUserLimit)
	}

	return nil
}

// poolLimits resolves each dimension independently. Return the original
// override too, so count approvals can compare and swap without losing limits.
func (service *Policy) poolLimits(ctx context.Context, key, pool string) (Quota, *store.PoolQuotaOverride, error) {
	row, err := service.policyRowOrDefault(ctx, key)
	if err != nil {
		return Quota{}, nil, err
	}

	q := Quota{Allowed: row.MaxVMPerUser, MaxPoolVCPUs: row.MaxPoolVCPUs, MaxPoolMemoryMB: row.MaxPoolMemoryMB}

	override, err := service.store.PoolQuotaOverride(ctx, key, pool)
	if errors.Is(err, sql.ErrNoRows) {
		return q, nil, nil
	}

	if err != nil {
		return Quota{}, nil, err
	}

	if !override.InheritVMs {
		q.Allowed = override.MaxVMs
	}

	if override.MaxPoolVCPUs != nil {
		q.MaxPoolVCPUs = *override.MaxPoolVCPUs
	}

	if override.MaxPoolMemoryMB != nil {
		q.MaxPoolMemoryMB = *override.MaxPoolMemoryMB
	}

	return q, &override, nil
}

func (service *Policy) poolAllowance(ctx context.Context, clusterName, pool string) (int, *store.PoolQuotaOverride, error) {
	q, override, err := service.poolLimits(ctx, clusterName, pool)
	return q.Allowed, override, err
}

// PoolAllowance returns the VM allowance that applies to pool on the cluster.
func (service *Policy) PoolAllowance(ctx context.Context, clusterName, pool string) (int, error) {
	allowed, _, err := service.poolAllowance(ctx, clusterName, pool)

	return allowed, err
}

// SetPoolQuotaOverride sets the absolute VM allowance of one pool, replacing
// the cluster-wide quota for that pool. actor is recorded as the last writer.
func (service *Policy) SetPoolQuotaOverride(ctx context.Context, clusterName, pool string, maxVMs int, actor string) error {
	return service.SetPoolLimits(ctx, store.PoolQuotaOverride{Cluster: clusterName, Pool: pool, MaxVMs: maxVMs, UpdatedBy: actor})
}

// SetPoolLimits replaces one pool's independent quota overrides.
func (service *Policy) SetPoolLimits(ctx context.Context, row store.PoolQuotaOverride) error {
	maxVMs := row.MaxVMs
	if err := validatePoolAllowance(maxVMs); err != nil {
		return err
	}

	cpu, ram := row.MaxPoolVCPUs, row.MaxPoolMemoryMB
	if cpu != nil && *cpu < 0 || ram != nil && *ram < 0 {
		return ErrInvalidPolicy
	}

	return service.store.UpsertPoolQuotaOverride(ctx, row)
}

// DeletePoolQuotaOverride removes a pool's override so it falls back to the
// cluster-wide quota. Returns sql.ErrNoRows when the pool has none.
func (service *Policy) DeletePoolQuotaOverride(ctx context.Context, clusterName, pool string) error {
	return service.store.DeletePoolQuotaOverride(ctx, clusterName, pool)
}
