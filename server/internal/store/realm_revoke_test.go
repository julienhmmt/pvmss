package store_test

import (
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
		realmOK(t, db.CreateSession(ctx, auth.SessionRecord{Hash: []byte{byte(i)}, Identity: auth.Identity{Username: s.user, Cluster: s.cluster, Provider: s.provider}, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}))
	}

	ended, err := db.SetRealmEnabled(ctx, realmEast, "a_b", false)
	realmOK(t, err)

	var left int
	realmOK(t, db.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions").Scan(&left))

	if ended["a_b"] != 2 || left != 3 {
		t.Fatalf("ended=%v left=%d", ended, left)
	}
}
