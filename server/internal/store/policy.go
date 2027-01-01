package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Gabarit is the administrator-editable size ceiling for one VM. A zero
// field imposes no cap - the same convention as the node capacités.
// IsolationVLANTag is the per-cluster imposed VLAN:
// 0 means no tag imposed; a positive value is stamped on every created NIC.
type Gabarit struct {
	MaxSockets       int
	MaxCores         int
	MaxMemoryMB      int
	MaxDiskPerVMGB   int
	MaxDisksPerVM    int
	MaxNetworkCards  int
	MaxSnapshots     int
	IsolationVLANTag int
	// VMIDMin/VMIDMax bound the ids of new VMs; both 0 = Proxmox's next free id.
	VMIDMin int
	VMIDMax int
	// LeaseDays is the lease length given to new VMs and the cap on owner
	// extensions; 0 = no lease (VMs never expire).
	LeaseDays int
	// LeaseWarningDays is how many days before the expiry the first warning
	// shows; 0 = only the reminder on the last day.
	LeaseWarningDays int
	// LeaseGraceDays is how many days an expired VM stays stopped before it is
	// deleted; 0 = deleted at expiry.
	LeaseGraceDays int
}

// PolicyRow is the persisted per-cluster gabarit and quota row.
type PolicyRow struct {
	Gabarit

	Cluster                       string
	MaxPoolVCPUs, MaxPoolMemoryMB int
	MaxVMPerUser                  int
}

// policyColumns lists the vm_limits columns besides the cluster key. Every
// query on the table is built from it, with PolicyRow.values in the same order.
var policyColumns = []string{
	"max_sockets", "max_cores", "max_memory_mb", "max_disk_per_vm_gb", "max_disks_per_vm", "max_network_cards",
	"max_snapshots", "max_vm_per_user", "isolation_vlan_tag", "vmid_min", "vmid_max", "lease_days",
	"lease_warning_days", "lease_grace_days", "max_pool_vcpus", "max_pool_memory_mb",
}

// values points at the fields behind policyColumns, for a Scan or as arguments.
func (row *PolicyRow) values() []any {
	return []any{
		&row.MaxSockets, &row.MaxCores, &row.MaxMemoryMB, &row.MaxDiskPerVMGB, &row.MaxDisksPerVM, &row.MaxNetworkCards,
		&row.MaxSnapshots, &row.MaxVMPerUser, &row.IsolationVLANTag, &row.VMIDMin, &row.VMIDMax, &row.LeaseDays,
		&row.LeaseWarningDays, &row.LeaseGraceDays, &row.MaxPoolVCPUs, &row.MaxPoolMemoryMB,
	}
}

var (
	policySelect = "SELECT " + strings.Join(policyColumns, ", ") + " FROM vm_limits WHERE cluster = ?"
	policyInsert = "INSERT INTO vm_limits (cluster, " + strings.Join(policyColumns, ", ") + ") VALUES (?" + strings.Repeat(", ?", len(policyColumns)) + ") ON CONFLICT(cluster) DO "
	policyUpdate = "UPDATE vm_limits SET " + eachPolicyColumn("%[1]s = ?", ", ") + " WHERE cluster = ? AND " + eachPolicyColumn("%[1]s = ?", " AND ")
	policyUpsert = policyInsert + "UPDATE SET " + eachPolicyColumn("%[1]s = excluded.%[1]s", ", ") //nolint:gosec // built from policyColumns only, never from input
)

func eachPolicyColumn(format, separator string) string {
	parts := make([]string, len(policyColumns))
	for i, column := range policyColumns {
		parts[i] = fmt.Sprintf(format, column)
	}

	return strings.Join(parts, separator)
}

// NodePolicyRow is the persisted per-node capacité row.
type NodePolicyRow struct {
	Cluster   string
	Node      string
	MaxVMs    int
	MaxVCPUs  int
	MaxRAMGB  int
	MaxDiskGB int
}

// PolicyRow reads one cluster's persisted gabarit and quota values.
func (s *Store) PolicyRow(ctx context.Context, cluster string) (PolicyRow, error) {
	row := PolicyRow{Cluster: cluster}

	err := s.db.QueryRowContext(ctx, policySelect, cluster).Scan(row.values()...)
	if errors.Is(err, sql.ErrNoRows) {
		return PolicyRow{}, fmt.Errorf("policy row for cluster %q: %w", cluster, sql.ErrNoRows)
	}

	if err != nil {
		return PolicyRow{}, fmt.Errorf("query policy row: %w", err)
	}

	return row, nil
}

// ErrPolicyConflict reports a policy row that changed between the caller's
// read and its conditional write - a concurrent update landed in between.
var ErrPolicyConflict = errors.New("policy row changed concurrently")

// ReplacePolicyRow writes next only when the stored row still equals
// expected. A nil expected means the row must not exist yet: the write is an
// insert guarded by ON CONFLICT DO NOTHING. Either guard failing returns
// ErrPolicyConflict so callers can retry the read-modify-write cycle.
func (s *Store) ReplacePolicyRow(ctx context.Context, expected *PolicyRow, next PolicyRow) error {
	return replacePolicyRow(ctx, s.db, expected, next)
}

// execer is the subset of *sql.DB and *sql.Tx used by the policy CAS write, so
// the same guard runs standalone or inside a caller's transaction.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func replacePolicyRow(ctx context.Context, db execer, expected *PolicyRow, next PolicyRow) error {
	if expected == nil {
		res, err := db.ExecContext(ctx, policyInsert+"NOTHING", append([]any{next.Cluster}, next.values()...)...)
		if err != nil {
			return fmt.Errorf("insert policy row: %w", err)
		}

		if n, _ := res.RowsAffected(); n == 0 {
			return ErrPolicyConflict
		}

		return nil
	}

	args := append(next.values(), expected.Cluster)

	res, err := db.ExecContext(ctx, policyUpdate, append(args, expected.values()...)...)
	if err != nil {
		return fmt.Errorf("replace policy row: %w", err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return ErrPolicyConflict
	}

	return nil
}

// UpsertPolicyRow persists the complete gabarit and quota row atomically.
func (s *Store) UpsertPolicyRow(ctx context.Context, row PolicyRow) error {
	_, err := s.db.ExecContext(ctx, policyUpsert, append([]any{row.Cluster}, row.values()...)...)
	if err != nil {
		return fmt.Errorf("upsert policy row: %w", err)
	}

	return nil
}

// defaultPolicySeed inserts the shipped gabarit/quota values for a cluster
// that has no policy
// row yet. ON CONFLICT DO NOTHING preserves an existing row when a
// soft-deleted cluster is reactivated.
const defaultPolicySeed = `INSERT INTO vm_limits (
	cluster, max_sockets, max_cores, max_memory_mb, max_disk_per_vm_gb,
	max_disks_per_vm, max_network_cards, max_snapshots, max_vm_per_user, isolation_vlan_tag, vmid_min, vmid_max
) VALUES (?, 1, 4, 16384, 256, 2, 2, 5, -1, 0, 0, 0)
ON CONFLICT(cluster) DO NOTHING`

// NodePolicyRow reads one node's configured capacité. Missing rows are reported
// as sql.ErrNoRows so callers can apply the all-zero no-cap default.
func (s *Store) NodePolicyRow(ctx context.Context, cluster, node string) (NodePolicyRow, error) {
	var row NodePolicyRow

	err := s.db.QueryRowContext(ctx, `
		SELECT cluster, node, max_vms, max_vcpus, max_ram_gb, max_disk_gb
		FROM node_limits WHERE cluster = ? AND node = ?`, cluster, node).Scan(
		&row.Cluster, &row.Node, &row.MaxVMs, &row.MaxVCPUs, &row.MaxRAMGB, &row.MaxDiskGB,
	)
	if err != nil {
		return NodePolicyRow{}, err
	}

	return row, nil
}

// NodePolicyRows returns all configured capacité rows for a cluster.
func (s *Store) NodePolicyRows(ctx context.Context, cluster string) ([]NodePolicyRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT cluster, node, max_vms, max_vcpus, max_ram_gb, max_disk_gb
		FROM node_limits WHERE cluster = ? ORDER BY node`, cluster)
	if err != nil {
		return nil, fmt.Errorf("query node policy rows: %w", err)
	}
	defer func() { _ = rows.Close() }()

	result := make([]NodePolicyRow, 0)

	for rows.Next() {
		var row NodePolicyRow
		if err := rows.Scan(&row.Cluster, &row.Node, &row.MaxVMs, &row.MaxVCPUs, &row.MaxRAMGB, &row.MaxDiskGB); err != nil {
			return nil, fmt.Errorf("scan node policy row: %w", err)
		}

		result = append(result, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate node policy rows: %w", err)
	}

	return result, nil
}

// UpsertNodePolicyRow persists one node's capacité row atomically.
func (s *Store) UpsertNodePolicyRow(ctx context.Context, row NodePolicyRow) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO node_limits (cluster, node, max_vms, max_vcpus, max_ram_gb, max_disk_gb)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(cluster, node) DO UPDATE SET
			max_vms = excluded.max_vms,
			max_vcpus = excluded.max_vcpus,
			max_ram_gb = excluded.max_ram_gb,
			max_disk_gb = excluded.max_disk_gb`,
		row.Cluster, row.Node, row.MaxVMs, row.MaxVCPUs, row.MaxRAMGB, row.MaxDiskGB,
	)
	if err != nil {
		return fmt.Errorf("upsert node policy row: %w", err)
	}

	return nil
}
