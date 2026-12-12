//nolint:wsl_v5 // tag handlers keep cluster selection and catalog mapping adjacent
package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/inventory"
)

type adminTagDTO struct {
	Name      string `json:"name"`
	Color     string `json:"color"`
	VMCount   int    `json:"vmCount"`
	Protected bool   `json:"protected"`
}

type tagCreateRequest struct {
	Cluster string `json:"cluster"`
	Name    string `json:"name"`
	Color   string `json:"color"`
}

type tagColorRequest struct {
	Cluster string `json:"cluster"`
	Color   string `json:"color"`
}

// ServeTags handles GET /api/v1/admin/tags - lists all tags with live VM
// counts computed from the inventory projection.
func (h *AdminCatalog) ServeTags(w http.ResponseWriter, r *http.Request) {
	clusterName, clusterErr := ResolveClusterParam(r, h.clusters)
	if clusterErr != nil {
		status, code, message := clusterParamError(clusterErr)
		writeAdminError(w, status, code, message)
		return
	}

	tags, err := catalog.ListTags(r.Context(), h.store, h.tagProjection(clusterName), clusterName)
	if err != nil {
		SetErrorMsg(w, "admin list tags failed", err)
		writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return
	}

	dto := make([]adminTagDTO, len(tags))
	for i, t := range tags {
		dto[i] = adminTagDTO{
			Name: t.Name, Color: t.Color, VMCount: t.VMCount, Protected: t.Protected,
		}
	}

	writeAdminJSON(w, http.StatusOK, dto)
}

// ServeTagCreate handles POST /api/v1/admin/tags.
func (h *AdminCatalog) ServeTagCreate(w http.ResponseWriter, r *http.Request) {
	var req tagCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	clusterName, clusterErr := ResolveClusterValue(req.Cluster, h.clusters)
	if clusterErr != nil {
		status, code, message := clusterParamError(clusterErr)
		writeAdminError(w, status, code, message)
		return
	}

	tag, err := catalog.CreateTag(r.Context(), h.store, clusterName, req.Name, req.Color)
	if errors.Is(err, catalog.ErrDuplicateTag) {
		writeAdminError(w, http.StatusConflict, "duplicate_tag", tagAlreadyExistsMsg(req.Name))
		return
	}

	if errors.Is(err, catalog.ErrInvalidTagName) {
		writeAdminError(w, http.StatusBadRequest, "invalid_tag_name", err.Error())
		return
	}

	if err != nil {
		SetErrorMsg(w, "admin create tag failed", err)
		writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return
	}

	h.recordAdminAction(r, "admin.tags.create", "tag", tag.Name,
		fmt.Sprintf("created tag %s on cluster %s", tag.Name, clusterName),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyName: tag.Name, "color": tag.Color, "protected": tag.Protected}})
	writeAdminJSON(w, http.StatusCreated, adminTagDTO{
		Name: tag.Name, Color: tag.Color, VMCount: h.tagVMCount(clusterName, tag.Name), Protected: tag.Protected,
	})
}

// ServeTagColor handles PUT /api/v1/admin/tags/{name}/color.
func (h *AdminCatalog) ServeTagColor(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "tag name is required")
		return
	}

	var req tagColorRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	clusterName, clusterErr := ResolveClusterValue(req.Cluster, h.clusters)
	if clusterErr != nil {
		status, code, message := clusterParamError(clusterErr)
		writeAdminError(w, status, code, message)
		return
	}

	tag, err := catalog.SetTagColor(r.Context(), h.store, clusterName, name, req.Color)
	if errors.Is(err, catalog.ErrTagNotFound) {
		writeAdminError(w, http.StatusNotFound, "not_found", tagNotFoundMsg(name))
		return
	}

	if errors.Is(err, catalog.ErrInvalidTagColor) {
		writeAdminError(w, http.StatusBadRequest, "invalid_tag_color", err.Error())
		return
	}

	if errors.Is(err, catalog.ErrInvalidTagName) {
		writeAdminError(w, http.StatusBadRequest, "invalid_tag_name", err.Error())
		return
	}

	if err != nil {
		SetErrorMsg(w, "admin update tag color failed", err)
		writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return
	}

	h.recordAdminAction(r, "admin.tags.color", "tag", name,
		fmt.Sprintf("updated tag %s color to %s on cluster %s", name, tag.Color, clusterName),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyName: tag.Name, "color": tag.Color, "protected": tag.Protected}})
	writeAdminJSON(w, http.StatusOK, adminTagDTO{
		Name: tag.Name, Color: tag.Color, VMCount: h.tagVMCount(clusterName, tag.Name), Protected: tag.Protected,
	})
}

// ServeTagDelete handles DELETE /api/v1/admin/tags/{name}. The cluster is
// read from the query string (?cluster=default), not the JSON body -
// DELETE-with-body is awkward and the frontend uses the query param form.
func (h *AdminCatalog) ServeTagDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "tag name is required")
		return
	}

	clusterName, clusterErr := ResolveClusterParam(r, h.clusters)
	if clusterErr != nil {
		status, code, message := clusterParamError(clusterErr)
		writeAdminError(w, status, code, message)
		return
	}

	err := catalog.DeleteTag(r.Context(), h.store, clusterName, name)
	if errors.Is(err, catalog.ErrProtectedTag) {
		writeAdminError(w, http.StatusForbidden, "protected_tag", "the pvmss tag cannot be deleted")
		return
	}

	if errors.Is(err, catalog.ErrTagNotFound) {
		writeAdminError(w, http.StatusNotFound, "not_found", tagNotFoundMsg(name))
		return
	}

	if err != nil {
		SetErrorMsg(w, "admin delete tag failed", err)
		writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return
	}

	h.recordAdminAction(r, "admin.tags.delete", "tag", name,
		fmt.Sprintf("deleted tag %s on cluster %s", name, clusterName),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyName: name}})
	writeAdminJSON(w, http.StatusOK, statusResponse{Status: statusDeleted})
}

// A missing registry entry has no counts. Never substitute another cluster's projection.
func (h *AdminCatalog) tagProjection(clusterName string) *inventory.Projection {
	if registry, ok := h.inventory.(*inventory.Registry); ok {
		projection, err := registry.Projection(clusterName)
		if err != nil {
			return nil
		}
		return projection
	}
	return h.projection
}

func (h *AdminCatalog) tagVMCount(clusterName, name string) int {
	projection := h.tagProjection(clusterName)
	if projection == nil {
		return 0
	}

	idx := projection.Load()
	if idx == nil {
		return 0
	}

	count := 0

	for _, vm := range idx.ByVMID {
		for _, t := range vm.Tags {
			if t == name {
				count++
			}
		}
	}

	return count
}

// tagAlreadyExistsMsg builds the conflict message for a duplicate tag name
// (SonarQube go:S1192: factor the "tag \"" prefix out of every call site).
func tagAlreadyExistsMsg(name string) string {
	return "tag \"" + name + "\" already exists"
}

// tagNotFoundMsg builds the not-found message for a missing tag name
// (SonarQube go:S1192: factor the "tag \"" prefix out of every call site).
func tagNotFoundMsg(name string) string {
	return "tag \"" + name + "\" not found"
}
