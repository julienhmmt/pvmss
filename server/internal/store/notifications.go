package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Notification event names, part of the webhook contract.
const (
	EventQuotaRequested     = "quota_request.created"
	EventQuotaDecided       = "quota_request.decided"
	EventSnapshotFailed     = "snapshot.failed"
	EventClusterUnreachable = "cluster.unreachable"
	EventLeaseExpiring      = "lease.expiring"
	EventLeaseExpired       = "lease.expired"
	// EventTest is sent by the settings page only and is never queued.
	EventTest = "test"
)

// notificationEvents are the events an administrator can select. Add an event
// here once something queues it with EnqueueNotification.
var notificationEvents = []string{
	EventQuotaRequested, EventQuotaDecided, EventSnapshotFailed, EventClusterUnreachable, EventLeaseExpiring, EventLeaseExpired,
}

// NotificationEvents returns a copy of the selectable events.
func NotificationEvents() []string { return slices.Clone(notificationEvents) }

// Delivery statuses. "sending" is written before the request leaves, so a
// crash cannot send the same notification twice.
const (
	DeliveryPending = "pending"
	DeliverySending = "sending"
	DeliverySent    = "sent"
	DeliveryFailed  = "failed"
)

// maxNotificationAge drops notifications too old to be useful, such as those
// in a database file restored from a backup.
const maxNotificationAge = 24 * time.Hour

// ErrNoWebhook reports that no webhook URL is stored.
var ErrNoWebhook = errors.New("no webhook configured")

// notificationTables hold the outgoing webhook (one row), its queue, and the
// cluster outages already reported.
const notificationTables = `
CREATE TABLE notification_webhook (
	id                INTEGER PRIMARY KEY CHECK (id = 1),
	enabled           INTEGER NOT NULL DEFAULT 0,
	format            TEXT NOT NULL DEFAULT 'json',
	-- The URL is a secret too: chat tools put their token in it.
	url_ciphertext    BLOB,
	url_host          TEXT NOT NULL DEFAULT '',
	secret_ciphertext BLOB,
	allow_private     INTEGER NOT NULL DEFAULT 0,
	events            TEXT NOT NULL DEFAULT ''
);
INSERT INTO notification_webhook (id) VALUES (1);
CREATE TABLE notification_outbox (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	dedupe_key      TEXT NOT NULL UNIQUE,
	event_id        TEXT NOT NULL,
	event           TEXT NOT NULL,
	data            TEXT NOT NULL,
	status          TEXT NOT NULL DEFAULT 'pending',
	attempts        INTEGER NOT NULL DEFAULT 0,
	next_attempt_at INTEGER NOT NULL,
	created_at      INTEGER NOT NULL,
	last_error      TEXT NOT NULL DEFAULT '',
	channel         TEXT NOT NULL DEFAULT 'webhook'
);
CREATE INDEX notification_outbox_due ON notification_outbox (status, next_attempt_at);
CREATE TABLE cluster_incidents (
	cluster TEXT PRIMARY KEY,
	since   TEXT NOT NULL
);
`

// NotificationData is what an event says. Unused fields are left out of the
// JSON; it never holds a secret.
type NotificationData struct {
	Cluster        string `json:"cluster,omitempty"`
	Pool           string `json:"pool,omitempty"`
	VMID           int    `json:"vmid,omitempty"`
	VMName         string `json:"vmName,omitempty"`
	User           string `json:"user,omitempty"`
	RequestID      int64  `json:"requestId,omitempty"`
	CurrentQuota   *int   `json:"currentQuota,omitempty"`
	RequestedQuota *int   `json:"requestedQuota,omitempty"`
	GrantedQuota   *int   `json:"grantedQuota,omitempty"`
	Status         string `json:"status,omitempty"`
	Reason         string `json:"reason,omitempty"`
	DecidedBy      string `json:"decidedBy,omitempty"`
	Comment        string `json:"comment,omitempty"`
	Failure        string `json:"failure,omitempty"`
	Since          string `json:"since,omitempty"`
	ExpiresAt      string `json:"expiresAt,omitempty"`
	Action         string `json:"action,omitempty"`
	DeletesAt      string `json:"deletesAt,omitempty"`
}

// Notification is one event to send. Key identifies the occurrence: a key
// already queued or sent is ignored.
type Notification struct {
	Key   string
	Event string
	Data  NotificationData
}

// Webhook is the stored configuration without its secrets.
type Webhook struct {
	Enabled      bool
	Format       string
	Host         string
	HasURL       bool
	HasSecret    bool
	AllowPrivate bool
	Events       []string
}

// WebhookUpdate replaces the configuration. An empty URL or Secret keeps the
// stored one.
type WebhookUpdate struct {
	Enabled      bool
	Format       string
	URL          string
	Secret       string
	AllowPrivate bool
	Events       []string
}

// WebhookTarget is the decrypted destination. It never leaves the server.
type WebhookTarget struct {
	Format       string
	URL          string
	Secret       string
	AllowPrivate bool
}

// Delivery is one queued notification. Error is a short code, never a URL or
// a response body.
type Delivery struct {
	Channel   string
	ID        int64
	EventID   string
	Event     string
	Data      NotificationData
	Status    string
	Attempts  int
	CreatedAt time.Time
	Error     string
}

// Webhook returns the configuration. It decrypts nothing, so it stays
// readable after the session secret changed.
func (s *Store) Webhook(ctx context.Context) (Webhook, error) {
	var (
		webhook Webhook
		events  string
	)

	err := s.db.QueryRowContext(ctx, `SELECT enabled, format, url_host, COALESCE(length(url_ciphertext), 0) > 0,
		COALESCE(length(secret_ciphertext), 0) > 0, allow_private, events FROM notification_webhook WHERE id = 1`,
	).Scan(&webhook.Enabled, &webhook.Format, &webhook.Host, &webhook.HasURL, &webhook.HasSecret, &webhook.AllowPrivate, &events)
	if err != nil {
		return Webhook{}, fmt.Errorf("read webhook: %w", err)
	}

	if events != "" {
		webhook.Events = strings.Split(events, ",")
	}

	return webhook, nil
}

// WebhookTarget returns the decrypted destination, or ErrNoWebhook.
func (s *Store) WebhookTarget(ctx context.Context) (WebhookTarget, error) {
	var (
		target      WebhookTarget
		url, secret []byte
	)

	err := s.db.QueryRowContext(ctx,
		`SELECT format, url_ciphertext, secret_ciphertext, allow_private FROM notification_webhook WHERE id = 1`,
	).Scan(&target.Format, &url, &secret, &target.AllowPrivate)
	if err != nil {
		return WebhookTarget{}, fmt.Errorf("read webhook target: %w", err)
	}

	if len(url) == 0 {
		return WebhookTarget{}, ErrNoWebhook
	}

	if target.URL, err = s.decryptToken(url); err != nil {
		return WebhookTarget{}, fmt.Errorf("decrypt webhook url: %w", err)
	}

	if target.Secret, err = s.decryptToken(secret); err != nil {
		return WebhookTarget{}, fmt.Errorf("decrypt webhook secret: %w", err)
	}

	return target, nil
}

// SaveWebhook stores a validated configuration. Turning the webhook off drops
// what was still waiting, so turning it on again sends no backlog.
func (s *Store) SaveWebhook(ctx context.Context, update WebhookUpdate) error {
	var (
		urlCipher, secretCipher []byte
		host                    string
		err                     error
	)

	if update.URL != "" {
		parsed, parseErr := url.Parse(update.URL)
		if parseErr != nil {
			return errors.New("invalid webhook url") // parseErr quotes the URL
		}

		host = parsed.Host

		if urlCipher, err = s.encryptToken(update.URL); err != nil {
			return fmt.Errorf("encrypt webhook url: %w", err)
		}
	}

	if update.Secret != "" {
		if secretCipher, err = s.encryptToken(update.Secret); err != nil {
			return fmt.Errorf("encrypt webhook secret: %w", err)
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin webhook update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `UPDATE notification_webhook SET enabled = ?, format = ?, allow_private = ?, events = ?,
		url_ciphertext = COALESCE(?, url_ciphertext), url_host = CASE WHEN ? = '' THEN url_host ELSE ? END,
		secret_ciphertext = COALESCE(?, secret_ciphertext) WHERE id = 1`,
		update.Enabled, update.Format, update.AllowPrivate, strings.Join(update.Events, ","),
		nullableBlob(urlCipher), host, host, nullableBlob(secretCipher)); err != nil {
		return fmt.Errorf("update webhook: %w", err)
	}

	if !update.Enabled {
		if _, err := tx.ExecContext(ctx, `DELETE FROM notification_outbox WHERE channel='webhook' AND status = ?`, DeliveryPending); err != nil {
			return fmt.Errorf("drop waiting notifications: %w", err)
		}

		// An outage still going on is reported when the webhook comes back.
		if _, err := tx.ExecContext(ctx, `DELETE FROM cluster_incidents WHERE NOT EXISTS(SELECT 1 FROM notification_smtp WHERE enabled=1)`); err != nil {
			return fmt.Errorf("drop reported outages: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit webhook update: %w", err)
	}

	return nil
}

// nullableBlob binds an absent value as NULL rather than an empty blob.
func nullableBlob(value []byte) any {
	if len(value) == 0 {
		return nil
	}

	return value
}

type dbRunner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// EnqueueNotification queues one delivery for each subscribed channel.
// A failure is logged, never returned: the caller's work comes first.
func (s *Store) EnqueueNotification(ctx context.Context, n Notification) {
	s.enqueue(ctx, s.db, n)
}

// enqueue is EnqueueNotification inside the caller's transaction, so an event
// is queued if and only if the change it reports is committed.
func (s *Store) enqueue(ctx context.Context, db dbRunner, n Notification) {
	if err := insertNotification(ctx, db, n); err != nil {
		s.log().ErrorContext(ctx, "notification not queued", "component", "notify", "event", "notification_queue_failed",
			"notification", n.Event, "error", err)
	}
}

func insertNotification(ctx context.Context, db dbRunner, n Notification) error {
	wanted, err := subscribed(ctx, db, n.Event)
	if err != nil || !wanted {
		return err
	}

	data, err := json.Marshal(n.Data)
	if err != nil {
		return fmt.Errorf("encode notification: %w", err)
	}

	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return fmt.Errorf("generate notification id: %w", err)
	}

	now := time.Now().UnixMilli()

	if _, err := db.ExecContext(ctx, `INSERT INTO notification_outbox (channel, dedupe_key, event_id, event, data, next_attempt_at, created_at)
  SELECT channel, prefix || ?, ?, ?, ?, ?, ? FROM (
   SELECT 'webhook' AS channel, '' AS prefix FROM notification_webhook
   WHERE enabled = 1 AND instr(',' || events || ',', ',' || ? || ',') > 0
   UNION ALL SELECT 'smtp', 'smtp:' FROM notification_smtp WHERE enabled = 1
  ) WHERE true ON CONFLICT (dedupe_key) DO NOTHING`,
		n.Key, hex.EncodeToString(id), n.Event, string(data), now, now, n.Event); err != nil {
		return fmt.Errorf("insert notification: %w", err)
	}

	return nil
}

func subscribed(ctx context.Context, db dbRunner, event string) (bool, error) {
	var wanted bool

	err := db.QueryRowContext(ctx,
		`SELECT (SELECT enabled FROM notification_smtp) OR EXISTS(SELECT 1 FROM notification_webhook WHERE enabled = 1 AND instr(',' || events || ',', ',' || ? || ',') > 0)`,
		event).Scan(&wanted)
	if err != nil {
		return false, fmt.Errorf("read notification subscriptions: %w", err)
	}

	return wanted, nil
}

// ClaimDelivery marks the oldest due notification as being sent and returns
// it. ok is false when nothing is due. Notifications past maxNotificationAge
// are given up first.
func (s *Store) ClaimDelivery(ctx context.Context, now time.Time) (delivery Delivery, ok bool, err error) {
	if err := execWrite(ctx, s.db, `UPDATE notification_outbox SET status = ?, last_error = 'expired' WHERE status = ? AND created_at < ?`,
		[]any{DeliveryFailed, DeliveryPending, now.Add(-maxNotificationAge).UnixMilli()}); err != nil {
		return Delivery{}, false, err
	}

	row := s.db.QueryRowContext(ctx, `UPDATE notification_outbox SET status = ?, attempts = attempts + 1
		WHERE id = (SELECT id FROM notification_outbox WHERE status = ? AND next_attempt_at <= ? ORDER BY next_attempt_at, id LIMIT 1)
		RETURNING `+deliveryColumns, DeliverySending, DeliveryPending, now.UnixMilli())

	delivery, err = scanDelivery(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Delivery{}, false, nil
	}

	return delivery, err == nil, err
}

// RetryDelivery puts a claimed notification back in the queue until at. It is
// given up instead when the channel was turned off during the attempt.
func (s *Store) RetryDelivery(ctx context.Context, id int64, code string, at time.Time) error {
	return execWrite(ctx, s.db, `UPDATE notification_outbox SET last_error = ?, next_attempt_at = ?,
		status = CASE WHEN (CASE channel WHEN 'smtp' THEN (SELECT enabled FROM notification_smtp) ELSE (SELECT enabled FROM notification_webhook) END) THEN ? ELSE ? END WHERE id = ?`,
		[]any{code, at.UnixMilli(), DeliveryPending, DeliveryFailed, id})
}

// FinishDelivery closes a claimed notification: sent when code is empty,
// otherwise given up with that error code.
func (s *Store) FinishDelivery(ctx context.Context, id int64, code string) error {
	status := DeliverySent
	if code != "" {
		status = DeliveryFailed
	}

	return execWrite(ctx, s.db, `UPDATE notification_outbox SET status = ?, last_error = ? WHERE id = ?`, []any{status, code, id})
}

// FailInterruptedDeliveries gives up what a stopped process was sending. The
// receiver may have it already, and a duplicate is worse than a listed failure.
func (s *Store) FailInterruptedDeliveries(ctx context.Context) error {
	return execWrite(ctx, s.db, `UPDATE notification_outbox SET status = ?, last_error = 'interrupted' WHERE status = ?`,
		[]any{DeliveryFailed, DeliverySending})
}

// PruneDeliveries deletes notifications created before the given time.
func (s *Store) PruneDeliveries(ctx context.Context, before time.Time) error {
	return execWrite(ctx, s.db, `DELETE FROM notification_outbox WHERE created_at < ? AND status <> ?`,
		[]any{before.UnixMilli(), DeliverySending})
}

// RecentDeliveries returns the latest webhook deliveries, newest first.
func (s *Store) RecentDeliveries(ctx context.Context, limit int) ([]Delivery, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+deliveryColumns+` FROM notification_outbox WHERE channel='webhook' ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list deliveries: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Delivery

	for rows.Next() {
		delivery, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}

		out = append(out, delivery)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deliveries: %w", err)
	}

	return out, nil
}

const deliveryColumns = `channel, id, event_id, event, data, status, attempts, created_at, last_error`

func scanDelivery(row interface{ Scan(dest ...any) error }) (Delivery, error) {
	var (
		delivery Delivery
		data     string
		created  int64
	)

	if err := row.Scan(&delivery.Channel, &delivery.ID, &delivery.EventID, &delivery.Event, &data, &delivery.Status, &delivery.Attempts, &created, &delivery.Error); err != nil {
		return Delivery{}, fmt.Errorf("scan delivery: %w", err)
	}

	if err := json.Unmarshal([]byte(data), &delivery.Data); err != nil {
		return Delivery{}, fmt.Errorf("decode delivery: %w", err)
	}

	delivery.CreatedAt = time.UnixMilli(created).UTC()

	return delivery, nil
}

// OpenClusterIncident reports an outage once. The incident is stored with the
// notification, so a restart during the outage does not report it again. It is
// not stored while the event is not selected.
func (s *Store) OpenClusterIncident(ctx context.Context, cluster string, since time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin cluster incident: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	wanted, err := subscribed(ctx, tx, EventClusterUnreachable)
	if err != nil || !wanted {
		return err
	}

	at := since.UTC().Format(time.RFC3339)

	result, err := tx.ExecContext(ctx, `INSERT INTO cluster_incidents (cluster, since) VALUES (?, ?) ON CONFLICT DO NOTHING`, cluster, at)
	if err != nil {
		return fmt.Errorf("insert cluster incident: %w", err)
	}

	if opened, err := result.RowsAffected(); err != nil || opened == 0 {
		return err
	}

	if err := insertNotification(ctx, tx, Notification{
		Key: EventClusterUnreachable + ":" + cluster + ":" + at, Event: EventClusterUnreachable,
		Data: NotificationData{Cluster: cluster, Since: at},
	}); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit cluster incident: %w", err)
	}

	return nil
}

// CloseClusterIncidents forgets every outage except those of the clusters
// still down, so a recovered or removed cluster is reported again next time.
func (s *Store) CloseClusterIncidents(ctx context.Context, down []string) error {
	names, err := json.Marshal(append([]string{}, down...))
	if err != nil {
		return fmt.Errorf("encode cluster names: %w", err)
	}

	return execWrite(ctx, s.db, `DELETE FROM cluster_incidents WHERE cluster NOT IN (SELECT value FROM json_each(?))`, []any{string(names)})
}
