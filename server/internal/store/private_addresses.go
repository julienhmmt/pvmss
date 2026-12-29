package store

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
)

// DefaultPrivateSubnet is reusable across isolated layer 2 segments.
const DefaultPrivateSubnet = "10.77.0.0/24"

const privateAddresses = `
ALTER TABLE private_networks ADD COLUMN subnet TEXT NOT NULL DEFAULT '` + DefaultPrivateSubnet + `';
CREATE TABLE private_addresses (
 cluster TEXT NOT NULL, vnet TEXT NOT NULL, vmid INTEGER NOT NULL,
 host INTEGER NOT NULL CHECK(host BETWEEN 1 AND 254),
 PRIMARY KEY(cluster,vnet,vmid), UNIQUE(cluster,vnet,host)
);
`

// ValidPrivateSubnet accepts aligned RFC 1918 /24 networks.
func ValidPrivateSubnet(raw string) bool {
	prefix, err := netip.ParsePrefix(raw)
	return err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() && prefix.Bits() == 24 && prefix == prefix.Masked()
}

// ForPool returns the authenticated pool's assignment or an empty claim.
func (cfg PreparedNetworks) ForPool(pool string) PrivateNetwork {
	for _, c := range cfg.Claims {
		if c.Pool == pool {
			return c
		}
	}

	return PrivateNetwork{Pool: pool}
}

func privateCIDR(subnet string, host int) string {
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil || !prefix.Addr().Is4() {
		return ""
	}

	addr := prefix.Addr().As4()
	addr[3] = byte(host) //nolint:gosec // SQLite restricts host to 1..254.

	return netip.PrefixFrom(netip.AddrFrom4(addr), 24).String()
}

// PrivateAddress allocates the lowest free host atomically. Retried clone
// steps keep their original address. The claim is checked inside the write.
func (s *Store) PrivateAddress(ctx context.Context, cluster string, claim PrivateNetwork, vmid int) (string, error) {
	if vmid <= 0 || !ValidPrivateSubnet(claim.Subnet) {
		return "", ErrNetworkUnavailable
	}

	var host int

	err := s.db.QueryRowContext(ctx, `
 WITH RECURSIVE hosts(id) AS (VALUES(1) UNION ALL SELECT id+1 FROM hosts WHERE id<254)
 INSERT INTO private_addresses(cluster,vnet,vmid,host)
 SELECT n.cluster,n.vnet,?,hosts.id FROM private_networks n JOIN private_zones z USING(cluster) CROSS JOIN hosts
 WHERE n.cluster=? AND n.vnet=? AND n.pool=? AND n.subnet=? AND z.enabled
 AND NOT EXISTS(SELECT 1 FROM private_addresses a WHERE a.cluster=n.cluster AND a.vnet=n.vnet AND a.host=hosts.id AND a.vmid<>?)
 ORDER BY hosts.id LIMIT 1
 ON CONFLICT(cluster,vnet,vmid) DO UPDATE SET host=private_addresses.host RETURNING host`,
		vmid, cluster, claim.VNet, claim.Pool, claim.Subnet, vmid).Scan(&host)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNetworkUnavailable
	}

	if err != nil {
		return "", err
	}

	return privateCIDR(claim.Subnet, host), nil
}

// PrivateAddresses lists reservations for one pool, including manual guest configuration.
func (s *Store) PrivateAddresses(ctx context.Context, cluster string, claim PrivateNetwork) (map[int]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.vmid,a.host FROM private_addresses a JOIN private_networks n USING(cluster,vnet)
 WHERE n.cluster=? AND n.pool=? AND n.vnet=? AND n.subnet=?`, cluster, claim.Pool, claim.VNet, claim.Subnet)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	result := map[int]string{}

	for rows.Next() {
		var id, host int
		if err := rows.Scan(&id, &host); err != nil {
			return nil, err
		}

		result[id] = privateCIDR(claim.Subnet, host)
	}

	return result, rows.Err()
}

// DropPrivateAddress frees a detached card only while its pool still owns the VNet.
func (s *Store) DropPrivateAddress(ctx context.Context, cluster string, claim PrivateNetwork, vmid int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM private_addresses WHERE cluster=? AND vnet=? AND vmid=?
 AND EXISTS(SELECT 1 FROM private_networks WHERE cluster=? AND vnet=? AND pool=?)`, cluster, claim.VNet, vmid, cluster, claim.VNet, claim.Pool)

	return err
}
