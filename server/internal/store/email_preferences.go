package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const emailPreferencesTable = `
CREATE TABLE email_preferences (
 cluster TEXT NOT NULL,
 pool TEXT NOT NULL,
 username TEXT NOT NULL,
 address TEXT NOT NULL,
 quota INTEGER NOT NULL,
 snapshot INTEGER NOT NULL,
 PRIMARY KEY(cluster, pool, username)
);
`

// EmailPreferences customize individual delivery. Lease notices are mandatory.
type EmailPreferences struct {
	Address  string `json:"address"`
	Quota    bool   `json:"quota"`
	Snapshot bool   `json:"snapshot"`
}

// EmailPreferences defaults to the Proxmox address and all notifications.
func (s *Store) EmailPreferences(ctx context.Context, who NotificationData) (EmailPreferences, error) {
	var p EmailPreferences

	err := s.db.QueryRowContext(ctx, `SELECT address,quota,snapshot FROM email_preferences
 WHERE cluster=? AND pool=? AND username=?`, who.Cluster, who.Pool, who.User).Scan(&p.Address, &p.Quota, &p.Snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return EmailPreferences{Quota: true, Snapshot: true}, nil
	}

	if err != nil {
		return EmailPreferences{}, fmt.Errorf("read email preferences: %w", err)
	}

	return p, nil
}

// SaveEmailPreferences updates only the signed-in user's settings.
func (s *Store) SaveEmailPreferences(ctx context.Context, who NotificationData, p EmailPreferences) error {
	return execWrite(ctx, s.db, `INSERT INTO email_preferences(cluster,pool,username,address,quota,snapshot)
 VALUES(?,?,?,?,?,?) ON CONFLICT(cluster,pool,username) DO UPDATE SET
 address=excluded.address,quota=excluded.quota,snapshot=excluded.snapshot`,
		[]any{who.Cluster, who.Pool, who.User, p.Address, p.Quota, p.Snapshot})
}

// EmailRecipient describes the account to look up if there is no override.
type EmailRecipient struct {
	Username string
	Address  string
	Muted    bool
}

// EmailRecipient resolves preferences at delivery time, including on retries.
func (s *Store) EmailRecipient(ctx context.Context, d Delivery) (EmailRecipient, error) {
	who := d.Data
	if who.User == "" {
		owner, found, err := s.ManagedPoolSSOUser(ctx, who.Cluster, who.Pool)
		if err != nil || !found {
			return EmailRecipient{}, err
		}

		who.User = owner
		if who.User == "" {
			who.User = who.Pool + "@pve"
		}
	}

	p, err := s.EmailPreferences(ctx, who)
	if err != nil {
		return EmailRecipient{}, err
	}

	return EmailRecipient{Username: who.User, Address: p.Address, Muted: (d.Event == EventQuotaDecided && !p.Quota) || (d.Event == EventSnapshotFailed && !p.Snapshot)}, nil
}

// SkipEmail retains the deduplication key without counting an opt-out as a failure.
func (s *Store) SkipEmail(ctx context.Context, id int64) error {
	return execWrite(ctx, s.db, `UPDATE notification_outbox SET status='skipped' WHERE id=? AND channel='smtp'`, []any{id})
}
