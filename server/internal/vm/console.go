// Package vm issues single-use console tickets for authorized VMs.
package vm

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/inventory"
	"slices"
	"strings"
	"sync"
	"time"
)

// TicketTTL allows time for the WebSocket upgrade while limiting exposure of unused tickets.
const TicketTTL = 30 * time.Second

// ticketStoreCapacity caps the number of outstanding tickets. When the cap is
// reached, the oldest entry is evicted before inserting a new one.
const ticketStoreCapacity = 256

// ErrInvalidTicket is returned by ConsoleTicketStore.Consume when the token is
// missing, expired, already consumed, or bound to a different (kind, cluster,
// vmid) than the one in the WebSocket URL. The WebSocket handler maps this to
// a 400 without upgrading the connection.
var ErrInvalidTicket = errors.New("invalid console ticket")

// ErrConsoleOriginMismatch is returned by Consume when the WebSocket Origin
// differs from the Origin the ticket was requested from (a cross-site
// WebSocket hijacking attempt). The ticket is not consumed.
var ErrConsoleOriginMismatch = errors.New("console origin does not match the ticket request")

// ErrClusterConsoleUnavailable is returned by GetConsoleTicket when the
// cluster client's proxy ticket call fails - Proxmox is unreachable, the VM
// is not running, etc. The HTTP handler maps this to 502 console_unavailable.
var ErrClusterConsoleUnavailable = errors.New("console unavailable")

// AuditActionConsoleOpen is the audit record action for opening a console
// (VNC or serial terminal) session. Exported so external tests can assert on
// it without repeating the literal.
const AuditActionConsoleOpen = "console_open"

// ConsoleKind distinguishes VNC console tickets from serial terminal tickets.
// Both share the same store, TTL, and eviction policy; the kind prevents a
// VNC ticket from being consumed by the serial WebSocket handler (and vice
// versa).
type ConsoleKind int

const (
	// KindVNC marks a ticket for the VNC console WebSocket path.
	KindVNC ConsoleKind = iota
	// KindTerminal marks a ticket for the serial terminal WebSocket path.
	KindTerminal
)

// ConsoleTicket is an in-memory, single-use, TTL-bound capability binding an
// opaque token to (kind, cluster, vmid, node, ProxmoxTicket, port). The client
// ever sees only the Token; every other field stays server-side. Never persisted, never
// serialized to a store. Issued by
// GetConsoleTicket, consumed once by the VNC or serial WebSocket handler.
type ConsoleTicket struct {
	Kind          ConsoleKind
	Token         string
	Username      string // the issuing user; only they can consume it
	Cluster       string
	VMID          int
	Node          string
	ProxmoxTicket string
	Port          int
	// Origin is the browser Origin of the ticket request; the WebSocket must
	// present the same one. Compared to the ticket, not to Host, so it holds
	// behind reverse proxies that rewrite Host.
	Origin    string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// ConsoleTicketStore keeps tickets in memory because PVMSS runs as a single instance.
type ConsoleTicketStore struct {
	mu      sync.Mutex
	tickets map[string]ConsoleTicket
	order   []string
}

// NewConsoleTicketStore creates an empty store.
func NewConsoleTicketStore() *ConsoleTicketStore {
	return &ConsoleTicketStore{
		tickets: make(map[string]ConsoleTicket),
		order:   make([]string, 0, ticketStoreCapacity),
	}
}

// Issue binds a random token to the supplied ticket and evicts the oldest entry at capacity.
func (s *ConsoleTicketStore) Issue(ticket ConsoleTicket) ConsoleTicket {
	token, err := generateConsoleToken()
	if err != nil {
		// crypto/rand failure is a fatal environment condition - surface it as
		// a ticket with an empty token so the caller can detect it, and let the
		// HTTP layer turn it into a 500. This path is not reachable in practice.
		return ticket
	}

	now := time.Now()
	ticket.Token = token
	ticket.IssuedAt = now
	ticket.ExpiresAt = now.Add(TicketTTL)

	s.mu.Lock()
	defer s.mu.Unlock()

	s.tickets[token] = ticket
	s.order = append(s.order, token)

	if len(s.tickets) > ticketStoreCapacity {
		s.evictOldestLocked()
	}

	return ticket
}

// Consume removes a matching ticket under lock so concurrent upgrades cannot reuse it.
// A binding mismatch leaves the ticket available to its intended client.
func (s *ConsoleTicketStore) Consume(kind ConsoleKind, token, username, clusterName string, vmid int, origin string) (ConsoleTicket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ticket, ok := s.tickets[token]
	if !ok {
		return ConsoleTicket{}, ErrInvalidTicket
	}

	if time.Now().After(ticket.ExpiresAt) {
		s.removeOrderLocked(token)
		delete(s.tickets, token)

		return ConsoleTicket{}, ErrInvalidTicket
	}

	if ticket.Kind != kind || ticket.Username != username || ticket.Cluster != clusterName || ticket.VMID != vmid {
		return ConsoleTicket{}, ErrInvalidTicket
	}

	if ticket.Origin == "" || !strings.EqualFold(ticket.Origin, origin) {
		return ConsoleTicket{}, ErrConsoleOriginMismatch
	}

	s.removeOrderLocked(token)
	delete(s.tickets, token)

	return ticket, nil
}

// evictOldestLocked removes the oldest live token from the map and the order
// slice. The order slice is kept in sync with the map on Consume, so the front
// of the slice is always the oldest live entry. Called only with s.mu held.
func (s *ConsoleTicketStore) evictOldestLocked() {
	if len(s.order) == 0 {
		return
	}

	oldest := s.order[0]
	s.order = s.order[1:]
	delete(s.tickets, oldest)
}

// removeOrderLocked removes token from the insertion-order slice. Called only
// with s.mu held.
func (s *ConsoleTicketStore) removeOrderLocked(token string) {
	if i := slices.Index(s.order, token); i >= 0 {
		s.order = slices.Delete(s.order, i, i+1)
	}
}

// generateConsoleToken returns a 32-byte, base64url-encoded opaque token.
func generateConsoleToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate console token: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ProxyFetcher fetches the Proxmox-side ticket and port for a console session.
// The VNC path supplies a wrapper around relay.GetVNCTicket; the serial path
// supplies one around relay.GetTermProxy. Both return (ticket, port, error).
// Kept as a function type so the domain test can substitute a closure without
// spinning a real cluster.Client.
type ProxyFetcher func(ctx context.Context, clusterName string, vmid int, node string) (ticket string, port int, err error)

// ConsoleTicketDeps groups the shared dependencies and resolution context
// for GetConsoleTicket (SonarQube go:S107).
type ConsoleTicketDeps struct {
	Index       *inventory.Index
	Actor       auth.Identity
	ClusterName string
	VMID        int
	Kind        ConsoleKind
	Fetcher     ProxyFetcher
	Store       *ConsoleTicketStore
	Audit       AuditRecorder
	// Origin is the ticket request's Origin header, bound to the ticket.
	Origin string
}

// GetConsoleTicket checks ownership before fetching a proxy ticket for the inventory node.
func GetConsoleTicket(ctx context.Context, deps ConsoleTicketDeps) (ConsoleTicket, error) {
	entity, err := Resolve(deps.Index, deps.Actor, deps.ClusterName, deps.VMID)
	if err != nil {
		return ConsoleTicket{}, err
	}

	proxyTicket, port, err := deps.Fetcher(ctx, deps.ClusterName, deps.VMID, entity.Node)
	if err != nil {
		return ConsoleTicket{}, fmt.Errorf("%w: %w", ErrClusterConsoleUnavailable, err)
	}

	ticket := deps.Store.Issue(ConsoleTicket{
		Kind:          deps.Kind,
		Username:      deps.Actor.Username,
		Cluster:       deps.ClusterName,
		VMID:          deps.VMID,
		Node:          entity.Node,
		ProxmoxTicket: proxyTicket,
		Port:          port,
		Origin:        deps.Origin,
	})

	if err := deps.Audit.RecordAction(ctx, deps.Actor.Username, deps.ClusterName, deps.VMID, AuditActionConsoleOpen); err != nil {
		return ConsoleTicket{}, fmt.Errorf(auditWrapFmt, err)
	}

	return ticket, nil
}

// expireForTest forces a ticket's ExpiresAt into the past. Test-only.
func (s *ConsoleTicketStore) expireForTest(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if ticket, ok := s.tickets[token]; ok {
		ticket.ExpiresAt = time.Now().Add(-time.Second)
		s.tickets[token] = ticket
	}
}

// oldestTokenForTest returns the first still-present token in insertion order.
// Test-only.
func (s *ConsoleTicketStore) oldestTokenForTest() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if i := slices.IndexFunc(s.order, func(t string) bool { _, ok := s.tickets[t]; return ok }); i >= 0 {
		return s.order[i]
	}

	return ""
}
