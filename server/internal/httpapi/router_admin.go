package httpapi

import "net/http"

// adminRouteProtect wraps an admin handler with the appropriate guards. For
// state-changing methods it also applies per-user rate limiting and CSRF
// validation; GET requests only go through the admin role check.
type adminRouteProtect func(next http.Handler) http.Handler

// registerAdminRoutes wires every admin-only route group behind the
// RequireAdmin guard. Each group is delegated to its own helper so NewRouter
// stays a flat sequence of registrations (SonarQube go:S3776 on NewRouter).
func registerAdminRoutes(mux routeRegistrar, cfg RouterConfig, adminProtect adminRouteProtect) {
	if cfg.AdminCatalog != nil {
		registerAdminCatalogRoutes(mux, adminProtect, cfg.AdminCatalog)
	}

	if cfg.AdminPolicy != nil {
		registerAdminPolicyRoutes(mux, adminProtect, cfg.AdminPolicy)
	}

	if cfg.QuotaRequests != nil {
		registerAdminQuotaRequestRoutes(mux, adminProtect, cfg.QuotaRequests)
		registerAdminQuotaOverrideRoutes(mux, adminProtect, cfg.QuotaRequests)
	}

	if cfg.AdminPools != nil {
		registerAdminPoolRoutes(mux, adminProtect, cfg.AdminPools)
	}

	if cfg.AdminRecovery != nil {
		mux.Handle("GET /api/v1/admin/recovery", adminProtect(http.HandlerFunc(cfg.AdminRecovery.ServeReport)))
		mux.Handle("POST /api/v1/admin/recovery", adminProtect(http.HandlerFunc(cfg.AdminRecovery.ServeAdopt)))
		mux.Handle("POST /api/v1/admin/recovery/hide", adminProtect(http.HandlerFunc(cfg.AdminRecovery.ServeHide)))
		mux.Handle("POST /api/v1/admin/recovery/unhide", adminProtect(http.HandlerFunc(cfg.AdminRecovery.ServeUnhide)))
		mux.Handle("POST /api/v1/admin/recovery/scan", adminProtect(http.HandlerFunc(cfg.AdminRecovery.ServeScan)))
	}

	if cfg.AdminOps != nil {
		registerAdminOpsRoutes(mux, adminProtect, cfg.AdminOps)
	}

	if cfg.AdminClusters != nil {
		registerAdminClusterRoutes(mux, adminProtect, cfg.AdminClusters)
	}

	if cfg.AdminDocs != nil {
		registerAdminDocsRoutes(mux, adminProtect, cfg.AdminDocs)
	}

	if cfg.Announcements != nil {
		mux.Handle("GET /api/v1/admin/announcements", adminProtect(http.HandlerFunc(cfg.Announcements.ServeList)))
		mux.Handle("POST /api/v1/admin/announcements", adminProtect(http.HandlerFunc(cfg.Announcements.ServeCreate)))
		mux.Handle("PUT /api/v1/admin/announcements/{id}", adminProtect(http.HandlerFunc(cfg.Announcements.ServeUpdate)))
		mux.Handle("DELETE /api/v1/admin/announcements/{id}", adminProtect(http.HandlerFunc(cfg.Announcements.ServeDelete)))
	}

	if cfg.AdminMigration != nil {
		mux.Handle("GET /api/v1/admin/vms/{cluster}/{vmid}/migrate", adminProtect(http.HandlerFunc(cfg.AdminMigration.ServePreflight)))
		mux.Handle("POST /api/v1/admin/vms/{cluster}/{vmid}/migrate", adminProtect(http.HandlerFunc(cfg.AdminMigration.ServeStart)))
	}

	if cfg.Notifications != nil {
		registerAdminNotificationRoutes(mux, adminProtect, cfg.Notifications)
	}

	if cfg.AdminAccounts != nil {
		registerAdminAccountRoutes(mux, adminProtect, cfg.AdminAccounts)
	}
}

// registerAdminAccountRoutes wires the owner-only management of DB-backed
// local administrators. The admin guard runs first; each handler then checks
// that the caller is the bootstrap owner.
func registerAdminAccountRoutes(mux routeRegistrar, adminProtect adminRouteProtect, h *AdminAccounts) {
	mux.Handle("GET /api/v1/admin/accounts", adminProtect(http.HandlerFunc(h.ServeList)))
	mux.Handle("POST /api/v1/admin/accounts", adminProtect(http.HandlerFunc(h.ServeCreate)))
	mux.Handle("PUT /api/v1/admin/accounts/{id}/role", adminProtect(http.HandlerFunc(h.ServeSetRole)))
	mux.Handle("PUT /api/v1/admin/accounts/{id}/password", adminProtect(http.HandlerFunc(h.ServeResetPassword)))
	mux.Handle("POST /api/v1/admin/accounts/{id}/toggle", adminProtect(http.HandlerFunc(h.ServeToggle)))
	mux.Handle("DELETE /api/v1/admin/accounts/{id}", adminProtect(http.HandlerFunc(h.ServeDelete)))
}

// registerAdminCatalogRoutes wires the admin catalog endpoints (nodes,
// storages, bridges, isos, profiles, tags) and the admin cloud-init
// template CRUD. Every route is admin-only.
func registerAdminCatalogRoutes(mux routeRegistrar, adminProtect adminRouteProtect, h *AdminCatalog) {
	mux.Handle("GET /api/v1/admin/nodes", adminProtect(http.HandlerFunc(h.ServeNodes)))
	mux.Handle("GET /api/v1/admin/nodes/{cluster}/{name}", adminProtect(http.HandlerFunc(h.ServeNodeDetails)))
	mux.Handle("GET /api/v1/admin/nodes/{cluster}/{name}/health", adminProtect(http.HandlerFunc(h.ServeNodeHealth)))
	mux.Handle("GET /api/v1/admin/nodes/{cluster}/{name}/network", adminProtect(http.HandlerFunc(h.ServeNodeNetwork)))
	mux.Handle("GET /api/v1/admin/nodes/{cluster}/{name}/pci", adminProtect(http.HandlerFunc(h.ServeNodePCI)))
	mux.Handle("POST /api/v1/admin/nodes/toggle", adminProtect(http.HandlerFunc(h.ServeNodeToggle)))
	mux.Handle("DELETE /api/v1/admin/nodes/{cluster}/{name}", adminProtect(http.HandlerFunc(h.ServeNodeDelete)))
	mux.Handle("GET /api/v1/admin/storages", adminProtect(http.HandlerFunc(h.ServeStorages)))
	mux.Handle("POST /api/v1/admin/storages/toggle", adminProtect(http.HandlerFunc(h.ServeStorageToggle)))
	mux.Handle("DELETE /api/v1/admin/storages/{cluster}/{node}/{name}", adminProtect(http.HandlerFunc(h.ServeStorageDelete)))
	mux.Handle("GET /api/v1/admin/private-networks", adminProtect(http.HandlerFunc(h.ServePreparedNetworks)))
	mux.Handle("PUT /api/v1/admin/private-networks", adminProtect(http.HandlerFunc(h.ServePreparedNetworks)))
	mux.Handle("GET /api/v1/admin/bridges", adminProtect(http.HandlerFunc(h.ServeBridges)))
	mux.Handle("POST /api/v1/admin/bridges/toggle", adminProtect(http.HandlerFunc(h.ServeBridgeToggle)))
	mux.Handle("DELETE /api/v1/admin/bridges/{cluster}/{node}/{name}", adminProtect(http.HandlerFunc(h.ServeBridgeDelete)))
	mux.Handle("GET /api/v1/admin/ip-ranges", adminProtect(http.HandlerFunc(h.ServeIPRanges)))
	mux.Handle("PUT /api/v1/admin/ip-ranges/{cluster}/{bridge}/{vlan}", adminProtect(http.HandlerFunc(h.ServeIPRangeUpsert)))
	mux.Handle("DELETE /api/v1/admin/ip-ranges/{cluster}/{bridge}/{vlan}", adminProtect(http.HandlerFunc(h.ServeIPRangeDelete)))
	mux.Handle("GET /api/v1/admin/isos", adminProtect(http.HandlerFunc(h.ServeISOs)))
	mux.Handle("POST /api/v1/admin/isos/toggle", adminProtect(http.HandlerFunc(h.ServeISOToggle)))
	mux.Handle("DELETE /api/v1/admin/isos/{cluster}/{node}/{storage}/{file}", adminProtect(http.HandlerFunc(h.ServeISODelete)))
	mux.Handle("GET /api/v1/admin/cloud-images", adminProtect(http.HandlerFunc(h.ServeCloudImages)))
	mux.Handle("GET /api/v1/admin/template-builds", adminProtect(http.HandlerFunc(h.ServeTemplateBuilds)))
	mux.Handle("POST /api/v1/admin/template-builds", adminProtect(http.HandlerFunc(h.ServeTemplateBuildCreate)))
	mux.Handle("GET /api/v1/admin/templates", adminProtect(http.HandlerFunc(h.ServeTemplates)))
	mux.Handle("POST /api/v1/admin/templates/toggle", adminProtect(http.HandlerFunc(h.ServeTemplateToggle)))
	mux.Handle("PUT /api/v1/admin/templates/{cluster}/{vmid}", adminProtect(http.HandlerFunc(h.ServeTemplateUpdate)))
	mux.Handle("DELETE /api/v1/admin/templates/{cluster}/{vmid}", adminProtect(http.HandlerFunc(h.ServeTemplateDelete)))
	mux.Handle("POST /api/v1/admin/templates/{cluster}/{vmid}/destroy", adminProtect(http.HandlerFunc(h.ServeTemplateDestroy)))
	mux.Handle("GET /api/v1/admin/profiles", adminProtect(http.HandlerFunc(h.ServeProfiles)))
	mux.Handle("POST /api/v1/admin/profiles", adminProtect(http.HandlerFunc(h.ServeProfileCreate)))
	mux.Handle("PUT /api/v1/admin/profiles/order", adminProtect(http.HandlerFunc(h.ServeProfileReorder)))
	mux.Handle("POST /api/v1/admin/profiles/import", adminProtect(http.HandlerFunc(h.ServeProfileImport)))
	mux.Handle("PUT /api/v1/admin/profiles/{id}", adminProtect(http.HandlerFunc(h.ServeProfileUpdate)))
	mux.Handle("DELETE /api/v1/admin/profiles/{id}", adminProtect(http.HandlerFunc(h.ServeProfileDelete)))
	mux.Handle("POST /api/v1/admin/profiles/{id}/toggle", adminProtect(http.HandlerFunc(h.ServeProfileToggle)))
	mux.Handle("GET /api/v1/admin/tags", adminProtect(http.HandlerFunc(h.ServeTags)))
	mux.Handle("POST /api/v1/admin/tags", adminProtect(http.HandlerFunc(h.ServeTagCreate)))
	mux.Handle("PUT /api/v1/admin/tags/{name}/color", adminProtect(http.HandlerFunc(h.ServeTagColor)))
	mux.Handle("DELETE /api/v1/admin/tags/{name}", adminProtect(http.HandlerFunc(h.ServeTagDelete)))
}

// registerAdminPolicyRoutes wires the admin policy endpoints (gabarits,
// quotas, node capacity, their imports). Admin-only.
func registerAdminPolicyRoutes(mux routeRegistrar, adminProtect adminRouteProtect, h *AdminPolicy) {
	routes := []struct {
		pattern string
		handler http.HandlerFunc
	}{
		{"GET /api/v1/admin/policy", h.ServePolicy},
		{"PUT /api/v1/admin/policy", h.ServePolicyUpdate},
		{"POST /api/v1/admin/policy/import", h.ServePolicyImport},
		{"GET /api/v1/admin/policy/nodes", h.ServePolicyNodes},
		{"PUT /api/v1/admin/policy/nodes/{node}", h.ServePolicyNodeUpdate},
		{"POST /api/v1/admin/policy/nodes/import", h.ServePolicyNodesImport},
	}

	for _, route := range routes {
		mux.Handle(route.pattern, adminProtect(route.handler))
	}
}

// registerAdminQuotaOverrideRoutes wires the per-pool quota override endpoints
// (list, set, remove). Admin-only.
func registerAdminQuotaOverrideRoutes(mux routeRegistrar, adminProtect adminRouteProtect, h *QuotaRequests) {
	mux.Handle("GET /api/v1/admin/quota-overrides", adminProtect(http.HandlerFunc(h.ServeOverrideList)))
	mux.Handle("PUT /api/v1/admin/quota-overrides/{cluster}/{pool}", adminProtect(http.HandlerFunc(h.ServeOverrideUpsert)))
	mux.Handle("DELETE /api/v1/admin/quota-overrides/{cluster}/{pool}", adminProtect(http.HandlerFunc(h.ServeOverrideDelete)))
}

// registerAdminPoolRoutes wires the admin pool endpoints (create, list,
// detail, comment update, password reset, cascade delete). Admin-only.
func registerAdminPoolRoutes(mux routeRegistrar, adminProtect adminRouteProtect, h *AdminPools) {
	mux.Handle("GET /api/v1/admin/pools", adminProtect(http.HandlerFunc(h.ServeList)))
	mux.Handle("GET /api/v1/admin/pools/candidates", adminProtect(http.HandlerFunc(h.ServeCandidates)))
	mux.Handle("GET /api/v1/admin/pools/{name}", adminProtect(http.HandlerFunc(h.ServeDetail)))
	mux.Handle("POST /api/v1/admin/pools", adminProtect(http.HandlerFunc(h.ServeCreate)))
	mux.Handle("PATCH /api/v1/admin/pools/{name}", adminProtect(http.HandlerFunc(h.ServeUpdate)))
	mux.Handle("POST /api/v1/admin/pools/{name}/reset-totp", adminProtect(http.HandlerFunc(h.ServeResetTOTP)))
	mux.Handle("PUT /api/v1/admin/pools/{name}/password", adminProtect(http.HandlerFunc(h.ServeResetPassword)))
	mux.Handle("PUT /api/v1/admin/pools/{name}/disabled", adminProtect(http.HandlerFunc(h.ServeSetDisabled)))
	mux.Handle("DELETE /api/v1/admin/pools/{name}", adminProtect(http.HandlerFunc(h.ServeDelete)))
}

// registerAdminOpsRoutes wires the admin exploitation endpoints (audit
// log, dashboard, db export/import, app info). The public version endpoint is
// registered outside the admin guard group. Admin-only.
func registerAdminOpsRoutes(mux routeRegistrar, adminProtect adminRouteProtect, h *AdminOps) {
	mux.Handle("GET /api/v1/admin/audit", adminProtect(http.HandlerFunc(h.ServeAudit)))
	mux.Handle("GET /api/v1/admin/audit/config", adminProtect(http.HandlerFunc(h.ServeAuditConfig)))
	mux.Handle("PUT /api/v1/admin/audit/config", adminProtect(http.HandlerFunc(h.ServeAuditConfigUpdate)))
	mux.Handle("GET /api/v1/admin/audit/prune-preview", adminProtect(http.HandlerFunc(h.ServeAuditPrunePreview)))
	mux.Handle("GET /api/v1/admin/audit/export", adminProtect(http.HandlerFunc(h.ServeAuditExport)))
	mux.Handle("GET /api/v1/admin/dashboard", adminProtect(http.HandlerFunc(h.ServeDashboard)))
	mux.Handle("PUT /api/v1/admin/onboarding", adminProtect(http.HandlerFunc(h.ServeOnboardingDone)))
	mux.Handle("GET /api/v1/admin/db/export", adminProtect(http.HandlerFunc(h.ServeDBExport)))
	mux.Handle("POST /api/v1/admin/db/import", adminProtect(http.HandlerFunc(h.ServeDBImport)))
	mux.Handle("POST /api/v1/admin/db/import/confirm", adminProtect(http.HandlerFunc(h.ServeDBImportConfirm)))
	mux.Handle("GET /api/v1/admin/appinfo", adminProtect(http.HandlerFunc(h.ServeAppInfo)))
	mux.HandleFunc("GET /api/v1/public/version", h.ServePublicVersion)

	if h.logLevel != nil {
		mux.Handle("GET /api/v1/admin/ops/log-level", adminProtect(http.HandlerFunc(h.ServeLogLevel)))
		mux.Handle("PUT /api/v1/admin/ops/log-level", adminProtect(http.HandlerFunc(h.ServeLogLevelUpdate)))
	}
}

// registerAdminClusterRoutes wires the admin cluster management endpoints
// (list, create, detail, update, test, delete, rename). Admin-only.
func registerAdminClusterRoutes(mux routeRegistrar, adminProtect adminRouteProtect, h *AdminClusters) {
	mux.Handle("GET /api/v1/admin/clusters", adminProtect(http.HandlerFunc(h.ServeList)))
	mux.Handle("POST /api/v1/admin/clusters", adminProtect(http.HandlerFunc(h.ServeCreate)))
	mux.Handle("POST /api/v1/admin/clusters/probe", adminProtect(http.HandlerFunc(h.ServeProbe)))
	mux.Handle("GET /api/v1/admin/clusters/{name}", adminProtect(http.HandlerFunc(h.ServeClusterDetail)))
	mux.Handle("PUT /api/v1/admin/clusters/{name}", adminProtect(http.HandlerFunc(h.ServeUpdate)))
	mux.Handle("PUT /api/v1/admin/clusters/{name}/rename", adminProtect(http.HandlerFunc(h.ServeRename)))
	mux.Handle("PUT /api/v1/admin/clusters/{name}/vm-creation", adminProtect(http.HandlerFunc(h.ServeVMCreation)))
	mux.Handle("GET /api/v1/admin/clusters/{name}/realms", adminProtect(http.HandlerFunc(h.ServeRealmList)))
	mux.Handle("PUT /api/v1/admin/clusters/{name}/realms/{realm}", adminProtect(http.HandlerFunc(h.ServeRealmSwitch)))
	mux.Handle("POST /api/v1/admin/clusters/{name}/realms/{realm}/review", adminProtect(http.HandlerFunc(h.ServeRealmReview)))
	mux.Handle("GET /api/v1/admin/clusters/{name}/realms/{realm}/grants", adminProtect(http.HandlerFunc(h.ServeRealmGrants)))
	mux.Handle("POST /api/v1/admin/clusters/{name}/realms/{realm}/grants/{pool}/approve", adminProtect(http.HandlerFunc(h.ServeRealmApprove)))
	mux.Handle("GET /api/v1/admin/clusters/{name}/tests", adminProtect(http.HandlerFunc(h.ServeTestHistory)))
	mux.Handle("POST /api/v1/admin/clusters/{name}/test", adminProtect(http.HandlerFunc(h.ServeTest)))
	mux.Handle("DELETE /api/v1/admin/clusters/{name}", adminProtect(http.HandlerFunc(h.ServeDelete)))
}

// registerAdminDocsRoutes wires the admin documentation CRUD
// (list, create, update, delete, toggle). Admin-only.
//

func registerAdminDocsRoutes(mux routeRegistrar, adminProtect adminRouteProtect, h *AdminDocs) {
	mux.Handle("GET /api/v1/admin/docs", adminProtect(http.HandlerFunc(h.ServeDocsList)))
	mux.Handle("POST /api/v1/admin/docs", adminProtect(http.HandlerFunc(h.ServeDocCreate)))
	mux.Handle("PUT /api/v1/admin/docs/order", adminProtect(http.HandlerFunc(h.ServeDocOrder)))
	mux.Handle("PUT /api/v1/admin/docs/{id}/{lang}", adminProtect(http.HandlerFunc(h.ServeDocUpdate)))
	mux.Handle("DELETE /api/v1/admin/docs/{id}/{lang}", adminProtect(http.HandlerFunc(h.ServeDocDelete)))
	mux.Handle("POST /api/v1/admin/docs/{id}/{lang}/toggle", adminProtect(http.HandlerFunc(h.ServeDocToggle)))
}
