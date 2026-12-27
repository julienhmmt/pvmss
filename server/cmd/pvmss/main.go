// Command pvmss serves the SPA and REST API on a single port.
//
//nolint:wsl_v5 // composition root keeps dependency wiring readable
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/config"
	"pvmss/server/internal/notify"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/telemetry"
	"pvmss/server/internal/vm"
	"runtime/debug"
	"syscall"
	"time"

	"go.opentelemetry.io/otel"
)

const (
	readHeaderTimeout = 2 * time.Second
	readTimeout       = 5 * time.Second
	writeTimeout      = 10 * time.Second
	idleTimeout       = 120 * time.Second
	maxHeaderBytes    = 1 << 20 // 1 MiB

	// Timeout strategy (defence in depth):
	//
	// 1. Server-level (here): readHeader, read, write, idle bound every
	// request. The write timeout is the outer ceiling for any handler,
	// including cluster calls.
	// 2. Handler-level: every handler that calls the cluster client passes
	// r.Context(), so cluster operations inherit the server's write
	// deadline and are cancelled when it fires.
	// 3. Worker-level: inventory refreshCycle wraps its cluster call in
	// context.WithTimeout(ctx, cfg.InventoryRefreshTimeout) so a hung
	// upstream cannot hold the singleflight lock indefinitely.
	//
	// Authenticated writes (VM actions, snapshots, bulk, manual refresh) can
	// outlast writeTimeout (lock retry 30s, refresh timeout 15s): the router's
	// withLongWriteDeadline lifts it per request for them.

	// appVersion is the version string surfaced in the dashboard, the admin
	// app info page, and the public /api/v1/public/version endpoint.
	// It is a compile-time literal; no runtime discovery is performed.
	appVersion = "1.2.0"
)

func main() {
	os.Exit(run())
}

// run is the composition root: it wires every runtime dependency in startup
// order and drives the server lifecycle. Each phase is extracted into a named
// function so the wiring sequence stays readable; defers for closeable
// resources remain here so they always fire on any return path.
func run() int {
	stderr := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	cfg, logger, logLevel, logCloser, err := loadConfig(stderr)
	if err != nil {
		return 1
	}
	defer func() { _ = logCloser.Close() }()

	bi, _ := debug.ReadBuildInfo()

	tel, err := telemetry.Setup(context.Background(), telemetry.Config{
		Version: appVersion, Commit: vcsSetting(bi, "vcs.revision"), Metrics: cfg.MetricsPort != 0,
	}, os.Getenv)
	if err != nil {
		logger.Warn("telemetry disabled: setup failed", "component", "main", "error", err)
	}

	defer shutdownTelemetry(tel, logger)

	st, err := openStore(cfg, logger)
	if err != nil {
		return 1
	}
	defer func() { _ = st.Close() }()

	webDir, err := resolveWebBuildDir(cfg.WebDir)
	if err != nil {
		logger.Error("web build directory not found", "component", "main", "error", err)
		return 1
	}
	logger.Debug("web build directory resolved", "component", "main", "webDir", webDir)

	clusterRegistry, err := initCluster(st, logger)
	if err != nil {
		return 1
	}

	inventoryRegistry := initInventory(cfg, clusterRegistry, logger)

	logBanner(logger, cfg, clusterRegistry.List(), bi, telemetry.EndpointHost(os.Getenv))
	logTLSAdvice(logger, cfg)

	if _, err := telemetry.RegisterInventoryGauges(otel.Meter("pvmss"), inventoryStats(inventoryRegistry)); err != nil {
		logger.Warn("inventory gauges not registered", "component", "main", "error", err)
	}

	stopMetrics, err := startMetricsServer(cfg, tel.MetricsHandler, logger)
	if err != nil {
		logger.Error("metrics server failed to start", "component", "main", "error", err)
		return 1
	}

	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_ = stopMetrics(ctx)
	}()

	// Start every worker before the HTTP server accepts traffic so the
	// projections are populated before the first request can arrive.
	inventoryCtx, cancelInventory := context.WithCancel(context.Background())

	var jobs backgroundJobs
	postCreateCtx, cancelPostCreate := context.WithCancel(context.Background())
	defer func() {
		cancelInventory()
		if !jobs.drain(cancelPostCreate) {
			logger.Warn("background jobs still running after shutdown deadline", "component", "main")
		}
	}()

	inventoryRegistry.StartTracked(inventoryCtx, jobs.start)

	// The one policy service shared by the router and the background
	// sweeps: projections are resolved per cluster through the inventory
	// registry, so quota and name checks never read another cluster's VMs.
	policyService := policy.New(st, nil)
	policyService.SetClusterProvider(clusterRegistry)
	policyService.SetProjectionSource(inventoryRegistry)
	policyService.SetQuotaAuditor(st)

	// Daily audit prune tick: deletes audit_log rows older than
	// the configured retention. Runs in its own goroutine so it does not
	// couple to the inventory worker's refresh cycle. A prune runs once at
	// startup, then every 24h.
	jobs.start(func() { runAuditPrune(inventoryCtx, st, logger) })

	// Daily lease sweep: stops and deletes VMs whose lease expired. Runs once
	// at startup, then every 24h, like the audit prune.
	jobs.start(func() { runLeaseSweep(inventoryCtx, st, clusterRegistry, inventoryRegistry, logger) })

	// Scheduled snapshots: a sweep every snapshotSweepInterval takes the due
	// automatic snapshots and prunes them to each VM's retention.
	jobs.start(func() {
		runSnapshotSweep(inventoryCtx, vm.SweepDependencies{
			Store:   st,
			Indexes: inventoryRegistry,
			Clients: clusterRegistry,
			Policy:  policyService,
			Log:     logger,
			Now:     time.Now,
			Notify:  st.EnqueueNotification,
		})
	})

	// Outgoing notifications: delivers the queue and reports clusters that
	// stay unreachable. Off until an administrator configures a webhook.
	dispatcher := notify.Dispatcher{
		Store: st, Sender: notify.NewSender(), Log: logger, Now: time.Now,
		Clusters: clusterRegistry.List, Fresh: inventoryRegistry.IsIndexFresh,
	}
	jobs.start(func() { dispatcher.Run(inventoryCtx) })

	sessions, err := auth.NewSessionManager(st, cfg.SessionSecret, cfg.CookieSecure)
	if err != nil {
		logger.Error("failed to create session manager", "component", "main", "error", err)
		return 1
	}

	deps := routerDeps{cfg: cfg, clusterRegistry: clusterRegistry, inventoryRegistry: inventoryRegistry, sessions: sessions, st: st, policy: policyService, webDir: webDir, logger: logger, logLevel: logLevel}
	deps.runPostCreate = func(job func(context.Context)) {
		jobs.start(func() { job(postCreateCtx) })
	}
	build := func() http.Handler { return buildRouter(deps) }
	var handler http.Handler
	if len(clusterRegistry.List()) == 0 {
		handler = newSetupRouterSwap(buildSetupRouter(deps), clusterRegistry, build)
	} else {
		handler = build()
	}

	// Discover cluster display names in the background so a down cluster
	// cannot block startup. DisplayName calls a GET (retried 3× with a 20s
	// client timeout) - a dead cluster would hang the server for up to 60s
	// per cluster before it ever started listening. The 5s per-cluster cap
	// bounds the worst case; a successful discovery updates the row and the
	// sidebar picks it up on the next /me or page load.
	jobs.start(func() { discoverClusterDisplayNames(inventoryCtx, clusterRegistry, st, logger) })

	return serve(handler, cfg, logger)
}

// shutdownTelemetry flushes the provider with a bounded deadline so a slow
// OTLP exporter cannot delay process exit.
func shutdownTelemetry(tel telemetry.Result, logger *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := tel.Shutdown(ctx); err != nil {
		logger.Warn("telemetry flush failed", "component", "main", "error", err)
	}
}

// serve starts the HTTP server and blocks until it stops via error or signal.
// On SIGINT/SIGTERM it gives the server 5 s to drain in-flight requests.
func serve(router http.Handler, cfg config.Configuration, logger *slog.Logger) int {
	srv := &http.Server{
		Addr:              listenAddr(cfg),
		Handler:           router,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		// Failed handshakes (missing client cert, ...) go to slog, not stderr.
		ErrorLog: slog.NewLogLogger(logger.With("component", "http").Handler(), slog.LevelWarn),
	}

	tlsCfg, err := cfg.ServerTLSConfig()
	if err != nil {
		logger.Error("server tls config failed", "component", "main", "error", err)
		return 1
	}

	srv.TLSConfig = tlsCfg

	ln, err := new(net.ListenConfig).Listen(context.Background(), "tcp", srv.Addr)
	if err != nil {
		logger.Error("server listen failed", "component", "main", "addr", srv.Addr, "error", err)
		return 1
	}

	logger.Info("server ready", "component", "main", "addr", srv.Addr)

	errCh := make(chan error, 1)
	go func() {
		if tlsCfg != nil {
			errCh <- srv.ServeTLS(ln, "", "")
			return
		}
		errCh <- srv.Serve(ln)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	var drainStart time.Time

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server error", "component", "main", "error", err)
			return 1
		}
	case sig := <-sigCh:
		logger.Info("shutdown signal received", "component", "main", "signal", sig.String())

		drainStart = time.Now()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error("server shutdown failed", "component", "main", "error", err)
			return 1
		}
	}

	logger.Info("server stopped", "component", "main", "durationMs", time.Since(drainStart).Milliseconds())

	return 0
}
