package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"time"

	"github.com/coder/websocket"
)

// consoleEnv groups the shared collaborators both console ticket and websocket
// flows need. Bundling them keeps the shared helper signatures under the
// parameter-count limit (go:S107) without hiding individual dependencies.
type consoleEnv struct {
	auth     *Auth
	resolver vm.ClusterIndexResolver
	clients  cluster.ClientProvider
	relay    any
	tickets  *vm.ConsoleTicketStore
	store    *store.Store
	log      *slog.Logger

	sessionCheckEvery time.Duration
}

// ticketResponse is the shared JSON body for POST /vnc-ticket and POST
// /serial-ticket. Both endpoints return the same shape: only the opaque token
// and its TTL.
type ticketResponse struct {
	Token            string `json:"token"`
	ExpiresInSeconds int    `json:"expiresInSeconds"`
}

// consoleTicketParams captures the kind-specific differences for the
// ticket-issuance flow. Both VNC and serial paths share the same flow;
// this struct parameterizes the parts that differ.
type consoleTicketParams struct {
	kind           vm.ConsoleKind
	capabilityName string
	fetcher        vm.ProxyFetcher
	invalidMsg     string
	noTokenMsg     string
	issuedMsg      string
}

// serveConsoleTicket is the shared ticket-issuance flow for both VNC and
// serial handlers. It authenticates, parses the path, loads the cluster index,
// resolves the relay, calls vm.GetConsoleTicket, and writes the JSON response.
func serveConsoleTicket(
	w http.ResponseWriter,
	r *http.Request,
	env consoleEnv,
	params consoleTicketParams,
	parsePath func(r *http.Request) (string, int, bool),
) {
	identity, err := env.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}

	clusterName, vmid, ok := parsePath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid VM path")
		return
	}

	// The ticket is bound to the requesting page's Origin; the WebSocket must
	// present the same one (see vm.ConsoleTicketStore.Consume).
	origin := r.Header.Get("Origin")
	if origin == "" {
		writeAPIError(w, http.StatusForbidden, "forbidden", "invalid origin")
		return
	}

	index, ok := loadClusterIndex(w, env.resolver, clusterName)
	if !ok {
		return
	}

	relay, err := resolveCapability(env.clients, env.relay, clusterName, params.capabilityName)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}

	_ = relay // early cluster/capability check; the fetcher resolves its own per call

	ticket, err := vm.GetConsoleTicket(r.Context(), vm.ConsoleTicketDeps{
		Index:       index,
		Actor:       identity,
		ClusterName: clusterName,
		VMID:        vmid,
		Kind:        params.kind,
		Fetcher:     params.fetcher,
		Store:       env.tickets,
		Audit:       env.store,
		Origin:      origin,
	})
	if err != nil {
		writeConsoleTicketError(w, err, params.invalidMsg)
		return
	}

	if ticket.Token == "" {
		SetError(w, errors.New(params.noTokenMsg))
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to issue console ticket")

		return
	}

	env.log.InfoContext(r.Context(), params.issuedMsg, "component", "httpapi", "cluster", clusterName, "vmid", vmid, "node", ticket.Node) //nolint:sloglint // message differs per console kind (vnc/serial)
	writeJSON(w, http.StatusOK, ticketResponse{Token: ticket.Token, ExpiresInSeconds: int(vm.TicketTTL.Seconds())})
}

// consoleWebSocketParams captures the kind-specific differences for the
// websocket-relay flow.
type consoleWebSocketParams struct {
	kind             vm.ConsoleKind
	invalidTicketMsg string
	wsUpgradeMsg     string
	acceptedMsg      string
}

// acceptConsoleWebSocket is the shared websocket-setup flow for both VNC and
// serial handlers. It authenticates, parses the path, consumes the ticket,
// checks origin, clears deadlines, and upgrades to WebSocket. On success it
// returns the consumed ticket and the websocket connection; the caller is
// responsible for creating the peer and relaying bytes. On failure it writes
// the error response and returns ok=false.
func acceptConsoleWebSocket(
	w http.ResponseWriter,
	r *http.Request,
	env consoleEnv,
	params consoleWebSocketParams,
	parsePath func(r *http.Request) (string, int, bool),
) (ticket vm.ConsoleTicket, conn *websocket.Conn, ok bool) {
	principal, err := env.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return vm.ConsoleTicket{}, nil, false
	}

	clusterName, vmid, pathOK := parsePath(r)
	if !pathOK {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid VM path")
		return vm.ConsoleTicket{}, nil, false
	}

	token := r.URL.Query().Get("token")
	if token == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "missing token parameter")
		return vm.ConsoleTicket{}, nil, false
	}

	// Origin is compared to the ticket request's Origin, never to Host, so a
	// reverse proxy that rewrites Host cannot break it. A mismatch does not
	// burn the user's single-use ticket.
	consumed, err := env.tickets.Consume(params.kind, token, principal.Username, clusterName, vmid, r.Header.Get("Origin"))
	if errors.Is(err, vm.ErrConsoleOriginMismatch) {
		writeAPIError(w, http.StatusForbidden, "forbidden", "invalid origin")
		return vm.ConsoleTicket{}, nil, false
	}

	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_ticket", params.invalidTicketMsg)
		return vm.ConsoleTicket{}, nil, false
	}

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	// Origin was already checked against the ticket by Consume; coder/websocket's
	// own check compares Origin to Host only and would refuse every deployment
	// where a reverse proxy rewrites Host.
	wsConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		env.log.WarnContext(r.Context(), params.wsUpgradeMsg, "component", "httpapi", "error", err) //nolint:sloglint // message differs per console kind (vnc/serial)
		return vm.ConsoleTicket{}, nil, false
	}

	// Closing the socket fails the relay's reads and writes, so the relay returns.
	// The watcher ends with the request, when the handler returns.
	go watchSession(r.Context(), env.sessionCheckEvery, env.auth.sessionChecker(r), func() { _ = wsConn.CloseNow() })

	env.log.InfoContext(r.Context(), params.acceptedMsg, "component", "httpapi", "cluster", consumed.Cluster, "vmid", consumed.VMID, "node", consumed.Node, "port", consumed.Port) //nolint:sloglint // message differs per console kind (vnc/serial)

	return consumed, wsConn, true
}
