//nolint:wsl_v5 // composition root keeps dependency wiring readable
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/notify"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
	"pvmss/server/internal/telemetry"
	"pvmss/server/internal/vm"
	"sync"
	"sync/atomic"
	"time"
)

// routerDeps groups the shared dependencies for building the HTTP router.
// It collapses the eleven positional parameters buildRouter used to take
// (SonarQube go:S107).
type routerDeps struct {
	runPostCreate     func(func(context.Context))
	holdShutdown      vm.ShutdownHold
	cfg               config.Configuration
	clusterRegistry   *cluster.Registry
	inventoryRegistry *inventory.Registry
	sessions          *auth.SessionManager
	st                *store.Store
	policy            *policy.Policy
	webDir            string
	logger            *slog.Logger
	logLevel          *slog.LevelVar
}

// runNotifications delivers queued notifications until ctx ends.
func runNotifications(ctx context.Context, st *store.Store, clusters *cluster.Registry, indexes *inventory.Registry, log *slog.Logger) {
	dispatcher := notify.Dispatcher{
		Store: st, Sender: notify.NewSender(), Log: log, Now: time.Now,
		Clusters: clusters.List, Fresh: indexes.IsIndexFresh,
		UserEmail: func(ctx context.Context, data store.NotificationData) (string, error) {
			user := data.User
			if user == "" {
				owner, found, err := st.ManagedPoolSSOUser(ctx, data.Cluster, data.Pool)
				if err != nil || !found {
					return "", err
				}
				user = owner
				if user == "" {
					user = data.Pool + "@pve"
				}
			}
			client, err := clusters.Client(data.Cluster)
			if err != nil {
				return "", err
			}
			directory, ok := client.(interface {
				UserEmail(context.Context, string) (string, error)
			})
			if !ok {
				return "", nil
			}
			return directory.UserEmail(ctx, user)
		},
	}
	dispatcher.Run(ctx)
}

// initialHandler serves the setup router until a first cluster is registered,
// then the full one.
func initialHandler(deps routerDeps) http.Handler {
	build := func() http.Handler { return buildRouter(deps) }
	if len(deps.clusterRegistry.List()) == 0 {
		return newSetupRouterSwap(buildSetupRouter(deps), deps.clusterRegistry, build)
	}

	return build()
}

// buildRouter wires all HTTP handlers into the final router. On a first run,
// with zero clusters, buildSetupRouter is served until one is registered.
func buildRouter(deps routerDeps) http.Handler {
	cfg := deps.cfg
	clusterRegistry := deps.clusterRegistry
	inventoryRegistry := deps.inventoryRegistry
	sessions := deps.sessions
	st := deps.st
	webDir := deps.webDir
	logger := deps.logger
	policyService := deps.policy
	freshness := inventoryFreshness{registry: inventoryRegistry}
	health := httpapi.NewHealth(st, logger, freshness, 2*cfg.InventoryRefreshInterval)
	authHandler := httpapi.NewAuthWithRegistry(clusterRegistry, st, sessions, cfg.AdminPasswordHash, logger)
	authHandler.SetClusterFreshnessChecker(freshness, 2*cfg.InventoryRefreshInterval)
	health.SetAuthHandler(authHandler)
	clusterNodes := httpapi.NewClusterNodesWithRegistry(inventoryRegistry, authHandler, logger)
	clusterRefresh := httpapi.NewClusterRefreshWithRegistry(inventoryRegistry, clusterRegistry, authHandler, logger)
	vms := httpapi.NewVMsWithRegistry(inventoryRegistry, authHandler, cfg.MaxListPageSize, 0, logger, st, policyService)

	refreshers := httpapi.NewRegistryRefresherResolver(inventoryRegistry)
	consoleTickets := vm.NewConsoleTicketStore()

	// Every handler resolves its cluster.Client and inventory.Index per request
	// from the request's own :cluster value - a request scoped to one cluster
	// must never be served from another cluster's client (cross-tenant data leak
	// when node names or vmids collide between clusters).
	vmDetail := httpapi.NewVMDetailWithRegistry(httpapi.VMDetailDeps{Source: inventoryRegistry, Auth: authHandler, Clients: clusterRegistry, Store: st, Refreshers: refreshers, Log: logger}, policyService)
	vmBulk := httpapi.NewVMBulkWithRegistry(httpapi.VMBulkRegistryDeps{Registry: inventoryRegistry, Auth: authHandler, Store: st, Log: logger, Clients: clusterRegistry, Refreshers: refreshers})
	vmStatusBatch := httpapi.NewVMStatusBatch(httpapi.VMStatusBatchDeps{Source: inventoryRegistry, Auth: authHandler, Clients: clusterRegistry, Log: logger})
	vmCloudInit := httpapi.NewVMCloudInit(httpapi.VMCloudInitDeps{Source: inventoryRegistry, Auth: authHandler, Clients: clusterRegistry, Audit: st, Log: logger})
	vmCreate := httpapi.NewVMCreateWithRegistry(
		authHandler,
		st,
		clusterRegistry,
		logger,
		policyService,
	)
	vmCreate.SetPostCreateRunner(deps.runPostCreate)
	vmCreate.SetShutdownHold(deps.holdShutdown)
	vmCreate.SetInventoryRefreshers(refreshers)
	vmCreate.SetInventorySource(inventoryRegistry)
	// The router serves nothing yet, so no new VM can take the name, quota slot or
	// address of a clone that the last stop cut short.
	vmCreate.ResumeCreations(context.Background())
	tasks := httpapi.NewTasksWithRegistry(authHandler, clusterRegistry, refreshers, logger)
	snapshots := httpapi.NewVMSnapshotsWithRegistry(httpapi.VMSnapshotsRegistryDeps{Source: inventoryRegistry, Auth: authHandler, Clients: clusterRegistry, Store: st, Log: logger, Policy: policyService})
	adminMigration := httpapi.NewAdminMigrationWithRegistry(httpapi.AdminMigrationRegistryDeps{Source: inventoryRegistry, Auth: authHandler, Clients: clusterRegistry, Store: st, Log: logger})
	vmConsole := httpapi.NewVMConsole(httpapi.VMConsoleDeps{Source: inventoryRegistry, Auth: authHandler, Clients: clusterRegistry, Tickets: consoleTickets, Store: st, Log: logger})
	vmSerialConsole := httpapi.NewVMSerialConsole(httpapi.VMConsoleDeps{Source: inventoryRegistry, Auth: authHandler, Clients: clusterRegistry, Tickets: consoleTickets, Store: st, Log: logger})
	vmMetrics := httpapi.NewVMMetricsWithRegistry(inventoryRegistry, authHandler, clusterRegistry, st, logger)
	adminCatalog := httpapi.NewAdminCatalogWithRegistry(authHandler, st, clusterRegistry, inventoryRegistry, logger)
	adminPolicy := httpapi.NewAdminPolicyWithRegistry(authHandler, policyService, clusterRegistry, logger)
	adminPolicy.SetStore(st)
	quotaRequests := httpapi.NewQuotaRequests(authHandler, policyService, st, logger)
	adminPools := httpapi.NewAdminPoolsWithRegistry(httpapi.AdminPoolsRegistryDeps{Auth: authHandler, Clients: clusterRegistry, Source: inventoryRegistry, Audit: st, Store: st, Policy: policyService, Log: logger})
	adminRecovery := httpapi.NewAdminRecovery(httpapi.AdminRecoveryDeps{Auth: authHandler, Clients: clusterRegistry, Source: inventoryRegistry, Store: st, Log: logger})
	adminOps := httpapi.NewAdminOps(authHandler, st, inventoryRegistry, appVersion, logger)
	// The level at build time is the startup default (LOG_LEVEL); nothing has
	// changed it yet. The runtime endpoint can move it and reset back to it.
	adminOps.SetLogLevel(deps.logLevel, deps.logLevel.Level())
	adminOps.SetInventorySource(inventoryRegistry, 2*cfg.InventoryRefreshInterval)

	// Browser trace export (ADR 0002): the proxy exists only when an OTLP
	// trace endpoint is configured, and the public version endpoint tells the
	// SPA so it sends nothing otherwise.
	traces := newTracesProxy(logger)
	adminOps.SetBrowserTelemetry(traces != nil)
	adminClusters := httpapi.NewAdminClusters(authHandler, st, clusterRegistry, inventoryRegistry, logger)
	docsHandler := httpapi.NewDocsAPIHandler(authHandler, st, logger)
	adminDocs := httpapi.NewAdminDocs(authHandler, st, docsHandler, logger)
	adminAccounts := httpapi.NewAdminAccounts(authHandler, st, cfg.MaxLocalAdmins, logger)
	setup := httpapi.NewSetup(st, cfg.AdminPasswordHash != "", logger)

	authHandler.SetTrustedProxyHops(cfg.TrustedProxyHops)
	authHandler.DisableMaintenanceBlock(cfg.MaintenanceDisabled)

	return httpapi.NewRouter(httpapi.RouterConfig{
		Health:           health,
		ClusterNodes:     clusterNodes,
		ClusterRefresh:   clusterRefresh,
		VMs:              vms,
		VMDetail:         vmDetail,
		VMBulk:           vmBulk,
		VMStatusBatch:    vmStatusBatch,
		VMCloudInit:      vmCloudInit,
		VMCreate:         vmCreate,
		Tasks:            tasks,
		Auth:             authHandler,
		WebBuildDir:      webDir,
		Log:              logger,
		Store:            st,
		VMSnapshots:      snapshots,
		VMConsole:        vmConsole,
		VMSerialConsole:  vmSerialConsole,
		VMMetrics:        vmMetrics,
		AdminCatalog:     adminCatalog,
		AdminPolicy:      adminPolicy,
		QuotaRequests:    quotaRequests,
		AdminPools:       adminPools,
		AdminRecovery:    adminRecovery,
		AdminOps:         adminOps,
		AdminClusters:    adminClusters,
		Docs:             docsHandler,
		AdminDocs:        adminDocs,
		Announcements:    httpapi.NewAnnouncements(authHandler, st, logger),
		AdminMigration:   adminMigration,
		AdminAccounts:    adminAccounts,
		Notifications:    httpapi.NewAdminNotifications(authHandler, st, notify.NewSender(), logger),
		Setup:            setup,
		TrustedProxyHops: cfg.TrustedProxyHops,
		RateLimitMax:     cfg.RateLimitMax,
		Traces:           traces,
		Telemetry:        telemetryOn(cfg),
	})
}

// telemetryOn mirrors telemetry.Setup's own condition: OTLP export or the
// metrics listener. Without either, no request is traced or measured.
func telemetryOn(cfg config.Configuration) bool {
	return telemetry.Enabled(os.Getenv) || cfg.MetricsPort != 0
}

// buildSetupRouter wires the reduced first-run router: everything the setup
// wizard needs (SPA, health, auth, cluster registration, setup endpoints) and
// nothing that would dereference a cluster client. The registries are shared
// with the full router, so POST /admin/clusters registers into the live
// instance and the swapper promotes to the full router on the next request.
func buildSetupRouter(deps routerDeps) http.Handler {
	cfg := deps.cfg
	st := deps.st
	logger := deps.logger
	freshness := inventoryFreshness{registry: deps.inventoryRegistry}
	health := httpapi.NewHealth(st, logger, freshness, 2*cfg.InventoryRefreshInterval)
	authHandler := httpapi.NewAuthWithRegistry(deps.clusterRegistry, st, deps.sessions, cfg.AdminPasswordHash, logger)
	authHandler.SetClusterFreshnessChecker(freshness, 2*cfg.InventoryRefreshInterval)
	health.SetAuthHandler(authHandler)
	authHandler.SetTrustedProxyHops(cfg.TrustedProxyHops)
	authHandler.DisableMaintenanceBlock(cfg.MaintenanceDisabled)
	adminClusters := httpapi.NewAdminClusters(authHandler, st, deps.clusterRegistry, deps.inventoryRegistry, logger)
	return httpapi.NewRouter(httpapi.RouterConfig{
		Health:           health,
		Auth:             authHandler,
		AdminClusters:    adminClusters,
		Announcements:    httpapi.NewAnnouncements(authHandler, st, logger),
		Setup:            httpapi.NewSetup(st, cfg.AdminPasswordHash != "", logger),
		WebBuildDir:      deps.webDir,
		Log:              logger,
		Store:            st,
		TrustedProxyHops: cfg.TrustedProxyHops,
		RateLimitMax:     cfg.RateLimitMax,
		Telemetry:        telemetryOn(cfg),
	})
}

// setupRouterSwap serves the setup router until the first cluster lands in
// the registry, then builds the full router once and delegates to it. It lets
// the wizard's own POST /admin/clusters complete against the setup router
// while the very next request reaches the complete API.
type setupRouterSwap struct {
	setup    http.Handler
	registry *cluster.Registry
	full     func() http.Handler
	swapped  atomic.Bool
}

func newSetupRouterSwap(setup http.Handler, registry *cluster.Registry, build func() http.Handler) *setupRouterSwap {
	return &setupRouterSwap{setup: setup, registry: registry, full: sync.OnceValue(build)}
}

func (s *setupRouterSwap) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.swapped.Load() {
		if len(s.registry.List()) == 0 {
			s.setup.ServeHTTP(w, r)
			return
		}
		s.swapped.Store(true)
	}
	s.full().ServeHTTP(w, r)
}

// inventoryFreshness adapts inventory.Registry to httpapi.ClusterFreshnessChecker.
// It reads each cluster's Index.RefreshedAt (already maintained by the refresh
// goroutines), so the health handler never calls a cluster.
type inventoryFreshness struct {
	registry *inventory.Registry
}

func (f inventoryFreshness) Clusters() []httpapi.ClusterFreshness {
	all := f.registry.All()
	result := make([]httpapi.ClusterFreshness, 0, len(all))
	for name, index := range all {
		refreshedAt := time.Time{}
		if index != nil {
			refreshedAt = index.RefreshedAt
		}
		result = append(result, httpapi.ClusterFreshness{Name: name, RefreshedAt: refreshedAt})
	}
	return result
}

// newTracesProxy returns the browser trace proxy, or nil when no OTLP trace
// endpoint is configured or its collector TLS files cannot be loaded (the
// proxy is then left unregistered and a warning is logged).
func newTracesProxy(logger *slog.Logger) *httpapi.TracesProxy {
	endpoint := telemetry.TraceEndpoint(os.Getenv)
	if endpoint == "" {
		return nil
	}

	tlsCfg, err := telemetry.TraceTLSConfig(os.Getenv)
	if err != nil {
		logger.Warn("browser trace proxy disabled", "component", "main", "error", err)

		return nil
	}

	traces := httpapi.NewTracesProxy(endpoint, telemetry.TraceHeaders(os.Getenv))
	traces.SetTLSConfig(tlsCfg)

	return traces
}
