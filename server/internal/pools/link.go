package pools

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"regexp"
	"slices"
	"strings"
)

// ErrAccount means a requested realm or account cannot be linked.
var ErrAccount = errors.New("invalid or unavailable realm account")

var accountID = regexp.MustCompile(`^[^[:space:][:cntrl:]/:!,;]+@[^@[:space:][:cntrl:]/:!,;]+$`)

func eligible(ctx context.Context, d cluster.Directory, id string) error {
	blocked, err := d.SelfServiceBlocked(ctx, id)
	if err != nil {
		return err
	}

	if blocked {
		return ErrForbidden
	}

	return nil
}

func assigned(ctx context.Context, client cluster.Client, d cluster.Directory, st *store.Store, key string) (map[string]bool, error) {
	rows, err := st.ManagedPools(ctx, key)
	if err != nil {
		return nil, err
	}

	pools, err := client.ListPools(ctx)
	if err != nil {
		return nil, err
	}

	assigned := map[string]bool{}

	for _, row := range rows {
		if !containsPool(pools, row.Name) {
			continue
		}

		owner := row.SSOUser
		if owner == "" {
			owner = poolUsername(row.Name)
		}

		assigned[owner] = true
	}

	owners, err := d.PoolOwners(ctx)
	if err != nil {
		return nil, err
	}

	for _, ids := range owners {
		for _, id := range ids {
			assigned[id] = true
		}
	}

	return assigned, nil
}

// Candidates lists unassigned non-administrators in one selected realm.
//
// shortcut: one privilege lookup per account, batch it if a large directory
// realm makes the picker time out.
func Candidates(ctx context.Context, client cluster.Client, d cluster.Directory, st *store.Store, key, realm string) ([]string, error) {
	taken, err := assigned(ctx, client, d, st, key)
	if err != nil {
		return nil, err
	}

	ids, err := d.AccountIDs(ctx)
	if err != nil {
		return nil, err
	}

	result := []string{}

	for _, id := range ids {
		if !strings.HasSuffix(id, "@"+realm) || taken[id] || !validID(id) {
			continue
		}

		blocked, err := d.SelfServiceBlocked(ctx, id)
		if err != nil {
			return nil, err
		}

		if !blocked {
			result = append(result, id)
		}
	}

	slices.Sort(result)

	return result, nil
}

func validID(id string) bool {
	return len(id) <= 255 && accountID.MatchString(id) && id != "root@pam"
}

// Link grants an existing identity a personal pool. Only explicit registration
// can create an external account record, and never a password.
func Link(ctx context.Context, client cluster.Client, st *store.Store, key, id string, register bool) (GeneratedCredentials, error) {
	d, ok := client.(cluster.Directory)
	if !ok || st == nil || key == "" || !validID(id) {
		return GeneratedCredentials{}, ErrAccount
	}

	ssoMu.Lock()
	defer ssoMu.Unlock()

	taken, err := assigned(ctx, client, d, st, key)
	if err != nil {
		return GeneratedCredentials{}, err
	}

	if taken[id] {
		return GeneratedCredentials{}, ErrAlreadyExists
	}

	if err := verifyAccount(ctx, d, st, key, id, register); err != nil {
		return GeneratedCredentials{}, err
	}

	comment := "Linked user " + id

	name, err := grantPool(ctx, client, st, key, id, comment)
	if err != nil {
		return GeneratedCredentials{}, err
	}

	return GeneratedCredentials{PoolName: name, Username: id, Comment: comment}, nil
}

func verifyAccount(ctx context.Context, d cluster.Directory, st *store.Store, key, id string, register bool) error {
	// pve is always open.
	if store.RealmOf(id) != "pve" {
		policy, err := st.RealmPolicy(ctx, key)
		if err != nil {
			return err
		}

		if !policy.Allows(store.RealmOf(id)) {
			return ErrAccount
		}
	}

	realms, err := d.Realms(ctx)
	if err != nil {
		return err
	}

	realm := store.RealmOf(id)

	kind, ok := realms[realm]
	if !ok {
		return ErrAccount
	}

	ids, err := d.AccountIDs(ctx)
	if err != nil {
		return err
	}

	// A registered account is kept when a later step fails, so registering it again is a no-op.
	if !slices.Contains(ids, id) {
		if !register || kind == "pve" {
			return ErrAccount
		}

		if err := d.RegisterAccount(ctx, id); err != nil {
			return &ProvisionError{Step: "registration", Err: err}
		}
	}

	return eligible(ctx, d, id)
}
