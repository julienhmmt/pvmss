//nolint:paralleltest,wsl_v5,goconst // tests use shared fake fixtures and fixed credentials
package pools_test

import (
	"context"
	"errors"
	"path/filepath"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/config"
	"pvmss/server/internal/pools"
	"pvmss/server/internal/store"
	"slices"
	"strings"
	"testing"
)

func TestCreateManaged_RoleProvisionedOnce(t *testing.T) {
	clustertest.New(t)
	admin := auth.Identity{Username: "admin", IsAdmin: true}
	client := clustertest.For(t)
	client.RemovePoolRole()

	first, err := pools.CreateManaged(context.Background(), admin, client, nil, "default", "erin", "")
	if err != nil {
		t.Fatalf("first CreateManaged: %v", err)
	}
	second, err := pools.CreateManaged(context.Background(), admin, client, nil, "default", "dave", "")
	if err != nil {
		t.Fatalf("second CreateManaged: %v", err)
	}
	if first.PoolName != "pvmss-erin" || second.PoolName != "pvmss-dave" {
		t.Fatalf("created pools = %+v, %+v", first, second)
	}
	wantCalls := []string{
		"POST /access/roles",
		"POST /access/users", "DELETE /access/users/pvmss-erin@pve", "POST /access/users", "POST /pools", "PUT /access/acl",
		"POST /access/users", "DELETE /access/users/pvmss-dave@pve", "POST /access/users", "POST /pools", "PUT /access/acl",
	}
	calls := client.Writes()
	if got := clustertest.Lines(calls); !slices.Equal(got, wantCalls) {
		t.Fatalf("calls = %q, want %q", got, wantCalls)
	}
	privileges := strings.FieldsFunc(calls[0].Form.Get("privs"), func(r rune) bool { return r == ',' || r == ' ' })
	if len(privileges) != 16 || privileges[0] != "VM.Allocate" || privileges[15] != "SDN.Use" {
		t.Fatalf("role privileges = %v, want fixed 16-entry list", privileges)
	}
}

func TestCreateManaged_ValidationAndDuplicateBeforeProvisioning(t *testing.T) {
	cases := []struct {
		name    string
		wantErr error
	}{
		{name: "", wantErr: pools.ErrInvalidName},
		{name: "-leading", wantErr: pools.ErrInvalidName},
		{name: "trailing-", wantErr: pools.ErrInvalidName},
		{name: "UPPER", wantErr: pools.ErrInvalidName},
		{name: "has_underscore", wantErr: pools.ErrInvalidName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clustertest.New(t)
			_, err := pools.CreateManaged(context.Background(), auth.Identity{Username: "admin", IsAdmin: true}, clustertest.For(t), nil, "default", tc.name, "")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if calls := clustertest.For(t).Writes(); len(calls) != 0 {
				t.Fatalf("provision calls = %+v, want none", calls)
			}
		})
	}

	client := clustertest.New(t)
	admin := auth.Identity{Username: "admin", IsAdmin: true}
	if _, err := pools.CreateManaged(context.Background(), admin, client, nil, "default", "erin", ""); err != nil {
		t.Fatalf("seed CreateManaged: %v", err)
	}
	before := clustertest.For(t).Writes()
	if _, err := pools.CreateManaged(context.Background(), admin, client, nil, "default", "erin", ""); !errors.Is(err, pools.ErrAlreadyExists) {
		t.Fatalf("duplicate error = %v, want ErrAlreadyExists", err)
	}
	if calls := clustertest.For(t).Writes(); len(calls) != len(before) {
		t.Fatalf("duplicate made %d new calls, want none", len(calls)-len(before))
	}
}

func TestCreateManaged_NonAdminIsRejectedBeforeClusterCalls(t *testing.T) {
	clustertest.New(t)
	_, err := pools.CreateManaged(context.Background(), auth.Identity{Username: "alice"}, clustertest.For(t), nil, "default", "erin", "")
	if !errors.Is(err, pools.ErrForbidden) {
		t.Fatalf("error = %v, want ErrForbidden", err)
	}
	if calls := clustertest.For(t).Writes(); len(calls) != 0 {
		t.Fatalf("calls = %+v, want none", calls)
	}
}

// TestCreateManaged_RegistersManagedPool verifies that a successful
// CreateManaged records the prefixed pool name as managed in the store.
//
//nolint:paralleltest // serial: shared fake fixtures
func TestCreateManaged_RegistersManagedPool(t *testing.T) {
	clustertest.New(t)
	admin := auth.Identity{Username: "admin", IsAdmin: true}
	client := clustertest.For(t)
	st, err := store.Open(config.Configuration{DBPath: filepath.Join(t.TempDir(), "pools-managed.db")})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if _, err := pools.CreateManaged(context.Background(), admin, client, st, "default", "team-y", ""); err != nil {
		t.Fatalf("CreateManaged: %v", err)
	}
	managed, err := st.IsPoolManaged(context.Background(), "default", "pvmss-team-y")
	if err != nil {
		t.Fatalf("IsPoolManaged: %v", err)
	}
	if !managed {
		t.Fatal("pool not recorded as managed after CreateManaged")
	}
}

// TestCreateManaged_GeneratesPasswordAndPrefixesPool verifies that CreateManaged
// generates a password, prefixes the pool name with pvmss-, and registers the
// prefixed name as managed.
//
//nolint:paralleltest // serial: shared fake fixtures
func TestCreateManaged_GeneratesPasswordAndPrefixesPool(t *testing.T) {
	clustertest.New(t)
	admin := auth.Identity{Username: "admin", IsAdmin: true}
	client := clustertest.For(t)
	st, err := store.Open(config.Configuration{DBPath: filepath.Join(t.TempDir(), "pools-managed-gen.db")})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	creds, err := pools.CreateManaged(context.Background(), admin, client, st, "default", "frank", "Frank pool")
	if err != nil {
		t.Fatalf("CreateManaged: %v", err)
	}
	if creds.PoolName != "pvmss-frank" {
		t.Errorf("PoolName = %q, want pvmss-frank", creds.PoolName)
	}
	if creds.Username != "pvmss-frank" {
		t.Errorf("Username = %q, want pvmss-frank", creds.Username)
	}
	if len(creds.Password) < 8 {
		t.Errorf("Password length = %d, want >= 8", len(creds.Password))
	}
	if creds.Comment != "Frank pool" {
		t.Errorf("Comment = %q, want %q", creds.Comment, "Frank pool")
	}
	managed, err := st.IsPoolManaged(context.Background(), "default", "pvmss-frank")
	if err != nil {
		t.Fatalf("IsPoolManaged: %v", err)
	}
	if !managed {
		t.Fatal("pvmss-frank not recorded as managed")
	}
}

// TestCreateManaged_RejectsNonAdmin verifies that non-admins cannot create
// managed pools.
func TestCreateManaged_RejectsNonAdmin(t *testing.T) {
	clustertest.New(t)
	_, err := pools.CreateManaged(context.Background(), auth.Identity{IsAdmin: false}, clustertest.For(t), nil, "default", "alice", "")
	if !errors.Is(err, pools.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
}

// TestCreateManaged_RejectsInvalidName verifies name validation still applies.
func TestCreateManaged_RejectsInvalidName(t *testing.T) {
	clustertest.New(t)
	_, err := pools.CreateManaged(context.Background(), auth.Identity{IsAdmin: true}, clustertest.For(t), nil, "default", "UPPER", "")
	if !errors.Is(err, pools.ErrInvalidName) {
		t.Fatalf("err = %v, want ErrInvalidName", err)
	}
}

// TestCreateManaged_ExistingPoolUserGetsNewPassword verifies that a pool user
// left behind by an earlier partial create does not keep its old password: the
// password returned to the admin must be the one that signs in.
//
//nolint:paralleltest // serial: shared fake fixtures
func TestCreateManaged_ExistingPoolUserGetsNewPassword(t *testing.T) {
	clustertest.New(t)
	ctx := context.Background()
	client := clustertest.For(t)
	const oldPassword = "old-password-value"
	if _, err := client.EnsurePoolUser(ctx, "pvmss-erin", oldPassword); err != nil {
		t.Fatalf("seed pool user: %v", err)
	}

	admin := auth.Identity{Username: "admin", IsAdmin: true}
	creds, err := pools.CreateManaged(ctx, admin, client, nil, "default", "erin", "")
	if err != nil {
		t.Fatalf("CreateManaged: %v", err)
	}
	if _, err := client.Authenticate(ctx, "pvmss-erin@pve", oldPassword); !errors.Is(err, cluster.ErrNotFound) {
		t.Fatalf("old password still accepted: err = %v", err)
	}
	if _, err := client.Authenticate(ctx, "pvmss-erin@pve", creds.Password); err != nil {
		t.Fatalf("returned password rejected: %v", err)
	}
}
