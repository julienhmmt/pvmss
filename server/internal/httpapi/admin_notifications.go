package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/notify"
	"pvmss/server/internal/store"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxWebhookURLLength    = 2048
	minWebhookSecretLength = 16
	maxWebhookSecretLength = 256
	maxWebhookNameLength   = 64
	recentDeliveriesLimit  = 10
)

// AdminNotifications serves the outgoing webhook and email settings. The URL and the
// signing secret are write-only: only the host is ever returned.
type AdminNotifications struct {
	auth   *Auth
	store  *store.Store
	sender notify.WebhookSender
	log    *slog.Logger
}

// NewAdminNotifications creates the webhook settings handlers.
func NewAdminNotifications(auth *Auth, st *store.Store, sender notify.WebhookSender, log *slog.Logger) *AdminNotifications {
	return &AdminNotifications{auth: auth, store: st, sender: sender, log: log}
}

func registerAdminNotificationRoutes(mux routeRegistrar, adminProtect adminRouteProtect, h *AdminNotifications) {
	mux.Handle("GET /api/v1/admin/notifications/smtp", adminProtect(http.HandlerFunc(h.ServeSMTP)))
	mux.Handle("PUT /api/v1/admin/notifications/smtp", adminProtect(http.HandlerFunc(h.ServeSMTPUpdate)))
	mux.Handle("POST /api/v1/admin/notifications/smtp/test", adminProtect(http.HandlerFunc(h.ServeSMTPTest)))
	mux.Handle("GET /api/v1/admin/notifications/webhooks", adminProtect(http.HandlerFunc(h.ServeWebhooks)))
	mux.Handle("POST /api/v1/admin/notifications/webhooks", adminProtect(http.HandlerFunc(h.ServeWebhookCreate)))
	mux.Handle("PUT /api/v1/admin/notifications/webhooks/{id}", adminProtect(http.HandlerFunc(h.ServeWebhookUpdate)))
	mux.Handle("DELETE /api/v1/admin/notifications/webhooks/{id}", adminProtect(http.HandlerFunc(h.ServeWebhookDelete)))
	mux.Handle("POST /api/v1/admin/notifications/webhooks/{id}/test", adminProtect(http.HandlerFunc(h.ServeWebhookTest)))
}

type deliveryDTO struct {
	Webhook   string `json:"webhook"`
	Event     string `json:"event"`
	Status    string `json:"status"`
	Attempts  int    `json:"attempts"`
	CreatedAt string `json:"createdAt"`
	Error     string `json:"error"`
}

type webhookDTO struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	Format       string   `json:"format"`
	Host         string   `json:"host"`
	HasSecret    bool     `json:"hasSecret"`
	AllowPrivate bool     `json:"allowPrivate"`
	Events       []string `json:"events"`
}

type webhooksDTO struct {
	Webhooks        []webhookDTO  `json:"webhooks"`
	Max             int           `json:"max"`
	AvailableEvents []string      `json:"availableEvents"`
	Deliveries      []deliveryDTO `json:"deliveries"`
}

type webhookRequest struct {
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	Format       string   `json:"format"`
	URL          string   `json:"url"`
	Secret       string   `json:"secret"`
	AllowPrivate bool     `json:"allowPrivate"`
	Events       []string `json:"events"`
}

type webhookTestDTO struct {
	Delivered bool   `json:"delivered"`
	Error     string `json:"error"`
}

// ServeWebhooks handles GET /api/v1/admin/notifications/webhooks.
func (h *AdminNotifications) ServeWebhooks(w http.ResponseWriter, r *http.Request) {
	h.writeWebhooks(w, r, http.StatusOK)
}

func (h *AdminNotifications) writeWebhooks(w http.ResponseWriter, r *http.Request, status int) {
	webhooks, err := h.store.Webhooks(r.Context())
	if err != nil {
		writeInternalError(w, "read webhook settings failed", err)
		return
	}

	rows, err := h.store.RecentDeliveries(r.Context(), recentDeliveriesLimit)
	if err != nil {
		writeInternalError(w, "list notification deliveries failed", err)
		return
	}

	items := make([]webhookDTO, 0, len(webhooks))
	for _, webhook := range webhooks {
		items = append(items, webhookDTO{
			ID: webhook.ID, Name: webhook.Name, Enabled: webhook.Enabled, Format: webhook.Format, Host: webhook.Host,
			HasSecret: webhook.HasSecret, AllowPrivate: webhook.AllowPrivate, Events: append([]string{}, webhook.Events...),
		})
	}

	deliveries := make([]deliveryDTO, 0, len(rows))
	for _, row := range rows {
		deliveries = append(deliveries, deliveryDTO{
			Webhook: row.WebhookName, Event: row.Event, Status: row.Status, Attempts: row.Attempts,
			CreatedAt: row.CreatedAt.Format(time.RFC3339), Error: row.Error,
		})
	}

	writeJSON(w, status, webhooksDTO{
		Webhooks: items, Max: store.MaxWebhooks, AvailableEvents: store.NotificationEvents(), Deliveries: deliveries,
	})
}

// ServeWebhookCreate handles POST /api/v1/admin/notifications/webhooks.
func (h *AdminNotifications) ServeWebhookCreate(w http.ResponseWriter, r *http.Request) {
	h.saveWebhook(w, r, store.Webhook{})
}

// ServeWebhookUpdate handles PUT /api/v1/admin/notifications/webhooks/{id}. An
// empty url or secret keeps the stored one.
func (h *AdminNotifications) ServeWebhookUpdate(w http.ResponseWriter, r *http.Request) {
	before, ok := h.pathWebhook(w, r)
	if ok {
		h.saveWebhook(w, r, before)
	}
}

// pathWebhook reads the webhook named by the path, or answers the request.
func (h *AdminNotifications) pathWebhook(w http.ResponseWriter, r *http.Request) (store.Webhook, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)

	webhook := store.Webhook{}
	if err == nil {
		webhook, err = h.store.Webhook(r.Context(), id)
	} else {
		err = store.ErrNoWebhook
	}

	if errors.Is(err, store.ErrNoWebhook) {
		writeAPIError(w, http.StatusNotFound, "webhook_not_found", "this webhook does not exist")
		return store.Webhook{}, false
	}

	if err != nil {
		writeInternalError(w, "read webhook settings failed", err)
		return store.Webhook{}, false
	}

	return webhook, true
}

// saveWebhook creates a webhook when before has no ID, otherwise replaces it.
func (h *AdminNotifications) saveWebhook(w http.ResponseWriter, r *http.Request, before store.Webhook) {
	var req webhookRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}

	req.URL = strings.TrimSpace(req.URL)
	req.Name = strings.TrimSpace(req.Name)

	if code, message := h.validateWebhook(r.Context(), req, before); code != "" {
		writeAPIError(w, http.StatusBadRequest, code, message)
		return
	}

	id, err := h.store.SaveWebhook(r.Context(), store.WebhookUpdate{
		ID: before.ID, Name: req.Name, Enabled: req.Enabled, Format: req.Format, URL: req.URL, Secret: req.Secret,
		AllowPrivate: req.AllowPrivate, Events: req.Events,
	})
	if errors.Is(err, store.ErrWebhookLimit) {
		writeAPIError(w, http.StatusConflict, "webhook_limit", "no more than 10 webhooks can be configured")
		return
	}

	if err != nil {
		writeInternalError(w, "save webhook settings failed", err)
		return
	}

	action, summary, status := "admin.webhook.update", "outgoing webhook updated", http.StatusOK
	if before.ID == 0 {
		action, summary, status = "admin.webhook.create", "outgoing webhook created", http.StatusCreated
	}

	// The audit trail says that the URL or the secret changed, never its value.
	h.auth.recordAdminAction(r, h.store, action, "webhook", strconv.FormatInt(id, 10), summary, []any{
		store.AuditChange("name", before.Name, req.Name),
		store.AuditChange("enabled", before.Enabled, req.Enabled),
		store.AuditChange("format", before.Format, req.Format),
		store.AuditChange("allowPrivate", before.AllowPrivate, req.AllowPrivate),
		store.AuditChange("events", strings.Join(before.Events, ","), strings.Join(req.Events, ",")),
		store.AuditChange("urlReplaced", false, req.URL != ""),
		store.AuditChange("secretReplaced", false, req.Secret != ""),
	})

	h.writeWebhooks(w, r, status)
}

// ServeWebhookDelete handles DELETE /api/v1/admin/notifications/webhooks/{id}.
func (h *AdminNotifications) ServeWebhookDelete(w http.ResponseWriter, r *http.Request) {
	webhook, ok := h.pathWebhook(w, r)
	if !ok {
		return
	}

	if err := h.store.DeleteWebhook(r.Context(), webhook.ID); err != nil {
		writeInternalError(w, "delete webhook failed", err)
		return
	}

	h.auth.recordAdminAction(r, h.store, "admin.webhook.delete", "webhook", strconv.FormatInt(webhook.ID, 10), "outgoing webhook deleted", []any{
		store.AuditChange("name", webhook.Name, ""),
	})

	h.writeWebhooks(w, r, http.StatusOK)
}

// validateWebhook returns an error code and message, or two empty strings.
func (h *AdminNotifications) validateWebhook(ctx context.Context, req webhookRequest, before store.Webhook) (code, message string) {
	if req.Name == "" || utf8.RuneCountInString(req.Name) > maxWebhookNameLength {
		return "webhook_name_required", "a name of 1 to 64 characters is required"
	}

	if !notify.ValidFormat(req.Format) {
		return "invalid_request", "format must be one of " + strings.Join(notify.Formats(), ", ")
	}

	known := store.NotificationEvents()
	for i, event := range req.Events {
		if !slices.Contains(known, event) || slices.Contains(req.Events[:i], event) {
			return "invalid_request", "unknown or repeated event"
		}
	}

	if req.Secret != "" && (len(req.Secret) < minWebhookSecretLength || len(req.Secret) > maxWebhookSecretLength) {
		return "webhook_secret_length", "the signing secret must be 16 to 256 characters long"
	}

	if code, message := h.validateDestination(ctx, req, before); code != "" || !req.Enabled {
		return code, message
	}

	return missingSetting(req, before)
}

// missingSetting names what an enabled webhook still lacks.
func missingSetting(req webhookRequest, before store.Webhook) (code, message string) {
	switch {
	case req.URL == "" && before.Host == "":
		return "webhook_url_required", "a webhook url is required"
	case len(req.Events) == 0:
		return "webhook_events_required", "select at least one event"
	case req.Format == notify.FormatJSON && req.Secret == "" && !before.HasSecret:
		return "webhook_secret_required", "a signing secret is required for the JSON format"
	}

	return "", ""
}

// validateDestination checks the new URL, or the stored one when the private
// network option is being turned off under it.
func (h *AdminNotifications) validateDestination(ctx context.Context, req webhookRequest, before store.Webhook) (code, message string) {
	raw := req.URL

	if raw == "" && before.Host != "" && before.AllowPrivate && !req.AllowPrivate {
		// An unreadable URL is not a reason to refuse: it has to be replaced.
		if target, err := h.store.WebhookTarget(ctx, before.ID); err == nil {
			raw = target.URL
		}
	}

	if raw == "" {
		return "", ""
	}

	if len(raw) > maxWebhookURLLength {
		return "invalid_webhook_url", "the webhook url is too long"
	}

	switch err := notify.ValidateURL(raw, req.AllowPrivate); {
	case errors.Is(err, notify.ErrBlockedAddress):
		return "webhook_address_blocked", "this webhook address is not allowed"
	case err != nil:
		return "invalid_webhook_url", "the webhook url is not valid"
	}

	return "", ""
}

// ServeWebhookTest handles POST /api/v1/admin/notifications/webhooks/{id}/test: one
// attempt with the stored settings, on or off. The receiver's answer is
// reduced to a code, so the button cannot read an internal service.
func (h *AdminNotifications) ServeWebhookTest(w http.ResponseWriter, r *http.Request) {
	webhook, ok := h.pathWebhook(w, r)
	if !ok {
		return
	}

	target, err := h.store.WebhookTarget(r.Context(), webhook.ID)
	if errors.Is(err, store.ErrNoWebhook) {
		writeAPIError(w, http.StatusBadRequest, "webhook_url_required", "a webhook url is required")
		return
	}

	if err != nil {
		writeInternalError(w, "read webhook settings failed", err)
		return
	}

	result := webhookTestDTO{Delivered: true}

	err = h.sender.Send(r.Context(), target, store.Delivery{EventID: "test", Event: store.EventTest, CreatedAt: time.Now()})
	if err != nil {
		result = webhookTestDTO{Error: "connection_failed"}

		if failure, ok := errors.AsType[*notify.SendError](err); ok {
			result.Error = failure.Code
		}

		logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "webhook test failed",
			"component", "notify", "event", "webhook_test_failed", "reason", result.Error)
	}

	h.auth.recordAdminAction(r, h.store, "admin.webhook.test", "webhook", strconv.FormatInt(webhook.ID, 10), "outgoing webhook tested", []any{
		store.AuditChange("delivered", false, result.Delivered),
	})

	writeJSON(w, http.StatusOK, result)
}

// ServeSMTP returns the relay settings without its password.
func (h *AdminNotifications) ServeSMTP(w http.ResponseWriter, r *http.Request) {
	c, _, err := h.store.SMTP(r.Context())
	if err != nil {
		writeInternalError(w, "read smtp settings failed", err)
		return
	}

	writeJSON(w, http.StatusOK, c)
}

// ServeSMTPUpdate validates and saves the relay configuration.
func (h *AdminNotifications) ServeSMTPUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		store.SMTP
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &req); err != nil || !notify.ValidSMTP(req.SMTP) || len(req.Password) > 1024 || strings.ContainsRune(req.Password, 0) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid smtp settings")
		return
	}

	before, _, err := h.store.SMTP(r.Context())
	if err != nil {
		writeInternalError(w, "read smtp settings failed", err)
		return
	}

	keep := before.HasPassword && before.Host == req.Host && before.Port == req.Port && before.Username == req.Username
	if (req.Username == "") != (req.Password == "" && !keep) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "provide both smtp username and password")
		return
	}

	if err := h.store.SaveSMTP(r.Context(), req.SMTP, req.Password); err != nil {
		writeInternalError(w, "save smtp settings failed", err)
		return
	}

	h.auth.recordAdminAction(r, h.store, "admin.smtp.update", "smtp", "", "smtp settings updated", []any{
		store.AuditChange("enabled", before.Enabled, req.Enabled),
		store.AuditChange("passwordReplaced", false, req.Password != ""),
	})
	h.ServeSMTP(w, r)
}

// ServeSMTPTest sends a test to the saved administrator address.
func (h *AdminNotifications) ServeSMTPTest(w http.ResponseWriter, r *http.Request) {
	c, password, err := h.store.SMTP(r.Context())
	if err != nil {
		writeInternalError(w, "read smtp settings failed", err)
		return
	}

	err = notify.SendSMTP(r.Context(), c, password, c.Admin, store.Delivery{Event: store.EventTest})

	result := webhookTestDTO{Delivered: err == nil}
	if err != nil {
		result.Error = "connection_failed"
		if failure, ok := errors.AsType[*notify.SendError](err); ok {
			result.Error = failure.Code
		}

		logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "smtp test failed", "component", "notify", "reason", result.Error)
	}

	h.auth.recordAdminAction(r, h.store, "admin.smtp.test", "smtp", "", "smtp tested", []any{store.AuditChange("delivered", false, result.Delivered)})
	writeJSON(w, http.StatusOK, result)
}
