package cluster

import (
	"context"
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
	var rows []struct{ Realm, Type string }
	if err := p.rest().read(ctx, http.MethodGet, "/access/domains", nil, "realms", &rows); err != nil {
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
	var rows []struct {
		UserID string
		Enable int
	}
	if err := p.rest().read(ctx, http.MethodGet, proxmoxUsersPath, nil, "users", &rows); err != nil {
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
	var rows []rootACL
	if err := p.rest().read(ctx, http.MethodGet, "/access/acl", nil, "access list", &rows); err != nil {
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
