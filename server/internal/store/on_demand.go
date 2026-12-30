package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"strings"
)

const demandTables = `
ALTER TABLE private_zones ADD COLUMN on_demand INTEGER NOT NULL DEFAULT 0;
CREATE TABLE sdn_ids(cluster TEXT NOT NULL, vnet TEXT NOT NULL, marker TEXT NOT NULL, active INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(cluster,vnet));
CREATE TABLE sdn_pending(cluster TEXT PRIMARY KEY, vnet TEXT NOT NULL, pool TEXT NOT NULL, name TEXT NOT NULL, subnet TEXT NOT NULL, removing INTEGER NOT NULL, phase TEXT NOT NULL DEFAULT '', token BLOB, task TEXT NOT NULL DEFAULT '');
`

// SDNOperation is a single durable change. Never serialize the lock to clients.
type SDNOperation struct {
	PrivateNetwork
	Cluster, Node, Zone, Marker, Phase, Task string
	Removing                                 bool
	Lock                                     string `json:"-"`
}

// BeginSDN reserves the identifier before any remote write. IDs stay retired even on rollback.
func (s *Store) BeginSDN(ctx context.Context, cluster string, claim PrivateNetwork, removing bool) (SDNOperation, error) {
	op := SDNOperation{PrivateNetwork: claim, Cluster: cluster, Removing: removing}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return op, err
	}

	defer func() { _ = tx.Rollback() }()

	err = tx.QueryRowContext(ctx, `SELECT node,zone FROM private_zones WHERE cluster=? AND on_demand AND (enabled OR ?)`, cluster, removing).Scan(&op.Node, &op.Zone)
	if err != nil {
		return op, err
	}

	if err = op.reserve(ctx, tx); err != nil {
		return op, err
	}

	_, err = tx.ExecContext(ctx, `INSERT INTO sdn_pending(cluster,vnet,pool,name,subnet,removing) VALUES(?,?,?,?,?,?)`, cluster, op.VNet, op.Pool, op.Name, op.Subnet, removing)
	if err != nil {
		return op, err
	}

	return op, tx.Commit()
}

func (op *SDNOperation) reserve(ctx context.Context, tx *sql.Tx) error {
	if op.Pool == "" || op.Name == "" || !ValidPrivateSubnet(op.Subnet) {
		return ErrNetworkUnavailable
	}

	if op.Removing {
		return tx.QueryRowContext(ctx, `SELECT marker FROM sdn_ids JOIN private_networks USING(cluster,vnet)
 WHERE cluster=? AND vnet=? AND active AND pool=?`, op.Cluster, op.VNet, op.Pool).Scan(&op.Marker)
	}

	op.VNet = "p" + strings.ToLower(rand.Text()[:7])

	op.Marker = "PVMSS-" + rand.Text()
	if _, err := tx.ExecContext(ctx, `INSERT INTO sdn_ids(cluster,vnet,marker) VALUES(?,?,?)`, op.Cluster, op.VNet, op.Marker); err != nil {
		return err
	}

	return networkChanged(tx.ExecContext(ctx, `INSERT INTO private_networks(cluster,vnet) SELECT ?,?
 WHERE NOT EXISTS(SELECT 1 FROM private_networks WHERE cluster=? AND pool=?)
 AND NOT EXISTS(SELECT 1 FROM catalog_bridges WHERE cluster=? AND name=? AND enabled)`, op.Cluster, op.VNet, op.Cluster, op.Pool, op.Cluster, op.VNet))
}

// SaveSDN checkpoints the lock and task before moving to the next phase.
func (s *Store) SaveSDN(ctx context.Context, op SDNOperation) error {
	var ciphertext []byte

	if op.Lock != "" {
		data, err := s.encryptToken(op.Lock)
		if err != nil {
			return err
		}

		ciphertext = data
	}

	return networkChanged(s.db.ExecContext(ctx, "UPDATE sdn_pending SET phase=?,token=?,task=? WHERE cluster=? AND vnet=? AND removing=?", op.Phase, ciphertext, op.Task, op.Cluster, op.VNet, op.Removing))
}

// PendingSDN loads the change for explicit reconciliation after an interruption.
func (s *Store) PendingSDN(ctx context.Context, cluster string) (SDNOperation, error) {
	op := SDNOperation{Cluster: cluster}

	var ciphertext []byte

	err := s.db.QueryRowContext(ctx, `SELECT vnet,p.pool,p.name,p.subnet,p.removing,p.phase,p.token,p.task,z.node,z.zone,i.marker FROM sdn_pending p JOIN private_zones z USING(cluster) JOIN sdn_ids i USING(cluster,vnet) WHERE cluster=?`, cluster).Scan(&op.VNet, &op.Pool, &op.Name, &op.Subnet, &op.Removing, &op.Phase, &ciphertext, &op.Task, &op.Node, &op.Zone, &op.Marker)
	if err != nil {
		return op, err
	}

	op.Lock, err = s.decryptToken(ciphertext)

	return op, err
}

// FinishSDN publishes a verified change or restores the previous ownership atomically.
func (s *Store) FinishSDN(ctx context.Context, op SDNOperation, applied bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err = networkChanged(tx.ExecContext(ctx, `DELETE FROM sdn_pending WHERE cluster=? AND vnet=? AND pool=? AND removing=?`, op.Cluster, op.VNet, op.Pool, op.Removing)); err != nil {
		return err
	}

	if applied {
		if err = networkChanged(tx.ExecContext(ctx, `UPDATE sdn_ids SET active=? WHERE cluster=? AND vnet=?`, !op.Removing, op.Cluster, op.VNet)); err != nil {
			return err
		}
	}

	switch {
	case applied == op.Removing:
		err = networkChanged(tx.ExecContext(ctx, `DELETE FROM private_networks WHERE cluster=? AND vnet=? AND NOT EXISTS(SELECT 1 FROM private_addresses WHERE cluster=? AND vnet=?)`, op.Cluster, op.VNet, op.Cluster, op.VNet))
	case applied:
		err = networkChanged(tx.ExecContext(ctx, `UPDATE private_networks SET pool=?,name=?,subnet=? WHERE cluster=? AND vnet=? AND pool IS NULL`, op.Pool, op.Name, op.Subnet, op.Cluster, op.VNet))
	}

	if err != nil {
		return err
	}

	return tx.Commit()
}
