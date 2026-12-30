package policy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
)

// Upper sanity bounds for editable policy values. These are safety rails, not
// Proxmox hard limits - they prevent fat-fingered values from being persisted.
const (
	maxSocketsLimit      = 16
	maxCoresLimit        = 128
	maxMemoryMBLimit     = 1048576
	maxDiskPerVMGBLimit  = 1048576
	maxDisksPerVMLimit   = 32
	maxNetworkCardsLimit = 32
	maxSnapshotsLimit    = 1000
	maxVMPerUserLimit    = 100000
)

// MaxVMPerUserLimit is the largest per-pool VM allowance an administrator can
// set; a quota request above it is refused up front.
const MaxVMPerUserLimit = maxVMPerUserLimit

// Update is the outcome of UpdatePolicy: the policy state before and
// after the mutation. Changed is false when the mutation produced no
// difference - nothing was written and nothing is worth auditing.
type Update struct {
	Before  Settings
	After   Settings
	Changed bool
}

// maxPolicyUpdateAttempts bounds the optimistic-concurrency retries of
// UpdatePolicy. Concurrent admin writes are rare; a few retries absorb a
// losing race instead of surfacing a spurious conflict.
const maxPolicyUpdateAttempts = 3

// UpdatePolicy applies mutate to the cluster's stored policy and writes the
// result atomically: the write only lands when the stored row still equals
// what mutate saw (compare-and-swap), so a concurrent update between the read
// and the write is retried rather than silently overwritten. A mutation that
// changes nothing skips the write and reports Changed=false.
func (service *Policy) UpdatePolicy(ctx context.Context, clusterName string, mutate func(current Settings) Settings) (Update, error) {
	for range maxPolicyUpdateAttempts {
		update, err := service.attemptPolicyUpdate(ctx, clusterName, mutate)
		if errors.Is(err, store.ErrPolicyConflict) {
			continue
		}

		return update, err
	}

	return Update{}, ErrConcurrentUpdate
}

// attemptPolicyUpdate runs one compare-and-swap round of UpdatePolicy. A
// store.ErrPolicyConflict error means the row changed mid-flight and the
// caller may retry; any other error is final.
func (service *Policy) attemptPolicyUpdate(ctx context.Context, clusterName string, mutate func(current Settings) Settings) (Update, error) {
	staged, err := service.stagePolicy(ctx, clusterName, mutate)
	if err != nil {
		return Update{}, err
	}

	if staged.before == staged.after {
		return Update{Before: staged.before, After: staged.after}, nil
	}

	if err := service.store.ReplacePolicyRow(ctx, staged.expected(), policyRowFrom(clusterName, staged.after)); err != nil {
		return Update{}, err
	}

	return Update{Before: staged.before, After: staged.after, Changed: true}, nil
}

// ApproveQuota sets the pool's allowance override to target and marks the quota
// request approved in one transaction: the override CAS and the status CAS
// commit together or not at all. The cluster-wide quota is never touched. It
// retries override conflicts like UpdatePolicy. Before/After carry the pool's
// effective allowance. sql.ErrNoRows means the request was already decided;
// ErrConcurrentUpdate means the override kept changing.
func (service *Policy) ApproveQuota(ctx context.Context, clusterName, pool string, target int, requestID int64, decidedBy, comment string) (Update, error) {
	for range maxPolicyUpdateAttempts {
		update, err := service.attemptApproveQuota(ctx, clusterName, pool, target, requestID, decidedBy, comment)
		if errors.Is(err, store.ErrPolicyConflict) {
			continue
		}

		return update, err
	}

	return Update{}, ErrConcurrentUpdate
}

func (service *Policy) attemptApproveQuota(ctx context.Context, clusterName, pool string, target int, requestID int64, decidedBy, comment string) (Update, error) {
	if err := validatePoolAllowance(target); err != nil {
		return Update{}, err
	}

	before, expected, err := service.poolAllowance(ctx, clusterName, pool)
	if err != nil {
		return Update{}, err
	}

	// -1 is unlimited: nothing is above it, and it is above every number.
	if before == -1 || (target != -1 && target <= before) {
		return Update{}, ErrQuotaNotIncreased
	}

	next := store.PoolQuotaOverride{Cluster: clusterName, Pool: pool, MaxVMs: target, UpdatedBy: decidedBy}

	err = service.store.DecideQuotaRequestWithPolicy(ctx, requestID, store.QuotaRequestApproved, decidedBy, comment, expected, next)
	if err != nil {
		return Update{}, err
	}

	return Update{Before: Settings{Allowed: before}, After: Settings{Allowed: target}, Changed: before != target}, nil
}

// stagedPolicy is one read-mutate-validate step of a policy update, waiting for
// its compare-and-swap write. expected is the row the write must still find.
type stagedPolicy struct {
	row     store.PolicyRow
	missing bool
	before  Settings
	after   Settings
}

func (staged stagedPolicy) expected() *store.PolicyRow {
	if staged.missing {
		return nil
	}

	row := staged.row

	return &row
}

func (service *Policy) stagePolicy(ctx context.Context, clusterName string, mutate func(current Settings) Settings) (stagedPolicy, error) {
	row, err := service.store.PolicyRow(ctx, clusterName)

	missing := errors.Is(err, sql.ErrNoRows)
	if err != nil && !missing {
		return stagedPolicy{}, err
	}

	if missing {
		row = defaultPolicyRow(clusterName)
	}

	before := Settings{Gabarit: row.Gabarit, Allowed: row.MaxVMPerUser, MaxPoolVCPUs: row.MaxPoolVCPUs, MaxPoolMemoryMB: row.MaxPoolMemoryMB}
	after := mutate(before)

	if err := validateSettings(after); err != nil {
		return stagedPolicy{}, err
	}

	return stagedPolicy{row: row, missing: missing, before: before, after: after}, nil
}

// SetPolicy replaces the global gabarit and quota in one atomic update.
func (service *Policy) SetPolicy(ctx context.Context, clusterName string, gabarit Gabarit, allowed int) error {
	_, err := service.UpdatePolicy(ctx, clusterName, func(current Settings) Settings {
		current.Gabarit, current.Allowed = gabarit, allowed
		return current
	})

	return err
}

func validateSettings(settings Settings) error {
	if err := validateGabarit(settings.Gabarit); err != nil {
		return err
	}

	if settings.MaxPoolVCPUs < 0 || settings.MaxPoolMemoryMB < 0 {
		return ErrInvalidPolicy
	}

	return validatePoolAllowance(settings.Allowed)
}

// SetNodeCapacity validates current usage and physical CPU/RAM before replacing
// a node capacité row. A zero value means no cap and always passes validation.
func (service *Policy) SetNodeCapacity(ctx context.Context, clusterName, node string, requested Capacity) error {
	if err := validateCapacity(requested); err != nil {
		return err
	}

	physicalNode, err := service.discoveredNode(ctx, clusterName, node)
	if err != nil {
		return err
	}

	current, err := service.NodeCapacity(ctx, clusterName, node)
	if err != nil {
		return err
	}

	if err := checkBelowUsage(node, requested, current); err != nil {
		return err
	}

	if err := checkPhysicalCapacity(node, requested, physicalNode); err != nil {
		return err
	}

	return service.store.UpsertNodePolicyRow(ctx, store.NodePolicyRow{
		Cluster: clusterName, Node: node, MaxVMs: requested.MaxVMs,
		MaxVCPUs: requested.MaxVCPUs, MaxRAMGB: requested.MaxRAMGB, MaxDiskGB: requested.MaxDiskGB,
	})
}

func validateGabarit(gabarit Gabarit) error {
	values := []struct {
		name  string
		value int
		max   int
	}{
		{"maxSockets", gabarit.MaxSockets, maxSocketsLimit},
		{"maxCores", gabarit.MaxCores, maxCoresLimit},
		{"maxMemoryMB", gabarit.MaxMemoryMB, maxMemoryMBLimit},
		{"maxDiskPerVmGb", gabarit.MaxDiskPerVMGB, maxDiskPerVMGBLimit},
		{"maxDisksPerVm", gabarit.MaxDisksPerVM, maxDisksPerVMLimit},
		{"maxNetworkCards", gabarit.MaxNetworkCards, maxNetworkCardsLimit},
		{"maxSnapshots", gabarit.MaxSnapshots, maxSnapshotsLimit},
	}
	for _, item := range values {
		if item.value < 0 {
			return fmt.Errorf("%w: %s must not be negative", ErrInvalidPolicy, item.name)
		}

		if item.value > item.max {
			return fmt.Errorf("%w: %s exceeds the upper limit of %d", ErrInvalidPolicy, item.name, item.max)
		}
	}

	// Isolation VLAN tag is 0 (no tag) or a valid 802.1Q
	// tag (1–4094). 4095 is reserved in Proxmox and rejected here.
	if gabarit.IsolationVLANTag < 0 || gabarit.IsolationVLANTag > 4094 {
		return fmt.Errorf("%w: isolationVlanTag must be between 0 and 4094", ErrInvalidPolicy)
	}

	for _, item := range []struct {
		name  string
		value int
	}{
		{"leaseDays", gabarit.LeaseDays},
		{"leaseWarningDays", gabarit.LeaseWarningDays},
		{"leaseGraceDays", gabarit.LeaseGraceDays},
	} {
		if item.value < 0 || item.value > maxLeaseDays {
			return fmt.Errorf("%w: %s must be between 0 and %d", ErrInvalidPolicy, item.name, maxLeaseDays)
		}
	}

	return validateVMIDRange(gabarit.VMIDMin, gabarit.VMIDMax)
}

// maxLeaseDays bounds the lease length (0 = off), warning and grace period: ten years.
const maxLeaseDays = 3650

// validateVMIDRange accepts 0/0 (off) or 100 <= min <= max <= 999999999.
func validateVMIDRange(lo, hi int) error {
	if lo == 0 && hi == 0 {
		return nil
	}

	if lo < 100 || hi > 999999999 || lo > hi {
		return fmt.Errorf("%w: vmid range must be 0/0 (off) or 100 <= min <= max <= 999999999", ErrInvalidPolicy)
	}

	return nil
}

func validateCapacity(capacity Capacity) error {
	values := []struct {
		name  string
		value int
	}{
		{"maxVms", capacity.MaxVMs},
		{"maxVcpus", capacity.MaxVCPUs},
		{"maxRamGb", capacity.MaxRAMGB},
		{"maxDiskGb", capacity.MaxDiskGB},
	}
	for _, item := range values {
		if item.value < 0 {
			return fmt.Errorf("%w: %s must not be negative", ErrInvalidPolicy, item.name)
		}
	}

	return nil
}

func (service *Policy) discoveredNode(ctx context.Context, clusterName, node string) (cluster.Node, error) {
	nodes, err := service.discoveredNodes(ctx, clusterName)
	if err != nil {
		return cluster.Node{}, err
	}

	for _, item := range nodes {
		if item.Name == node {
			return item, nil
		}
	}

	return cluster.Node{}, cluster.ErrNotFound
}

func checkBelowUsage(node string, requested, current Capacity) error {
	values := []struct {
		dimension       string
		requested, used int
	}{
		{dimensionVMs, requested.MaxVMs, current.UsedVMs},
		{dimensionVCPUs, requested.MaxVCPUs, current.UsedVCPUs},
		{dimensionRAM, requested.MaxRAMGB, current.UsedRAMGB},
		{dimensionDisk, requested.MaxDiskGB, current.UsedDiskGB},
	}
	for _, item := range values {
		if item.requested != 0 && item.requested < item.used {
			return &BelowCurrentUsageError{Node: node, Dimension: item.dimension, Requested: item.requested, Used: item.used}
		}
	}

	return nil
}

func checkPhysicalCapacity(node string, requested Capacity, physical cluster.Node) error {
	values := []struct {
		dimension           string
		requested, physical int
	}{
		{dimensionVCPU, requested.MaxVCPUs, physical.CPUCores},
		{dimensionRAM, requested.MaxRAMGB, int(physical.MemoryTotal / cluster.GiB)},
	}
	for _, item := range values {
		if item.requested != 0 && item.requested > item.physical {
			return &AboveNodeCapacityError{Node: node, Dimension: item.dimension, Requested: item.requested, Physical: item.physical}
		}
	}

	return nil
}

// BelowCurrentUsageError identifies a node capacité below live usage.
type BelowCurrentUsageError struct {
	Node, Dimension string
	Requested, Used int
}

func (failure *BelowCurrentUsageError) Error() string {
	dimension := failure.Dimension
	if dimension == dimensionVCPUs {
		dimension = dimensionVCPU
	}

	return fmt.Sprintf("%s cap (%d) is below %s's current usage (%d)", dimension, failure.Requested, failure.Node, failure.Used)
}
func (failure *BelowCurrentUsageError) Unwrap() error { return ErrBelowCurrentUsage }

// AboveNodeCapacityError identifies a node capacité above physical capacity.
type AboveNodeCapacityError struct {
	Node, Dimension     string
	Requested, Physical int
}

func (failure *AboveNodeCapacityError) Error() string {
	unit := ""
	if failure.Dimension == dimensionRAM {
		unit = " GB"
	}

	return fmt.Sprintf("%s cap (%d%s) exceeds %s's physical capacity (%d%s)", failure.Dimension, failure.Requested, unit, failure.Node, failure.Physical, unit)
}
func (failure *AboveNodeCapacityError) Unwrap() error { return ErrAboveNodeCapacity }
