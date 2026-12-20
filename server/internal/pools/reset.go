//nolint:wsl_v5 // reset sequence is intentionally linear and ordered
package pools

import (
	"context"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
)

// ResetManagedPassword rotates the sign-in credential of a managed pool's
// Proxmox user. An empty password means generate one. The sequence doubles
// as drift repair: a pool user deleted directly in Proxmox is recreated with
// the new password and its ACL is re-granted. The password is returned once
// and never stored.
func ResetManagedPassword(ctx context.Context, actor auth.Identity, client cluster.Client, registry *store.Store, clusterName, name, password string) (GeneratedCredentials, error) {
	if !actor.IsAdmin {
		return GeneratedCredentials{}, ErrForbidden
	}
	if err := ensurePoolExists(ctx, client, name); err != nil {
		return GeneratedCredentials{}, err
	}
	if _, err := requireManaged(ctx, registry, clusterName, name); err != nil {
		return GeneratedCredentials{}, err
	}
	if err := refuseSSOPool(ctx, registry, clusterName, name); err != nil {
		return GeneratedCredentials{}, err
	}
	if password == "" {
		generated, err := generatePassword()
		if err != nil {
			return GeneratedCredentials{}, err
		}
		password = generated
	}
	if err := client.EnsurePoolRole(ctx); err != nil {
		return GeneratedCredentials{}, &ProvisionError{Step: "role", Err: err}
	}
	username, err := client.EnsurePoolUser(ctx, name, password)
	if err != nil {
		return GeneratedCredentials{}, &ProvisionError{Step: "user", Err: err}
	}
	// EnsurePoolUser only creates: an existing user still carries the old
	// password, so the set must always run. On Proxmox the set recreates the
	// user, which drops its ACL - the SetPoolACL below re-grants it.
	if err := client.SetUserPassword(ctx, username, password); err != nil {
		return GeneratedCredentials{}, &ProvisionError{Step: "password", Err: err}
	}
	if err := client.SetPoolACL(ctx, username, name, "PVMSSUser"); err != nil {
		return GeneratedCredentials{}, &ProvisionError{Step: "ACL", Err: err}
	}
	return GeneratedCredentials{PoolName: name, Username: username, Password: password}, nil
}

// ManagedUsername returns the Proxmox login of a managed, local-password pool.
func ManagedUsername(ctx context.Context, actor auth.Identity, client cluster.Client, registry *store.Store, clusterName, name string) (string, error) {
	if !actor.IsAdmin {
		return "", ErrForbidden
	}
	if err := ensurePoolExists(ctx, client, name); err != nil {
		return "", err
	}
	if _, err := requireManaged(ctx, registry, clusterName, name); err != nil {
		return "", err
	}
	if err := refuseSSOPool(ctx, registry, clusterName, name); err != nil {
		return "", err
	}
	return name + "@pve", nil
}

// refuseSSOPool stops a reset on an SSO pool: it would create a local @pve
// user with access to the SSO user's pool.
func refuseSSOPool(ctx context.Context, registry *store.Store, clusterName, name string) error {
	if registry == nil || clusterName == "" {
		return nil
	}
	managed, err := registry.ManagedPools(ctx, clusterName)
	if err != nil {
		return err
	}
	for _, entry := range managed {
		if entry.Name == name && entry.SSOUser != "" {
			return ErrSSOPool
		}
	}
	return nil
}
