//nolint:wsl_v5 // test scaffolding keeps setup and assertions adjacent
package seed_test

import (
	"context"
	"path/filepath"
	"pvmss/server/internal/config"
	"pvmss/server/internal/docs/seed"
	"pvmss/server/internal/store"
	"testing"
)

func openSeedStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(config.Configuration{
		DBPath:    filepath.Join(t.TempDir(), "seed-docs.db"),
		LogLevel:  "info",
		LogFormat: "json",
		LogOutput: "stdout",
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })

	return st
}

//nolint:paralleltest // seed idempotency owns a shared SQLite fixture
func TestSeedDocumentationPages_Idempotent(t *testing.T) {
	ctx := context.Background()
	st := openSeedStore(t)

	if err := seed.SeedDocumentationPages(ctx, st); err != nil {
		t.Fatalf("first seed: %v", err)
	}

	all, err := st.DocumentationPagesAll(ctx)
	if err != nil {
		t.Fatalf("list after first seed: %v", err)
	}

	firstCount := len(all)
	if firstCount == 0 {
		t.Fatal("expected seeded pages, got 0")
	}

	// Every seeded row is a system page.
	for _, p := range all {
		if !p.IsSystem {
			t.Fatalf("seeded page %q is not is_system", p.ID)
		}
	}

	assertRecoveredBilingual(t, st)
	assertBuiltInAdminBilingual(t, st)

	// Edit one seeded page's title, then re-seed - the edit must survive.
	const id, lang = "getting-started", "en"
	edited, err := storeRow(st, id, lang)
	if err != nil {
		t.Fatalf("read seeded page: %v", err)
	}

	if err := st.UpdateSystemDocumentationPage(ctx, store.DocumentationPageUpdate{
		ID: id, Lang: lang, Title: "Edited title", Category: edited.Category, BodyMD: edited.BodyMD,
		Audience: edited.Audience, Enabled: edited.Enabled, SortOrder: edited.SortOrder, UpdatedAt: "2026-01-02T00:00:00Z",
	}); err != nil {
		t.Fatalf("edit seeded page: %v", err)
	}

	if err := seed.SeedDocumentationPages(ctx, st); err != nil {
		t.Fatalf("second seed: %v", err)
	}

	all, err = st.DocumentationPagesAll(ctx)
	if err != nil {
		t.Fatalf("list after second seed: %v", err)
	}

	if len(all) != firstCount {
		t.Fatalf("after re-seed: %d rows, want %d (no duplicates)", len(all), firstCount)
	}

	after, err := storeRow(st, id, lang)
	if err != nil {
		t.Fatalf("read after re-seed: %v", err)
	}

	if after.Title != "Edited title" {
		t.Fatalf("re-seed clobbered edit: title = %q, want %q", after.Title, "Edited title")
	}
}

func assertRecoveredBilingual(t *testing.T, st *store.Store) {
	t.Helper()

	const audienceAdmin = "admin"

	type pageKey struct {
		id   string
		lang string
	}

	wantRecovered := map[pageKey]struct {
		lang     string
		audience string
	}{
		{idUserGuide, "en"}:           {"en", audienceUser},
		{idUserGuide, "fr"}:           {"fr", audienceUser},
		{idAdminGuide, "en"}:          {"en", audienceAdmin},
		{idAdminGuide, "fr"}:          {"fr", audienceAdmin},
		{"proxmox-permissions", "en"}: {"en", audienceAdmin},
		{"proxmox-permissions", "fr"}: {"fr", audienceAdmin},
	}

	for key, want := range wantRecovered {
		row, err := storeRow(st, key.id, key.lang)
		if err != nil {
			t.Fatalf("recovered page %q/%s missing after seed: %v", key.id, key.lang, err)
		}
		if row.Lang != want.lang {
			t.Fatalf("recovered page %q/%s lang = %q, want %q", key.id, key.lang, row.Lang, want.lang)
		}
		if row.Audience != want.audience {
			t.Fatalf("recovered page %q/%s audience = %q, want %q", key.id, key.lang, row.Audience, want.audience)
		}
		if len(row.BodyMD) < 500 {
			t.Fatalf("recovered page %q/%s body too short (%d bytes)", key.id, key.lang, len(row.BodyMD))
		}
	}
}

func assertBuiltInAdminBilingual(t *testing.T, st *store.Store) {
	t.Helper()

	const audienceAdmin = "admin"

	for _, lang := range []string{"en", "fr"} {
		row, err := storeRow(st, "admin", lang)
		if err != nil {
			t.Fatalf("built-in admin page %q missing after seed: %v", lang, err)
		}
		if row.Audience != audienceAdmin {
			t.Fatalf("built-in admin page %q audience = %q, want %q", lang, row.Audience, audienceAdmin)
		}
		if len(row.BodyMD) < 500 {
			t.Fatalf("built-in admin page %q body too short (%d bytes)", lang, len(row.BodyMD))
		}
	}
}

func storeRow(st *store.Store, id, lang string) (store.DocumentationPageRow, error) {
	return st.GetDocumentationPage(context.Background(), id, lang)
}

const (
	oldSeedStamp = "2026-01-01T00:00:00Z"
	oldSeedBody  = "# Old text"
	audienceUser = "user"
	idAdminGuide = "admin-guide"
	idUserGuide  = "user-guide"
)

func insertOldPage(t *testing.T, st *store.Store, id, updatedAt string) {
	t.Helper()
	if err := st.InsertDocumentationPage(context.Background(), store.DocumentationPageRow{
		ID: id, Lang: "en", Title: "Old title", Category: "Old", BodyMD: oldSeedBody,
		Audience: audienceUser, Enabled: true, IsSystem: true, SortOrder: 42,
		CreatedAt: oldSeedStamp, UpdatedAt: updatedAt,
	}); err != nil {
		t.Fatalf("insert %s: %v", id, err)
	}
}

func mustSeed(t *testing.T, st *store.Store) {
	t.Helper()
	if err := seed.SeedDocumentationPages(context.Background(), st); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func mustRow(t *testing.T, st *store.Store, id string) store.DocumentationPageRow {
	t.Helper()
	row, err := storeRow(st, id, "en")
	if err != nil {
		t.Fatalf("read %s: %v", id, err)
	}
	return row
}

// A page nobody edited takes the build's text, and a restart changes nothing.
//
//nolint:paralleltest // owns a SQLite fixture
func TestSeedDocumentationPages_RefreshesUneditedPage(t *testing.T) {
	st := openSeedStore(t)
	insertOldPage(t, st, idUserGuide, oldSeedStamp)
	mustSeed(t, st)

	got := mustRow(t, st, idUserGuide)
	if got.Title != "User guide" || got.BodyMD == oldSeedBody {
		t.Errorf("page was not refreshed: %q", got.Title)
	}
	if got.CreatedAt != got.UpdatedAt || got.UpdatedAt == oldSeedStamp {
		t.Errorf("dates %q, %q; want one new stamp", got.CreatedAt, got.UpdatedAt)
	}

	mustSeed(t, st)
	if after := mustRow(t, st, idUserGuide); after != got {
		t.Error("a restart rewrote an up-to-date page")
	}
}

//nolint:paralleltest // owns a SQLite fixture
func TestSeedDocumentationPages_KeepsEditedPage(t *testing.T) {
	st := openSeedStore(t)
	insertOldPage(t, st, idUserGuide, "2026-01-02T00:00:00Z")
	before := mustRow(t, st, idUserGuide)
	mustSeed(t, st)

	if after := mustRow(t, st, idUserGuide); after != before {
		t.Errorf("an edited page was overwritten: %q", after.Title)
	}
}

// Hiding and reordering are not edits: the text follows the build, while the
// administrator's choices stay.
//
//nolint:paralleltest // owns a SQLite fixture
func TestSeedDocumentationPages_RefreshesHiddenAndMovedPage(t *testing.T) {
	ctx := context.Background()
	st := openSeedStore(t)
	insertOldPage(t, st, idUserGuide, oldSeedStamp)
	insertOldPage(t, st, idAdminGuide, oldSeedStamp)

	if err := st.SetDocumentationPageEnabled(ctx, idAdminGuide, "en", false); err != nil {
		t.Fatalf("hide: %v", err)
	}
	if err := st.ReorderDocumentationPages(ctx, []string{idUserGuide, idAdminGuide}); err != nil {
		t.Fatalf("reorder: %v", err)
	}
	mustSeed(t, st)

	got := mustRow(t, st, idAdminGuide)
	if got.BodyMD == oldSeedBody || got.Audience != "admin" {
		t.Errorf("page was not refreshed: %q, %q", got.Title, got.Audience)
	}
	if got.Enabled || got.SortOrder != 1 {
		t.Errorf("enabled %v, order %d; want false, 1", got.Enabled, got.SortOrder)
	}
}
