package store_test

import (
	"path/filepath"
	"pvmss/server/internal/config"
	"pvmss/server/internal/store"
	"testing"
)

const (
	realmEast     = "east"
	testDirectory = "corp"
	ldapKind      = "ldap"
	testPVE       = "pve"
	testPAM       = "pam"
)

func realmOK(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func realmCluster(name string) store.ClusterRow {
	return store.ClusterRow{Name: name, URL: testInvalidClusterURL, TokenID: testClusterTokenID, TokenSecret: testClusterTokenSecret}
}

func TestRealmPolicyIsolation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cfg := config.Configuration{DBPath: filepath.Join(t.TempDir(), "realms.db"), ClusterSource: "fake", SessionSecret: clusterTestSecret}
	db, err := store.Open(cfg)
	realmOK(t, err)

	for _, name := range []string{realmEast, "secondary-lab"} {
		realmOK(t, db.CreateCluster(ctx, realmCluster(name)))
		realmOK(t, db.ReconcileRealms(ctx, name, map[string]string{testPVE: testPVE, testDirectory: "ad"}))
		realmOK(t, db.SetRealmEnabled(ctx, name, testDirectory, true))
	}

	realmOK(t, db.SetRealmEnabled(ctx, realmEast, testDirectory, false))
	realmOK(t, db.Close())

	reopened, err := store.Open(cfg)
	realmOK(t, err)
	t.Cleanup(func() { realmOK(t, reopened.Close()) })

	for name, want := range map[string]bool{realmEast: false, "secondary-lab": true} {
		policy, err := reopened.RealmPolicy(ctx, name)
		realmOK(t, err)

		if policy.Realms[testDirectory].Enabled != want {
			t.Errorf("%s policy after restart: %+v", name, policy)
		}
	}
}

func TestRealmPolicyClusterLifecycle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	db := openClusterStore(t)
	for _, name := range []string{realmEast, "secondary-lab"} {
		realmOK(t, db.CreateCluster(ctx, realmCluster(name)))
	}

	found := map[string]string{testPVE: testPVE, testPAM: testPAM, testDirectory: ldapKind, "ad1": "ad", "sso": "openid"}
	realmOK(t, db.ReconcileRealms(ctx, realmEast, found))
	p, err := db.RealmPolicy(ctx, realmEast)
	realmOK(t, err)

	for name := range found {
		if r, ok := p.Realms[name]; !ok || r.Enabled != (name == testPVE) {
			t.Errorf("unexpected default %s: %+v", name, r)
		}
	}

	for _, name := range []string{testPVE, "unknown"} {
		if db.SetRealmEnabled(ctx, realmEast, name, false) == nil {
			t.Errorf("changed %s", name)
		}
	}

	realmOK(t, db.SetRealmEnabled(ctx, realmEast, testPAM, true))
	realmOK(t, db.RenameCluster(ctx, realmEast, "north"))
	p, err = db.RealmPolicy(ctx, "north")
	realmOK(t, err)

	if !p.Realms[testPAM].Enabled {
		t.Error("rename lost PAM setting")
	}

	realmOK(t, db.SoftDeleteCluster(ctx, "north"))

	if _, err = db.RealmPolicy(ctx, "north"); err == nil {
		t.Error("removed cluster is available")
	}

	realmOK(t, db.CreateCluster(ctx, realmCluster("north")))
	realmOK(t, db.ReconcileRealms(ctx, "north", found))
	p, err = db.RealmPolicy(ctx, "north")
	realmOK(t, err)

	if p.Realms[testPAM].Enabled {
		t.Error("re-added cluster inherited PAM")
	}
}

func TestRealmPolicyUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openClusterStore(t)
	realmOK(t, db.CreateCluster(ctx, realmCluster("legacy")))
	realmOK(t, db.SetClusterOIDCRealm(ctx, "legacy", "sso"))
	_, err := db.DB().ExecContext(ctx, "ALTER TABLE clusters DROP COLUMN realm_policy; PRAGMA user_version = 3")
	realmOK(t, err)
	realmOK(t, store.InitializeSchema(ctx, db.DB()))

	if db.ReconcileRealms(ctx, "legacy", nil) == nil {
		t.Error("accepted unavailable discovery")
	}

	p, err := db.RealmPolicy(ctx, "legacy")
	realmOK(t, err)

	if !p.MigrationPending || len(p.Realms) != 1 || !p.Realms[testPVE].Enabled {
		t.Fatalf("before discovery: %+v", p)
	}

	found := map[string]string{testPVE: testPVE, testPAM: testPAM, testDirectory: ldapKind, "sso": "openid", "other": "openid"}
	realmOK(t, db.ReconcileRealms(ctx, "legacy", found))
	p, err = db.RealmPolicy(ctx, "legacy")
	realmOK(t, err)

	if p.MigrationPending || !p.Realms[testPAM].Enabled || !p.Realms[testDirectory].Enabled || !p.Realms["sso"].Enabled || p.Realms["other"].Enabled {
		t.Fatalf("after migration: %+v", p)
	}

	realmOK(t, db.SetRealmEnabled(ctx, "legacy", testDirectory, false))
	realmOK(t, store.InitializeSchema(ctx, db.DB()))

	found["later"] = "ad"
	realmOK(t, db.ReconcileRealms(ctx, "legacy", found))
	p, err = db.RealmPolicy(ctx, "legacy")
	realmOK(t, err)

	if p.Realms[testDirectory].Enabled || p.Realms["later"].Enabled {
		t.Fatal("applied migration defaults twice")
	}
}

func TestRealmPolicyReplacement(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openClusterStore(t)
	realmOK(t, db.CreateCluster(ctx, realmCluster(realmEast)))

	found := map[string]string{testPVE: testPVE, testDirectory: ldapKind}
	refresh := func() { t.Helper(); realmOK(t, db.ReconcileRealms(ctx, realmEast, found)) }
	check := func(enabled, missing bool, generation int) {
		t.Helper()

		p, err := db.RealmPolicy(ctx, realmEast)
		realmOK(t, err)

		r, ok := p.Realms[testDirectory]
		if !ok || r.Enabled != enabled || r.Unavailable != missing || r.ReviewGeneration != generation {
			t.Fatalf("corp: %+v", r)
		}
	}

	refresh()
	realmOK(t, db.SetRealmEnabled(ctx, realmEast, testDirectory, true))

	for _, bad := range []map[string]string{nil, {}, {testDirectory: "ad"}, {testPVE: testPVE, testDirectory: "invalid"}} {
		if db.ReconcileRealms(ctx, realmEast, bad) == nil {
			t.Errorf("accepted incomplete discovery %v", bad)
		}

		check(true, false, 0)
	}

	delete(found, testDirectory)
	refresh()
	refresh()
	check(false, true, 1)

	if db.SetRealmEnabled(ctx, realmEast, testDirectory, true) == nil {
		t.Fatal("enabled missing realm")
	}

	found[testDirectory] = ldapKind

	refresh()
	check(false, false, 1)
	realmOK(t, db.SetRealmEnabled(ctx, realmEast, testDirectory, true))
	refresh()
	check(true, false, 1)

	found[testDirectory] = "ad"

	refresh()
	refresh()
	check(false, false, 2)
}
