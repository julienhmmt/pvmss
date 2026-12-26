//nolint:wsl_v5 // parallel reader methods keep the scan closure and query adjacent
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrDocumentationOrderMismatch reports a duplicate, unknown, or incomplete page-order submission.
var ErrDocumentationOrderMismatch = errors.New("documentation order does not match the existing pages")

// DocumentationPageRow is one documentation_pages row used by admin and public readers.
type DocumentationPageRow struct {
	ID        string
	Lang      string
	Title     string
	Category  string
	BodyMD    string
	Audience  string
	Enabled   bool
	IsSystem  bool
	SortOrder int
	CreatedAt string
	UpdatedAt string
}

// selectDocumentationPages reads the columns scanDocumentationPage expects.
const selectDocumentationPages = `SELECT id, lang, title, category, body_md, audience, enabled, is_system, sort_order, created_at, updated_at
	 FROM documentation_pages`

func scanDocumentationPage(row rowScanner) (DocumentationPageRow, error) {
	var p DocumentationPageRow
	return p, row.Scan(&p.ID, &p.Lang, &p.Title, &p.Category, &p.BodyMD,
		&p.Audience, &p.Enabled, &p.IsSystem, &p.SortOrder, &p.CreatedAt, &p.UpdatedAt)
}

// DocumentationPagesAll returns every documentation page row (including
// disabled ones), ordered by sort_order then title - the admin list's data
// source.
func (s *Store) DocumentationPagesAll(ctx context.Context) ([]DocumentationPageRow, error) {
	return queryCatalog(ctx, s.db, "documentation pages all",
		selectDocumentationPages+` ORDER BY sort_order, title`, nil,
		func(rows *sql.Rows) (DocumentationPageRow, error) { return scanDocumentationPage(rows) })
}

// DocumentationPagesEnabled returns only enabled documentation page rows,
// ordered by sort_order then title - the public reader's data source.
func (s *Store) DocumentationPagesEnabled(ctx context.Context) ([]DocumentationPageRow, error) {
	return queryCatalog(ctx, s.db, "documentation pages enabled",
		selectDocumentationPages+` WHERE enabled = 1 ORDER BY sort_order, title`, nil,
		func(rows *sql.Rows) (DocumentationPageRow, error) { return scanDocumentationPage(rows) })
}

// GetDocumentationPage returns one row by ID and language or sql.ErrNoRows.
func (s *Store) GetDocumentationPage(ctx context.Context, id, lang string) (DocumentationPageRow, error) {
	p, err := scanDocumentationPage(s.db.QueryRowContext(ctx, selectDocumentationPages+` WHERE id = ? AND lang = ?`, id, lang))
	if err != nil {
		return DocumentationPageRow{}, fmt.Errorf("query documentation page: %w", err)
	}

	return p, nil
}

// InsertDocumentationPage inserts a page row or returns ErrDuplicate when the ID/language pair exists.
func (s *Store) InsertDocumentationPage(ctx context.Context, p DocumentationPageRow) error {
	return execInsertOne(ctx, s.db,
		`INSERT INTO documentation_pages (id, lang, title, category, body_md, audience, enabled, is_system, sort_order, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id, lang) DO NOTHING`,
		[]any{p.ID, p.Lang, p.Title, p.Category, p.BodyMD, p.Audience, p.Enabled, p.IsSystem, p.SortOrder, p.CreatedAt, p.UpdatedAt},
	)
}

// DocumentationPageUpdate carries mutable page fields; ID and Lang identify the row.
type DocumentationPageUpdate struct {
	ID        string
	Lang      string
	Title     string
	Category  string
	BodyMD    string
	Audience  string
	Enabled   bool
	SortOrder int
	UpdatedAt string
}

// UpdateDocumentationPage updates mutable fields of a non-system page or returns sql.ErrNoRows.
func (s *Store) UpdateDocumentationPage(ctx context.Context, u DocumentationPageUpdate) error {
	return s.updateDocumentationPage(ctx, u, false)
}

// UpdateSystemDocumentationPage updates mutable fields of a built-in page or returns sql.ErrNoRows.
func (s *Store) UpdateSystemDocumentationPage(ctx context.Context, u DocumentationPageUpdate) error {
	return s.updateDocumentationPage(ctx, u, true)
}

func (s *Store) updateDocumentationPage(ctx context.Context, u DocumentationPageUpdate, system bool) error {
	return execUpdateOne(ctx, s.db,
		`UPDATE documentation_pages SET title = ?, category = ?, body_md = ?, audience = ?, enabled = ?, sort_order = ?, updated_at = ?
		 WHERE id = ? AND lang = ? AND is_system = ?`,
		[]any{u.Title, u.Category, u.BodyMD, u.Audience, u.Enabled, u.SortOrder, u.UpdatedAt, u.ID, u.Lang, system},
	)
}

// DeleteDocumentationPage removes a non-system page or returns sql.ErrNoRows, guarding system pages at storage level.
func (s *Store) DeleteDocumentationPage(ctx context.Context, id, lang string) error {
	return execUpdateOne(ctx, s.db,
		`DELETE FROM documentation_pages WHERE id = ? AND lang = ? AND is_system = 0`,
		[]any{id, lang},
	)
}

// RefreshSystemDocumentationPage gives a built-in page its current text, unless
// an administrator edited the page. Seeding writes one stamp in both date
// columns and only an edit moves updated_at, so equal dates mean "not edited".
// The enabled state and the position are the administrator's and stay as is.
// It reports whether the row changed.
func (s *Store) RefreshSystemDocumentationPage(ctx context.Context, p DocumentationPageRow) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		`UPDATE documentation_pages SET title = ?, category = ?, body_md = ?, audience = ?, created_at = ?, updated_at = ?
		 WHERE id = ? AND lang = ? AND is_system = 1 AND created_at = updated_at
		   AND (title, category, body_md, audience) IS NOT (?, ?, ?, ?)`,
		p.Title, p.Category, p.BodyMD, p.Audience, p.UpdatedAt, p.UpdatedAt,
		p.ID, p.Lang, p.Title, p.Category, p.BodyMD, p.Audience)
	if err != nil {
		return false, fmt.Errorf("refresh documentation page: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count refreshed documentation pages: %w", err)
	}

	return affected > 0, nil
}

// SetDocumentationPageEnabled updates one page's enabled state or returns
// sql.ErrNoRows. It leaves updated_at alone: see RefreshSystemDocumentationPage.
func (s *Store) SetDocumentationPageEnabled(ctx context.Context, id, lang string, enabled bool) error {
	return execUpdateOne(ctx, s.db,
		`UPDATE documentation_pages SET enabled = ? WHERE id = ? AND lang = ?`,
		[]any{enabled, id, lang},
	)
}

// DocumentationPageExists reports whether the ID/language row exists.
func (s *Store) DocumentationPageExists(ctx context.Context, id, lang string) (bool, error) {
	return rowExists(ctx, s.db, "documentation page exists",
		`SELECT COUNT(*) FROM documentation_pages WHERE id = ? AND lang = ?`, id, lang)
}

// ReorderDocumentationPages stores a complete page order atomically or returns
// ErrDocumentationOrderMismatch. It leaves updated_at alone: see
// RefreshSystemDocumentationPage.
func (s *Store) ReorderDocumentationPages(ctx context.Context, ids []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin reorder documentation pages: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT id FROM documentation_pages`)
	if err != nil {
		return fmt.Errorf("query documentation page ids: %w", err)
	}
	defer func() { _ = rows.Close() }()

	existing := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("scan documentation page id: %w", err)
		}
		existing[id] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate documentation page ids: %w", err)
	}
	_ = rows.Close()

	if len(ids) != len(existing) {
		return ErrDocumentationOrderMismatch
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !existing[id] || seen[id] {
			return ErrDocumentationOrderMismatch
		}
		seen[id] = true
	}

	for i, id := range ids {
		if _, err := tx.ExecContext(ctx,
			`UPDATE documentation_pages SET sort_order = ? WHERE id = ?`, i, id); err != nil {
			return fmt.Errorf("update documentation page order: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit reorder documentation pages: %w", err)
	}

	return nil
}
