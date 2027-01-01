package store_test

import (
	"bytes"
	"context"
	"errors"
	"pvmss/server/internal/store"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	hookURL    = "https://hooks.example.test/services/T0KEN"
	hookSecret = "0123456789abcdef-signing"
	hookCreate = "quota_request.created:1"
)

const testWebhookName = "ops"

func notificationStore(t *testing.T) *store.Store {
	t.Helper()

	db := openTestDB(t)
	db.SetMaxOpenConns(1)

	if err := store.InitializeSchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	st, err := store.NewFromDBWithSecret(db, strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}

	return st
}

func enableWebhook(t *testing.T, st *store.Store, events ...string) {
	t.Helper()

	if len(events) == 0 {
		events = store.NotificationEvents()
	}

	// The first call creates webhook 1, later ones replace it.
	var id int64
	if _, err := st.Webhook(t.Context(), 1); err == nil {
		id = 1
	}

	_, err := st.SaveWebhook(t.Context(), store.WebhookUpdate{ID: id, Name: testWebhookName, Enabled: true, Format: testStoreLogFormat, URL: hookURL, Secret: hookSecret, Events: events})
	if err != nil {
		t.Fatal(err)
	}
}

func recent(t *testing.T, st *store.Store) []store.Delivery {
	t.Helper()

	rows, err := st.RecentDeliveries(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}

	return rows
}

func fileQuotaRequest(t *testing.T, st *store.Store) store.QuotaRequest {
	t.Helper()

	err := st.CreateQuotaRequest(t.Context(), store.QuotaRequest{
		Requester: testAuditActor, Cluster: "c1", Pool: "p1", CurrentQuota: 2, RequestedQuota: 5, Reason: "lab",
	})
	if err != nil {
		t.Fatal(err)
	}

	row, err := st.PendingQuotaRequest(t.Context(), testAuditActor, "c1", "p1")
	if err != nil {
		t.Fatal(err)
	}

	return row
}

// Off by default: a fresh or upgraded database queues nothing.
func TestNotifications_OffByDefault(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	fileQuotaRequest(t, st)

	webhook, err := st.Webhook(t.Context(), 1)
	if !errors.Is(err, store.ErrNoWebhook) {
		t.Fatalf("webhook = %+v, err = %v", webhook, err)
	}

	if rows := recent(t, st); len(rows) != 0 {
		t.Fatalf("queued %d notifications while off", len(rows))
	}
}

func TestWebhook_SecretsEncryptedAndKept(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	enableWebhook(t, st)

	var url, secret []byte
	if err := st.DB().QueryRowContext(t.Context(), `SELECT url_ciphertext, secret_ciphertext FROM notification_webhook`).Scan(&url, &secret); err != nil {
		t.Fatal(err)
	}

	if bytes.Contains(url, []byte("hooks.example")) || bytes.Contains(secret, []byte("signing")) {
		t.Fatal("webhook secrets stored in clear")
	}

	// Empty URL and secret keep the stored ones.
	if _, err := st.SaveWebhook(t.Context(), store.WebhookUpdate{ID: 1, Name: testWebhookName, Enabled: true, Format: "slack", Events: []string{store.EventClusterUnreachable}}); err != nil {
		t.Fatal(err)
	}

	target, err := st.WebhookTarget(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}

	if target.URL != hookURL || target.Secret != hookSecret || target.Format != "slack" {
		t.Fatal("stored url or secret not kept")
	}

	webhook, err := st.Webhook(t.Context(), 1)
	if err != nil || webhook.Host != "hooks.example.test" || !webhook.HasSecret {
		t.Fatalf("webhook = %+v, err = %v", webhook, err)
	}
}

func TestQuotaEvents_QueuedOnce(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	enableWebhook(t, st)

	row := fileQuotaRequest(t, st)
	if err := st.DecideQuotaRequest(t.Context(), row.ID, store.QuotaRequestDenied, "root", "no room"); err != nil {
		t.Fatal(err)
	}

	// A lost decision race changes nothing, so it must queue nothing.
	if err := st.DecideQuotaRequest(t.Context(), row.ID, store.QuotaRequestDenied, "root", ""); err == nil {
		t.Fatal("second decision accepted")
	}

	rows := recent(t, st)
	if len(rows) != 2 || rows[0].Event != store.EventQuotaDecided || rows[1].Event != store.EventQuotaRequested {
		t.Fatalf("deliveries = %+v", rows)
	}

	claimed, ok, err := st.ClaimDelivery(t.Context(), time.Now())
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}

	if claimed.Data.User != testAuditActor || claimed.Data.RequestedQuota == nil || *claimed.Data.RequestedQuota != 5 {
		t.Fatalf("data = %+v", claimed.Data)
	}
}

func TestQuotaApproval_QueuesWithPolicy(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	enableWebhook(t, st, store.EventQuotaDecided)
	row := fileQuotaRequest(t, st)

	next := store.PoolQuotaOverride{Cluster: "c1", Pool: "p1", MaxVMs: 4, UpdatedBy: "root"}
	if err := st.DecideQuotaRequestWithPolicy(t.Context(), row.ID, store.QuotaRequestApproved, "root", "", nil, next); err != nil {
		t.Fatal(err)
	}

	claimed, ok, err := st.ClaimDelivery(t.Context(), time.Now())
	if err != nil || !ok || claimed.Data.Status != store.QuotaRequestApproved || claimed.Data.GrantedQuota == nil || *claimed.Data.GrantedQuota != 4 {
		t.Fatalf("claimed = %+v, ok = %v, err = %v", claimed, ok, err)
	}

	if len(recent(t, st)) != 1 {
		t.Fatal("an unselected event was queued")
	}
}

// A broken outbox must never fail the user's action.
func TestQuotaRequest_SurvivesOutboxFailure(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	enableWebhook(t, st)

	if _, err := st.DB().ExecContext(t.Context(), `DROP TABLE notification_outbox`); err != nil {
		t.Fatal(err)
	}

	row := fileQuotaRequest(t, st)
	if err := st.DecideQuotaRequest(t.Context(), row.ID, store.QuotaRequestDenied, "root", ""); err != nil {
		t.Fatal(err)
	}
}

func TestOutbox_DeduplicatesByKey(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	enableWebhook(t, st)

	for range 3 {
		st.EnqueueNotification(t.Context(), store.Notification{Key: "snapshot:1", Event: store.EventSnapshotFailed})
	}

	if got := len(recent(t, st)); got != 1 {
		t.Fatalf("queued %d, want 1", got)
	}
}

func TestOutbox_ClaimRetryAndFinish(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	enableWebhook(t, st)
	st.EnqueueNotification(t.Context(), store.Notification{Key: hookCreate, Event: store.EventQuotaRequested})

	now := time.Now()

	first, ok, err := st.ClaimDelivery(t.Context(), now)
	if err != nil || !ok || first.Attempts != 1 {
		t.Fatalf("first claim = %+v %v %v", first, ok, err)
	}

	if _, again, _ := st.ClaimDelivery(t.Context(), now); again {
		t.Fatal("a claimed delivery was claimed twice")
	}

	if err := st.RetryDelivery(t.Context(), first.ID, "timeout", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	if _, early, _ := st.ClaimDelivery(t.Context(), now); early {
		t.Fatal("retried before its time")
	}

	second, ok, err := st.ClaimDelivery(t.Context(), now.Add(2*time.Minute))
	if err != nil || !ok || second.Attempts != 2 || second.EventID != first.EventID {
		t.Fatalf("second claim = %+v %v %v", second, ok, err)
	}

	if err := st.FinishDelivery(t.Context(), second.ID, ""); err != nil {
		t.Fatal(err)
	}

	if rows := recent(t, st); rows[0].Status != store.DeliverySent {
		t.Fatalf("status = %q", rows[0].Status)
	}
}

// A delivery in flight at a crash may have arrived: it is not sent again.
func TestOutbox_InterruptedIsNotResent(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	enableWebhook(t, st)
	st.EnqueueNotification(t.Context(), store.Notification{Key: hookCreate, Event: store.EventQuotaRequested})

	if _, ok, err := st.ClaimDelivery(t.Context(), time.Now()); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}

	if err := st.FailInterruptedDeliveries(t.Context()); err != nil {
		t.Fatal(err)
	}

	if _, ok, _ := st.ClaimDelivery(t.Context(), time.Now().Add(time.Hour)); ok {
		t.Fatal("interrupted delivery sent again")
	}

	if rows := recent(t, st); rows[0].Status != store.DeliveryFailed || rows[0].Error != "interrupted" {
		t.Fatalf("row = %+v", rows[0])
	}
}

func TestOutbox_StaleAndDisabled(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	enableWebhook(t, st)
	st.EnqueueNotification(t.Context(), store.Notification{Key: "old", Event: store.EventQuotaRequested})

	if _, ok, _ := st.ClaimDelivery(t.Context(), time.Now().Add(25*time.Hour)); ok {
		t.Fatal("a day-old notification was sent")
	}

	st.EnqueueNotification(t.Context(), store.Notification{Key: "new", Event: store.EventQuotaRequested})

	if _, err := st.SaveWebhook(t.Context(), store.WebhookUpdate{ID: 1, Name: testWebhookName, Format: testStoreLogFormat, Events: store.NotificationEvents()}); err != nil {
		t.Fatal(err)
	}

	enableWebhook(t, st)

	if _, ok, _ := st.ClaimDelivery(t.Context(), time.Now()); ok {
		t.Fatal("turning the webhook off must drop what was waiting")
	}
}

func TestOutbox_Prune(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	enableWebhook(t, st)
	st.EnqueueNotification(t.Context(), store.Notification{Key: hookCreate, Event: store.EventQuotaRequested})

	if err := st.PruneDeliveries(t.Context(), time.Now().Add(-time.Hour)); err != nil || len(recent(t, st)) != 1 {
		t.Fatalf("recent row pruned, err = %v", err)
	}

	if err := st.PruneDeliveries(t.Context(), time.Now().Add(time.Hour)); err != nil || len(recent(t, st)) != 0 {
		t.Fatalf("old row kept, err = %v", err)
	}
}

func TestClusterIncident_OnePerOutage(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	ctx := context.Background()
	since := time.Now()

	// While nobody listens the outage is not recorded, so enabling the
	// webhook during an outage still reports it.
	if err := st.OpenClusterIncident(ctx, "c1", since); err != nil {
		t.Fatal(err)
	}

	enableWebhook(t, st)

	for range 2 {
		if err := st.OpenClusterIncident(ctx, "c1", since); err != nil {
			t.Fatal(err)
		}
	}

	if got := len(recent(t, st)); got != 1 {
		t.Fatalf("queued %d, want 1", got)
	}

	// Still down: the incident stays open.
	if err := st.CloseClusterIncidents(ctx, []string{"c1"}); err != nil {
		t.Fatal(err)
	}

	if err := st.OpenClusterIncident(ctx, "c1", since.Add(time.Minute)); err != nil || len(recent(t, st)) != 1 {
		t.Fatalf("outage reported twice, err = %v", err)
	}

	if err := st.CloseClusterIncidents(ctx, nil); err != nil {
		t.Fatal(err)
	}

	if err := st.OpenClusterIncident(ctx, "c1", since.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	if got := len(recent(t, st)); got != 2 {
		t.Fatalf("queued %d after a second outage, want 2", got)
	}
}

func TestWebhook_UnreadableSecret(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	enableWebhook(t, st)

	other, err := store.NewFromDBWithSecret(st.DB(), strings.Repeat("z", 32))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := other.WebhookTarget(t.Context(), 1); err == nil {
		t.Fatal("decrypted with another key")
	}

	if webhook, err := other.Webhook(t.Context(), 1); err != nil {
		t.Fatalf("settings must stay readable: %+v %v", webhook, err)
	}
}

func TestNotificationEvents_IsACopy(t *testing.T) {
	t.Parallel()

	events := store.NotificationEvents()
	events[0] = "changed"

	if slices.Contains(store.NotificationEvents(), "changed") {
		t.Fatal("shared slice")
	}
}

func TestWebhookTarget_Unset(t *testing.T) {
	t.Parallel()

	if _, err := notificationStore(t).WebhookTarget(t.Context(), 1); !errors.Is(err, store.ErrNoWebhook) {
		t.Fatalf("err = %v", err)
	}
}

// Turning the webhook off while a request is in flight must also stop its
// retries, and an outage still going on is reported once it is back on.
func TestOutbox_DisabledDuringAttempt(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	enableWebhook(t, st)

	since := time.Now()
	if err := st.OpenClusterIncident(t.Context(), "c1", since); err != nil {
		t.Fatal(err)
	}

	claimed, ok, err := st.ClaimDelivery(t.Context(), time.Now())
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}

	if _, err := st.SaveWebhook(t.Context(), store.WebhookUpdate{ID: 1, Name: testWebhookName, Format: testStoreLogFormat}); err != nil {
		t.Fatal(err)
	}

	if err := st.RetryDelivery(t.Context(), claimed.ID, "timeout", time.Now()); err != nil {
		t.Fatal(err)
	}

	enableWebhook(t, st)

	if _, ok, _ := st.ClaimDelivery(t.Context(), time.Now().Add(time.Hour)); ok {
		t.Fatal("retried after the webhook was turned off")
	}

	if err := st.OpenClusterIncident(t.Context(), "c1", since.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	if _, ok, _ := st.ClaimDelivery(t.Context(), time.Now().Add(time.Hour)); !ok {
		t.Fatal("ongoing outage not reported after turning the webhook on again")
	}
}

func TestSMTPQueue(t *testing.T) {
	t.Parallel()
	st := notificationStore(t)
	ctx := t.Context()
	n := store.Notification{Key: "one", Event: store.EventQuotaRequested}
	st.EnqueueNotification(ctx, n)

	if _, ok, err := st.ClaimDelivery(ctx, time.Now()); ok || err != nil {
		t.Fatal("unexpected default delivery", err)
	}

	enableWebhook(t, st)

	if err := st.SaveSMTP(ctx, store.SMTP{Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}

	st.EnqueueNotification(ctx, n)
	st.EnqueueNotification(ctx, n)

	if _, err := st.SaveWebhook(ctx, store.WebhookUpdate{ID: 1, Name: "off", Format: "json"}); err != nil {
		t.Fatal(err)
	}

	d, ok, err := st.ClaimDelivery(ctx, time.Now())
	if err != nil || !ok || d.Channel != "smtp" {
		t.Fatal("missing SMTP delivery", err)
	}

	if _, ok, err := st.ClaimDelivery(ctx, time.Now()); ok || err != nil {
		t.Fatal("duplicate delivery", err)
	}
}

func TestEmailPreferences(t *testing.T) {
	t.Parallel()
	st := notificationStore(t)

	ctx := t.Context()
	if err := st.RegisterManagedPool(ctx, "one", testPool); err != nil {
		t.Fatal(err)
	}

	data := store.NotificationData{Cluster: "one", Pool: testPool, User: "alice@pve"}

	prefs := store.EmailPreferences{Address: "personal@example.org"}
	if err := st.SaveEmailPreferences(ctx, data, prefs); err != nil {
		t.Fatal(err)
	}

	for _, event := range []string{store.EventQuotaDecided, store.EventSnapshotFailed, store.EventLeaseExpiring, store.EventLeaseExpired} {
		d := store.Delivery{Event: event, Data: data}
		if event != store.EventQuotaDecided {
			d.Data.User = ""
		}

		recipient, err := st.EmailRecipient(ctx, d)

		lease := event == store.EventLeaseExpiring || event == store.EventLeaseExpired
		if err != nil || recipient.Muted == lease || recipient.Address != prefs.Address {
			t.Fatalf("incorrect routing for %s: %v", event, err)
		}
	}

	checkEmailIsolation(t, st, data)

	if err := st.UnregisterManagedPool(ctx, "one", testPool); err != nil {
		t.Fatal(err)
	}

	if got, err := st.EmailPreferences(ctx, data); err != nil || got.Address != "" {
		t.Fatal("stale preferences", err)
	}
}

func checkEmailIsolation(t *testing.T, st *store.Store, data store.NotificationData) {
	t.Helper()

	ctx := t.Context()
	for _, other := range []store.NotificationData{{Cluster: "two", Pool: testPool, User: data.User}, {Cluster: "one", Pool: testPool, User: "other@pve"}} {
		got, err := st.EmailPreferences(ctx, other)
		if err != nil || got.Address != "" || !got.Quota || !got.Snapshot {
			t.Fatal("preferences leaked across identities", err)
		}
	}
}

func TestWebhooks_LimitFanOutAndDeletion(t *testing.T) {
	t.Parallel()

	st := notificationStore(t)
	create := func(enabled bool, events ...string) (int64, error) {
		return st.SaveWebhook(t.Context(), store.WebhookUpdate{Name: "hook", Enabled: enabled, Format: "slack", URL: hookURL, Events: events})
	}

	for i := range store.MaxWebhooks {
		// Two subscribe to the event, one of the others is off.
		event := store.EventLeaseExpired
		if i < 3 {
			event = store.EventSnapshotFailed
		}

		if _, err := create(i != 2, event); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := create(true); !errors.Is(err, store.ErrWebhookLimit) {
		t.Fatalf("eleventh webhook: %v", err)
	}

	st.EnqueueNotification(t.Context(), store.Notification{Key: "k", Event: store.EventSnapshotFailed})
	st.EnqueueNotification(t.Context(), store.Notification{Key: "k", Event: store.EventSnapshotFailed})

	if rows := recent(t, st); len(rows) != 2 || rows[0].WebhookID == rows[1].WebhookID || rows[0].WebhookName != "hook" {
		t.Fatalf("rows = %+v", rows)
	}

	if err := st.DeleteWebhook(t.Context(), 1); err != nil {
		t.Fatal(err)
	}

	if rows := recent(t, st); len(rows) != 1 || rows[0].WebhookID != 2 {
		t.Fatalf("after deletion = %+v", rows)
	}

	if err := st.DeleteWebhook(t.Context(), 1); !errors.Is(err, store.ErrNoWebhook) {
		t.Fatalf("second deletion: %v", err)
	}
}
