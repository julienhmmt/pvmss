package cluster

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// proxmoxPoolsPath is the /pools collection endpoint, shared by the pool
// list, create and comment-update calls below (delete appends the pool id).
const proxmoxPoolsPath = "/pools"

// proxmoxUsersPath is the /access/users collection endpoint, shared by the
// pool-user ensure and password-reset calls below.
const proxmoxUsersPath = "/access/users"

// ListPools implements Client.
func (p Proxmox) ListPools(ctx context.Context) ([]Pool, error) {
	return proxmoxListPools(ctx, p.rest())
}

func proxmoxListPools(ctx context.Context, rest proxmoxRESTClient) ([]Pool, error) {
	var rows []struct {
		PoolID  string `json:"poolid"`
		Comment string `json:"comment"`
	}
	if err := rest.read(ctx, http.MethodGet, proxmoxPoolsPath, nil, "pools", &rows); err != nil {
		return nil, err
	}

	pools := make([]Pool, 0, len(rows))
	for _, row := range rows {
		pools = append(pools, Pool{Name: row.PoolID, Comment: row.Comment})
	}

	return pools, nil
}

// poolRoleName is the shared role granted on every PVMSS pool.
const poolRoleName = "PVMSSUser"

var rolePrivileges = []string{
	"VM.Allocate", "VM.Audit", "VM.Console", "VM.Config.Disk",
	"VM.Config.Network", "VM.Config.CPU", "VM.Config.Memory", "VM.Config.Options",
	"VM.Config.Cloudinit", "VM.Config.CDROM", "VM.PowerMgmt", "VM.Snapshot",
	"VM.Snapshot.Rollback", "Datastore.AllocateSpace", "Datastore.Audit", "SDN.Use",
}

// EnsurePoolRole implements Client: creates the shared PVMSSUser role once
// and never rewrites it on a later call.
func (p Proxmox) EnsurePoolRole(ctx context.Context) error {
	rest := p.rest()

	var rows []struct {
		RoleID string `json:"roleid"`
	}
	if err := rest.read(ctx, http.MethodGet, "/access/roles", nil, "roles", &rows); err != nil {
		return err
	}

	for _, row := range rows {
		if row.RoleID == poolRoleName {
			return nil
		}
	}

	_, err := rest.do(ctx, http.MethodPost, "/access/roles", url.Values{
		"roleid": {poolRoleName},
		"privs":  {strings.Join(rolePrivileges, ",")},
	})

	return err
}

// EnsurePoolUser implements Client: creates the pool's PVE login once,
// following the "<pool>@pve" convention every other pool operation assumes
// (SetPoolACL's caller, pools/delete.go's deletePoolUser, proxmoxOwnedPool).
func (p Proxmox) EnsurePoolUser(ctx context.Context, pool, password string) (string, error) {
	rest := p.rest()
	username := pool + "@pve"

	var rows []struct {
		UserID string `json:"userid"`
	}
	if err := rest.read(ctx, http.MethodGet, proxmoxUsersPath, nil, "users", &rows); err != nil {
		return "", err
	}

	for _, row := range rows {
		if row.UserID == username {
			return username, nil
		}
	}

	_, err := rest.do(ctx, http.MethodPost, proxmoxUsersPath, url.Values{
		"userid":            {username},
		proxmoxFormPassword: {password},
		"comment":           {"PVMSS self-service user for pool " + pool},
	})
	if err != nil {
		return "", err
	}

	return username, nil
}

// CreatePool implements Client, idempotently - a pool that already exists is
// left untouched.
func (p Proxmox) CreatePool(ctx context.Context, poolID, comment string) error {
	rest := p.rest()

	pools, err := proxmoxListPools(ctx, rest)
	if err != nil {
		return err
	}

	for _, pool := range pools {
		if pool.Name == poolID {
			return nil
		}
	}

	return p.CreateNewPool(ctx, poolID, comment)
}

// CreateNewPool requires Proxmox to reject a concurrently created pool.
func (p Proxmox) CreateNewPool(ctx context.Context, poolID, comment string) error {
	form := url.Values{"poolid": {poolID}}
	if comment != "" {
		form.Set("comment", comment)
	}

	_, err := p.rest().do(ctx, http.MethodPost, proxmoxPoolsPath, form)

	return err
}

// SetPoolACL implements Client, granting role to username at the pool's ACL
// path with propagation so it applies to every VM later added to the pool.
func (p Proxmox) SetPoolACL(ctx context.Context, username, poolID, role string) error {
	_, err := p.rest().do(ctx, http.MethodPut, "/access/acl", url.Values{
		"path":      {"/pool/" + poolID},
		"users":     {username},
		"roles":     {role},
		"propagate": {"1"},
	})

	return err
}

// UpdatePoolComment implements Client. Existence is checked first so an
// unknown pool returns ErrNotFound. PUT /pools (PVE 8.1+)
// replaces the deprecated PUT /pools/{poolid}.
func (p Proxmox) UpdatePoolComment(ctx context.Context, poolID, comment string) error {
	rest := p.rest()

	pools, err := proxmoxListPools(ctx, rest)
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(pools, func(pool Pool) bool { return pool.Name == poolID }) {
		return ErrNotFound
	}

	_, err = rest.do(ctx, http.MethodPut, proxmoxPoolsPath, url.Values{"poolid": {poolID}, "comment": {comment}})

	return err
}

// DeletePool implements Client. ErrNotFound on an unknown pool:
// Proxmox's own DELETE does not 404 cleanly on a missing
// pool, so existence is checked first. The pool's ACL entry is cleared too:
// harmless to leave (Proxmox tolerates an ACL pointing at a removed path) but
// worth clearing so entries do not accumulate indefinitely.
func (p Proxmox) DeletePool(ctx context.Context, poolID string) error {
	rest := p.rest()

	pools, err := proxmoxListPools(ctx, rest)
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(pools, func(pool Pool) bool { return pool.Name == poolID }) {
		return ErrNotFound
	}

	if _, err := rest.do(ctx, http.MethodDelete, "/pools/"+url.PathEscape(poolID), nil); err != nil {
		return err
	}

	_, _ = rest.do(ctx, http.MethodPut, "/access/acl", url.Values{"path": {"/pool/" + poolID}, actionDelete: {"1"}})

	return nil
}

// SetUserPassword implements Client by recreating the user: PVE refuses
// PUT /access/password to API tokens ("need proper ticket") and
// PUT /access/users/{userid} silently ignores a password field, while
// POST /access/users accepts one. Deleting the user drops its ACL entries,
// so callers must re-grant them afterwards (pools.ResetManagedPassword does).
func (p Proxmox) SetUserPassword(ctx context.Context, username, password string) error {
	rest := p.rest()

	if _, err := rest.do(ctx, http.MethodDelete, "/access/users/"+url.PathEscape(username), nil); err != nil {
		return err
	}

	_, err := rest.do(ctx, http.MethodPost, proxmoxUsersPath, url.Values{
		"userid":            {username},
		proxmoxFormPassword: {password},
		"comment":           {"PVMSS self-service user for pool " + strings.TrimSuffix(username, "@pve")},
	})

	return err
}

// DeleteUser implements Client. Best-effort by contract (pools/delete.go's
// deletePoolUser logs and continues on failure rather than treating it as
// fatal), so no ErrNotFound translation is needed here.
func (p Proxmox) DeleteUser(ctx context.Context, username string) error {
	_, err := p.rest().do(ctx, http.MethodDelete, "/access/users/"+url.PathEscape(username), nil)

	return err
}

// UserEmail reads the current address without persisting it in notification data.
func (p Proxmox) UserEmail(ctx context.Context, username string) (string, error) {
	var rows []struct {
		ID    string `json:"userid"`
		Email string `json:"email"`
	}
	if err := p.rest().read(ctx, http.MethodGet, proxmoxUsersPath, nil, "users", &rows); err != nil {
		return "", err
	}

	for _, row := range rows {
		if row.ID == username {
			return row.Email, nil
		}
	}

	return "", nil
}
