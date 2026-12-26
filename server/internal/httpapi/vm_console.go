package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// VMConsole serves one kind of VM console, graphical (VNC) or text (serial):
//   - POST .../{vnc,serial}-ticket issues an opaque, single-use ticket after
//     the ownership check of vm.GetConsoleTicket.
//   - GET .../{console,serial}/websocket?token=<opaque> consumes the ticket,
//     upgrades, and relays bytes until either side closes.
//
// The Proxmox ticket, node, and port never reach the browser.
type VMConsole struct {
	flow     consoleFlow
	resolver vm.ClusterIndexResolver
	auth     *Auth
	clients  cluster.ClientProvider
	tickets  *vm.ConsoleTicketStore
	store    *store.Store
	log      *slog.Logger

	sessionCheckEvery time.Duration
}

// VMConsoleDeps groups the collaborators of the console constructors.
// Bundling them keeps the parameter count under go:S107.
type VMConsoleDeps struct {
	Source  inventory.LookupSource
	Auth    *Auth
	Clients cluster.ClientProvider
	Tickets *vm.ConsoleTicketStore
	Store   *store.Store
	Log     *slog.Logger
}

// consoleFlow is all that differs between the graphical and text consoles.
type consoleFlow struct {
	kind             vm.ConsoleKind
	name             string // "console" attribute of the log lines
	ticketSuffix     string
	unavailableMsg   string
	invalidTicketMsg string
	relay            func(clients cluster.ClientProvider, clusterName string) (consoleRelay, error)
}

// consoleRelay is the Proxmox side of one console kind.
type consoleRelay struct {
	ticket func(ctx context.Context, clusterName string, vmid int, node string) (cluster.ConsoleProxyTicket, error)
	run    func(ctx context.Context, clusterName string, vmid int, proxy cluster.ConsoleProxyTicket, peer io.ReadWriteCloser) error
}

// NewVMConsole creates the graphical console handler.
func NewVMConsole(deps VMConsoleDeps) *VMConsole {
	return newConsole(deps, consoleFlow{
		kind:             vm.KindVNC,
		name:             "vnc",
		ticketSuffix:     "/vnc-ticket",
		unavailableMsg:   "console is not available for this VM",
		invalidTicketMsg: "invalid or expired console ticket",
		relay: func(clients cluster.ClientProvider, clusterName string) (consoleRelay, error) {
			relay, err := resolveCapability[cluster.ConsoleRelay](clients, clusterName, "ConsoleRelay")
			if err != nil {
				return consoleRelay{}, err
			}

			return consoleRelay{ticket: relay.GetVNCTicket, run: relay.RelayConsole}, nil
		},
	})
}

// NewVMSerialConsole creates the text console handler.
func NewVMSerialConsole(deps VMConsoleDeps) *VMConsole {
	return newConsole(deps, consoleFlow{
		kind:             vm.KindTerminal,
		name:             "serial",
		ticketSuffix:     "/serial-ticket",
		unavailableMsg:   "serial terminal is not available for this VM",
		invalidTicketMsg: "invalid or expired serial ticket",
		relay: func(clients cluster.ClientProvider, clusterName string) (consoleRelay, error) {
			relay, err := resolveCapability[cluster.TerminalRelay](clients, clusterName, "TerminalRelay")
			if err != nil {
				return consoleRelay{}, err
			}

			return consoleRelay{ticket: relay.GetTermProxy, run: relay.RelaySerial}, nil
		},
	})
}

func newConsole(deps VMConsoleDeps, flow consoleFlow) *VMConsole {
	return &VMConsole{
		flow:     flow,
		resolver: registryResolver{registry: depsSourceRegistry(deps.Source)},
		auth:     deps.Auth,
		clients:  deps.Clients,
		tickets:  deps.Tickets,
		store:    deps.Store,
		log:      deps.Log,
	}
}

// WithSessionCheckInterval returns a copy that re-checks the browser session
// on this interval while a WebSocket is open. Zero keeps the default.
func (h *VMConsole) WithSessionCheckInterval(every time.Duration) *VMConsole {
	c := *h
	c.sessionCheckEvery = every

	return &c
}

// ServeHTTP dispatches between the ticket endpoint and the WebSocket endpoint,
// the only two routes the router gives each console.
func (h *VMConsole) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, h.flow.ticketSuffix) {
		h.issueTicket(w, r)
		return
	}

	h.serveWebSocket(w, r)
}

// ticketResponse is all the browser learns: the opaque token and its TTL.
type ticketResponse struct {
	Token            string `json:"token"`
	ExpiresInSeconds int    `json:"expiresInSeconds"`
}

func (h *VMConsole) issueTicket(w http.ResponseWriter, r *http.Request) {
	identity, clusterName, vmid, ok := parseVMRequestTarget(w, h.auth, r)
	if !ok {
		return
	}

	// The ticket is bound to the requesting page's Origin; the WebSocket must
	// present the same one (see vm.ConsoleTicketStore.Consume).
	origin := r.Header.Get("Origin")
	if origin == "" {
		writeAPIError(w, http.StatusForbidden, "forbidden", "invalid origin")
		return
	}

	index, ok := loadClusterIndex(w, h.resolver, clusterName)
	if !ok {
		return
	}

	if _, err := resolveCapability[any](h.clients, clusterName, "console"); err != nil {
		writeAPIError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}

	ticket, err := vm.GetConsoleTicket(r.Context(), vm.ConsoleTicketDeps{
		Index:       index,
		Actor:       identity,
		ClusterName: clusterName,
		VMID:        vmid,
		Kind:        h.flow.kind,
		Fetcher:     h.fetchProxyTicket,
		Store:       h.tickets,
		Audit:       h.store,
		Origin:      origin,
	})
	if err != nil {
		h.writeTicketError(w, err)
		return
	}

	if ticket.Token == "" {
		SetError(w, errors.New("console ticket has no token"))
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to issue console ticket")

		return
	}

	h.log.InfoContext(r.Context(), "console ticket issued", "component", "httpapi", "console", h.flow.name, "cluster", clusterName, "vmid", vmid, "node", ticket.Node)
	writeJSON(w, http.StatusOK, ticketResponse{Token: ticket.Token, ExpiresInSeconds: int(vm.TicketTTL.Seconds())})
}

// fetchProxyTicket is the vm.ProxyFetcher of this console. The relay is
// resolved per call: an admin cluster edit replaces the client.
func (h *VMConsole) fetchProxyTicket(ctx context.Context, clusterName string, vmid int, node string) (string, int, error) {
	relay, err := h.flow.relay(h.clients, clusterName)
	if err != nil {
		return "", 0, err
	}

	proxy, err := relay.ticket(ctx, clusterName, vmid, node)
	if err != nil {
		return "", 0, err
	}

	return proxy.Ticket, proxy.Port, nil
}

func (h *VMConsole) writeTicketError(w http.ResponseWriter, err error) {
	unavailable := errorTable{{err: vm.ErrClusterConsoleUnavailable, status: http.StatusBadGateway, code: "console_unavailable", message: h.flow.unavailableMsg}}
	if !vmAccessErrors.write(w, err) && !unavailable.write(w, err) {
		writeInternalError(w, "console ticket issuance failed", err)
	}
}

func (h *VMConsole) serveWebSocket(w http.ResponseWriter, r *http.Request) {
	ticket, ok := h.consumeTicket(w, r)
	if !ok {
		return
	}

	// A console outlives the server's read and write timeouts.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	// Origin was already checked against the ticket; coder/websocket's own check
	// compares Origin to Host only and would refuse every deployment where a
	// reverse proxy rewrites Host.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		h.log.WarnContext(r.Context(), "console websocket upgrade failed", "component", "httpapi", "console", h.flow.name, "error", err)
		return
	}
	defer func() { _ = conn.CloseNow() }()

	// Closing the socket fails the relay's reads and writes, so the relay returns.
	// The watcher ends with the request, when the handler returns.
	go watchSession(r.Context(), h.sessionCheckEvery, h.auth.sessionChecker(r), func() { _ = conn.CloseNow() })

	h.log.InfoContext(r.Context(), "console websocket accepted, relaying to proxmox", "component", "httpapi", "console", h.flow.name, "cluster", ticket.Cluster, "vmid", ticket.VMID, "node", ticket.Node, "port", ticket.Port)

	// Both kinds use binary frames: VNC is a binary protocol, and a chunk of
	// terminal output may end inside a UTF-8 character, which browsers refuse
	// in a text frame.
	peer := websocket.NetConn(context.Background(), conn, websocket.MessageBinary)
	defer func() { _ = peer.Close() }()

	h.relay(r.Context(), ticket, peer)
}

// consumeTicket authenticates the caller and spends the ticket of the request.
func (h *VMConsole) consumeTicket(w http.ResponseWriter, r *http.Request) (vm.ConsoleTicket, bool) {
	identity, clusterName, vmid, ok := parseVMRequestTarget(w, h.auth, r)
	if !ok {
		return vm.ConsoleTicket{}, false
	}

	token := r.URL.Query().Get("token")
	if token == "" {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "missing token parameter")
		return vm.ConsoleTicket{}, false
	}

	// Origin is compared to the ticket request's Origin, never to Host, so a
	// reverse proxy that rewrites Host cannot break it. A mismatch does not
	// burn the user's single-use ticket.
	ticket, err := h.tickets.Consume(h.flow.kind, token, identity.Username, clusterName, vmid, r.Header.Get("Origin"))
	if errors.Is(err, vm.ErrConsoleOriginMismatch) {
		writeAPIError(w, http.StatusForbidden, "forbidden", "invalid origin")
		return vm.ConsoleTicket{}, false
	}

	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_ticket", h.flow.invalidTicketMsg)
		return vm.ConsoleTicket{}, false
	}

	return ticket, true
}

func (h *VMConsole) relay(ctx context.Context, ticket vm.ConsoleTicket, peer io.ReadWriteCloser) {
	log := logctx.FromOr(ctx, h.log).With("component", "httpapi", "console", h.flow.name, "cluster", ticket.Cluster, "vmid", ticket.VMID)

	relay, err := h.flow.relay(h.clients, ticket.Cluster)
	if err != nil {
		log.ErrorContext(ctx, "console relay resolution failed", "error", err)
		return
	}

	err = relay.run(ctx, ticket.Cluster, ticket.VMID, cluster.ConsoleProxyTicket{Ticket: ticket.ProxmoxTicket, Port: ticket.Port, Node: ticket.Node}, peer)
	if isNormalClose(err) {
		log.InfoContext(ctx, "console relay ended normally", "error", err)
	} else {
		log.WarnContext(ctx, "console relay ended with error", "error", err)
	}
}

func isNormalClose(err error) bool {
	if err == nil || errors.Is(err, io.EOF) {
		return true
	}

	status := websocket.CloseStatus(err)

	return status == websocket.StatusNormalClosure || status == websocket.StatusGoingAway
}
