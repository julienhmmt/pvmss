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
		{"user-guide", "en"}:          {"en", "user"},
		{"user-guide", "fr"}:          {"fr", "user"},
		{"admin-guide", "en"}:         {"en", audienceAdmin},
		{"admin-guide", "fr"}:         {"fr", audienceAdmin},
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

// An installed page follows the build's text until an administrator edits it.
//
//nolint:paralleltest // owns a SQLite fixture
func TestSeedDocumentationPages_RefreshesUneditedPages(t *testing.T) {
	ctx := context.Background()
	st := openSeedStore(t)

	const oldStamp = "2026-01-01T00:00:00Z"
	insertOld := func(id, updatedAt string) {
		t.Helper()
		if err := st.InsertDocumentationPage(ctx, store.DocumentationPageRow{
			ID: id, Lang: "en", Title: "Old title", Category: "Old", BodyMD: "# Old text",
			Audience: "user", Enabled: true, IsSystem: true, SortOrder: 42,
			CreatedAt: oldStamp, UpdatedAt: updatedAt,
		}); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insertOld("user-guide", oldStamp)
	insertOld("admin-guide", oldStamp)
	insertOld("getting-started", "2026-01-02T00:00:00Z") // edited

	// Hiding and reordering are not edits: the text still follows the build.
	if err := st.SetDocumentationPageEnabled(ctx, "admin-guide", "en", false); err != nil {
		t.Fatalf("hide: %v", err)
	}
	if err := st.ReorderDocumentationPages(ctx, []string{"admin-guide", "getting-started", "user-guide"}); err != nil {
		t.Fatalf("reorder: %v", err)
	}

	if err := seed.SeedDocumentationPages(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	for _, want := range []struct {
		id, title, audience string
		enabled             bool
		sortOrder           int
	}{
		{"user-guide", "User guide", "user", true, 2},
		{"admin-guide", "Administrator guide", "admin", false, 0},
	} {
		got, err := storeRow(st, want.id, "en")
		if err != nil {
			t.Fatalf("read %s: %v", want.id, err)
		}
		if got.Title != want.title || got.Audience != want.audience || got.BodyMD == "# Old text" {
			t.Errorf("%s was not refreshed: %q, %q", want.id, got.Title, got.Audience)
		}
		if got.Enabled != want.enabled || got.SortOrder != want.sortOrder {
			t.Errorf("%s: enabled %v, order %d; want %v, %d", want.id, got.Enabled, got.SortOrder, want.enabled, want.sortOrder)
		}
		if got.CreatedAt != got.UpdatedAt || got.UpdatedAt == oldStamp {
			t.Errorf("%s: dates %q, %q; want one new stamp", want.id, got.CreatedAt, got.UpdatedAt)
		}
	}

	edited, err := storeRow(st, "getting-started", "en")
	if err != nil {
		t.Fatalf("read edited page: %v", err)
	}
	if edited.BodyMD != "# Old text" || edited.Title != "Old title" {
		t.Errorf("an edited page was overwritten: %q", edited.Title)
	}

	// The same build changes nothing on its next start.
	before, _ := storeRow(st, "user-guide", "en")
	if err := seed.SeedDocumentationPages(ctx, st); err != nil {
		t.Fatalf("second seed: %v", err)
	}
	if after, _ := storeRow(st, "user-guide", "en"); after != before {
		t.Errorf("a restart rewrote an up-to-date page")
	}
}
