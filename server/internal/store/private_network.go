package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
)

const preparedTables = `
CREATE TABLE private_zones (
 cluster TEXT PRIMARY KEY, zone TEXT NOT NULL, node TEXT NOT NULL, enabled INTEGER NOT NULL,
 on_demand INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE private_networks (
 cluster TEXT NOT NULL, vnet TEXT NOT NULL, pool TEXT, name TEXT NOT NULL DEFAULT '',
 subnet TEXT NOT NULL DEFAULT '` + DefaultPrivateSubnet + `',
 PRIMARY KEY(cluster,vnet), UNIQUE(cluster,pool)
);
CREATE TRIGGER reserve_private_bridge BEFORE INSERT ON catalog_bridges
WHEN NEW.enabled AND EXISTS (SELECT 1 FROM private_networks WHERE cluster=NEW.cluster AND vnet=NEW.name)
BEGIN SELECT RAISE(ABORT,'reserved private network'); END;
CREATE TRIGGER protect_private_bridge BEFORE UPDATE ON catalog_bridges
WHEN NEW.enabled AND EXISTS (SELECT 1 FROM private_networks WHERE cluster=NEW.cluster AND vnet=NEW.name)
BEGIN SELECT RAISE(ABORT,'reserved private network'); END;
`

// PreparedNetworks holds the dedicated zone and its pool assignments.
type PreparedNetworks struct {
	Markers     map[string]string `json:"-"`
	PendingVNet string            `json:"pendingVNet,omitempty"`
	OnDemand    bool              `json:"onDemand"`
	Pending     bool              `json:"pending"`
	Enabled     bool              `json:"enabled"`
	Zone        string            `json:"zone"`
	Node        string            `json:"node"`
	VNets       []string          `json:"vnets"`
	Claims      []PrivateNetwork  `json:"claims"`
}

// PrivateNetwork assigns a prepared VNet to a pool.
type PrivateNetwork struct {
	Subnet string `json:"subnet"`
	VNet   string `json:"vnet"`
	Pool   string `json:"pool"`
	Name   string `json:"name"`
}

// ErrNetworkUnavailable indicates a conflicting reservation.
var ErrNetworkUnavailable = errors.New("private network unavailable")

// PreparedNetworks returns disabled settings for unconfigured clusters.
func (s *Store) PreparedNetworks(ctx context.Context, cluster string) (PreparedNetworks, error) {
	var settings PreparedNetworks

	rows, err := s.db.QueryContext(ctx, `SELECT z.enabled,z.zone,z.node,z.on_demand,coalesce(p.vnet,''),
 coalesce(n.vnet,''),coalesce(n.pool,''),coalesce(n.name,''),coalesce(n.subnet,''),coalesce(i.marker,'')
 FROM private_zones z LEFT JOIN private_networks n USING(cluster)
 LEFT JOIN sdn_pending p ON p.cluster=z.cluster
 LEFT JOIN sdn_ids i ON i.cluster=z.cluster AND i.vnet=n.vnet AND i.active WHERE z.cluster=? ORDER BY n.vnet`, cluster)
	if err != nil {
		return settings, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			claim  PrivateNetwork
			marker string
		)
		if err := rows.Scan(&settings.Enabled, &settings.Zone, &settings.Node, &settings.OnDemand, &settings.PendingVNet, &claim.VNet, &claim.Pool, &claim.Name, &claim.Subnet, &marker); err != nil {
			return settings, err
		}

		settings.Pending = settings.PendingVNet != ""
		if marker != "" {
			if settings.Markers == nil {
				settings.Markers = make(map[string]string)
			}

			settings.Markers[claim.VNet] = marker
		}

		if claim.VNet == "" {
			continue
		}

		settings.VNets = append(settings.VNets, claim.VNet)
		if claim.Pool != "" {
			settings.Claims = append(settings.Claims, claim)
		}
	}

	return settings, rows.Err()
}

func (cfg PreparedNetworks) validZone() bool {
	return cfg.Zone != "" && cfg.Node != "" && (cfg.OnDemand || len(cfg.VNets) > 0)
}

// SavePreparedNetworks keeps reservations when disabled. Re-enabling may add
// VNets but must never orphan an existing reservation or change its zone.
func (s *Store) SavePreparedNetworks(ctx context.Context, cluster string, cfg PreparedNetworks) error {
	if cfg.Pending {
		return ErrNetworkUnavailable
	}

	if !cfg.Enabled {
		_, err := s.db.ExecContext(ctx, "UPDATE private_zones SET enabled=0 WHERE cluster=?", cluster)
		return err
	}

	if !cfg.validZone() {
		return ErrNetworkUnavailable
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, `INSERT INTO private_zones(cluster,zone,node,enabled,on_demand) VALUES(?,?,?,1,?)
 ON CONFLICT(cluster) DO UPDATE SET enabled=1,on_demand=excluded.on_demand WHERE zone=excluded.zone AND node=excluded.node AND (on_demand=excluded.on_demand OR NOT EXISTS(SELECT 1 FROM private_networks WHERE cluster=? AND pool IS NOT NULL))`, cluster, cfg.Zone, cfg.Node, cfg.OnDemand, cluster)
	if err = networkChanged(result, err); err != nil {
		return err
	}

	for _, vnet := range cfg.VNets {
		var approved bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM catalog_bridges WHERE cluster=? AND name=? AND enabled)", cluster, vnet).Scan(&approved); err != nil {
			return err
		}

		if approved || vnet == "" {
			return ErrNetworkUnavailable
		}

		if _, err := tx.ExecContext(ctx, "INSERT INTO private_networks(cluster,vnet) VALUES(?,?) ON CONFLICT DO NOTHING", cluster, vnet); err != nil {
			return err
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM catalog_bridges WHERE cluster=? AND NOT enabled AND name IN (SELECT vnet FROM private_networks WHERE cluster=?)`, cluster, cluster); err != nil {
		return err
	}

	return tx.Commit()
}

func networkChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}

	count, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if count != 1 {
		return ErrNetworkUnavailable
	}

	return nil
}

// ClaimNetwork atomically reserves a free VNet, with one network per pool.
func (s *Store) ClaimNetwork(ctx context.Context, cluster string, claim PrivateNetwork) error {
	if claim.Pool == "" || claim.Name == "" {
		return ErrNetworkUnavailable
	}

	if claim.Subnet == "" {
		claim.Subnet = DefaultPrivateSubnet
	}

	if !ValidPrivateSubnet(claim.Subnet) {
		return ErrNetworkUnavailable
	}

	return networkChanged(s.db.ExecContext(ctx, `UPDATE OR IGNORE private_networks SET pool=?,name=?,subnet=?
 WHERE cluster=? AND vnet=? AND pool IS NULL AND EXISTS (SELECT 1 FROM private_zones WHERE cluster=? AND enabled AND NOT on_demand)`, claim.Pool, claim.Name, claim.Subnet, cluster, claim.VNet, cluster))
}

// ReleaseNetwork clears the assignment only for the owning pool.
func (s *Store) ReleaseNetwork(ctx context.Context, cluster, pool, vnet string) error {
	return networkChanged(s.db.ExecContext(ctx, `UPDATE private_networks SET pool=NULL,name='' WHERE cluster=? AND pool=? AND vnet=? AND NOT EXISTS (SELECT 1 FROM private_addresses WHERE cluster=? AND vnet=?)`, cluster, pool, vnet, cluster, vnet))
}

// Reserved reports whether a VNet is excluded from shared approvals.
func (cfg PreparedNetworks) Reserved(vnet string) bool { return slices.Contains(cfg.VNets, vnet) }

// LockPrivateNetworks serializes ownership changes and Proxmox writes across
// the gap between a live guest scan and a SQLite transaction.
func (s *Store) LockPrivateNetworks() func() {
	s.privateWrites.Lock()
	return s.privateWrites.Unlock
}
