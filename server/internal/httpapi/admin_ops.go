//nolint:wsl_v5 // endpoint handlers keep validation and contract mapping adjacent
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/config"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
	"strconv"
	"time"
)

// maxAuditPageSize is the upper bound on audit log page size. Matches the
// default MaxListPageSize used by VM list.
const maxAuditPageSize = 100

// AdminOps serves the admin exploitation endpoints: the audit log read,
// the dashboard aggregate, the database export/import, and the app info with
// redaction. Every /api/v1/admin/* route is wrapped by Auth.RequireAdmin
// the public version endpoint is not.
type AdminOps struct {
	auth             *Auth
	store            *store.Store
	projection       *inventory.Projection
	inventory        dashboardInventory
	staleAfter       time.Duration
	version          string
	log              *slog.Logger
	trustedProxyHops int
	// logLevel/logLevelDefault back the runtime log-level endpoint; nil means
	// the endpoint is not wired (see SetLogLevel).
	logLevel        *slog.LevelVar
	logLevelDefault slog.Level
	// browserTelemetry is surfaced on the public version endpoint so the SPA
	// only ships trace exports when a collector endpoint is configured.
	browserTelemetry bool
}

// NewAdminOps creates the handler for all admin exploitation endpoints.
// The projection feeds the dashboard's node/VM counts and storage occupancy
// (from Index.StoragesByNode) and the appinfo's per-cluster refresh state.
// The version string is surfaced in the dashboard and the public version
// endpoint.
func NewAdminOps(authHandler *Auth, st *store.Store, projection *inventory.Projection, version string, log *slog.Logger) *AdminOps {
	return &AdminOps{
		auth:       authHandler,
		store:      st,
		projection: projection,
		inventory:  projection,
		version:    version,
		log:        log,
	}
}

// SetTrustedProxyHops configures how many X-Forwarded-For hops are trusted
// when extracting the client IP for audit entries.
func (h *AdminOps) SetTrustedProxyHops(n int) {
	h.trustedProxyHops = n
}

// SetBrowserTelemetry tells the public version endpoint whether the SPA may
// ship OTLP exports - true only when a collector trace endpoint is configured
// (the operator's consent point).
func (h *AdminOps) SetBrowserTelemetry(enabled bool) {
	h.browserTelemetry = enabled
}

// actorAndIP returns the resolved identity and client IP for the request.
// It never fails; on principal resolution failure it returns an empty actor.
func (h *AdminOps) actorAndIP(r *http.Request) (auth.Identity, string) {
	identity, err := h.auth.Principal(r)
	if err != nil {
		return auth.Identity{}, clientIP(r, h.trustedProxyHops)
	}

	return identity, clientIP(r, h.trustedProxyHops)
}

type auditEntryDTO struct {
	ID         int64  `json:"id"`
	Actor      string `json:"actor"`
	Cluster    string `json:"cluster"`
	VMID       *int   `json:"vmid"`
	Action     string `json:"action"`
	Timestamp  string `json:"timestamp"`
	TargetType string `json:"targetType"`
	TargetID   string `json:"targetId"`
	Detail     string `json:"detail"`
	IPAddress  string `json:"ipAddress"`
	Severity   string `json:"severity"`
}

type auditPageDTO struct {
	Items    []auditEntryDTO `json:"items"`
	Total    int             `json:"total"`
	Page     int             `json:"page"`
	PageSize int             `json:"pageSize"`
}

func toAuditEntryDTO(e store.AuditEntry) auditEntryDTO {
	return auditEntryDTO{
		ID:         e.ID,
		Actor:      e.Actor,
		Cluster:    e.Cluster,
		VMID:       e.VMID,
		Action:     e.Action,
		Timestamp:  e.Timestamp.UTC().Format(time.RFC3339),
		TargetType: e.TargetType.String,
		TargetID:   e.TargetID.String,
		Detail:     e.Detail.String,
		IPAddress:  e.IPAddress.String,
		Severity:   e.Severity,
	}
}

// ServeAudit handles GET /api/v1/admin/audit.
func (h *AdminOps) ServeAudit(w http.ResponseWriter, r *http.Request) {
	filter, ok := parseAuditFilter(w, r)
	if !ok {
		return
	}

	result, err := h.store.ListAuditLog(r.Context(), filter)
	if err != nil {
		SetErrorMsg(w, "admin audit list failed", err)
		writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
		return
	}

	items := make([]auditEntryDTO, len(result.Items))
	for i, e := range result.Items {
		items[i] = toAuditEntryDTO(e)
	}

	writeAdminJSON(w, http.StatusOK, auditPageDTO{
		Items:    items,
		Total:    result.Total,
		Page:     result.Page,
		PageSize: result.PageSize,
	})
}

type auditConfigDTO struct {
	RetentionDays int `json:"retentionDays"`
}

// ServeAuditConfig handles GET /api/v1/admin/audit/config. Returns
// the current audit retention in days.
func (h *AdminOps) ServeAuditConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.store.GetAuditConfig(r.Context())
	if err != nil {
		SetErrorMsg(w, "admin audit config get failed", err)
		writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
		return
	}

	writeAdminJSON(w, http.StatusOK, auditConfigDTO{RetentionDays: cfg.RetentionDays})
}

type auditConfigRequest struct {
	RetentionDays int `json:"retentionDays"`
}

// ServeAuditConfigUpdate handles PUT /api/v1/admin/audit/config.
// Rejects retention below 30 days with 400. The actual prune of now-expired
// rows is left to the daily tick - this endpoint only changes the setting.
func (h *AdminOps) ServeAuditConfigUpdate(w http.ResponseWriter, r *http.Request) {
	var req auditConfigRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}

	if req.RetentionDays < 30 {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "retention_days must be at least 30")
		return
	}

	if err := h.store.SetAuditConfig(r.Context(), req.RetentionDays); err != nil {
		SetErrorMsg(w, "admin audit config set failed", err)
		writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
		return
	}

	actor, ip := h.actorAndIP(r)
	_ = h.store.RecordAdminAction(r.Context(), actor.Username, "admin.audit_config.update", "audit_config", "",
		detailJSON(fmt.Sprintf("retention set to %d days", req.RetentionDays), nil), ip)

	writeAdminJSON(w, http.StatusOK, auditConfigDTO(req))
}

type prunePreviewDTO struct {
	RetentionDays int   `json:"retentionDays"`
	RowsToDelete  int64 `json:"rowsToDelete"`
}

// ServeAuditPrunePreview handles GET /api/v1/admin/audit/prune-preview.
// Returns the count of rows that would be deleted at the given
// retention, without deleting them. Used by the UI confirmation flow.
func (h *AdminOps) ServeAuditPrunePreview(w http.ResponseWriter, r *http.Request) {
	daysStr := r.URL.Query().Get("retention_days")
	if daysStr == "" {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "retention_days query parameter is required")
		return
	}

	days, err := strconv.Atoi(daysStr)
	if err != nil || days < 1 {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "retention_days must be a positive integer")
		return
	}

	count, err := h.store.CountAuditPrunePreview(r.Context(), days)
	if err != nil {
		SetErrorMsg(w, "admin audit prune preview failed", err)
		writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
		return
	}

	writeAdminJSON(w, http.StatusOK, prunePreviewDTO{RetentionDays: days, RowsToDelete: count})
}

// parseAuditFilter extracts the AuditFilter from query parameters. It returns
// ok=false if the page size exceeds the maximum (the error response is already
// written in that case).
func parseAuditFilter(w http.ResponseWriter, r *http.Request) (store.AuditFilter, bool) {
	q := r.URL.Query()

	pageSize, err := strconv.Atoi(q.Get("pageSize"))
	if err != nil || pageSize < 1 {
		pageSize = 20
	}

	if pageSize > maxAuditPageSize {
		writeAdminError(w, http.StatusBadRequest, "page_size_too_large", "pageSize exceeds the maximum of 100")
		return store.AuditFilter{}, false
	}

	page, err := strconv.Atoi(q.Get("page"))
	if err != nil || page < 1 {
		page = 1
	}

	filter := store.AuditFilter{
		Cluster:  q.Get("cluster"),
		Actor:    q.Get("actor"),
		Action:   q.Get("action"),
		Page:     page,
		PageSize: pageSize,
	}

	if vmidStr := q.Get("vmid"); vmidStr != "" {
		vmid, err := strconv.Atoi(vmidStr)
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "vmid must be an integer")
			return store.AuditFilter{}, false
		}
		filter.VMID = &vmid
	}

	if fromStr := q.Get("from"); fromStr != "" {
		from, err := time.Parse(time.RFC3339Nano, fromStr)
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "from must be a valid RFC3339 timestamp")
			return store.AuditFilter{}, false
		}
		filter.From = &from
	}

	if toStr := q.Get("to"); toStr != "" {
		to, err := time.Parse(time.RFC3339Nano, toStr)
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "to must be a valid RFC3339 timestamp")
			return store.AuditFilter{}, false
		}
		filter.To = &to
	}

	if sev := q.Get("severity"); sev != "" {
		filter.Severity = &sev
	}

	return filter, true
}

// ServeDBExport handles GET /api/v1/admin/db/export. Streams a
// VACUUM INTO-produced snapshot as a binary file download.
func (h *AdminOps) ServeDBExport(w http.ResponseWriter, r *http.Request) {
	actor, ip := h.actorAndIP(r)

	filename := "pvmss-" + time.Now().UTC().Format("20060102-150405") + ".db"
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)

	if err := h.store.ExportDatabase(r.Context(), w); err != nil {
		logctx.FromOr(r.Context(), h.log).ErrorContext(r.Context(), "admin db export failed", "component", "httpapi", "error", err)
		// Headers already sent - the best we can do is log; the client will
		// see a truncated stream.
		return
	}

	tables, err := h.store.ExportTables(r.Context())
	if err != nil {
		logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "admin db export audit detail incomplete", "component", "httpapi", "error", err)
	}

	detail := exportDetail(tables)
	_ = h.store.RecordAdminAction(r.Context(), actor.Username, "admin.db_export", "db", "", detail, ip)
}

type importPreviewDTO struct {
	StagingToken  string               `json:"stagingToken"`
	ExpiresAt     string               `json:"expiresAt"`
	Tables        []store.TablePreview `json:"tables"`
	IgnoredTables []string             `json:"ignoredTables"`
}

type importConfirmRequest struct {
	StagingToken string `json:"stagingToken"`
}

type importResultDTO struct {
	Status string               `json:"status"`
	Tables []store.TablePreview `json:"tables"`
}

// ServeDBImport handles POST /api/v1/admin/db/import.
// Accepts a multipart file upload, validates it, and returns a preview
// without writing anything to the live database.
func (h *AdminOps) ServeDBImport(w http.ResponseWriter, r *http.Request) {
	// Limit upload size to 50 MiB - a configuration database is small.
	// MaxBytesReader wraps the body so ParseMultipartForm cannot read beyond
	// the limit (gosec G120: unbounded form parsing).
	r.Body = http.MaxBytesReader(w, r.Body, 50<<20)

	actor, ip := h.actorAndIP(r)

	//nolint:gosec // body is bounded by MaxBytesReader above
	if err := r.ParseMultipartForm(50 << 20); err != nil {
		h.recordImportRejected(r.Context(), actor, ip, "upload parse failed: "+err.Error())
		writeAdminError(w, http.StatusBadRequest, "invalid_upload", "could not parse multipart upload")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	file, _, err := r.FormFile("file")
	if err != nil {
		h.recordImportRejected(r.Context(), actor, ip, "missing file field")
		writeAdminError(w, http.StatusBadRequest, "invalid_upload", "missing 'file' field in multipart upload")
		return
	}
	defer func() { _ = file.Close() }()

	preview, err := h.store.ValidateImport(r.Context(), file)
	if err != nil {
		if errors.Is(err, store.ErrInvalidDatabase) {
			h.recordImportRejected(r.Context(), actor, ip, "invalid SQLite database")
			writeAdminError(w, http.StatusBadRequest, "invalid_database", "uploaded file is not a valid SQLite database")
			return
		}
		SetErrorMsg(w, "admin db import validate failed", err)
		h.recordImportRejected(r.Context(), actor, ip, "validation failed: "+err.Error())
		writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
		return
	}

	writeAdminJSON(w, http.StatusOK, importPreviewDTO{
		StagingToken:  preview.StagingToken,
		ExpiresAt:     preview.ExpiresAt.UTC().Format(time.RFC3339),
		Tables:        preview.Tables,
		IgnoredTables: preview.IgnoredTables,
	})
}

// ServeDBImportConfirm handles POST /api/v1/admin/db/import/confirm.
func (h *AdminOps) ServeDBImportConfirm(w http.ResponseWriter, r *http.Request) {
	var req importConfirmRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}

	if req.StagingToken == "" {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "stagingToken is required")
		return
	}

	actor, ip := h.actorAndIP(r)
	// Trace the import attempt before the swap so a failure still leaves a row.
	// We record a generic summary here because reading the staging preview
	// before ConfirmImport would consume the token's Lookup (which deletes
	// expired entries as a side effect), collapsing the 410/404 distinction
	// the HTTP handler relies on. The detailed table list is recorded after
	// the swap succeeds via result.Tables.
	_ = h.store.RecordAdminAction(r.Context(), actor.Username, "admin.db_import", "db", "",
		detailJSON("database import confirmed", nil), ip)

	result, err := h.store.ConfirmImport(r.Context(), req.StagingToken)
	if err != nil {
		if store.IsNotFound(err) {
			writeAdminError(w, http.StatusNotFound, "not_found", "staging token not found")
			return
		}
		if store.IsExpired(err) {
			writeAdminError(w, http.StatusGone, "expired", "import preview expired - upload again")
			return
		}
		SetErrorMsg(w, "admin db import confirm failed", err)
		writeAdminError(w, http.StatusInternalServerError, "import_failed", "import failed, no changes were applied")
		return
	}

	// Re-insert the same trace into the (now imported) live database so the
	// success is also recorded with the actual table list.
	_ = h.store.RecordAdminAction(r.Context(), actor.Username, "admin.db_import", "db", "", importDetail(result.Tables), ip)

	writeAdminJSON(w, http.StatusOK, importResultDTO{Status: "restored", Tables: result.Tables})
}

func (h *AdminOps) recordImportRejected(ctx context.Context, actor auth.Identity, ip, reason string) {
	detail := detailJSON("database import rejected: "+reason, nil)
	_ = h.store.RecordAdminAction(ctx, actor.Username, "admin.db_import.rejected", "db", "", detail, ip)
}

type configFieldDTO struct {
	Name     string  `json:"name"`
	Value    *string `json:"value"`
	Redacted bool    `json:"redacted"`
}

type clusterHealthDTO struct {
	Name                 string `json:"name"`
	RefreshedAt          string `json:"refreshedAt"`
	LastRefreshSucceeded bool   `json:"lastRefreshSucceeded"`
}

type appInfoDTO struct {
	Version  string             `json:"version"`
	Config   []configFieldDTO   `json:"config"`
	Clusters []clusterHealthDTO `json:"clusters"`
}

// ServeAppInfo handles GET /api/v1/admin/appinfo.
// Only the owner may request an audited reveal.
func (h *AdminOps) ServeAppInfo(w http.ResponseWriter, r *http.Request) {
	// The Configuration is loaded fresh from the environment so the admin
	// sees the current effective config, not a stale snapshot.
	cfg, err := config.Load()
	if err != nil {
		// If the env is broken, show what we can - the redaction logic does
		// not depend on a valid config, only on the field values.
		cfg = config.Configuration{}
	}

	fields := cfg.Redacted()
	reveal, _ := strconv.ParseBool(r.URL.Query().Get("reveal"))
	if reveal {
		actor, ip := h.actorAndIP(r)
		if !actor.IsOwner {
			writeAdminError(w, http.StatusForbidden, "owner_only", msgOwnerOnly)
			return
		}
		if err := h.store.RecordAdminAction(r.Context(), actor.Username, "admin.appinfo.reveal", "appinfo", "",
			detailJSON("configuration reveal requested", nil), ip); err != nil {
			SetErrorMsg(w, "record app info reveal failed", err)
			writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		fields = cfg.Unredacted()
	}

	configDTOs := buildConfigFieldDTOs(fields, reveal)
	clusters := h.buildClusterHealthDTOs()

	writeAdminJSON(w, http.StatusOK, appInfoDTO{
		Version:  h.version,
		Config:   configDTOs,
		Clusters: clusters,
	})
}

// buildConfigFieldDTOs maps the redacted config fields to their DTO form.
// Redacted fields leave Value nil so they serialize as JSON null; on the
// ?reveal path they carry the real value - possibly an empty string when
// the variable is unset, so the UI can tell "unset" apart from "hidden".
func buildConfigFieldDTOs(fields []config.Field, reveal bool) []configFieldDTO {
	dtos := make([]configFieldDTO, 0, len(fields))
	for _, f := range fields {
		dto := configFieldDTO{Name: f.Name, Redacted: f.Redacted}
		if !f.Redacted || reveal {
			dto.Value = &f.Value
		}
		dtos = append(dtos, dto)
	}
	return dtos
}

// buildClusterHealthDTOs builds the per-cluster health view. When the
// freshness checker behind /health is wired, each cluster reports its own
// refresh state with the same stale rule as the status banner, so App info
// never calls a cluster healthy that the banner calls unreachable.
func (h *AdminOps) buildClusterHealthDTOs() []clusterHealthDTO {
	if h.auth != nil && h.auth.freshness != nil {
		return h.freshClusterHealthDTOs()
	}

	return h.projectionClusterHealthDTOs()
}

// freshClusterHealthDTOs maps the per-cluster freshness snapshot, labelled
// with the admin-facing display name when the store has one.
func (h *AdminOps) freshClusterHealthDTOs() []clusterHealthDTO {
	displayNames := map[string]string{}
	if rows, err := h.store.ListClusterSummaries(context.Background()); err == nil {
		for _, row := range rows {
			if row.DisplayName != "" {
				displayNames[row.Name] = row.DisplayName
			}
		}
	}

	now := time.Now()
	freshness := h.auth.freshness.Clusters()
	clusters := make([]clusterHealthDTO, 0, len(freshness))
	for _, c := range freshness {
		name := c.Name
		if display, ok := displayNames[c.Name]; ok {
			name = display
		}
		dto := clusterHealthDTO{
			Name:                 name,
			LastRefreshSucceeded: !c.RefreshedAt.IsZero() && now.Sub(c.RefreshedAt) <= h.auth.staleThreshold,
		}
		if !c.RefreshedAt.IsZero() {
			dto.RefreshedAt = c.RefreshedAt.UTC().Format(time.RFC3339)
		}
		clusters = append(clusters, dto)
	}
	return clusters
}

// projectionClusterHealthDTOs is the fallback when no freshness checker is
// wired: one global refresh state from the projection, repeated per cluster
// row. When no projection is loaded or no cluster rows exist, a single
// "unknown" entry is returned so the admin still sees the last refresh
// timestamp.
func (h *AdminOps) projectionClusterHealthDTOs() []clusterHealthDTO {
	idx := h.projection.Load()
	if idx == nil {
		return make([]clusterHealthDTO, 0, 1)
	}

	refreshedAt := idx.RefreshedAt.UTC().Format(time.RFC3339)
	succeeded := !idx.RefreshedAt.IsZero()

	clusterRows, err := h.store.ListClusterSummaries(context.Background())
	if err != nil || len(clusterRows) == 0 {
		return []clusterHealthDTO{{
			Name:                 unknownValue,
			RefreshedAt:          refreshedAt,
			LastRefreshSucceeded: succeeded,
		}}
	}

	clusters := make([]clusterHealthDTO, 0, len(clusterRows))
	for _, row := range clusterRows {
		name := row.DisplayName
		if name == "" {
			name = row.Name
		}
		clusters = append(clusters, clusterHealthDTO{
			Name:                 name,
			RefreshedAt:          refreshedAt,
			LastRefreshSucceeded: succeeded,
		})
	}
	return clusters
}

type publicVersionDTO struct {
	Version          string `json:"version"`
	BrowserTelemetry bool   `json:"browserTelemetry"`
}

// ServePublicVersion handles GET /api/v1/public/version. No
// authentication required - the version alone is visible in the public
// footer. browserTelemetry lets the SPA decide once whether trace exports
// are wanted; it reveals only that a collector exists, never its address.
func (h *AdminOps) ServePublicVersion(w http.ResponseWriter, _ *http.Request) {
	body, err := json.Marshal(publicVersionDTO{Version: h.version, BrowserTelemetry: h.browserTelemetry})
	if err != nil {
		_ = writeJSON(w, http.StatusInternalServerError, []byte(`{"code":"internal_error"}`))
		return
	}
	_ = writeJSON(w, http.StatusOK, body)
}

// Audit detail JSON map keys. Declared as constants to satisfy goconst and
// keep the audit payload schema documented in one place.
const (
	auditKeySummary  = "summary"
	auditKeyChanges  = "changes"
	auditKeyCluster  = "cluster"
	auditKeyUsername = "username"
	auditKeyVMID     = "vmid"
	auditKeyName     = "name"
	auditKeyField    = "field"
	auditKeyEnabled  = "enabled"
	auditKeyOld      = "old"
	auditKeyNew      = "new"
	auditKeyID       = "id"
	auditKeyLabel    = "label"
	auditKeyActor    = "actor"
	auditKeyType     = "keyType"
	auditKeyNode     = "node"
	auditKeyStorage  = "storage"
	auditKeyFile     = "file"
)

func detailJSON(summary string, changes []any) string {
	body, err := json.Marshal(map[string]any{auditKeySummary: summary, auditKeyChanges: changes})
	if err != nil {
		return `{"summary":"` + summary + `","changes":[]}`
	}

	return string(body)
}

func importDetail(tables []store.TablePreview) string {
	changes := make([]any, len(tables))
	for i, t := range tables {
		changes[i] = map[string]any{"table": t.Name, "rowCount": t.RowCount}
	}

	return detailJSON("database import", changes)
}

func exportDetail(tables []store.TablePreview) string {
	changes := make([]any, len(tables))
	for i, t := range tables {
		changes[i] = map[string]any{"table": t.Name, "rowCount": t.RowCount}
	}

	return detailJSON("database export: full database snapshot, includes credential tables (local_accounts, clusters) and sessions", changes)
}
