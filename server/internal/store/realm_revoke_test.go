package store_test

import (
	"errors"
	"pvmss/server/internal/auth"
	"testing"
	"time"
)

func TestRealmDisableEndsOnlyItsSessions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openClusterStore(t)
	realmOK(t, db.CreateCluster(ctx, realmCluster(realmEast)))
	realmChange(t)(db.ReconcileRealms(ctx, realmEast, map[string]string{testPVE: testPVE, "a_b": ldapKind}))
	realmChange(t)(db.SetRealmEnabled(ctx, realmEast, "a_b", true))

	// "a_b" must not match "axb": "_" is not a wildcard here.
	sessions := []struct {
		user, cluster string
		provider      auth.Provider
	}{
		{"sam@a_b", realmEast, auth.ProviderPVE},
		{"root@a_b", realmEast, auth.ProviderOIDC},
		{"sam@axb", realmEast, auth.ProviderPVE},
		{"sam@a_b", "west", auth.ProviderPVE},
		{"sam@a_b", "", auth.ProviderLocal},
	}
	for i, s := range sessions {
		// Inserted directly: CreateSession refuses closed realms.
		_, err := db.DB().ExecContext(ctx, "INSERT INTO sessions (token_hash, username, cluster, is_admin, provider, expires_at, created_at) VALUES (?, ?, ?, 0, ?, '', '')", []byte{byte(i)}, s.user, s.cluster, string(s.provider))
		realmOK(t, err)
	}

	ended, err := db.SetRealmEnabled(ctx, realmEast, "a_b", false)
	realmOK(t, err)

	var left int
	realmOK(t, db.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions").Scan(&left))

	if ended["a_b"] != 2 || left != 3 {
		t.Fatalf("ended=%v left=%d", ended, left)
	}
}

func TestRealmClosedSessionCannotBeCreated(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openClusterStore(t)
	realmOK(t, db.CreateCluster(ctx, realmCluster(realmEast)))
	realmChange(t)(db.ReconcileRealms(ctx, realmEast, map[string]string{testPVE: testPVE, testDirectory: ldapKind}))
	realmChange(t)(db.SetRealmEnabled(ctx, realmEast, testDirectory, true))

	create := func(hash byte, epoch int) error {
		identity := auth.Identity{Username: "sam@corp", Cluster: realmEast, Provider: auth.ProviderPVE, RealmEpoch: epoch}

		return db.CreateSession(ctx, auth.SessionRecord{Hash: []byte{hash}, Identity: identity, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)})
	}

	realmOK(t, create(1, 0))
	realmChange(t)(db.SetRealmEnabled(ctx, realmEast, testDirectory, false))

	if err := create(2, 0); !errors.Is(err, auth.ErrRealmClosed) {
		t.Errorf("disabled realm: %v", err)
	}

	realmChange(t)(db.SetRealmEnabled(ctx, realmEast, testDirectory, true))

	if err := create(3, 0); !errors.Is(err, auth.ErrRealmClosed) {
		t.Errorf("stale epoch after re-enable: %v", err)
	}

	realmOK(t, create(4, 1))
}
