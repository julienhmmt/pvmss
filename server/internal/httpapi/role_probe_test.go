package httpapi

import (
	"log/slog"
	"net/http"
)

// Register the real patterns with inert endpoints so the matrix exercises
// routing and authorization without executing VM or database operations.
type probeMux struct {
	*http.ServeMux
	patterns []string
}

func (m *probeMux) Handle(pattern string, _ http.Handler) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
}

func (m *probeMux) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	m.Handle(pattern, http.HandlerFunc(handler))
}

// RoleProbe builds the route guard with every optional route group enabled.
func RoleProbe(h *Auth) (http.Handler, []string) {
	mux := &probeMux{ServeMux: http.NewServeMux()}
	stub := http.NotFoundHandler()
	registerRoutes(mux, RouterConfig{
		Auth: h, Health: stub, ClusterNodes: stub, ClusterRefresh: stub, VMs: stub, VMDetail: stub,
		VMBulk: &VMBulk{}, VMStatusBatch: &VMStatusBatch{}, VMCloudInit: &VMCloudInit{}, VMCreate: &VMCreate{},
		Tasks: &Tasks{}, VMSnapshots: &VMSnapshots{}, VMConsole: &VMConsole{}, VMSerialConsole: &VMConsole{}, VMMetrics: &VMMetrics{},
		AdminCatalog: &AdminCatalog{}, AdminPolicy: &AdminPolicy{}, QuotaRequests: &QuotaRequests{}, AdminPools: &AdminPools{},
		AdminRecovery: &AdminRecovery{}, AdminOps: &AdminOps{logLevel: new(slog.LevelVar)}, AdminClusters: &AdminClusters{}, AdminMigration: &AdminMigration{},
		AdminAccounts: &AdminAccounts{}, Docs: &DocsAPIHandler{}, AdminDocs: &AdminDocs{}, Announcements: &Announcements{}, Traces: &TracesProxy{}, Setup: &Setup{},
	})

	return h.guardRoles(mux.ServeMux), mux.patterns
}
