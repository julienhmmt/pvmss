package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Quota request statuses. A request leaves "pending" exactly once.
const (
	QuotaRequestPending  = "pending"
	QuotaRequestApproved = "approved"
	QuotaRequestDenied   = "denied"
)

// QuotaRequest is one quota_requests row: a user's ask for a higher VM cap
// on their own pool. CurrentQuota is the snapshot taken when it was filed.
type QuotaRequest struct {
	ID             int64
	Requester      string
	Cluster        string
	Pool           string
	CurrentQuota   int
	RequestedQuota int
	Reason         string
	Status         string
	DecidedBy      string
	DecidedAt      string
	CreatedAt      string
	// GrantedQuota is the allowance an approval set; 0 while pending or denied.
	GrantedQuota int
	AdminComment string
}

const quotaRequestColumns = `id, requester, cluster, pool, current_quota, requested_quota,
	reason, status, COALESCE(decided_by, ''), COALESCE(decided_at, ''), created_at,
	COALESCE(granted_quota, CASE status WHEN 'approved' THEN requested_quota ELSE 0 END), admin_comment`

// CreateQuotaRequest files a pending request. It returns ErrDuplicate when the
// requester already has a pending request for the same cluster and pool.
func (s *Store) CreateQuotaRequest(ctx context.Context, row QuotaRequest) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin quota request transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx,
		`INSERT INTO quota_requests
			(requester, cluster, pool, current_quota, requested_quota, reason, status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		row.Requester, row.Cluster, row.Pool, row.CurrentQuota, row.RequestedQuota,
		row.Reason, QuotaRequestPending, time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("insert quota request: %w", err)
	}

	if inserted, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("count inserted quota requests: %w", err)
	} else if inserted == 0 {
		return ErrDuplicate
	}

	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("read quota request id: %w", err)
	}

	s.enqueueQuota(ctx, tx, EventQuotaRequested, id)

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit quota request: %w", err)
	}

	return nil
}

// enqueueQuota queues a quota event from the row as the transaction sees it.
func (s *Store) enqueueQuota(ctx context.Context, tx *sql.Tx, event string, id int64) {
	row, err := scanQuotaRequestRow(tx.QueryRowContext(ctx, `SELECT `+quotaRequestColumns+` FROM quota_requests WHERE id = ?`, id))
	if err != nil {
		s.log().ErrorContext(ctx, "notification not queued", "component", "notify", "event", "notification_queue_failed",
			"notification", event, "error", err)

		return
	}

	data := NotificationData{
		Cluster: row.Cluster, Pool: row.Pool, User: row.Requester, RequestID: row.ID,
		CurrentQuota: &row.CurrentQuota, RequestedQuota: &row.RequestedQuota, Status: row.Status,
		Reason: row.Reason, DecidedBy: row.DecidedBy, Comment: row.AdminComment,
	}

	if row.Status == QuotaRequestApproved {
		data.GrantedQuota = &row.GrantedQuota
	}

	s.enqueue(ctx, tx, Notification{Key: fmt.Sprintf("%s:%d", event, id), Event: event, Data: data})
}

// PendingQuotaRequest returns the requester's open request on the pool, or
// sql.ErrNoRows when there is none.
func (s *Store) PendingQuotaRequest(ctx context.Context, requester, cluster, pool string) (QuotaRequest, error) {
	return s.scanQuotaRequest(s.db.QueryRowContext(ctx,
		`SELECT `+quotaRequestColumns+` FROM quota_requests
		 WHERE requester = ? AND cluster = ? AND pool = ? AND status = ?`,
		requester, cluster, pool, QuotaRequestPending))
}

// LatestQuotaRequest returns the requester's most recent request on the pool
// whatever its status, or sql.ErrNoRows when they never asked.
func (s *Store) LatestQuotaRequest(ctx context.Context, requester, cluster, pool string) (QuotaRequest, error) {
	return s.scanQuotaRequest(s.db.QueryRowContext(ctx,
		`SELECT `+quotaRequestColumns+` FROM quota_requests
		 WHERE requester = ? AND cluster = ? AND pool = ? ORDER BY id DESC LIMIT 1`,
		requester, cluster, pool))
}

// QuotaRequestByID returns one request, or sql.ErrNoRows.
func (s *Store) QuotaRequestByID(ctx context.Context, id int64) (QuotaRequest, error) {
	return s.scanQuotaRequest(s.db.QueryRowContext(ctx,
		`SELECT `+quotaRequestColumns+` FROM quota_requests WHERE id = ?`, id))
}

// ListQuotaRequests returns requests with the given status, oldest first. An
// empty status returns every request.
func (s *Store) ListQuotaRequests(ctx context.Context, status string) ([]QuotaRequest, error) {
	query := `SELECT ` + quotaRequestColumns + ` FROM quota_requests`
	args := []any{}

	if status != "" {
		query += ` WHERE status = ?`

		args = append(args, status)
	}

	rows, err := s.db.QueryContext(ctx, query+` ORDER BY id`, args...)
	if err != nil {
		return nil, fmt.Errorf("query quota requests: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []QuotaRequest

	for rows.Next() {
		row, err := scanQuotaRequestRow(rows)
		if err != nil {
			return nil, err
		}

		out = append(out, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate quota requests: %w", err)
	}

	return out, nil
}

// DecideQuotaRequest moves a pending request to status (approved or denied).
// It returns sql.ErrNoRows when the request is missing or already decided, so
// a second admin deciding the same request cannot overwrite the first.
func (s *Store) DecideQuotaRequest(ctx context.Context, id int64, status, decidedBy, comment string) error {
	return s.decideQuotaRequest(ctx, id, quotaDecideArgs(id, status, decidedBy, nil, comment), nil)
}

// decideQuotaRequest commits the decision, its notification and whatever apply
// adds in one transaction.
func (s *Store) decideQuotaRequest(ctx context.Context, id int64, args []any, apply func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin quota decision transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, quotaDecideSQL, args...)
	if err != nil {
		return fmt.Errorf("exec quota decision: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count decided rows: %w", err)
	}

	if affected == 0 {
		return sql.ErrNoRows
	}

	if apply != nil {
		if err := apply(tx); err != nil {
			return err
		}
	}

	s.enqueueQuota(ctx, tx, EventQuotaDecided, id)

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit quota decision: %w", err)
	}

	return nil
}

const quotaDecideSQL = `UPDATE quota_requests SET status = ?, decided_by = ?, decided_at = ?,
	granted_quota = ?, admin_comment = ? WHERE id = ? AND status = ?`

func quotaDecideArgs(id int64, status, decidedBy string, granted *int, comment string) []any {
	return []any{status, decidedBy, time.Now().UTC().Format(time.RFC3339), granted, comment, id, QuotaRequestPending}
}

// DecideQuotaRequestWithPolicy decides a pending request and upserts the pool's
// quota override in one transaction. A lost decision race or a changed override
// rolls back both writes, so the request and the allowance can never disagree.
// expected is the override the write must still find (nil = none may exist).
func (s *Store) DecideQuotaRequestWithPolicy(ctx context.Context, id int64, status, decidedBy, comment string, expected *PoolQuotaOverride, next PoolQuotaOverride) error {
	return s.decideQuotaRequest(ctx, id, quotaDecideArgs(id, status, decidedBy, &next.MaxVMs, comment), func(tx *sql.Tx) error {
		return replacePoolQuotaOverride(ctx, tx, expected, next)
	})
}

func (s *Store) scanQuotaRequest(row *sql.Row) (QuotaRequest, error) {
	return scanQuotaRequestRow(row)
}

type quotaRequestScanner interface {
	Scan(dest ...any) error
}

func scanQuotaRequestRow(row quotaRequestScanner) (QuotaRequest, error) {
	var item QuotaRequest

	err := row.Scan(&item.ID, &item.Requester, &item.Cluster, &item.Pool, &item.CurrentQuota,
		&item.RequestedQuota, &item.Reason, &item.Status, &item.DecidedBy, &item.DecidedAt, &item.CreatedAt,
		&item.GrantedQuota, &item.AdminComment)
	if err != nil {
		return QuotaRequest{}, fmt.Errorf("scan quota request: %w", err)
	}

	return item, nil
}
