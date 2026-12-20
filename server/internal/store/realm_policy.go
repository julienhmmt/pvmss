package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"strings"
)

// RealmState describes a discovered authentication backend on one cluster.
type RealmState struct {
	Type        string
	Enabled     bool
	Unavailable bool
	// Grants approved before this generation need individual review.
	ReviewGeneration int
	// Logins started under an older epoch are refused.
	Epoch int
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

// Allows reports whether accounts of a realm may sign in or receive grants.
func (p RealmPolicy) Allows(realm string) bool {
	r := p.Realms[realm]

	return realm == pveRealm || (!p.MigrationPending && r.Enabled && !r.Unavailable)
}

// RealmOf returns the realm of a Proxmox user id.
func RealmOf(username string) string {
	return username[strings.LastIndexByte(username, '@')+1:]
}

// RealmPolicy reads one active cluster's policy.
func (s *Store) RealmPolicy(ctx context.Context, cluster string) (RealmPolicy, error) {
	return scanRealmPolicy(s.db.QueryRowContext(ctx, readRealmPolicy, cluster))
}

// changeRealmPolicy applies change and, in the same transaction, ends the
// sessions of every realm it switched off or put under review. It returns the
// number of sessions ended per realm.
func (s *Store) changeRealmPolicy(ctx context.Context, cluster string, change func(RealmPolicy) error) (map[string]int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	p, err := scanRealmPolicy(tx.QueryRowContext(ctx, readRealmPolicy, cluster))
	if err != nil {
		return nil, err
	}

	before := maps.Clone(p.Realms)

	if err = change(p); err != nil {
		return nil, err
	}

	ended, err := endRealmSessions(ctx, tx, cluster, before, p.Realms)
	if err != nil {
		return nil, err
	}

	raw, err := json.Marshal(p.Realms)
	if err != nil {
		return nil, err
	}

	if _, err = tx.ExecContext(ctx, "UPDATE clusters SET realm_policy = ? WHERE name = ?", string(raw), cluster); err != nil {
		return nil, err
	}

	return ended, tx.Commit()
}

// endRealmSessions deletes the sessions of every realm that closed or went
// under review between before and after, and moves their epoch on.
func endRealmSessions(ctx context.Context, tx *sql.Tx, cluster string, before, after map[string]RealmState) (map[string]int, error) {
	ended := map[string]int{}

	for name, r := range after {
		old, known := before[name]
		if (r.Enabled || (known && !old.Enabled)) && r.ReviewGeneration == old.ReviewGeneration {
			continue
		}

		// A realm seen for the first time has no login in flight to outdate.
		if known {
			r.Epoch++
			after[name] = r
		}

		result, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE "+realmSessions, cluster, name, name)
		if err != nil {
			return nil, err
		}

		n, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}

		// A realm that arrives disabled closed nothing.
		if known || n > 0 {
			ended[name] = int(n)
		}
	}

	return ended, nil
}

// realmSessions matches one realm's cluster sessions. Not LIKE: realm ids may
// hold "_", and LIKE ignores case.
const realmSessions = "cluster = ? AND provider IN ('pve', 'oidc') AND substr(username, -(length(?) + 1)) = '@' || ?"

// RealmSessions counts the live sessions of one realm.
func (s *Store) RealmSessions(ctx context.Context, cluster, name string) (int, error) {
	var n int

	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions WHERE "+realmSessions, cluster, name, name).Scan(&n)

	return n, err
}

// ReconcileRealms applies a successful discovery to the cluster.
func (s *Store) ReconcileRealms(ctx context.Context, cluster string, found map[string]string) (map[string]int, error) {
	if err := validateDiscovery(found); err != nil {
		return nil, err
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
func (s *Store) SetRealmEnabled(ctx context.Context, cluster, name string, enabled bool) (map[string]int, error) {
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

// RequireRealmReview suspends every grant of a realm until each is approved
// again, and ends its sessions.
func (s *Store) RequireRealmReview(ctx context.Context, cluster, name string) (map[string]int, error) {
	return s.changeRealmPolicy(ctx, cluster, func(p RealmPolicy) error {
		r, ok := p.Realms[name]
		if !ok || name == pveRealm {
			return errors.New("realm cannot be reviewed")
		}

		r.ReviewGeneration++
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
