package pools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	ssoSlugMax = 32
	// ssoHashLen hex chars of the username hash disambiguate a taken name.
	ssoHashLen = 8
)

// ssoMu serializes EnsureForSSO so two logins cannot pick the same name.
var ssoMu sync.Mutex

var ssoNonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// EnsureForSSO creates a managed pool named after a realm user and grants them
// PVMSSUser on it. Sign-in no longer calls it (access is granted through Link,
// which shares grantPool); tests still use it to set up SSO-owned pools.
//
// The ACL is only ever granted on a pool this call created: an existing name
// may belong to someone else (two usernames can share a slug), so the user
// gets a hash-suffixed pool, and when that is taken too the call fails.
//
// shortcut: ssoMu makes list-create-grant atomic for one PVMSS process only,
// switch to a fail-if-exists create if PVMSS ever runs several replicas.
func EnsureForSSO(ctx context.Context, client cluster.Client, recorder *store.Store, clusterName, username string) (string, error) {
	ssoMu.Lock()
	defer ssoMu.Unlock()

	return grantPool(ctx, client, recorder, clusterName, username, "SSO user "+username)
}

func grantPool(ctx context.Context, client cluster.Client, recorder *store.Store, clusterName, username, comment string) (string, error) {
	existing, err := client.ListPools(ctx)
	if err != nil {
		return "", err
	}

	slug := strings.Trim(ssoNonSlug.ReplaceAllString(strings.ToLower(username), "-"), "-")

	name := PoolPrefix + strings.TrimRight(truncate(slug, ssoSlugMax), "-")
	if slug == "" || containsPool(existing, name) {
		sum := sha256.Sum256([]byte(username))

		name = PoolPrefix + strings.TrimLeft(strings.TrimRight(truncate(slug, ssoSlugMax-ssoHashLen-1), "-")+"-", "-") + hex.EncodeToString(sum[:])[:ssoHashLen]
		if containsPool(existing, name) {
			return "", fmt.Errorf("%w: %q", ErrAlreadyExists, name)
		}
	}

	if err := client.EnsurePoolRole(ctx); err != nil {
		return "", &ProvisionError{Step: "role", Err: err}
	}

	createPool := client.CreatePool
	if directory, ok := client.(cluster.Directory); ok {
		createPool = directory.CreateNewPool
	}

	if err := createPool(ctx, name, comment); err != nil {
		return "", &ProvisionError{Step: "pool", Err: err}
	}

	rollback := func(step string, cause error) (string, error) {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()

		return "", &ProvisionError{Step: step, Err: errors.Join(cause, client.DeletePool(cleanup, name))}
	}
	if err := client.SetPoolACL(ctx, username, name, "PVMSSUser"); err != nil {
		return rollback("ACL", err)
	}

	if recorder != nil && clusterName != "" {
		if err := recorder.RegisterSSOPool(ctx, clusterName, name, username); err != nil {
			return rollback("ownership", err)
		}
	}

	return name, nil
}

func truncate(s string, limit int) string {
	if len(s) > limit {
		return s[:limit]
	}

	return s
}
