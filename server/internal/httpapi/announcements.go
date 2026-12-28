package httpapi

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxAnnouncementRunes = 500
	// maxAnnouncementBytes fits a full message of escaped 4-byte characters.
	maxAnnouncementBytes = 16 << 10
)

// Announcements serves the banner and maintenance state to every page, and
// their administration.
type Announcements struct {
	auth  *Auth
	store *store.Store
	log   *slog.Logger
}

// NewAnnouncements creates the announcement handlers.
func NewAnnouncements(authHandler *Auth, st *store.Store, log *slog.Logger) *Announcements {
	return &Announcements{auth: authHandler, store: st, log: log}
}

type announcementDTO struct {
	ID           int64      `json:"id"`
	Message      string     `json:"message"`
	Severity     string     `json:"severity"`
	StartsAt     *time.Time `json:"startsAt"`
	EndsAt       *time.Time `json:"endsAt"`
	Enabled      bool       `json:"enabled"`
	ShowOnLogin  bool       `json:"showOnLogin"`
	Dismissible  bool       `json:"dismissible"`
	BlocksAccess bool       `json:"blocksAccess"`
	// Active is the server's verdict, so the page needs no matching clock.
	Active    bool      `json:"active"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type announcementWrite struct {
	Message      string     `json:"message"`
	Severity     string     `json:"severity"`
	StartsAt     *time.Time `json:"startsAt"`
	EndsAt       *time.Time `json:"endsAt"`
	Enabled      bool       `json:"enabled"`
	ShowOnLogin  bool       `json:"showOnLogin"`
	Dismissible  bool       `json:"dismissible"`
	BlocksAccess bool       `json:"blocksAccess"`
}

// bannerDTO is what a page shows; it never names the author.
type bannerDTO struct {
	ID          int64     `json:"id"`
	Message     string    `json:"message"`
	Severity    string    `json:"severity"`
	Dismissible bool      `json:"dismissible"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type maintenanceDTO struct {
	Message string     `json:"message"`
	EndsAt  *time.Time `json:"endsAt"`
	// Overridden: PVMSS_MAINTENANCE_DISABLED lets everyone in. Only
	// administrators are told.
	Overridden bool `json:"overridden"`
}

type activeAnnouncementsDTO struct {
	Maintenance   *maintenanceDTO `json:"maintenance"`
	Announcements []bannerDTO     `json:"announcements"`
}

// ServeActive handles GET /api/v1/announcements: the running maintenance and
// the banners to show now. Anonymous visitors get the sign-in page ones only.
func (h *Announcements) ServeActive(w http.ResponseWriter, r *http.Request) {
	identity, authErr := h.auth.Principal(r)
	now := time.Now()

	rows, err := h.store.ListAnnouncements(r.Context())
	if err != nil {
		writeInternalError(w, "list announcements failed", err)
		return
	}

	current, err := h.store.MaintenanceAt(r.Context(), now)
	if err != nil {
		writeInternalError(w, "read maintenance state failed", err)
		return
	}

	result := activeAnnouncementsDTO{Announcements: []bannerDTO{}}

	overridden := h.auth.maintenanceDisabled
	if current.Active && (!overridden || identity.IsAdmin) {
		result.Maintenance = &maintenanceDTO{Message: current.Message, EndsAt: timePointer(current.EndsAt), Overridden: overridden}
	}

	for _, row := range rows {
		if row.BlocksAccess || !row.ActiveAt(now) || (authErr != nil && !row.ShowOnLogin) {
			continue
		}

		result.Announcements = append(result.Announcements, bannerDTO{ID: row.ID, Message: row.Message, Severity: row.Severity, Dismissible: row.Dismissible, UpdatedAt: row.UpdatedAt})
	}

	writeJSON(w, http.StatusOK, result)
}

// ServeList handles GET /api/v1/admin/announcements.
func (h *Announcements) ServeList(w http.ResponseWriter, r *http.Request) {
	rows, err := h.store.ListAnnouncements(r.Context())
	if err != nil {
		writeInternalError(w, "list announcements failed", err)
		return
	}

	now := time.Now()
	items := make([]announcementDTO, 0, len(rows))

	for _, row := range rows {
		items = append(items, announcementDTOFrom(row, now))
	}

	writeJSON(w, http.StatusOK, map[string]any{"announcements": items})
}

// ServeCreate handles POST /api/v1/admin/announcements.
func (h *Announcements) ServeCreate(w http.ResponseWriter, r *http.Request) {
	row, ok := h.decode(w, r)
	if !ok {
		return
	}

	created, err := h.store.CreateAnnouncement(r.Context(), row)
	if err != nil {
		writeInternalError(w, "create announcement failed", err)
		return
	}

	h.auth.recordAdminAction(r, h.store, "announcement.created", "announcement", strconv.FormatInt(created.ID, 10), announcementSummary("created", created), announcementChanges(store.Announcement{}, created))
	h.signOutBlocked(r)
	writeJSON(w, http.StatusCreated, announcementDTOFrom(created, time.Now()))
}

// ServeUpdate handles PUT /api/v1/admin/announcements/{id}.
func (h *Announcements) ServeUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := announcementID(w, r)
	if !ok {
		return
	}

	row, ok := h.decode(w, r)
	if !ok {
		return
	}

	row.ID = id

	before, after, err := h.store.UpdateAnnouncement(r.Context(), row)
	if err != nil {
		writeAnnouncementError(w, "update announcement failed", err)
		return
	}

	h.auth.recordAdminAction(r, h.store, "announcement.updated", "announcement", strconv.FormatInt(id, 10), announcementSummary("updated", after), announcementChanges(before, after))
	h.signOutBlocked(r)
	writeJSON(w, http.StatusOK, announcementDTOFrom(after, time.Now()))
}

// ServeDelete handles DELETE /api/v1/admin/announcements/{id}.
func (h *Announcements) ServeDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := announcementID(w, r)
	if !ok {
		return
	}

	before, err := h.store.DeleteAnnouncement(r.Context(), id)
	if err != nil {
		writeAnnouncementError(w, "delete announcement failed", err)
		return
	}

	h.auth.recordAdminAction(r, h.store, "announcement.deleted", "announcement", strconv.FormatInt(id, 10), announcementSummary("deleted", before), announcementChanges(before, store.Announcement{}))
	w.WriteHeader(http.StatusNoContent)
}

// signOutBlocked applies a maintenance that starts now without waiting for the
// next background check, which also retries a failure here.
func (h *Announcements) signOutBlocked(r *http.Request) {
	if h.auth.maintenanceDisabled {
		return
	}

	if _, err := h.store.EndBlockedSessions(r.Context(), time.Now()); err != nil {
		logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "maintenance sign-out failed", "component", "httpapi", "error", err)
	}
}

func (h *Announcements) decode(w http.ResponseWriter, r *http.Request) (store.Announcement, bool) {
	var body announcementWrite
	if err := decodeJSONLimit(w, r, &body, maxAnnouncementBytes); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid announcement")
		return store.Announcement{}, false
	}

	row := store.Announcement{
		Message: strings.TrimSpace(body.Message), Severity: body.Severity, StartsAt: timeValue(body.StartsAt), EndsAt: timeValue(body.EndsAt),
		Enabled: body.Enabled, ShowOnLogin: body.ShowOnLogin, Dismissible: body.Dismissible, BlocksAccess: body.BlocksAccess,
	}

	if problem := announcementProblem(row); problem != "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_announcement", problem)
		return store.Announcement{}, false
	}

	actor, _ := h.auth.Principal(r)
	row.UpdatedBy = actor.Username

	return row, true
}

func announcementProblem(row store.Announcement) string {
	switch {
	case row.Message == "":
		return "message is required"
	case utf8.RuneCountInString(row.Message) > maxAnnouncementRunes:
		return "message must be at most 500 characters"
	case row.Severity != "info" && row.Severity != "warning" && row.Severity != "critical":
		return "severity must be info, warning or critical"
	case !row.EndsAt.IsZero() && !row.EndsAt.After(row.StartsAt):
		return "end must be after start"
	default:
		return ""
	}
}

func announcementID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid announcement id")
		return 0, false
	}

	return id, true
}

func writeAnnouncementError(w http.ResponseWriter, message string, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeAPIError(w, http.StatusNotFound, "not_found", "announcement not found")
		return
	}

	writeInternalError(w, message, err)
}

func announcementDTOFrom(row store.Announcement, now time.Time) announcementDTO {
	return announcementDTO{
		ID: row.ID, Message: row.Message, Severity: row.Severity, StartsAt: timePointer(row.StartsAt), EndsAt: timePointer(row.EndsAt),
		Enabled: row.Enabled, ShowOnLogin: row.ShowOnLogin, Dismissible: row.Dismissible, BlocksAccess: row.BlocksAccess,
		Active: row.ActiveAt(now), UpdatedBy: row.UpdatedBy, UpdatedAt: row.UpdatedAt,
	}
}

func announcementSummary(verb string, row store.Announcement) string {
	if row.BlocksAccess {
		return verb + " maintenance announcement"
	}

	return verb + " announcement"
}

// announcementChanges lists the fields that differ, for the audit log.
func announcementChanges(before, after store.Announcement) []any {
	changes := []any{}

	add := func(field string, old, updated any) {
		if old != updated {
			changes = append(changes, store.AuditChange("announcement."+field, old, updated))
		}
	}

	add("message", before.Message, after.Message)
	add("severity", before.Severity, after.Severity)
	add("startsAt", auditTime(before.StartsAt), auditTime(after.StartsAt))
	add("endsAt", auditTime(before.EndsAt), auditTime(after.EndsAt))
	add("enabled", before.Enabled, after.Enabled)
	add("showOnLogin", before.ShowOnLogin, after.ShowOnLogin)
	add("dismissible", before.Dismissible, after.Dismissible)
	add("blocksAccess", before.BlocksAccess, after.BlocksAccess)

	return changes
}

func auditTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}

	return t.UTC().Format(time.RFC3339)
}

func timePointer(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}

	return &t
}

// timeValue drops the fraction the database does not keep.
func timeValue(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}

	return t.UTC().Truncate(time.Second)
}
