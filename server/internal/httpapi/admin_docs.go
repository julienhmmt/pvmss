//nolint:wsl_v5 // docs admin handlers keep validation and contract mapping adjacent
package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
	"time"
)

// AdminDocs serves the admin documentation CRUD endpoints: list
// all pages (all langs, enabled+disabled), create, update, delete (refuses
// system pages), and toggle. Every route is wrapped by Auth.RequireAdmin at
// the router, the same guard as every other admin surface.
type AdminDocs struct {
	auth  *Auth
	store *store.Store
	docs  *DocsAPIHandler
	log   *slog.Logger

	trustedProxyHops int
}

// SetTrustedProxyHops configures the X-Forwarded-For hops trusted when
// recording the client IP in audit rows.
func (h *AdminDocs) SetTrustedProxyHops(n int) { h.trustedProxyHops = n }

// Admin docs error codes and messages, centralized so the duplicated literals
// live in one place (go:S1192).
const (
	codeInvalidRequest     = "invalid_request"
	codeDocNotFound        = "not_found"
	codeDocDuplicatePage   = "duplicate_page"
	codeDocInvalidPage     = "invalid_page"
	codeDocSystemProtected = "system_protected"
	codeDocInvalidOrder    = "invalid_order"

	msgDocInvalidOrder = "ids must list every documentation page exactly once"

	msgDocInvalidRequestBody = "invalid request body"
	msgDocIDLangRequired     = "documentation id and lang are required"
	msgDocDuplicatePage      = "a documentation page with this title already exists for this language"
	msgDocSystemProtected    = "built-in documentation pages cannot be deleted"

	// docRequestBodyLimit gives doc writes a 64 KiB request budget, well under
	// the 256 KB store cap, while other JSON endpoints keep the 4 KiB default.
	docRequestBodyLimit = 64 * 1024
	// maxDocBody reserves 256 bytes of headroom for JSON overhead.
	maxDocBody        = docRequestBodyLimit - 256
	msgDocBodyTooLong = "body exceeds the maximum length of 65280 characters"
)

// docNotFoundMsg formats the not-found message for one page id, keeping the
// duplicated string fragments in one place (go:S1192).
func docNotFoundMsg(id string) string {
	return "documentation page \"" + id + "\" not found"
}

// NewAdminDocs creates the admin docs handler. The DocsAPIHandler is shared so
// admin mutations can invalidate the public render cache.
func NewAdminDocs(authHandler *Auth, st *store.Store, docs *DocsAPIHandler, log *slog.Logger) *AdminDocs {
	return &AdminDocs{auth: authHandler, store: st, docs: docs, log: log}
}

// adminDocDTO is the admin response shape for one page (full content).
type adminDocDTO struct {
	ID        string `json:"id"`
	Lang      string `json:"lang"`
	Title     string `json:"title"`
	Category  string `json:"category"`
	BodyMD    string `json:"bodyMd"`
	Audience  string `json:"audience"`
	Enabled   bool   `json:"enabled"`
	IsSystem  bool   `json:"isSystem"`
	SortOrder int    `json:"sortOrder"`
}

type docCreateRequest struct {
	Title    string `json:"title"`
	Lang     string `json:"lang"`
	Category string `json:"category"`
	BodyMD   string `json:"bodyMd"`
	Audience string `json:"audience"`
}

type docUpdateRequest struct {
	Title     string `json:"title"`
	Lang      string `json:"lang"`
	Category  string `json:"category"`
	BodyMD    string `json:"bodyMd"`
	Audience  string `json:"audience"`
	Enabled   bool   `json:"enabled"`
	SortOrder int    `json:"sortOrder"`
}

type docToggleRequest struct {
	Enabled bool `json:"enabled"`
}

func toAdminDocDTO(p catalog.DocumentationPage) adminDocDTO {
	return adminDocDTO{
		ID: p.ID, Lang: p.Lang, Title: p.Title, Category: p.Category, BodyMD: p.BodyMD,
		Audience: p.Audience, Enabled: p.Enabled, IsSystem: p.IsSystem, SortOrder: p.SortOrder,
	}
}

// ServeDocsList handles GET /api/v1/admin/docs - every page (all langs,
// enabled+disabled), ordered by sort_order then title.
func (h *AdminDocs) ServeDocsList(w http.ResponseWriter, r *http.Request) {
	pages, err := catalog.ListDocumentationPages(r.Context(), h.store)
	if err != nil {
		SetErrorMsg(w, "admin list docs failed", err)
		writeAdminError(w, http.StatusInternalServerError, codeInternalError, msgInternalServerError)
		return
	}

	dto := make([]adminDocDTO, len(pages))
	for i, p := range pages {
		dto[i] = toAdminDocDTO(p)
	}

	writeAdminJSON(w, http.StatusOK, dto)
}

// ServeDocCreate handles POST /api/v1/admin/docs.
func (h *AdminDocs) ServeDocCreate(w http.ResponseWriter, r *http.Request) {
	var req docCreateRequest
	if err := decodeJSONLimit(w, r, &req, docRequestBodyLimit); err != nil {
		writeAdminError(w, http.StatusBadRequest, codeInvalidRequest, msgDocInvalidRequestBody)
		return
	}

	if len(req.BodyMD) > maxDocBody {
		writeAdminError(w, http.StatusBadRequest, codeInvalidRequest, msgDocBodyTooLong)
		return
	}

	page, err := catalog.CreateDocumentationPage(r.Context(), h.store, req.Title, req.Lang, req.Category, req.BodyMD, req.Audience)
	if errors.Is(err, catalog.ErrDuplicateDocumentationPage) {
		writeAdminError(w, http.StatusConflict, codeDocDuplicatePage, msgDocDuplicatePage)
		return
	}

	if errors.Is(err, catalog.ErrInvalidDocumentationPage) {
		writeAdminError(w, http.StatusBadRequest, codeDocInvalidPage, err.Error())
		return
	}

	if err != nil {
		SetErrorMsg(w, "admin create doc failed", err)
		writeAdminError(w, http.StatusInternalServerError, codeInternalError, msgInternalServerError)
		return
	}

	h.recordDocAction(r, "docs.create", page.ID, "created documentation page", map[string]any{auditKeyLang: page.Lang, "audience": page.Audience})
	h.docs.InvalidateDocCache()
	writeAdminJSON(w, http.StatusCreated, toAdminDocDTO(page))
}

// ServeDocUpdate handles PUT /api/v1/admin/docs/{id}/{lang}.
func (h *AdminDocs) ServeDocUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	lang := r.PathValue("lang")
	if id == "" || lang == "" {
		writeAdminError(w, http.StatusBadRequest, codeInvalidRequest, msgDocIDLangRequired)
		return
	}

	var req docUpdateRequest
	if err := decodeJSONLimit(w, r, &req, docRequestBodyLimit); err != nil {
		writeAdminError(w, http.StatusBadRequest, codeInvalidRequest, msgDocInvalidRequestBody)
		return
	}

	if len(req.BodyMD) > maxDocBody {
		writeAdminError(w, http.StatusBadRequest, codeInvalidRequest, msgDocBodyTooLong)
		return
	}

	page, err := catalog.UpdateDocumentationPage(r.Context(), h.store, id, lang, catalog.DocumentationPageUpdate{
		Title: req.Title, Category: req.Category, BodyMD: req.BodyMD,
		Audience: req.Audience, Enabled: req.Enabled, SortOrder: req.SortOrder,
	})
	if errors.Is(err, catalog.ErrDocumentationPageNotFound) {
		writeAdminError(w, http.StatusNotFound, codeDocNotFound, docNotFoundMsg(id))
		return
	}

	if errors.Is(err, catalog.ErrInvalidDocumentationPage) {
		writeAdminError(w, http.StatusBadRequest, codeDocInvalidPage, err.Error())
		return
	}

	if err != nil {
		SetErrorMsg(w, "admin update doc failed", err)
		writeAdminError(w, http.StatusInternalServerError, codeInternalError, msgInternalServerError)
		return
	}

	h.recordDocAction(r, "docs.update", id, "updated documentation page", map[string]any{auditKeyLang: lang, "audience": page.Audience, auditKeyEnabled: page.Enabled})
	h.docs.InvalidateDocCache()
	writeAdminJSON(w, http.StatusOK, toAdminDocDTO(page))
}

// ServeDocDelete handles DELETE /api/v1/admin/docs/{id}/{lang}. Refuses
// built-in system pages with 403.
func (h *AdminDocs) ServeDocDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	lang := r.PathValue("lang")
	if id == "" || lang == "" {
		writeAdminError(w, http.StatusBadRequest, codeInvalidRequest, msgDocIDLangRequired)
		return
	}

	err := catalog.DeleteDocumentationPage(r.Context(), h.store, id, lang)
	if errors.Is(err, catalog.ErrSystemDocumentationPage) {
		writeAdminError(w, http.StatusForbidden, codeDocSystemProtected, msgDocSystemProtected)
		return
	}

	if errors.Is(err, catalog.ErrDocumentationPageNotFound) {
		writeAdminError(w, http.StatusNotFound, codeDocNotFound, docNotFoundMsg(id))
		return
	}

	if err != nil {
		SetErrorMsg(w, "admin delete doc failed", err)
		writeAdminError(w, http.StatusInternalServerError, codeInternalError, msgInternalServerError)
		return
	}

	h.recordDocAction(r, "docs.delete", id, "deleted documentation page", map[string]any{auditKeyLang: lang})
	h.docs.InvalidateDocCache()
	writeAdminJSON(w, http.StatusOK, statusResponse{Status: statusDeleted})
}

// ServeDocToggle handles POST /api/v1/admin/docs/{id}/{lang}/toggle.
func (h *AdminDocs) ServeDocToggle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	lang := r.PathValue("lang")
	if id == "" || lang == "" {
		writeAdminError(w, http.StatusBadRequest, codeInvalidRequest, msgDocIDLangRequired)
		return
	}

	var req docToggleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeAdminError(w, http.StatusBadRequest, codeInvalidRequest, msgDocInvalidRequestBody)
		return
	}

	err := catalog.SetDocumentationPageEnabled(r.Context(), h.store, id, lang, req.Enabled)
	if errors.Is(err, catalog.ErrDocumentationPageNotFound) {
		writeAdminError(w, http.StatusNotFound, codeDocNotFound, docNotFoundMsg(id))
		return
	}

	if err != nil {
		SetErrorMsg(w, "admin toggle doc failed", err)
		writeAdminError(w, http.StatusInternalServerError, codeInternalError, msgInternalServerError)
		return
	}

	h.recordDocAction(r, "docs.toggle", id, "changed documentation page visibility", map[string]any{auditKeyLang: lang, auditKeyEnabled: req.Enabled})
	h.docs.InvalidateDocCache()
	writeAdminJSON(w, http.StatusOK, docToggleResponse{ID: id, Lang: lang, Enabled: req.Enabled})
}

type docOrderRequest struct {
	IDs []string `json:"ids"`
}

// ServeDocOrder handles PUT /api/v1/admin/docs/order - saves the full page
// order (every page id exactly once, first = top).
func (h *AdminDocs) ServeDocOrder(w http.ResponseWriter, r *http.Request) {
	var req docOrderRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeAdminError(w, http.StatusBadRequest, codeInvalidRequest, msgDocInvalidRequestBody)
		return
	}

	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	err := h.store.ReorderDocumentationPages(r.Context(), req.IDs, stamp)
	if errors.Is(err, store.ErrDocumentationOrderMismatch) {
		writeAdminError(w, http.StatusBadRequest, codeDocInvalidOrder, msgDocInvalidOrder)
		return
	}

	if err != nil {
		SetErrorMsg(w, "admin reorder docs failed", err)
		writeAdminError(w, http.StatusInternalServerError, codeInternalError, msgInternalServerError)
		return
	}

	h.recordDocAction(r, "docs.reorder", "order", "reordered documentation pages", map[string]any{"ids": req.IDs})
	h.docs.InvalidateDocCache()
	writeAdminJSON(w, http.StatusOK, statusResponse{Status: "ok"})
}

const auditKeyLang = "lang"

func (h *AdminDocs) recordDocAction(r *http.Request, action, id, summary string, changes map[string]any) {
	actor, err := h.auth.Principal(r)
	if err == nil {
		err = h.store.RecordAdminAction(r.Context(), actor.Username, action, "documentation", id,
			detailJSON(summary, []any{changes}), clientIP(r, h.trustedProxyHops))
	}
	if err != nil {
		logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "documentation audit failed", "component", "httpapi", "action", action, "error", err)
	}
}

// docToggleResponse is the toggle response shape for docs (carries lang too).
type docToggleResponse struct {
	ID      string `json:"id"`
	Lang    string `json:"lang"`
	Enabled bool   `json:"enabled"`
}
