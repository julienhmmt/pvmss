package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// RealmState describes a discovered authentication backend on one cluster.
type RealmState struct {
	Type        string
	Enabled     bool
	Unavailable bool
	// Grants approved before this generation need individual review.
	ReviewGeneration int
}

// RealmPolicy holds the last successful discovery and local switch settings.
type RealmPolicy struct {
	Realms           map[string]RealmState
	MigrationPending bool
	oidcRealm        string
}

const pveRealm = "pve"

const readRealmPolicy = "SELECT realm_policy, oidc_realm FROM clusters WHERE name = ? AND removed_at IS NULL"

func scanRealmPolicy(row clusterScanner) (RealmPolicy, error) {
	var (
		raw  sql.NullString
		oidc string
	)
	if err := row.Scan(&raw, &oidc); err != nil {
		return RealmPolicy{}, err
	}

	p := RealmPolicy{MigrationPending: !raw.Valid, oidcRealm: oidc, Realms: make(map[string]RealmState)}
	if raw.Valid {
		if err := json.Unmarshal([]byte(raw.String), &p.Realms); err != nil {
			return RealmPolicy{}, err
		}
	}

	if p.Realms == nil {
		return RealmPolicy{}, errors.New("invalid realm policy")
	}

	p.Realms[pveRealm] = RealmState{Type: pveRealm, Enabled: true}

	return p, nil
}

// RealmPolicy reads one active cluster's policy.
func (s *Store) RealmPolicy(ctx context.Context, cluster string) (RealmPolicy, error) {
	return scanRealmPolicy(s.db.QueryRowContext(ctx, readRealmPolicy, cluster))
}

func (s *Store) changeRealmPolicy(ctx context.Context, cluster string, change func(RealmPolicy) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	p, err := scanRealmPolicy(tx.QueryRowContext(ctx, readRealmPolicy, cluster))
	if err != nil {
		return err
	}

	if err = change(p); err != nil {
		return err
	}

	raw, err := json.Marshal(p.Realms)
	if err != nil {
		return err
	}

	if _, err = tx.ExecContext(ctx, "UPDATE clusters SET realm_policy = ? WHERE name = ?", string(raw), cluster); err != nil {
		return err
	}

	return tx.Commit()
}

// ReconcileRealms applies a successful discovery to the cluster.
func (s *Store) ReconcileRealms(ctx context.Context, cluster string, found map[string]string) error {
	if err := validateDiscovery(found); err != nil {
		return err
	}

	return s.changeRealmPolicy(ctx, cluster, func(p RealmPolicy) error {
		for name, r := range p.Realms {
			kind, present := found[name]
			if !r.Unavailable && (!present || kind != r.Type) {
				r.Enabled = false
				r.ReviewGeneration++
			}

			r.Unavailable = !present
			if present {
				r.Type = kind
			}

			p.Realms[name] = r
		}

		for name, kind := range found {
			if _, ok := p.Realms[name]; !ok {
				enabled := p.MigrationPending && (kind != "openid" || name == p.oidcRealm)
				p.Realms[name] = RealmState{Type: kind, Enabled: enabled}
			}
		}

		return nil
	})
}

// SetRealmEnabled switches a known realm on one cluster.
func (s *Store) SetRealmEnabled(ctx context.Context, cluster, name string, enabled bool) error {
	return s.changeRealmPolicy(ctx, cluster, func(p RealmPolicy) error {
		r, ok := p.Realms[name]
		if !ok || r.Unavailable || name == pveRealm {
			return errors.New("realm cannot be switched")
		}

		r.Enabled = enabled
		p.Realms[name] = r

		return nil
	})
}

func validateDiscovery(found map[string]string) error {
	if found[pveRealm] != pveRealm {
		return errors.New("incomplete realm discovery")
	}

	for name, kind := range found {
		if name == "" || (kind == pveRealm) != (name == pveRealm) || (kind == "pam") != (name == "pam") {
			return errors.New("invalid realm identity")
		}

		switch kind {
		case pveRealm, "pam", "ad", "ldap", "openid":
		default:
			return errors.New("unsupported realm type")
		}
	}

	return nil
}
