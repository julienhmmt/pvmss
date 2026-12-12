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

// DocumentationPagesAll returns every documentation page row (including
// disabled ones), ordered by sort_order then title - the admin list's data
// source.
//
//nolint:dupl // intentionally parallel to DocumentationPagesEnabled (same shape, different filter)
func (s *Store) DocumentationPagesAll(ctx context.Context) ([]DocumentationPageRow, error) {
	return queryCatalog(ctx, s.db, "documentation pages all",
		`SELECT id, lang, title, category, body_md, audience, enabled, is_system, sort_order, created_at, updated_at
		 FROM documentation_pages ORDER BY sort_order, title`,
		nil,
		func(rows *sql.Rows) (DocumentationPageRow, error) {
			var p DocumentationPageRow
			return p, rows.Scan(&p.ID, &p.Lang, &p.Title, &p.Category, &p.BodyMD,
				&p.Audience, &p.Enabled, &p.IsSystem, &p.SortOrder, &p.CreatedAt, &p.UpdatedAt)
		},
	)
}

// DocumentationPagesEnabled returns only enabled documentation page rows,
// ordered by sort_order then title - the public reader's data source.
//
//nolint:dupl // intentionally parallel to DocumentationPagesAll (same shape, different filter)
func (s *Store) DocumentationPagesEnabled(ctx context.Context) ([]DocumentationPageRow, error) {
	return queryCatalog(ctx, s.db, "documentation pages enabled",
		`SELECT id, lang, title, category, body_md, audience, enabled, is_system, sort_order, created_at, updated_at
		 FROM documentation_pages WHERE enabled = 1 ORDER BY sort_order, title`,
		nil,
		func(rows *sql.Rows) (DocumentationPageRow, error) {
			var p DocumentationPageRow
			return p, rows.Scan(&p.ID, &p.Lang, &p.Title, &p.Category, &p.BodyMD,
				&p.Audience, &p.Enabled, &p.IsSystem, &p.SortOrder, &p.CreatedAt, &p.UpdatedAt)
		},
	)
}

// GetDocumentationPage returns one row by ID and language or sql.ErrNoRows.
func (s *Store) GetDocumentationPage(ctx context.Context, id, lang string) (DocumentationPageRow, error) {
	var p DocumentationPageRow
	err := s.db.QueryRowContext(ctx,
		`SELECT id, lang, title, category, body_md, audience, enabled, is_system, sort_order, created_at, updated_at
		 FROM documentation_pages WHERE id = ? AND lang = ?`,
		id, lang,
	).Scan(&p.ID, &p.Lang, &p.Title, &p.Category, &p.BodyMD,
		&p.Audience, &p.Enabled, &p.IsSystem, &p.SortOrder, &p.CreatedAt, &p.UpdatedAt)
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
	return execUpdateOne(ctx, s.db,
		`UPDATE documentation_pages SET title = ?, category = ?, body_md = ?, audience = ?, enabled = ?, sort_order = ?, updated_at = ?
		 WHERE id = ? AND lang = ? AND is_system = 0`,
		[]any{u.Title, u.Category, u.BodyMD, u.Audience, u.Enabled, u.SortOrder, u.UpdatedAt, u.ID, u.Lang},
	)
}

// UpdateSystemDocumentationPage updates mutable fields of a built-in page or returns sql.ErrNoRows.
func (s *Store) UpdateSystemDocumentationPage(ctx context.Context, u DocumentationPageUpdate) error {
	return execUpdateOne(ctx, s.db,
		`UPDATE documentation_pages SET title = ?, category = ?, body_md = ?, audience = ?, enabled = ?, sort_order = ?, updated_at = ?
		 WHERE id = ? AND lang = ? AND is_system = 1`,
		[]any{u.Title, u.Category, u.BodyMD, u.Audience, u.Enabled, u.SortOrder, u.UpdatedAt, u.ID, u.Lang},
	)
}

// DeleteDocumentationPage removes a non-system page or returns sql.ErrNoRows, guarding system pages at storage level.
func (s *Store) DeleteDocumentationPage(ctx context.Context, id, lang string) error {
	return execUpdateOne(ctx, s.db,
		`DELETE FROM documentation_pages WHERE id = ? AND lang = ? AND is_system = 0`,
		[]any{id, lang},
	)
}

// SetDocumentationPageEnabled updates one page's enabled state or returns sql.ErrNoRows.
func (s *Store) SetDocumentationPageEnabled(ctx context.Context, id, lang string, enabled bool, updatedAt string) error {
	return execUpdateOne(ctx, s.db,
		`UPDATE documentation_pages SET enabled = ?, updated_at = ? WHERE id = ? AND lang = ?`,
		[]any{enabled, updatedAt, id, lang},
	)
}

// DocumentationPageExists reports whether the ID/language row exists.
func (s *Store) DocumentationPageExists(ctx context.Context, id, lang string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM documentation_pages WHERE id = ? AND lang = ?`,
		id, lang).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("query documentation page exists: %w", err)
	}

	return count > 0, nil
}

// ReorderDocumentationPages stores a complete page order atomically or returns ErrDocumentationOrderMismatch.
func (s *Store) ReorderDocumentationPages(ctx context.Context, ids []string, updatedAt string) error {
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
			`UPDATE documentation_pages SET sort_order = ?, updated_at = ? WHERE id = ?`, i, updatedAt, id); err != nil {
			return fmt.Errorf("update documentation page order: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit reorder documentation pages: %w", err)
	}

	return nil
}
