package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// IPNetwork identifies the network a VM address belongs to: a bridge and its
// VLAN tag (0 = untagged). Two networks may reuse the same addresses.
type IPNetwork struct {
	Cluster string
	Bridge  string
	VLAN    int
}

// IPRange is the block of IPv4 addresses PVMSS may give to new VMs on one network.
type IPRange struct {
	IPNetwork

	FirstIP string
	LastIP  string
	Prefix  int
	// Gateway and DNS are optional. DNS is a space-separated address list.
	Gateway string
	DNS     string
}

// IPAllocation is one address PVMSS gave out. VMID is 0 while the VM is being created.
type IPAllocation struct {
	Address     string
	VMID        int
	AllocatedAt time.Time
}

// ListIPRanges returns a cluster's ranges ordered by bridge then VLAN.
func (s *Store) ListIPRanges(ctx context.Context, cluster string) ([]IPRange, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT cluster, bridge, vlan, first_ip, last_ip, prefix, gateway, dns FROM ip_ranges WHERE cluster = ? ORDER BY bridge, vlan`, cluster)
	if err != nil {
		return nil, fmt.Errorf("query ip ranges: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []IPRange

	for rows.Next() {
		var row IPRange
		if err := rows.Scan(&row.Cluster, &row.Bridge, &row.VLAN, &row.FirstIP, &row.LastIP, &row.Prefix, &row.Gateway, &row.DNS); err != nil {
			return nil, fmt.Errorf("scan ip range: %w", err)
		}

		out = append(out, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ip ranges: %w", err)
	}

	return out, nil
}

// UpsertIPRange creates or replaces the range of one network.
func (s *Store) UpsertIPRange(ctx context.Context, row IPRange) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO ip_ranges (cluster, bridge, vlan, first_ip, last_ip, prefix, gateway, dns) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(cluster, bridge, vlan) DO UPDATE SET first_ip = excluded.first_ip, last_ip = excluded.last_ip,
			prefix = excluded.prefix, gateway = excluded.gateway, dns = excluded.dns`,
		row.Cluster, row.Bridge, row.VLAN, row.FirstIP, row.LastIP, row.Prefix, row.Gateway, row.DNS)
	if err != nil {
		return fmt.Errorf("upsert ip range: %w", err)
	}

	return nil
}

// DeleteIPRange removes the range of one network, or returns sql.ErrNoRows.
// Allocations stay: the VMs still use their addresses.
func (s *Store) DeleteIPRange(ctx context.Context, network IPNetwork) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM ip_ranges WHERE cluster = ? AND bridge = ? AND vlan = ?`,
		network.Cluster, network.Bridge, network.VLAN)
	if err != nil {
		return fmt.Errorf("delete ip range: %w", err)
	}

	if n, _ := result.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// ListIPAllocations returns the addresses given out on one network.
func (s *Store) ListIPAllocations(ctx context.Context, network IPNetwork) ([]IPAllocation, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT address, vmid, allocated_at FROM ip_allocations WHERE cluster = ? AND bridge = ? AND vlan = ?`,
		network.Cluster, network.Bridge, network.VLAN)
	if err != nil {
		return nil, fmt.Errorf("query ip allocations: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []IPAllocation

	for rows.Next() {
		var (
			row IPAllocation
			at  string
		)

		if err := rows.Scan(&row.Address, &row.VMID, &at); err != nil {
			return nil, fmt.Errorf("scan ip allocation: %w", err)
		}

		if row.AllocatedAt, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, fmt.Errorf("parse ip allocation time: %w", err)
		}

		out = append(out, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ip allocations: %w", err)
	}

	return out, nil
}

// ReserveIPAddress claims an address for a VM about to be created. It reports
// false when the address is already allocated.
func (s *Store) ReserveIPAddress(ctx context.Context, network IPNetwork, address string) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		`INSERT INTO ip_allocations (cluster, bridge, vlan, address, vmid, allocated_at) VALUES (?, ?, ?, ?, 0, ?) ON CONFLICT DO NOTHING`,
		network.Cluster, network.Bridge, network.VLAN, address, nowRFC3339())
	if err != nil {
		return false, fmt.Errorf("reserve ip address: %w", err)
	}

	n, _ := result.RowsAffected()

	return n == 1, nil
}

// ErrIPAddressTaken reports an address that now belongs to another VM.
var ErrIPAddressTaken = errors.New("ip address already in use by another vm")

// BindIPAddress ties a reserved address to its VM. Other addresses held under
// this VMID belonged to a VM deleted outside PVMSS, whose id was reused. It can
// be repeated.
func (s *Store) BindIPAddress(ctx context.Context, network IPNetwork, address string, vmid int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM ip_allocations WHERE cluster = ? AND vmid = ? AND NOT (bridge = ? AND vlan = ? AND address = ?)`,
		network.Cluster, vmid, network.Bridge, network.VLAN, address)
	if err != nil {
		return fmt.Errorf("release former ip addresses: %w", err)
	}

	return s.HoldIPAddress(ctx, network, address, vmid)
}

// HoldIPAddress keeps an address for a VM, and restarts its age so that it does
// not look stale. It returns ErrIPAddressTaken when another VM has it.
func (s *Store) HoldIPAddress(ctx context.Context, network IPNetwork, address string, vmid int) error {
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO ip_allocations (cluster, bridge, vlan, address, vmid, allocated_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(cluster, bridge, vlan, address) DO UPDATE SET vmid = excluded.vmid, allocated_at = excluded.allocated_at
		WHERE ip_allocations.vmid IN (0, excluded.vmid)`,
		network.Cluster, network.Bridge, network.VLAN, address, vmid, nowRFC3339())
	if err != nil {
		return fmt.Errorf("hold ip address: %w", err)
	}

	if n, _ := result.RowsAffected(); n == 0 {
		return ErrIPAddressTaken
	}

	return nil
}

// ReleaseIPAddress frees one address held for vmid (0 = the VM is being created).
// An address that is absent, or held for another VM, is left as it is.
func (s *Store) ReleaseIPAddress(ctx context.Context, network IPNetwork, address string, vmid int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM ip_allocations WHERE cluster = ? AND bridge = ? AND vlan = ? AND address = ? AND vmid = ?`,
		network.Cluster, network.Bridge, network.VLAN, address, vmid)
	if err != nil {
		return fmt.Errorf("release ip address: %w", err)
	}

	return nil
}

// ReleaseVMIPAddresses frees every address of a deleted VM.
func (s *Store) ReleaseVMIPAddresses(ctx context.Context, cluster string, vmid int) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM private_addresses WHERE cluster=? AND vmid=?", cluster, vmid); err != nil {
		return err
	}

	_, err := s.db.ExecContext(ctx, `DELETE FROM ip_allocations WHERE cluster = ? AND vmid = ?`, cluster, vmid)
	if err != nil {
		return fmt.Errorf("release vm ip addresses: %w", err)
	}

	return nil
}
