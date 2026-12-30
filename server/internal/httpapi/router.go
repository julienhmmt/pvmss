package httpapi

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
	"strings"
	"time"

	"go.opentelemetry.io/otel/trace"
)

const (
	authRateLimitMaxRequests = 10
	authRateLimitWindow      = time.Minute
	// clusterListRateLimitMaxRequests: nearly every page loads the pre-login
	// cluster list, so it gets its own per-IP budget, apart from login's.
	clusterListRateLimitMaxRequests = 120
	clusterListRateLimitWindow      = time.Minute
	vmWriteRateLimitMaxRequests     = 30
	vmWriteRateLimitWindow          = time.Minute
	// vmStatusRateLimitMaxRequests allows the frontend convergence loop to
	// poll batch live status every 1.5s for up to 30s per action (20 polls),
	// with headroom for concurrent actions.
	vmStatusRateLimitMaxRequests = 120
	vmStatusRateLimitWindow      = time.Minute
	// taskPollRateLimitMaxRequests allows the task tray to poll several
	// tasks at once (one GET per task per second) without letting one user
	// hammer the Proxmox task API.
	taskPollRateLimitMaxRequests    = 300
	taskPollRateLimitWindow         = time.Minute
	clusterTestRateLimitMaxRequests = 10
	clusterTestRateLimitWindow      = time.Minute
	adminWriteRateLimitMaxRequests  = 60
	adminWriteRateLimitWindow       = time.Minute
	authWriteRateLimitMaxRequests   = 30
	authWriteRateLimitWindow        = time.Minute
	// clientErrorRateLimitMaxRequests stays generous - an error burst is
	// exactly what the endpoint exists to see - but unbounded logging is a
	// spam vector.
	clientErrorRateLimitMaxRequests = 60
	clientErrorRateLimitWindow      = time.Minute
	// tracesRateLimitMaxRequests: one export per page view, so 60/min is a
	// sustained page-view per second - generous for telemetry, bounded for a
	// proxy that spends an upstream round trip per request.
	tracesRateLimitMaxRequests = 60
	tracesRateLimitWindow      = time.Minute
	// announcementRateLimitMaxRequests: every open page polls this route twice
	// a minute, and a maintenance signs everyone out, so a whole office behind
	// one IP shares the budget.
	announcementRateLimitMaxRequests = 1200
	announcementRateLimitWindow      = time.Minute
)

// errorResponse is the public error shape for unknown API paths.
type errorResponse struct {
	Detail string `json:"detail"`
}

// spaHandler serves static assets and falls back to index.html for client-side routes.
type spaHandler struct {
	root  http.FileSystem
	index string
	log   *slog.Logger
}

// RouterConfig configures NewRouter. VMCloudInit, VMCreate, Tasks,
// VMSnapshots, VMConsole, AdminCatalog, AdminPolicy, AdminPools, and
// AdminOps are optional - left nil/empty, their routes are simply not
// registered (router tests rely on this to omit handlers without panicking).
type RouterConfig struct {
	Health          http.Handler
	ClusterNodes    http.Handler
	ClusterRefresh  http.Handler
	VMs             http.Handler
	VMDetail        http.Handler
	VMBulk          *VMBulk
	VMStatusBatch   *VMStatusBatch
	VMCloudInit     *VMCloudInit
	VMCreate        *VMCreate
	Tasks           *Tasks
	Auth            *Auth
	WebBuildDir     string
	Log             *slog.Logger
	VMSnapshots     *VMSnapshots
	VMConsole       *VMConsole
	VMSerialConsole *VMConsole
	VMMetrics       *VMMetrics
	AdminCatalog    *AdminCatalog
	AdminPolicy     *AdminPolicy
	QuotaRequests   *QuotaRequests
	Notifications   *AdminNotifications
	AdminPools      *AdminPools
	AdminRecovery   *AdminRecovery
	AdminOps        *AdminOps
	AdminClusters   *AdminClusters
	AdminMigration  *AdminMigration
	AdminAccounts   *AdminAccounts
	Docs            *DocsAPIHandler
	AdminDocs       *AdminDocs
	Announcements   *Announcements
	// Traces proxies browser OTLP exports to the collector. nil means the
	// route is not registered and POST /api/v1/traces falls through to the
	// API 404 - which is exactly what the client checks for.
	Traces *TracesProxy
	// Setup serves GET /api/v1/setup (and POST /api/v1/setup/admin). Optional;
	// both self-guard on live state, so they stay mounted after setup.
	Setup *Setup
	Store *store.Store
	// TrustedProxyHops is forwarded to the rate limiters so clientIP resolves
	// the real user IP behind a Kubernetes ingress via X-Forwarded-For.
	// Defaults to 0 (use RemoteAddr directly) when not set by the caller.
	TrustedProxyHops int
	// RateLimitMax overrides every limiter's ceiling when > 0 (0 keeps the
	// built-in defaults). Opt-in escape hatch for the e2e suite and load
	// tests; raising it weakens the login brute-force protection.
	RateLimitMax int
	// TracerProvider overrides the global OpenTelemetry provider for request
	// spans. nil uses the global one (no-op unless telemetry.Setup enabled it).
	TracerProvider trace.TracerProvider
	// Telemetry is true when telemetry.Setup builds anything (OTLP export or
	// the metrics listener). False with no TracerProvider skips withTracing,
	// so inbound traceparent/tracestate/baggage headers are never read.
	Telemetry bool
}

// limitMax resolves a limiter ceiling, honouring the RateLimitMax override.
func (cfg RouterConfig) limitMax(defaultMax int) int {
	if cfg.RateLimitMax > 0 {
		return cfg.RateLimitMax
	}

	return defaultMax
}

// NewRouter wires the public API and the static SPA handler from cfg.
func NewRouter(cfg RouterConfig) http.Handler {
	mux := http.NewServeMux()

	registerRoutes(mux, cfg)
	hops := cfg.TrustedProxyHops

	// Metrics live on their own port; the SPA fallback must not answer
	// /metrics on this one with index.html and a 200.
	mux.Handle("GET /metrics", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeDetail(w, http.StatusNotFound, "not found")
	}))

	registerAPINotFound(mux)
	registerSPA(mux, cfg)

	// Wrap the entire mux with security headers so every response (API and
	// SPA) gets CSP, X-Content-Type-Options, X-Frame-Options, Referrer-Policy,
	// Permissions-Policy, HSTS, and cache-control for API paths. The request-ID
	// middleware is outermost so every response, including errors, carries it.
	handler := withAccessLog(hops, withSecurityHeaders(spaSecurityPolicy(cfg.WebBuildDir), cfg.Auth.guardRoles(mux)))
	if cfg.Telemetry || cfg.TracerProvider != nil {
		handler = withTracing(cfg.TracerProvider, handler)
	}

	return withRequestID(cfg.Log, handler)
}

type routeRegistrar interface {
	Handle(string, http.Handler)
	HandleFunc(string, func(http.ResponseWriter, *http.Request))
}

func registerRoutes(mux routeRegistrar, cfg RouterConfig) {
	hops := cfg.TrustedProxyHops
	csrf := newCSRFMiddleware(cfg.Auth, cfg.Store, hops)
	vmWriteLimiter := newUserRateLimiter(cfg.limitMax(vmWriteRateLimitMaxRequests), vmWriteRateLimitWindow, hops, cfg.Store)
	vmStatusLimiter := newUserRateLimiter(cfg.limitMax(vmStatusRateLimitMaxRequests), vmStatusRateLimitWindow, hops, cfg.Store)
	clusterTestLimiter := newUserRateLimiter(cfg.limitMax(clusterTestRateLimitMaxRequests), clusterTestRateLimitWindow, hops, cfg.Store)
	adminWriteLimiter := newUserRateLimiter(cfg.limitMax(adminWriteRateLimitMaxRequests), adminWriteRateLimitWindow, hops, cfg.Store)
	authWriteLimiter := newUserRateLimiter(cfg.limitMax(authWriteRateLimitMaxRequests), authWriteRateLimitWindow, hops, cfg.Store)

	// protect combines per-user rate limiting (outer) and CSRF validation (inner)
	// for state-changing browser requests.
	protect := func(next http.Handler, limiter *userRateLimiter) http.Handler {
		return limiter.middleware(cfg.Auth, csrf(withLongWriteDeadline(next)))
	}

	adminProtect := func(next http.Handler) http.Handler {
		return newAdminProtect(cfg, next, adminWriteLimiter, csrf, hops)
	}

	mux.Handle("GET /health", cfg.Health)

	if cfg.ClusterNodes != nil {
		mux.Handle("GET /api/v1/cluster/nodes", cfg.Auth.Require(cfg.ClusterNodes))
	}

	if cfg.ClusterRefresh != nil {
		mux.Handle("POST /api/v1/cluster/refresh", protect(cfg.Auth.Require(cfg.ClusterRefresh), clusterTestLimiter))
	}

	if cfg.AdminCatalog != nil {
		networks := cfg.Auth.Require(http.HandlerFunc(cfg.AdminCatalog.ServePrivateNetworks))
		mux.Handle("GET /api/v1/private-networks", networks)
		mux.Handle("POST /api/v1/private-networks", protect(networks, vmWriteLimiter))
		mux.Handle("DELETE /api/v1/private-networks", protect(networks, vmWriteLimiter))
	}

	registerVMRoutes(mux, cfg, protect, vmWriteLimiter, vmStatusLimiter)

	if cfg.Notifications != nil {
		prefs := cfg.Auth.Require(http.HandlerFunc(cfg.Notifications.emailPreferences))
		mux.Handle("GET /api/v1/profile/email", prefs)
		mux.Handle("PUT /api/v1/profile/email", protect(prefs, authWriteLimiter))
	}

	if cfg.QuotaRequests != nil {
		registerQuotaRequestRoutes(mux, protect, vmWriteLimiter, cfg.QuotaRequests)
	}

	registerAuthRoutes(mux, cfg, protect, csrf, authWriteLimiter, hops)

	// Public documentation - audience-filtered list and rendered
	// single-page view. Not wrapped in auth.Require: the handler resolves the
	// caller itself (to hide admin-audience pages from non-admins) and issues
	// its own 401/403 on admin-audience pages.
	if cfg.Docs != nil {
		mux.Handle("GET /api/v1/docs", http.HandlerFunc(cfg.Docs.ServeDocsList))
		mux.Handle("GET /api/v1/docs/{id}", http.HandlerFunc(cfg.Docs.ServeDoc))
	}

	if cfg.Announcements != nil {
		announcementLimiter := newIPRateLimiter(cfg.limitMax(announcementRateLimitMaxRequests), announcementRateLimitWindow, hops, cfg.Store)
		mux.Handle("GET /api/v1/announcements", announcementLimiter.middleware(http.HandlerFunc(cfg.Announcements.ServeActive)))
	}

	// Admin-only route groups. Each group is
	// wired by its own helper behind the RequireAdmin guard. Extracted
	// from NewRouter to keep its Cognitive Complexity under the SonarQube
	// go:S3776 threshold.
	registerAdminRoutes(mux, cfg, adminProtect)
}

// protectFunc is the signature of NewRouter's `protect` closure, factored out
// so the extracted route-registration helpers can take it as a parameter.
type protectFunc func(next http.Handler, limiter *userRateLimiter) http.Handler

// registerVMRoutes wires the VM, task, console, serial, snapshot, and metrics
// routes. Extracted from NewRouter to keep its cyclomatic complexity under
// gocyclo's ceiling. The handlers call h.auth.Principal(r) directly and return
// 401 on their own, so they are not wrapped in auth.Require.
func registerVMRoutes(mux routeRegistrar, cfg RouterConfig, protect protectFunc, vmWriteLimiter, vmStatusLimiter *userRateLimiter) {
	// Not wrapped in auth.Require: the handler needs the resolved Identity
	// itself (for scope enforcement) and calls h.auth.Principal(r) directly,
	// returning 401 on its own - wrapping would just re-run the same check.
	if cfg.VMs != nil {
		mux.Handle("GET /api/v1/vms", cfg.VMs)
	}
	// Bulk VM power actions - same Principal pattern as VM list/detail:
	// the handler calls h.auth.Principal(r) directly and returns 401 on its
	// own, so it is not wrapped in auth.Require. Registered before the
	// {cluster}/{vmid} pattern so the literal "bulk-action" segment wins.
	if cfg.VMBulk != nil {
		mux.Handle("POST /api/v1/vms/bulk-action", protect(cfg.VMBulk, vmWriteLimiter))
	}
	// Batch live-status read (live reads, never the projection). Registered before the
	// {cluster}/{vmid} pattern so the literal "status" segment wins, same
	// reason as bulk-action above. Wrapped in protect for CSRF (it takes a
	// POST body) with a read-oriented rate limit.
	if cfg.VMStatusBatch != nil {
		mux.Handle("POST /api/v1/vms/status", protect(cfg.VMStatusBatch, vmStatusLimiter))
	}
	// VM creation + catalog + task polling - same Principal pattern as above.
	if cfg.VMCreate != nil {
		mux.Handle("POST /api/v1/vms", protect(cfg.VMCreate, vmWriteLimiter))
		mux.Handle("GET /api/v1/vm-create/catalog", http.HandlerFunc(cfg.VMCreate.ServeCatalog))
		// Polled by the task tray: rate limit only, no CSRF.
		creationPollLimiter := newUserRateLimiter(cfg.limitMax(taskPollRateLimitMaxRequests), taskPollRateLimitWindow, cfg.TrustedProxyHops, cfg.Store)
		mux.Handle("GET /api/v1/vm-creations", creationPollLimiter.middleware(cfg.Auth, http.HandlerFunc(cfg.VMCreate.ServeCreations)))
		mux.Handle("POST /api/v1/vms/{cluster}/{vmid}/clone", protect(http.HandlerFunc(cfg.VMCreate.ServeClone), vmWriteLimiter))
	}

	if cfg.Tasks != nil {
		// GET: rate limit only, no CSRF.
		taskPollLimiter := newUserRateLimiter(cfg.limitMax(taskPollRateLimitMaxRequests), taskPollRateLimitWindow, cfg.TrustedProxyHops, cfg.Store)
		mux.Handle("GET /api/v1/tasks/{upid}", taskPollLimiter.middleware(cfg.Auth, cfg.Tasks))
	}
	// VM detail + actions + delete + patch - all gated by vm.Resolve() inside
	// the handler. Same reason as GET /vms: not wrapped in auth.Require.
	if cfg.VMDetail != nil {
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}", cfg.VMDetail)
		mux.Handle("POST /api/v1/vms/{cluster}/{vmid}/actions", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("DELETE /api/v1/vms/{cluster}/{vmid}", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("PATCH /api/v1/vms/{cluster}/{vmid}", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("PUT /api/v1/vms/{cluster}/{vmid}/lease", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("DELETE /api/v1/vms/{cluster}/{vmid}/lease", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/hardware-options", cfg.VMDetail)
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/status", cfg.VMDetail)
		mux.Handle("POST /api/v1/vms/{cluster}/{vmid}/disks", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("PUT /api/v1/vms/{cluster}/{vmid}/disks/{diskKey}/resize", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("DELETE /api/v1/vms/{cluster}/{vmid}/disks/{diskKey}", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("PATCH /api/v1/vms/{cluster}/{vmid}/cdrom", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("POST /api/v1/vms/{cluster}/{vmid}/boot-cdrom", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("PUT /api/v1/vms/{cluster}/{vmid}/private-network", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("PUT /api/v1/vms/{cluster}/{vmid}/network", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("PUT /api/v1/vms/{cluster}/{vmid}/hardware", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("POST /api/v1/vms/{cluster}/{vmid}/serial", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("POST /api/v1/vms/{cluster}/{vmid}/retrofit-seabios", protect(cfg.VMDetail, vmWriteLimiter))
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/audit", cfg.VMDetail)
	}

	if cfg.VMCloudInit != nil {
		// The read stays: the Connect tab shows the SSH user from it.
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/cloudinit", cfg.VMCloudInit)
		mux.Handle("PUT /api/v1/vms/{cluster}/{vmid}/cloudinit", protect(cfg.VMCloudInit, vmWriteLimiter))
	}

	if cfg.VMSnapshots != nil {
		snapshots := cfg.VMSnapshots
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/snapshots", snapshots)
		mux.Handle("POST /api/v1/vms/{cluster}/{vmid}/snapshots", protect(snapshots, vmWriteLimiter))
		mux.Handle("POST /api/v1/vms/{cluster}/{vmid}/snapshots/{name}/rollback", protect(snapshots, vmWriteLimiter))
		mux.Handle("DELETE /api/v1/vms/{cluster}/{vmid}/snapshots/{name}", protect(snapshots, vmWriteLimiter))
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/snapshots/{name}/config", snapshots)
		mux.Handle("PUT /api/v1/vms/{cluster}/{vmid}/snapshot-schedule", protect(snapshots, vmWriteLimiter))
		mux.Handle("DELETE /api/v1/vms/{cluster}/{vmid}/snapshot-schedule", protect(snapshots, vmWriteLimiter))
	}

	registerConsoleRoutes(mux, cfg, protect, vmWriteLimiter)

	if cfg.VMMetrics != nil {
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/sizing", cfg.VMMetrics)
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/metrics/history", cfg.VMMetrics)
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/metrics/stream", cfg.VMMetrics)
	}
}

// registerAuthRoutes wires the unauthenticated credential-check endpoints
// (per-IP rate limited) and the authenticated password endpoint
// (per-user rate limited + CSRF). Extracted from NewRouter for gocyclo.
func registerAuthRoutes(mux routeRegistrar, cfg RouterConfig, protect protectFunc, csrf func(http.Handler) http.Handler, authWriteLimiter *userRateLimiter, hops int) {
	// Unauthenticated credential-check endpoints get a per-IP rate limit -
	// nothing else gates repeated guesses against them. The pre-login cluster
	// list is also unauthenticated and discloses cluster names, so it is
	// limited too, but on its own budget: pages load it on every visit, and
	// sharing login's would let browsing lock everyone behind an IP out.
	authLimiter := newIPRateLimiter(cfg.limitMax(authRateLimitMaxRequests), authRateLimitWindow, hops, cfg.Store)
	clusterListLimiter := newIPRateLimiter(cfg.limitMax(clusterListRateLimitMaxRequests), clusterListRateLimitWindow, hops, cfg.Store)
	// The JSON content-type guard sits outermost so refused cross-site posts
	// do not spend the per-IP login budget.
	mux.Handle("POST /api/v1/auth/login", requireJSONContentType(authLimiter.middleware(http.HandlerFunc(cfg.Auth.Login))))
	mux.Handle("POST /api/v1/auth/totp/enroll", requireJSONContentType(authLimiter.middleware(http.HandlerFunc(cfg.Auth.EnrollTOTP))))
	mux.Handle("POST /api/v1/auth/admin-login", requireJSONContentType(authLimiter.middleware(http.HandlerFunc(cfg.Auth.AdminLogin))))
	mux.HandleFunc("GET /api/v1/auth/me", cfg.Auth.Me)
	mux.HandleFunc("GET /api/v1/auth/totp", cfg.Auth.OwnTOTPStatus)
	// SSO handshake (browser navigations): same per-IP budget as login.
	mux.Handle("GET /api/v1/auth/oidc/start", authLimiter.middleware(http.HandlerFunc(cfg.Auth.OIDCStart)))
	mux.Handle("GET /api/v1/auth/oidc/callback", authLimiter.middleware(http.HandlerFunc(cfg.Auth.OIDCCallback)))
	mux.Handle("GET /api/v1/auth/clusters", clusterListLimiter.middleware(http.HandlerFunc(cfg.Auth.ServeClusters)))
	mux.Handle("GET /api/v1/auth/realms", clusterListLimiter.middleware(http.HandlerFunc(cfg.Auth.ServeRealms)))

	if cfg.Setup != nil {
		mux.Handle("GET /api/v1/setup", clusterListLimiter.middleware(http.HandlerFunc(cfg.Setup.ServeStatus)))
		// Credential-issuing endpoint: shares the login brute-force budget.
		mux.Handle("POST /api/v1/setup/admin", requireJSONContentType(authLimiter.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cfg.Setup.serveCreateAdmin(w, r, cfg.Auth, hops)
		}))))
	}

	mux.Handle("POST /api/v1/auth/logout", protect(http.HandlerFunc(cfg.Auth.Logout), authWriteLimiter))
	mux.Handle("POST /api/v1/auth/totp", protect(http.HandlerFunc(cfg.Auth.EnrollOwnTOTP), authWriteLimiter))
	mux.Handle("POST /api/v1/auth/totp/recovery", protect(http.HandlerFunc(cfg.Auth.GenerateRecoveryKeys), authWriteLimiter))
	mux.Handle("POST /api/v1/auth/password", protect(http.HandlerFunc(cfg.Auth.ChangePassword), authWriteLimiter))

	// Unauthenticated SPA telemetry: errors must report even before login, so
	// it shares the per-IP limiter style of the auth endpoints (its own
	// bucket - an error burst must not lock out logins).
	clientErrorLimiter := newIPRateLimiter(cfg.limitMax(clientErrorRateLimitMaxRequests), clientErrorRateLimitWindow, hops, cfg.Store)
	mux.Handle("POST /api/v1/client-errors", clientErrorLimiter.middleware(csrf(http.HandlerFunc(ServeClientError))))

	// Browser trace export: same unauthenticated + CSRF + per-IP shape as
	// client-errors. Registered only when a collector endpoint exists; the
	// SPA learns that through GET /api/v1/public/version.
	if cfg.Traces != nil {
		tracesLimiter := newIPRateLimiter(cfg.limitMax(tracesRateLimitMaxRequests), tracesRateLimitWindow, hops, cfg.Store)
		mux.Handle("POST "+tracesPath, tracesLimiter.middleware(csrf(cfg.Traces)))
	}
}

// registerAPINotFound installs the catch-all 404 for unknown /api/ paths across
// every method the SPA might use. Extracted from NewRouter for gocyclo.
func registerAPINotFound(mux *http.ServeMux) {
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		mux.Handle(method+" /api/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeDetail(w, http.StatusNotFound, "unknown API path")
		}))
	}
}

// registerSPA wires the static SPA handler when WebBuildDir is set. Extracted
// from NewRouter for gocyclo.
func registerSPA(mux *http.ServeMux, cfg RouterConfig) {
	if cfg.WebBuildDir == "" {
		return
	}

	spa := &spaHandler{
		root:  http.Dir(cfg.WebBuildDir),
		index: "/index.html",
		log:   cfg.Log,
	}
	mux.Handle("GET /", spa)
}

// newAdminProtect builds the admin authorization guard used by NewRouter.
// It rejects unauthenticated requests (401), audits and rejects non-admin
// identities (403), and wraps non-GET handlers with the admin write rate
// limiter and CSRF middleware.
func newAdminProtect(cfg RouterConfig, next http.Handler, limiter *userRateLimiter, csrf func(http.Handler) http.Handler, hops int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, err := cfg.Auth.Principal(r)
		if err != nil {
			writeAPIError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)

			return
		}

		if !identity.IsAdmin {
			if cfg.Store != nil {
				cfg.Store.RecordAdminAction(r.Context(), identity.Username, "auth.admin_denied", "auth", identity.Username,
					`{"summary":"admin route denied to non-admin user","changes":[]}`, clientIP(r, hops))
			}

			writeAPIError(w, http.StatusForbidden, "forbidden", msgAdminOnly)

			return
		}

		// A GET route also answers HEAD.
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)

			return
		}

		limiter.middleware(cfg.Auth, csrf(withLongWriteDeadline(next))).ServeHTTP(w, r)
	})
}

// longWriteDeadline covers the slowest authenticated write: a power action or
// snapshot retrying on a VM lock (vm.MaxLockRetryWait, 30s), its task wait and
// the post-action inventory refresh, or a bulk action over many VMs.
const longWriteDeadline = 2 * time.Minute

// withLongWriteDeadline lifts the server's 10s WriteTimeout for one
// authenticated write, so a slow-but-successful action reaches the client
// instead of a dropped connection. Handlers needing more (VM create) set
// their own deadline afterwards.
func withLongWriteDeadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(longWriteDeadline))
		next.ServeHTTP(w, r)
	})
}

func (s *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := path.Clean(r.URL.Path)
	if p == "." {
		p = "/"
	}

	// Asset paths and files with an extension must exist; never fall back.
	if strings.HasPrefix(p, "/_app/") || path.Ext(p) != "" {
		if err := s.serveFile(w, r, p); err != nil {
			if writeErr := writeTextError(w, http.StatusNotFound, "asset not found"); writeErr != nil {
				logctx.FromOr(r.Context(), s.log).WarnContext(r.Context(), "failed to write asset 404", "component", "httpapi", "path", p, "error", writeErr)
			}
		}

		return
	}

	// For client-side routes, try the file first, then fall back to index.html.
	if err := s.serveFile(w, r, p); err == nil {
		return
	}

	if err := s.serveFile(w, r, s.index); err != nil {
		if writeErr := writeTextError(w, http.StatusNotFound, "shell not found"); writeErr != nil {
			logctx.FromOr(r.Context(), s.log).WarnContext(r.Context(), "failed to write shell 404", "component", "httpapi", "path", p, "error", writeErr)
		}
	}
}

func (s *spaHandler) serveFile(w http.ResponseWriter, r *http.Request, name string) error {
	f, err := s.root.Open(name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logctx.FromOr(r.Context(), s.log).ErrorContext(r.Context(), "failed to open static file", "component", "httpapi", "path", name, "error", err)
		}

		return err
	}
	defer func() { _ = f.Close() }()

	st, err := f.Stat()
	if err != nil {
		return err
	}

	if st.IsDir() {
		return fs.ErrNotExist
	}

	if cc := spaCacheControl(name); cc != "" {
		w.Header().Set("Cache-Control", cc)
	}

	http.ServeContent(
		w,
		r,
		name,
		st.ModTime(),
		f,
	)

	return nil
}

// spaCacheControl returns the Cache-Control value for a static SPA file.
// Vite content-hashes everything under _app/immutable/, so those are cached
// for a year. The shell must revalidate so a new deploy is seen at once.
func spaCacheControl(name string) string {
	switch name = strings.TrimPrefix(name, "/"); {
	case strings.HasPrefix(name, "_app/immutable/"):
		return "public, max-age=31536000, immutable"
	case name == "" || name == "index.html":
		return "no-cache"
	default:
		return ""
	}
}

func writeTextError(w http.ResponseWriter, status int, detail string) error {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, err := w.Write([]byte(detail))

	return err
}

// registerConsoleRoutes wires the graphical and text console endpoints. It is
// apart from NewRouter to keep that function under the gocyclo threshold.
func registerConsoleRoutes(mux routeRegistrar, cfg RouterConfig, protect func(http.Handler, *userRateLimiter) http.Handler, limiter *userRateLimiter) {
	if cfg.VMConsole != nil {
		mux.Handle("POST /api/v1/vms/{cluster}/{vmid}/vnc-ticket", protect(cfg.VMConsole, limiter))
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/console/websocket", cfg.VMConsole)
	}

	if cfg.VMSerialConsole != nil {
		mux.Handle("POST /api/v1/vms/{cluster}/{vmid}/serial-ticket", protect(cfg.VMSerialConsole, limiter))
		mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/serial/websocket", cfg.VMSerialConsole)
	}
}
