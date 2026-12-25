//nolint:paralleltest // tests share the fake cluster state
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
	"testing"
)

var errBoom = errors.New("boom")

// faultyDirectory breaks one step of a grant.
type faultyDirectory struct {
	*clustertest.Cluster

	register func() error
	acl      func() error
}

func (f faultyDirectory) RegisterAccount(ctx context.Context, id string) error {
	if f.register != nil {
		return f.register()
	}

	return f.Cluster.RegisterAccount(ctx, id)
}

func (f faultyDirectory) SetPoolACL(ctx context.Context, user, pool, role string) error {
	if f.acl != nil {
		if err := f.acl(); err != nil {
			return err
		}
	}

	return f.Cluster.SetPoolACL(ctx, user, pool, role)
}

func hasPool(t *testing.T, name string) bool {
	t.Helper()

	rows, err := clustertest.For(t).ListPools(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	for _, row := range rows {
		if row.Name == name {
			return true
		}
	}

	return false
}

func TestLink_PartialFailureLeavesNoPoolAndCanRetry(t *testing.T) {
	const id, pool = "sam@corp", "pvmss-sam-corp"

	cases := map[string]func(t *testing.T, closeStore func()) faultyDirectory{
		"registration": func(t *testing.T, _ func()) faultyDirectory {
			t.Helper()

			return faultyDirectory{Cluster: clustertest.For(t), register: func() error { return errBoom }}
		},
		"acl": func(t *testing.T, _ func()) faultyDirectory {
			t.Helper()

			return faultyDirectory{Cluster: clustertest.For(t), acl: func() error { return errBoom }}
		},
		"ownership": func(t *testing.T, closeStore func()) faultyDirectory {
			t.Helper()

			return faultyDirectory{Cluster: clustertest.For(t), acl: func() error { closeStore(); return nil }}
		},
	}

	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			clustertest.New(t)

			st := openGrantStore(t)
			client := build(t, func() { _ = st.Close() })

			var provision *pools.ProvisionError
			if _, err := pools.Link(context.Background(), client, st, "default", id, true); !errors.As(err, &provision) {
				t.Fatalf("err = %v, want ProvisionError", err)
			}

			if hasPool(t, pool) {
				t.Fatal("pool left behind")
			}

			if _, err := pools.Link(context.Background(), clustertest.For(t), openGrantStore(t), "default", id, true); err != nil {
				t.Fatalf("retry: %v", err)
			}
		})
	}
}

// A pool deleted outside PVMSS leaves its ownership row: it must not block the user.
func TestStaleOwnershipRowDoesNotBlock(t *testing.T) {
	grants := map[string]func(context.Context, cluster.Client) error{}
	st := openGrantStore(t)
	grants["link"] = func(ctx context.Context, c cluster.Client) error {
		_, err := pools.Link(ctx, c, st, "default", "sam@corp", true)
		return err
	}
	grants["sso"] = func(ctx context.Context, c cluster.Client) error {
		_, err := pools.EnsureForSSO(ctx, c, st, "default", "sam@corp")
		return err
	}

	for name, grant := range grants {
		t.Run(name, func(t *testing.T) {
			clustertest.New(t)

			ctx := context.Background()
			client := clustertest.For(t)
			client.AddUsers("sam@corp")

			if err := grant(ctx, client); err != nil {
				t.Fatal(err)
			}

			if err := client.DeletePool(ctx, "pvmss-sam-corp"); err != nil {
				t.Fatal(err)
			}

			if err := grant(ctx, client); err != nil {
				t.Fatalf("second grant: %v", err)
			}
		})
	}
}

// "x-pve" generated locally and linked "x@pve" slug to the same name.
func TestLink_SlugCollision(t *testing.T) {
	clustertest.New(t)

	ctx := context.Background()
	client := clustertest.For(t)
	st := openAuditStore(t)

	if _, err := client.EnsurePoolUser(ctx, "x", "long-secret"); err != nil {
		t.Fatal(err)
	}

	if _, err := pools.CreateManaged(ctx, auth.Identity{Username: "operator", IsAdmin: true}, client, st, "default", "x-pve", ""); err != nil {
		t.Fatal(err)
	}

	linked, err := pools.Link(ctx, client, st, "default", "x@pve", false)
	if err != nil {
		t.Fatal(err)
	}

	if linked.PoolName == "pvmss-x-pve" {
		t.Fatal("linked onto the local user's pool")
	}

	if _, err := pools.Link(ctx, client, st, "other", "x@pve", false); !errors.Is(err, pools.ErrAlreadyExists) {
		t.Fatalf("same Proxmox grant on a second key: %v", err)
	}
}

// Creating the local user after the link must not take over the linked pool.
func TestLink_SlugCollisionReverseOrder(t *testing.T) {
	clustertest.New(t)

	ctx := context.Background()
	client := clustertest.For(t)
	st := openAuditStore(t)

	if _, err := client.EnsurePoolUser(ctx, "x", "long-secret"); err != nil {
		t.Fatal(err)
	}

	if _, err := pools.Link(ctx, client, st, "default", "x@pve", false); err != nil {
		t.Fatal(err)
	}

	actor := auth.Identity{Username: "operator", IsAdmin: true}
	if _, err := pools.CreateManaged(ctx, actor, client, st, "default", "x-pve", ""); !errors.Is(err, pools.ErrAlreadyExists) {
		t.Fatalf("err = %v, want ErrAlreadyExists", err)
	}

	owners, err := client.PoolOwners(ctx)
	if err != nil || len(owners["pvmss-x-pve"]) != 1 || owners["pvmss-x-pve"][0] != "x@pve" {
		t.Fatalf("owners = %v, %v", owners, err)
	}
}

const grantCluster = "default"

// openGrantStore has one cluster with the corp realm switched on.
func openGrantStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := t.Context()

	st, err := store.Open(config.Configuration{DBPath: filepath.Join(t.TempDir(), "grants.db"), SessionSecret: "a-session-secret-with-at-least-thirty-two-bytes"})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = st.Close() })

	err = st.CreateCluster(ctx, store.ClusterRow{Name: grantCluster, URL: "https://pve.invalid:8006", TokenID: "pvmss@pve!test", TokenSecret: "secret"}) //nolint:gosec // G101: test fixture
	if err != nil {
		t.Fatal(err)
	}

	found, err := clustertest.For(t).Realms(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := st.ReconcileRealms(ctx, grantCluster, found); err != nil {
		t.Fatal(err)
	}

	if _, err := st.SetRealmEnabled(ctx, grantCluster, "corp", true); err != nil {
		t.Fatal(err)
	}

	return st
}
