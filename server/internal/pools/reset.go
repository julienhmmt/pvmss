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
	if err := requireLocalPool(ctx, actor, client, registry, clusterName, name); err != nil {
		return GeneratedCredentials{}, err
	}
	if password == "" {
		generated, err := generatePassword()
		if err != nil {
			return GeneratedCredentials{}, err
		}
		password = generated
	}
	username, err := ensureCredentials(ctx, client, name, password)
	if err != nil {
		return GeneratedCredentials{}, err
	}
	if err := client.SetPoolACL(ctx, username, name, "PVMSSUser"); err != nil {
		return GeneratedCredentials{}, &ProvisionError{Step: "ACL", Err: err}
	}
	return GeneratedCredentials{PoolName: name, Username: username, Password: password}, nil
}

// ManagedUsername returns the Proxmox login of a managed, local-password pool.
func ManagedUsername(ctx context.Context, actor auth.Identity, client cluster.Client, registry *store.Store, clusterName, name string) (string, error) {
	if err := requireLocalPool(ctx, actor, client, registry, clusterName, name); err != nil {
		return "", err
	}
	return name + "@pve", nil
}

// requireLocalPool allows an administrator to act on the local user of a
// managed pool. An SSO pool is refused: a reset would create a local @pve user
// with access to the SSO user's pool.
func requireLocalPool(ctx context.Context, actor auth.Identity, client cluster.Client, registry *store.Store, clusterName, name string) error {
	if !actor.IsAdmin {
		return ErrForbidden
	}
	if err := ensurePoolExists(ctx, client, name); err != nil {
		return err
	}
	ssoUser, err := requireManaged(ctx, registry, clusterName, name)
	if err != nil {
		return err
	}
	if ssoUser != "" {
		return ErrSSOPool
	}
	return nil
}
