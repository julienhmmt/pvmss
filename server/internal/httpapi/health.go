package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"pvmss/server/internal/logctx"
	"time"
)

const (
	healthStatusHealthy   = "healthy"
	healthStatusUnhealthy = "unhealthy"
)

// Pinger is the dependency the health check probes.
type Pinger interface {
	Ping(ctx context.Context) error
}

// ClusterFreshness is one configured cluster's freshness signal - its name and
// the time its inventory projection was last successfully refreshed. The health
// handler compares RefreshedAt against twice the inventory refresh interval to
// decide staleness. The Name is never disclosed in the public
// health response - only the count of stale clusters is.
type ClusterFreshness struct {
	Name        string
	RefreshedAt time.Time
}

// ClusterFreshnessChecker supplies the health handler with per-cluster
// freshness data and the demonstration-mode flag. The health handler never
// calls cluster.Client - it reads state the inventory refresh goroutines
// already maintain.
type ClusterFreshnessChecker interface {
	// Clusters returns the freshness snapshot for every configured cluster.
	Clusters() []ClusterFreshness
	// DemoMode reports whether the instance is wired to the fake cluster
	// client (Configuration.ClusterSource == "fake").
	DemoMode() bool
}

// CheckResult is a single health check entry.
type CheckResult struct {
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	// Unreachable and Total carry the cluster counts as data so clients do
	// not have to parse them back out of the English Detail sentence.
	Unreachable int `json:"unreachable,omitempty"`
	Total       int `json:"total,omitempty"`
}

// HealthResponse is the public wire format for GET /health.
type HealthResponse struct {
	Status    string                 `json:"status"`
	Checks    map[string]CheckResult `json:"checks"`
	DemoMode  bool                   `json:"demoMode"`
	Timestamp string                 `json:"timestamp"`
}

// Health checks the runtime dependencies and writes the health contract.
type Health struct {
	store          Pinger
	freshness      ClusterFreshnessChecker
	staleThreshold time.Duration
	auth           *Auth
	log            *slog.Logger
}

// NewHealth creates a health handler for the given store and cluster freshness
// source. staleThreshold is the duration beyond which a cluster's
// RefreshedAt is declared stale - typically 2 * InventoryRefreshInterval
// (clusterStaleMultiplier). A nil freshness checker produces a healthy
// clusters check and demoMode=false (useful for original tests that predate the clusters
// aggregate).
func NewHealth(store Pinger, log *slog.Logger, freshness ClusterFreshnessChecker, staleThreshold time.Duration) *Health {
	return &Health{store: store, freshness: freshness, staleThreshold: staleThreshold, log: log}
}

// SetAuthHandler wires session resolution so a non-admin scoped session also
// gets a myCluster check for its own cluster. The aggregate clusters check
// keeps answering counts for everyone - the public login page needs them.
func (h *Health) SetAuthHandler(auth *Auth) {
	h.auth = auth
}

// ServeHTTP implements http.Handler.
func (h *Health) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")

		if err := writeError(w, http.StatusMethodNotAllowed, "method not allowed"); err != nil {
			logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "failed to write method not allowed", "component", "httpapi", "error", err)
		}

		return
	}

	timestamp := time.Now().UTC().Format(time.RFC3339)
	checks := make(map[string]CheckResult, 2)
	checks["database"] = CheckResult{Status: healthStatusHealthy}
	checks["clusters"] = h.clustersCheck()

	if mine := h.ownClusterCheck(r); mine != nil {
		checks["myCluster"] = *mine
	}

	resp := HealthResponse{
		Status:    healthStatusHealthy,
		Checks:    checks,
		DemoMode:  h.demoMode(),
		Timestamp: timestamp,
	}
	status := http.StatusOK

	if err := h.store.Ping(r.Context()); err != nil {
		// Not SetError: /health is capped at Debug in the access log, so a failing
		// dependency must be logged here to stay visible.
		logctx.FromOr(r.Context(), h.log).ErrorContext(r.Context(), "database health check failed", "component", "httpapi", "error", err)

		resp.Status = healthStatusUnhealthy
		resp.Checks["database"] = CheckResult{Status: healthStatusUnhealthy, Detail: "database unreachable"}
		status = http.StatusServiceUnavailable
	}

	body, err := json.Marshal(resp)
	if err != nil {
		logctx.FromOr(r.Context(), h.log).ErrorContext(r.Context(), "failed to marshal health response", "component", "httpapi", "error", err)

		if writeErr := writeError(w, http.StatusInternalServerError, "internal server error"); writeErr != nil {
			logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "failed to write health error response", "component", "httpapi", "error", writeErr)
		}

		return
	}

	if err := writeJSON(w, status, body); err != nil {
		logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "failed to write health response", "component", "httpapi", "error", err)
	}
}

// clustersCheck derives the aggregate clusters check from each configured
// cluster's RefreshedAt, without calling cluster.Client. A cluster is
// stale when time.Since(RefreshedAt) exceeds the stale threshold. The detail
// is a count, never a cluster name.
func (h *Health) clustersCheck() CheckResult {
	if h.freshness == nil {
		return CheckResult{Status: healthStatusHealthy}
	}

	clusters := h.freshness.Clusters()
	if len(clusters) == 0 {
		return CheckResult{Status: healthStatusHealthy}
	}

	stale := 0

	now := time.Now()
	for _, c := range clusters {
		if now.Sub(c.RefreshedAt) > h.staleThreshold {
			stale++
		}
	}

	if stale == 0 {
		return CheckResult{Status: healthStatusHealthy}
	}

	return CheckResult{
		Status:      healthStatusUnhealthy,
		Detail:      fmt.Sprintf("%d of %d clusters unreachable", stale, len(clusters)),
		Unreachable: stale,
		Total:       len(clusters),
	}
}

// ownClusterCheck reports the freshness of the caller's own cluster for a
// non-admin scoped session, so the banner only fires when THEIR cluster is
// down. Anonymous callers, admins (who watch the aggregate), and sessions
// without a cluster get nil - no myCluster check at all.
func (h *Health) ownClusterCheck(r *http.Request) *CheckResult {
	if h.auth == nil || h.freshness == nil {
		return nil
	}

	identity, err := h.auth.Principal(r)
	if err != nil || identity.IsAdmin || identity.Cluster == "" {
		return nil
	}

	for _, c := range h.freshness.Clusters() {
		if c.Name != identity.Cluster {
			continue
		}

		if time.Since(c.RefreshedAt) > h.staleThreshold {
			return &CheckResult{Status: healthStatusUnhealthy, Detail: "cluster unreachable"}
		}

		return &CheckResult{Status: healthStatusHealthy}
	}

	return nil
}

func (h *Health) demoMode() bool {
	if h.freshness == nil {
		return false
	}

	return h.freshness.DemoMode()
}
