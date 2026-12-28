package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// LeaseGraceAfterMaintenance delays lease deletions once a maintenance ends:
// blocked users could not renew a lease that expired meanwhile.
const LeaseGraceAfterMaintenance = 24 * time.Hour

// Announcement is one admin-authored banner. With BlocksAccess it also puts
// the instance in maintenance mode while it is active.
type Announcement struct {
	ID       int64
	Message  string
	Severity string
	// StartsAt and EndsAt bound the display; zero leaves that side open.
	StartsAt     time.Time
	EndsAt       time.Time
	Enabled      bool
	ShowOnLogin  bool
	Dismissible  bool
	BlocksAccess bool
	UpdatedBy    string
	UpdatedAt    time.Time
}

// ActiveAt reports whether the announcement applies at now. The end is exclusive.
func (a Announcement) ActiveAt(now time.Time) bool {
	return a.Enabled && !now.Before(a.StartsAt) && (a.EndsAt.IsZero() || now.Before(a.EndsAt))
}

// Maintenance is the maintenance mode at one instant.
type Maintenance struct {
	Active  bool
	Message string
	// EndsAt is the expected end; zero when none was given.
	EndsAt time.Time
}

const announcementColumns = `id, message, severity, starts_at, ends_at, enabled, show_on_login, dismissible, blocks_access, updated_by, updated_at`

// ListAnnouncements returns every announcement, newest first.
func (s *Store) ListAnnouncements(ctx context.Context) ([]Announcement, error) {
	return s.queryAnnouncements(ctx, "")
}

// Announcement returns one announcement, or sql.ErrNoRows.
func (s *Store) Announcement(ctx context.Context, id int64) (Announcement, error) {
	return scanAnnouncement(s.db.QueryRowContext(ctx, `SELECT `+announcementColumns+` FROM announcements WHERE id = ?`, id))
}

// CreateAnnouncement inserts row and returns it with its id and update time.
func (s *Store) CreateAnnouncement(ctx context.Context, row Announcement) (Announcement, error) {
	row.UpdatedAt = time.Now().UTC().Truncate(time.Second)

	result, err := s.db.ExecContext(ctx,
		`INSERT INTO announcements (message, severity, starts_at, ends_at, enabled, show_on_login, dismissible, blocks_access, updated_by, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		row.Message, row.Severity, optionalTime(row.StartsAt), optionalTime(row.EndsAt), row.Enabled, row.ShowOnLogin, row.Dismissible, row.BlocksAccess, row.UpdatedBy, optionalTime(row.UpdatedAt))
	if err != nil {
		return Announcement{}, fmt.Errorf("insert announcement: %w", err)
	}

	row.ID, err = result.LastInsertId()
	if err != nil {
		return Announcement{}, fmt.Errorf("read announcement id: %w", err)
	}

	return row, nil
}

// UpdateAnnouncement replaces the announcement row.ID. It returns the row
// before and after the change, or sql.ErrNoRows.
func (s *Store) UpdateAnnouncement(ctx context.Context, row Announcement) (before, after Announcement, err error) {
	row.UpdatedAt = time.Now().UTC().Truncate(time.Second)

	before, err = s.changeAnnouncement(ctx, row.ID, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`UPDATE announcements SET message = ?, severity = ?, starts_at = ?, ends_at = ?, enabled = ?, show_on_login = ?, dismissible = ?, blocks_access = ?, updated_by = ?, updated_at = ?
			 WHERE id = ?`,
			row.Message, row.Severity, optionalTime(row.StartsAt), optionalTime(row.EndsAt), row.Enabled, row.ShowOnLogin, row.Dismissible, row.BlocksAccess, row.UpdatedBy, optionalTime(row.UpdatedAt), row.ID)

		return err
	})

	return before, row, err
}

// DeleteAnnouncement removes the announcement and returns it, or sql.ErrNoRows.
func (s *Store) DeleteAnnouncement(ctx context.Context, id int64) (Announcement, error) {
	return s.changeAnnouncement(ctx, id, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM announcements WHERE id = ?`, id)

		return err
	})
}

// changeAnnouncement applies change to one announcement. The time it last
// blocked access is recorded in the same transaction, because the change may
// erase it and the lease grace period counts from there.
func (s *Store) changeAnnouncement(ctx context.Context, id int64, change func(*sql.Tx) error) (Announcement, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Announcement{}, fmt.Errorf("begin announcement change: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	before, err := scanAnnouncement(tx.QueryRowContext(ctx, `SELECT `+announcementColumns+` FROM announcements WHERE id = ?`, id))
	if err != nil {
		return Announcement{}, err
	}

	if blocked := lastBlocked(before, time.Now()); !blocked.IsZero() {
		// RFC 3339 UTC strings sort in time order.
		if _, err := tx.ExecContext(ctx, `UPDATE maintenance_state SET last_blocked_at = MAX(last_blocked_at, ?) WHERE id = 1`, optionalTime(blocked)); err != nil {
			return Announcement{}, fmt.Errorf("record maintenance end: %w", err)
		}
	}

	if err := change(tx); err != nil {
		return Announcement{}, fmt.Errorf("change announcement: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return Announcement{}, fmt.Errorf("commit announcement change: %w", err)
	}

	return before, nil
}

// lastBlocked is the latest instant up to now at which row blocked access, or
// zero if it never did.
func lastBlocked(row Announcement, now time.Time) time.Time {
	switch {
	case !row.Enabled || !row.BlocksAccess || now.Before(row.StartsAt):
		return time.Time{}
	case !row.EndsAt.IsZero() && row.EndsAt.Before(now):
		return row.EndsAt
	default:
		return now
	}
}

// MaintenanceAt derives the maintenance mode from the stored announcements, so
// it survives a restart. When several block access at once, the one that ends
// last is reported.
func (s *Store) MaintenanceAt(ctx context.Context, now time.Time) (Maintenance, error) {
	rows, err := s.blockingAnnouncements(ctx)
	if err != nil {
		return Maintenance{}, err
	}

	var current Maintenance

	for _, row := range rows {
		if !row.ActiveAt(now) {
			continue
		}

		endsLater := !current.EndsAt.IsZero() && (row.EndsAt.IsZero() || row.EndsAt.After(current.EndsAt))
		if !current.Active || endsLater {
			current = Maintenance{Active: true, Message: row.Message, EndsAt: row.EndsAt}
		}
	}

	return current, nil
}

// LeaseDeletionsPausedAt reports whether expired leases must wait: during a
// maintenance and for LeaseGraceAfterMaintenance after its end.
func (s *Store) LeaseDeletionsPausedAt(ctx context.Context, now time.Time) (bool, error) {
	rows, err := s.blockingAnnouncements(ctx)
	if err != nil {
		return false, err
	}

	var stamp string
	if err := s.db.QueryRowContext(ctx, `SELECT last_blocked_at FROM maintenance_state WHERE id = 1`).Scan(&stamp); err != nil {
		return false, fmt.Errorf("read maintenance end: %w", err)
	}

	latest, err := parseStoredTime(stamp)
	if err != nil {
		return false, err
	}

	for _, row := range rows {
		if blocked := lastBlocked(row, now); blocked.After(latest) {
			latest = blocked
		}
	}

	return !latest.IsZero() && now.Before(latest.Add(LeaseGraceAfterMaintenance)), nil
}

// EndBlockedSessions signs out everyone a running maintenance blocks and
// returns how many sessions it removed. It does nothing outside a maintenance.
func (s *Store) EndBlockedSessions(ctx context.Context, now time.Time) (int64, error) {
	current, err := s.MaintenanceAt(ctx, now)
	if err != nil || !current.Active {
		return 0, err
	}

	result, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE is_admin = 0`)
	if err != nil {
		return 0, fmt.Errorf("end blocked sessions: %w", err)
	}

	return result.RowsAffected()
}

func (s *Store) blockingAnnouncements(ctx context.Context) ([]Announcement, error) {
	return s.queryAnnouncements(ctx, `WHERE enabled = 1 AND blocks_access = 1`)
}

// queryAnnouncements lists announcements, newest first. where is a constant clause.
func (s *Store) queryAnnouncements(ctx context.Context, where string) ([]Announcement, error) {
	//nolint:gosec // where is one of the constants above, never input
	rows, err := s.db.QueryContext(ctx, `SELECT `+announcementColumns+` FROM announcements `+where+` ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("query announcements: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []Announcement

	for rows.Next() {
		row, err := scanAnnouncement(rows)
		if err != nil {
			return nil, err
		}

		out = append(out, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate announcements: %w", err)
	}

	return out, nil
}

func scanAnnouncement(scanner interface{ Scan(dest ...any) error }) (Announcement, error) {
	var (
		row                      Announcement
		startsAt, endsAt, update string
	)

	err := scanner.Scan(&row.ID, &row.Message, &row.Severity, &startsAt, &endsAt, &row.Enabled, &row.ShowOnLogin, &row.Dismissible, &row.BlocksAccess, &row.UpdatedBy, &update)
	if err != nil {
		return Announcement{}, fmt.Errorf("scan announcement: %w", err)
	}

	var startErr, endErr, updateErr error

	row.StartsAt, startErr = parseStoredTime(startsAt)
	row.EndsAt, endErr = parseStoredTime(endsAt)
	row.UpdatedAt, updateErr = parseStoredTime(update)

	return row, errors.Join(startErr, endErr, updateErr)
}

// optionalTime stores a time as RFC 3339 UTC, and a zero time as "".
func optionalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}

	return t.UTC().Format(time.RFC3339)
}

func parseStoredTime(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}

	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse stored time: %w", err)
	}

	return t, nil
}
