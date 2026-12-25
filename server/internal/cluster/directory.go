package cluster

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Directory provides the Proxmox account registry, never directory passwords.
type Directory interface {
	SelfServiceChecker
	Realms(context.Context) (map[string]string, error)
	AccountIDs(context.Context) ([]string, error)
	// Accounts maps every account id to whether it is enabled.
	Accounts(context.Context) (map[string]bool, error)
	RegisterAccount(context.Context, string) error
	PoolOwners(context.Context) (map[string][]string, error)
	CreateNewPool(context.Context, string, string) error
}

// Realms returns supported realm IDs and backend types.
func (p Proxmox) Realms(ctx context.Context) (map[string]string, error) {
	raw, err := p.rest().do(ctx, http.MethodGet, "/access/domains", nil)
	if err != nil {
		return nil, err
	}

	var rows []struct{ Realm, Type string }
	if err := decodeData(raw, &rows); err != nil {
		return nil, err
	}

	result := map[string]string{}

	for _, r := range rows {
		switch r.Type {
		case "pve", "pam", "ldap", "ad", "openid":
			result[r.Realm] = r.Type
		}
	}

	return result, nil
}

// Accounts maps Proxmox accounts to whether they are enabled.
func (p Proxmox) Accounts(ctx context.Context) (map[string]bool, error) {
	raw, err := p.rest().do(ctx, http.MethodGet, proxmoxUsersPath, nil)
	if err != nil {
		return nil, err
	}

	var rows []struct {
		UserID string
		Enable int
	}
	if err := decodeData(raw, &rows); err != nil {
		return nil, err
	}

	accounts := make(map[string]bool, len(rows))
	for _, r := range rows {
		accounts[r.UserID] = r.Enable == 1
	}

	return accounts, nil
}

// AccountIDs lists enabled Proxmox accounts.
func (p Proxmox) AccountIDs(ctx context.Context) ([]string, error) {
	accounts, err := p.Accounts(ctx)
	if err != nil {
		return nil, err
	}

	var ids []string

	for id, enabled := range accounts {
		if enabled {
			ids = append(ids, id)
		}
	}

	slices.Sort(ids)

	return ids, nil
}

// RegisterAccount registers an existing external identity without a password.
func (p Proxmox) RegisterAccount(ctx context.Context, id string) error {
	_, err := p.rest().do(ctx, http.MethodPost, proxmoxUsersPath, url.Values{permissionUser: {id}})
	return err
}

// PoolOwners reads direct personal grants for duplicate detection and recovery.
func (p Proxmox) PoolOwners(ctx context.Context) (map[string][]string, error) {
	raw, err := p.rest().do(ctx, http.MethodGet, "/access/acl", nil)
	if err != nil {
		return nil, err
	}

	var rows []rootACL
	if err := decodeData(raw, &rows); err != nil {
		return nil, err
	}

	if rows == nil {
		return nil, errIncompletePrivileges
	}

	owners := map[string][]string{}

	for _, r := range rows {
		if !r.complete() {
			return nil, errIncompletePrivileges
		}

		if pool, ok := strings.CutPrefix(r.Path, "/pool/"); ok && strings.HasPrefix(pool, ManagedPoolPrefix) && r.Type == "user" && r.RoleID == poolRoleName {
			owners[pool] = append(owners[pool], r.UGID)
		}
	}

	return owners, nil
}

// Realms supplies directory fixtures for the demo cluster.
func (Fake) Realms(context.Context) (map[string]string, error) {
	return map[string]string{"pve": "pve", "pam": "pam", "corp": "ad", "staff": "ldap", "zitadel": "openid"}, nil
}

// Accounts reports every fake account as enabled.
func (f Fake) Accounts(ctx context.Context) (map[string]bool, error) {
	ids, err := f.AccountIDs(ctx)
	if err != nil {
		return nil, err
	}

	accounts := make(map[string]bool, len(ids))
	for _, id := range ids {
		accounts[id] = true
	}

	return accounts, nil
}

// AccountIDs lists fake accounts.
func (f Fake) AccountIDs(context.Context) ([]string, error) {
	s := f.stateOrDefault()

	s.identMu.RLock()
	defer s.identMu.RUnlock()

	ids := make([]string, 0, len(s.identities))
	for id := range s.identities {
		ids = append(ids, id)
	}

	slices.Sort(ids)

	return ids, nil
}

// RegisterAccount stores the external ID without a local password.
func (f Fake) RegisterAccount(_ context.Context, id string) error {
	s := f.stateOrDefault()
	s.identMu.Lock()
	defer s.identMu.Unlock()

	if _, ok := s.identities[id]; ok {
		return errors.New("account exists")
	}

	s.identities[id] = fakeIdentity{}

	return nil
}

// PoolOwners reports direct grants on fake pools.
func (f Fake) PoolOwners(context.Context) (map[string][]string, error) {
	s := f.stateOrDefault()

	s.vmMu.RLock()
	defer s.vmMu.RUnlock()

	owners := map[string][]string{}

	for _, a := range s.acls {
		if a.Role == poolRoleName {
			owners[a.PoolID] = append(owners[a.PoolID], a.Username)
		}
	}

	return owners, nil
}
