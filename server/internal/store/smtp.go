package store

import (
	"context"
	"fmt"
)

const smtpTables = `
ALTER TABLE notification_outbox ADD COLUMN channel TEXT NOT NULL DEFAULT 'webhook';
CREATE TABLE notification_smtp (
 id INTEGER PRIMARY KEY CHECK(id=1),
 enabled INTEGER NOT NULL DEFAULT 0,
 host TEXT NOT NULL DEFAULT '',
 port INTEGER NOT NULL DEFAULT 587,
 sender TEXT NOT NULL DEFAULT '',
 admin TEXT NOT NULL DEFAULT '',
 username TEXT NOT NULL DEFAULT '',
 password_ciphertext BLOB,
 allow_private INTEGER NOT NULL DEFAULT 0
);
INSERT INTO notification_smtp(id) VALUES(1);
`

// SMTP holds the public relay settings.
type SMTP struct {
	Enabled      bool   `json:"enabled"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	From         string `json:"from"`
	Admin        string `json:"admin"`
	Username     string `json:"username"`
	HasPassword  bool   `json:"hasPassword"`
	AllowPrivate bool   `json:"allowPrivate"`
}

// SMTP returns the relay settings and password separately.
func (s *Store) SMTP(ctx context.Context) (SMTP, string, error) {
	var (
		c         SMTP
		encrypted []byte
	)

	err := s.db.QueryRowContext(ctx, `SELECT enabled,host,port,sender,admin,username,password_ciphertext,allow_private FROM notification_smtp WHERE id=1`).Scan(&c.Enabled, &c.Host, &c.Port, &c.From, &c.Admin, &c.Username, &encrypted, &c.AllowPrivate)
	if err != nil {
		return SMTP{}, "", fmt.Errorf("read smtp settings: %w", err)
	}

	c.HasPassword = len(encrypted) > 0
	password, err := s.decryptToken(encrypted)

	return c, password, err
}

// SaveSMTP only retains credentials for the same server and identity.
func (s *Store) SaveSMTP(ctx context.Context, c SMTP, password string) error {
	var encrypted []byte

	if password != "" {
		var err error

		encrypted, err = s.encryptToken(password)
		if err != nil {
			return fmt.Errorf("encrypt smtp password: %w", err)
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin smtp update: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `UPDATE notification_smtp SET enabled=?,host=?,port=?,sender=?,admin=?,username=?,allow_private=?,
 password_ciphertext=COALESCE(?,CASE WHEN host=? AND port=? AND username=? THEN password_ciphertext END) WHERE id=1`, c.Enabled, c.Host, c.Port, c.From, c.Admin, c.Username, c.AllowPrivate, nullableBlob(encrypted), c.Host, c.Port, c.Username)
	if err != nil {
		return fmt.Errorf("update smtp: %w", err)
	}

	if !c.Enabled {
		if _, err = tx.ExecContext(ctx, `DELETE FROM notification_outbox WHERE channel='smtp' AND status='pending'`); err != nil {
			return fmt.Errorf("drop pending email: %w", err)
		}

		if _, err = tx.ExecContext(ctx, `DELETE FROM cluster_incidents WHERE NOT EXISTS(SELECT 1 FROM notification_webhook WHERE enabled=1 AND instr(','||events||',', ',cluster.unreachable,')>0)`); err != nil {
			return fmt.Errorf("reset incidents: %w", err)
		}
	}

	return tx.Commit()
}
