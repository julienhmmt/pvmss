//nolint:wsl_v5 // composition root keeps dependency wiring readable
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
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
	cfg               config.Configuration
	clusterRegistry   *cluster.Registry
	inventoryRegistry *inventory.Registry
	clusterClient     cluster.Client
	projection        *inventory.Projection
	refresher         *inventory.Refresher
	worker            vm.IndexRefresher
	sessions          *auth.SessionManager
	st                *store.Store
	policy            *policy.Policy
	webDir            string
	logger            *slog.Logger
	logLevel          *slog.LevelVar
}

// buildRouter wires all HTTP handlers into the final router. It performs the
// cluster.Writer/Creator type assertions (both Fake and Proxmox satisfy them)
// and constructs the handler graph from the shared dependencies. With no
// cluster client - first run, zero clusters - it builds the reduced setup
// router instead.
func buildRouter(deps routerDeps) (http.Handler, error) {
	if deps.clusterClient == nil {
		return buildSetupRouter(deps), nil
	}
	cfg := deps.cfg
	clusterRegistry := deps.clusterRegistry
	inventoryRegistry := deps.inventoryRegistry
	clusterClient := deps.clusterClient
	projection := deps.projection
	worker := deps.worker
	sessions := deps.sessions
	st := deps.st
	webDir := deps.webDir
	logger := deps.logger
	policyService := deps.policy
	freshness := inventoryFreshness{registry: inventoryRegistry, demoMode: cfg.ClusterSource == "fake"}
	health := httpapi.NewHealth(st, logger, freshness, 2*cfg.InventoryRefreshInterval)
	authHandler := httpapi.NewAuthWithRegistry(clusterRegistry, st, sessions, cfg.AdminPasswordHash, logger)
	authHandler.SetClusterFreshnessChecker(freshness, 2*cfg.InventoryRefreshInterval)
	health.SetAuthHandler(authHandler)
	clusterNodes := httpapi.NewClusterNodesWithRegistry(inventoryRegistry, authHandler, logger)
	clusterRefresh := httpapi.NewClusterRefreshWithRegistry(inventoryRegistry, clusterRegistry, authHandler, logger)
	vms := httpapi.NewVMsWithRegistry(inventoryRegistry, authHandler, cfg.MaxListPageSize, 0, logger, st, policyService)

	clients, err := resolveClusterClientInterfaces(clusterClient)
	if err != nil {
		return nil, err
	}

	consoleTickets := vm.NewConsoleTicketStore()

	// Every *WithRegistry constructor below resolves its cluster.Client and
	// inventory.Index per request from the request's own :cluster value via
	// clusterRegistry/inventoryRegistry, instead of the single clusterClient
	// resolved above - a request scoped to a non-default cluster must never
	// be served from another cluster's client (cross-tenant data leak when
	// node names or vmids collide between clusters).
	vmDetail := httpapi.NewVMDetailWithRegistry(httpapi.VMDetailDeps{Source: inventoryRegistry, Projection: projection, Auth: authHandler, Writer: clients.writer, Clients: clusterRegistry, Store: st, Refresher: worker, StatusReader: clients.statusReader, Creator: clients.creator, GuestNetReader: clients.guestNetReader, Log: logger}, policyService)
	vmBulk := httpapi.NewVMBulkWithRegistry(httpapi.VMBulkRegistryDeps{Registry: inventoryRegistry, Projection: projection, Auth: authHandler, Writer: clients.writer, Store: st, Refresher: worker, Log: logger, Clients: clusterRegistry})
	vmStatusBatch := httpapi.NewVMStatusBatch(httpapi.VMStatusBatchDeps{Source: inventoryRegistry, Auth: authHandler, StatusReader: clients.statusReader, Clients: clusterRegistry, Log: logger})
	vmCloudInit := httpapi.NewVMCloudInit(httpapi.VMCloudInitDeps{Source: inventoryRegistry, Projection: projection, Auth: authHandler, Client: clients.cloudInit, Audit: st, Clients: clusterRegistry, Log: logger})
	vmCreate := httpapi.NewVMCreateWithRegistry(
		authHandler,
		st,
		clusterRegistry,
		clients.creator,
		logger,
		policyService,
	)
	vmCreate.SetPostCreateRunner(deps.runPostCreate)
	vmCreate.SetTrustedProxyHops(cfg.TrustedProxyHops)
	vmCreate.SetInventoryRefreshers(httpapi.NewRegistryRefresherResolver(inventoryRegistry))
	vmCreate.SetInventorySource(inventoryRegistry)
	tasks := httpapi.NewTasksWithRegistry(authHandler, clusterRegistry, clients.creator, worker, httpapi.NewRegistryRefresherResolver(inventoryRegistry), logger)
	snapshots := httpapi.NewVMSnapshotsWithRegistry(httpapi.VMSnapshotsRegistryDeps{Source: inventoryRegistry, Projection: projection, Auth: authHandler, Reader: clients.snapshotReader, Writer: clients.snapshotWriter, Clients: clusterRegistry, Store: st, Log: logger, Policy: policyService})
	adminMigration := httpapi.NewAdminMigrationWithRegistry(httpapi.AdminMigrationRegistryDeps{Source: inventoryRegistry, Projection: projection, Auth: authHandler, Migrator: clients.migrator, Status: clients.statusReader, Clients: clusterRegistry, Store: st, Log: logger})
	vmConsole := httpapi.NewVMConsoleWithRegistry(httpapi.VMConsoleRegistryDeps{Source: inventoryRegistry, Projection: projection, Auth: authHandler, Relay: clients.consoleRelay, Clients: clusterRegistry, Tickets: consoleTickets, Store: st, Log: logger})
	vmSerialConsole := httpapi.NewVMSerialConsoleWithRegistry(httpapi.VMSerialConsoleRegistryDeps{Source: inventoryRegistry, Projection: projection, Auth: authHandler, Relay: clients.serialRelay, Clients: clusterRegistry, Tickets: consoleTickets, Store: st, Log: logger})
	vmMetrics := httpapi.NewVMMetricsWithRegistry(inventoryRegistry, projection, authHandler, clients.metricsReader, clients.metricsCurrentReader, clusterRegistry, logger)
	adminCatalog := httpapi.NewAdminCatalogWithRegistry(authHandler, st, clusterRegistry, projection, logger)
	adminCatalog.SetTrustedProxyHops(cfg.TrustedProxyHops)
	adminPolicy := httpapi.NewAdminPolicyWithRegistry(authHandler, policyService, clusterRegistry, logger)
	adminPolicy.SetStore(st)
	adminPolicy.SetTrustedProxyHops(cfg.TrustedProxyHops)
	quotaRequests := httpapi.NewQuotaRequests(authHandler, policyService, st, logger)
	quotaRequests.SetTrustedProxyHops(cfg.TrustedProxyHops)
	adminPools := httpapi.NewAdminPoolsWithRegistry(httpapi.AdminPoolsRegistryDeps{Auth: authHandler, Clients: clusterRegistry, Source: inventoryRegistry, Projection: projection, Writer: clients.writer, Audit: st, Refresher: worker, Store: st, Policy: policyService, Log: logger})
	adminPools.SetTrustedProxyHops(cfg.TrustedProxyHops)
	adminRecovery := httpapi.NewAdminRecovery(httpapi.AdminRecoveryDeps{Auth: authHandler, Clients: clusterRegistry, Source: inventoryRegistry, Projection: projection, Store: st, Log: logger})
	adminRecovery.SetTrustedProxyHops(cfg.TrustedProxyHops)
	adminOps := httpapi.NewAdminOps(authHandler, st, projection, appVersion, logger)
	// The level at build time is the startup default (LOG_LEVEL); nothing has
	// changed it yet. The runtime endpoint can move it and reset back to it.
	adminOps.SetLogLevel(deps.logLevel, deps.logLevel.Level())
	adminOps.SetTrustedProxyHops(cfg.TrustedProxyHops)
	adminOps.SetInventorySource(inventoryRegistry, 2*cfg.InventoryRefreshInterval)

	// Browser trace export (ADR 0002): the proxy exists only when an OTLP
	// trace endpoint is configured, and the public version endpoint tells the
	// SPA so it sends nothing otherwise.
	traces := newTracesProxy(logger)
	adminOps.SetBrowserTelemetry(traces != nil)
	adminClusters := httpapi.NewAdminClusters(authHandler, st, clusterRegistry, inventoryRegistry, logger)
	adminClusters.SetTrustedProxyHops(cfg.TrustedProxyHops)
	docsHandler := httpapi.NewDocsAPIHandler(authHandler, st, logger)
	adminDocs := httpapi.NewAdminDocs(authHandler, st, docsHandler, logger)
	adminDocs.SetTrustedProxyHops(cfg.TrustedProxyHops)
	adminAccounts := httpapi.NewAdminAccounts(authHandler, st, cfg.MaxLocalAdmins, logger)
	adminAccounts.SetTrustedProxyHops(cfg.TrustedProxyHops)
	setup := httpapi.NewSetup(st, cfg.AdminPasswordHash != "", logger)

	authHandler.SetTrustedProxyHops(cfg.TrustedProxyHops)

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
		SnapshotHandlers: []*httpapi.VMSnapshots{snapshots},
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
		AdminMigration:   adminMigration,
		AdminAccounts:    adminAccounts,
		Setup:            setup,
		TrustedProxyHops: cfg.TrustedProxyHops,
		RateLimitMax:     cfg.RateLimitMax,
		Traces:           traces,
		Telemetry:        telemetryOn(cfg),
	}), nil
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
	freshness := inventoryFreshness{registry: deps.inventoryRegistry, demoMode: false}
	health := httpapi.NewHealth(st, logger, freshness, 2*cfg.InventoryRefreshInterval)
	authHandler := httpapi.NewAuthWithRegistry(deps.clusterRegistry, st, deps.sessions, cfg.AdminPasswordHash, logger)
	authHandler.SetClusterFreshnessChecker(freshness, 2*cfg.InventoryRefreshInterval)
	health.SetAuthHandler(authHandler)
	authHandler.SetTrustedProxyHops(cfg.TrustedProxyHops)
	adminClusters := httpapi.NewAdminClusters(authHandler, st, deps.clusterRegistry, deps.inventoryRegistry, logger)
	adminClusters.SetTrustedProxyHops(cfg.TrustedProxyHops)
	return httpapi.NewRouter(httpapi.RouterConfig{
		Health:           health,
		Auth:             authHandler,
		AdminClusters:    adminClusters,
		Setup:            httpapi.NewSetup(st, cfg.AdminPasswordHash != "", logger),
		WebBuildDir:      deps.webDir,
		Log:              logger,
		Store:            st,
		TrustedProxyHops: cfg.TrustedProxyHops,
		RateLimitMax:     cfg.RateLimitMax,
		Telemetry:        telemetryOn(cfg),
	})
}

// setupSwapHandler wraps the setup-only router so the first registered
// cluster triggers a one-time rebuild with the now-resolvable primary
// dependencies.
func setupSwapHandler(setup http.Handler, deps routerDeps) http.Handler {
	return &setupRouterSwap{
		setup: setup, registry: deps.clusterRegistry, log: deps.logger,
		build: func() (http.Handler, error) {
			names := deps.clusterRegistry.List()
			if len(names) == 0 {
				return nil, cluster.ErrClusterNotFound
			}
			primary := names[0]
			client, err := deps.clusterRegistry.Client(primary)
			if err != nil {
				return nil, err
			}
			projection, worker, refresher, err := resolvePrimaryInventory(deps.inventoryRegistry, primary)
			if err != nil {
				return nil, err
			}
			deps.clusterClient = client
			deps.projection = projection
			deps.worker = worker
			deps.refresher = refresher
			return buildRouter(deps)
		},
	}
}

// setupRouterSwap serves the setup router until the first cluster lands in
// the registry, then builds the full router once and delegates to it. It lets
// the wizard's own POST /admin/clusters complete against the setup router
// while the very next request reaches the complete API.
type setupRouterSwap struct {
	setup    http.Handler
	registry *cluster.Registry
	log      *slog.Logger
	build    func() (http.Handler, error)
	mu       sync.Mutex
	full     atomic.Pointer[http.Handler]
}

func (s *setupRouterSwap) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if full := s.full.Load(); full != nil {
		(*full).ServeHTTP(w, r)
		return
	}
	if len(s.registry.List()) == 0 {
		s.setup.ServeHTTP(w, r)
		return
	}
	// Only a successful build is stored, so a failed attempt is retried by the next request.
	s.mu.Lock()
	if s.full.Load() == nil {
		if built, err := s.build(); err != nil {
			s.log.ErrorContext(r.Context(), "full router build after setup failed", "component", "main", "error", err)
		} else {
			s.full.Store(&built)
		}
	}
	s.mu.Unlock()
	if full := s.full.Load(); full != nil {
		(*full).ServeHTTP(w, r)
		return
	}
	s.setup.ServeHTTP(w, r)
}

// registryClusterRefresh refreshes one cluster through the inventory
// registry, so it always drives the cluster's current worker - an admin edit
// replaces the worker and its client.
type registryClusterRefresh struct {
	registry *inventory.Registry
	name     string
}

func (r registryClusterRefresh) Refresh(ctx context.Context) (time.Time, error) {
	return r.registry.Refresh(ctx, r.name)
}

// clusterClientInterfaces bundles the cluster.Client capability interfaces
// resolved once at router build time.
type clusterClientInterfaces struct {
	writer               cluster.Writer
	creator              cluster.Creator
	cloudInit            vm.CloudInitReadWriter
	snapshotReader       cluster.SnapshotReader
	snapshotWriter       cluster.SnapshotWriter
	migrator             cluster.Migrator
	consoleRelay         cluster.ConsoleRelay
	serialRelay          cluster.TerminalRelay
	metricsReader        cluster.MetricsHistoryReader
	metricsCurrentReader cluster.MetricsCurrentReader
	statusReader         cluster.VMStatusReader
	guestNetReader       cluster.GuestNetworkReader
}

// must asserts the cluster client implements capability interface T. Every
// concrete client (Fake, Proxmox) satisfies all of them; a missing one is a
// wiring error, not a runtime condition.
func must[T any](client cluster.Client, name string) (T, error) {
	capability, ok := client.(T)
	if !ok {
		var zero T
		return zero, fmt.Errorf("cluster client does not implement %s", name)
	}
	return capability, nil
}

// resolveClusterClientInterfaces asserts that the cluster client implements
// every capability interface the router needs. Both cluster.Client
// implementations (Fake, Proxmox) satisfy all of them - reads and writes are
// separated by interface, not by implementation.
func resolveClusterClientInterfaces(clusterClient cluster.Client) (clusterClientInterfaces, error) {
	var c clusterClientInterfaces
	var err error

	if c.writer, err = must[cluster.Writer](clusterClient, "Writer"); err != nil {
		return c, err
	}
	if c.creator, err = must[cluster.Creator](clusterClient, "Creator"); err != nil {
		return c, err
	}
	if c.cloudInit, err = must[vm.CloudInitReadWriter](clusterClient, "CloudInitReadWriter"); err != nil {
		return c, err
	}
	if c.snapshotReader, err = must[cluster.SnapshotReader](clusterClient, "SnapshotReader"); err != nil {
		return c, err
	}
	if c.snapshotWriter, err = must[cluster.SnapshotWriter](clusterClient, "SnapshotWriter"); err != nil {
		return c, err
	}
	if c.migrator, err = must[cluster.Migrator](clusterClient, "Migrator"); err != nil {
		return c, err
	}
	if c.consoleRelay, err = must[cluster.ConsoleRelay](clusterClient, "ConsoleRelay"); err != nil {
		return c, err
	}
	if c.serialRelay, err = must[cluster.TerminalRelay](clusterClient, "TerminalRelay"); err != nil {
		return c, err
	}
	if c.metricsReader, err = must[cluster.MetricsHistoryReader](clusterClient, "MetricsHistoryReader"); err != nil {
		return c, err
	}
	if c.metricsCurrentReader, err = must[cluster.MetricsCurrentReader](clusterClient, "MetricsCurrentReader"); err != nil {
		return c, err
	}
	if c.statusReader, err = must[cluster.VMStatusReader](clusterClient, "VMStatusReader"); err != nil {
		return c, err
	}
	if c.guestNetReader, err = must[cluster.GuestNetworkReader](clusterClient, "GuestNetworkReader"); err != nil {
		return c, err
	}

	return c, nil
}

// inventoryFreshness adapts inventory.Registry to httpapi.ClusterFreshnessChecker.
// It reads each cluster's Index.RefreshedAt (already maintained by the refresh
// goroutines) and the demoMode flag - zero cluster.Client calls from the health
// handler.
type inventoryFreshness struct {
	registry *inventory.Registry
	demoMode bool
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

func (f inventoryFreshness) DemoMode() bool {
	return f.demoMode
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
