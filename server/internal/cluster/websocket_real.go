package cluster

import (
	"bytes"
	"context"
	"crypto/des" //nolint:gosec // required by the RFB spec's VNC Authentication type, not chosen for strength
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"pvmss/server/internal/store"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// RFB constants cover only the handshake; later framebuffer protocol is relayed opaque (RFC 6143).
const (
	rfbClientVersion  = "RFB 003.008\n"
	rfbSecTypeNone    = 1
	rfbSecTypeVNCAuth = 2
)

// proxmoxVNCProxyResponse is Proxmox's vncproxy ticket and port envelope.
type proxmoxVNCProxyResponse struct {
	Data struct {
		Ticket string `json:"ticket"`
		Port   string `json:"port"`
	} `json:"data"`
}

// proxmoxTermProxyResponse is Proxmox's termproxy ticket and port envelope.
type proxmoxTermProxyResponse struct {
	Data struct {
		Ticket string `json:"ticket"`
		Port   string `json:"port"`
	} `json:"data"`
}

// proxmoxVNCClient is the minimal REST and WebSocket client configuration used by console relays.
type proxmoxVNCClient struct {
	baseURL      string
	apiTokenName string
	apiTokenVal  string
	httpClient   *http.Client
}

// GetVNCTicket requests a Proxmox-side VNC ticket for the server-resolved node.
func (p Proxmox) GetVNCTicket(ctx context.Context, _ string, vmid int, node string) (VNCProxyTicket, error) {
	c := p.vncClient()
	return proxmoxGetVNCTicket(ctx, c, node, vmid)
}

// RelayConsole relays browser VNC WebSocket bytes through Proxmox's vncwebsocket endpoint.
func (p Proxmox) RelayConsole(ctx context.Context, _ string, vmid int, proxy VNCProxyTicket, peer io.ReadWriteCloser) error {
	c := p.vncClient()
	return proxmoxRelayConsole(ctx, c, proxy.Node, vmid, proxy, peer)
}

// GetTermProxy requests a Proxmox-side serial ticket for the server-resolved node.
func (p Proxmox) GetTermProxy(ctx context.Context, _ string, vmid int, node string) (TermProxyTicket, error) {
	c := p.vncClient()
	return proxmoxGetTermProxy(ctx, c, node, vmid)
}

// RelaySerial relays browser serial bytes through Proxmox's vncwebsocket endpoint.
// Serial has no RFB handshake or DES authentication, only termproxy's one-line ticket exchange.
func (p Proxmox) RelaySerial(ctx context.Context, _ string, vmid int, proxy TermProxyTicket, peer io.ReadWriteCloser) error {
	c := p.vncClient()
	return proxmoxRelaySerial(ctx, c, proxy.Node, vmid, proxy, peer)
}

// proxmoxGetVNCTicket dials the vncproxy endpoint and returns the ticket+port.
func proxmoxGetVNCTicket(ctx context.Context, c proxmoxVNCClient, node string, vmid int) (VNCProxyTicket, error) {
	endpoint := fmt.Sprintf("%s/nodes/%s/qemu/%d/vncproxy", apiBase(c.baseURL), url.PathEscape(node), vmid)

	form := url.Values{"websocket": {"1"}}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form))
	if err != nil {
		return VNCProxyTicket{}, fmt.Errorf("build vncproxy request: %w", err)
	}

	req.Header.Set("Authorization", fmt.Sprintf(proxmoxAuthHeaderFmt, c.apiTokenName, c.apiTokenVal))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return VNCProxyTicket{}, fmt.Errorf("vncproxy request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return VNCProxyTicket{}, fmt.Errorf("vncproxy returned %d", resp.StatusCode)
	}

	var envelope proxmoxVNCProxyResponse
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return VNCProxyTicket{}, fmt.Errorf("decode vncproxy response: %w", err)
	}

	port, err := strconv.Atoi(envelope.Data.Port)
	if err != nil {
		return VNCProxyTicket{}, fmt.Errorf("invalid vncproxy port %q: %w", envelope.Data.Port, err)
	}

	return VNCProxyTicket{Ticket: envelope.Data.Ticket, Port: port, Node: node}, nil
}

// proxmoxRelayConsole copies frames both ways until either side closes.
func proxmoxRelayConsole(ctx context.Context, c proxmoxVNCClient, node string, vmid int, proxy VNCProxyTicket, peer io.ReadWriteCloser) error {
	wsURL := buildProxmoxVNCWebSocketURL(c.baseURL, node, vmid, proxy.Port, proxy.Ticket)

	// Never dial a long-lived WebSocket with Client.Timeout: it bounds the whole connection,
	// not just the handshake. Reuse the TLS transport without Timeout; ctx bounds this dial.
	dialClient := &http.Client{Transport: c.httpClient.Transport}

	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	proxmoxConn, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{ //nolint:bodyclose // coder/websocket owns the response body lifecycle per its Dial docs
		HTTPHeader: http.Header{
			"Authorization": []string{fmt.Sprintf(proxmoxAuthHeaderFmt, c.apiTokenName, c.apiTokenVal)},
		},
		HTTPClient: dialClient,
	})
	if err != nil {
		return fmt.Errorf("dial proxmox vncwebsocket: %w", err)
	}
	defer func() { _ = proxmoxConn.CloseNow() }()

	proxmoxNetConn := websocket.NetConn(ctx, proxmoxConn, websocket.MessageBinary)
	defer func() { _ = proxmoxNetConn.Close() }()

	// Proxmox demands RFB VNC Authentication with the ticket as DES password; the URL ticket
	// only authorizes the WebSocket upgrade. Complete it server-side and show the browser
	// a no-auth facade so the ticket never reaches it.
	if err := completeProxmoxVNCAuth(proxmoxNetConn, proxy.Ticket); err != nil {
		return fmt.Errorf("proxmox vnc authentication: %w", err)
	}

	if err := presentNoAuthToPeer(peer); err != nil {
		return fmt.Errorf("present no-auth handshake to browser: %w", err)
	}

	errCh := make(chan error, 2)

	go func() { _, err := io.Copy(proxmoxNetConn, peer); errCh <- err }()
	go func() { _, err := io.Copy(peer, proxmoxNetConn); errCh <- err }()

	err = <-errCh
	_ = proxmoxNetConn.Close()
	_ = peer.Close()

	return err
}

// proxmoxGetTermProxy mirrors vncproxy but sends no websocket=1 form field.
func proxmoxGetTermProxy(ctx context.Context, c proxmoxVNCClient, node string, vmid int) (TermProxyTicket, error) {
	endpoint := fmt.Sprintf("%s/nodes/%s/qemu/%d/termproxy", apiBase(c.baseURL), url.PathEscape(node), vmid)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(""))
	if err != nil {
		return TermProxyTicket{}, fmt.Errorf("build termproxy request: %w", err)
	}

	req.Header.Set("Authorization", fmt.Sprintf(proxmoxAuthHeaderFmt, c.apiTokenName, c.apiTokenVal))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return TermProxyTicket{}, fmt.Errorf("termproxy request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return TermProxyTicket{}, fmt.Errorf("termproxy returned %d", resp.StatusCode)
	}

	var envelope proxmoxTermProxyResponse
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return TermProxyTicket{}, fmt.Errorf("decode termproxy response: %w", err)
	}

	port, err := strconv.Atoi(envelope.Data.Port)
	if err != nil {
		return TermProxyTicket{}, fmt.Errorf("invalid termproxy port %q: %w", envelope.Data.Port, err)
	}

	return TermProxyTicket{Ticket: envelope.Data.Ticket, Port: port, Node: node}, nil
}

// proxmoxRelaySerial copies serial bytes both ways through the vncwebsocket endpoint.
// The browser frames its input ("0:len:data"); terminal output comes back raw.
func proxmoxRelaySerial(ctx context.Context, c proxmoxVNCClient, node string, vmid int, proxy TermProxyTicket, peer io.ReadWriteCloser) error {
	wsURL := buildProxmoxVNCWebSocketURL(c.baseURL, node, vmid, proxy.Port, proxy.Ticket)

	// As in the VNC relay, reuse the TLS transport without Client.Timeout; ctx bounds this dial.
	dialClient := &http.Client{Transport: c.httpClient.Transport}

	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	proxmoxConn, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{ //nolint:bodyclose // coder/websocket owns the response body lifecycle per its Dial docs
		HTTPHeader: http.Header{
			"Authorization": []string{fmt.Sprintf(proxmoxAuthHeaderFmt, c.apiTokenName, c.apiTokenVal)},
		},
		HTTPClient: dialClient,
	})
	if err != nil {
		return fmt.Errorf("dial proxmox vncwebsocket (serial): %w", err)
	}
	defer func() { _ = proxmoxConn.CloseNow() }()

	// Proxmox's websocket proxy always sends binary frames, whatever the tunnel carries.
	proxmoxNetConn := websocket.NetConn(ctx, proxmoxConn, websocket.MessageBinary)
	defer func() { _ = proxmoxNetConn.Close() }()

	if err := authenticateTermProxy(proxmoxNetConn, c.apiTokenName, proxy.Ticket); err != nil {
		return fmt.Errorf("authenticate serial tunnel: %w", err)
	}

	// After authentication the tunnel is a plain byte pipe; PVMSS never inspects it.
	errCh := make(chan error, 2)

	go func() { _, err := io.Copy(proxmoxNetConn, peer); errCh <- err }()
	go func() { _, err := io.Copy(peer, proxmoxNetConn); errCh <- err }()

	err = <-errCh
	_ = proxmoxNetConn.Close()
	_ = peer.Close()

	return err
}

// termProxyAuthTimeout bounds the wait for termproxy's reply to the ticket.
const termProxyAuthTimeout = 15 * time.Second

// authenticateTermProxy sends "<user>:<ticket>\n", which termproxy requires first, and
// consumes its "OK" reply. Doing it server-side keeps the ticket out of the browser and
// the "OK" out of the terminal.
func authenticateTermProxy(conn net.Conn, user, ticket string) error {
	if _, err := io.WriteString(conn, user+":"+ticket+"\n"); err != nil {
		return fmt.Errorf("send ticket: %w", err)
	}

	if err := conn.SetReadDeadline(time.Now().Add(termProxyAuthTimeout)); err != nil {
		return fmt.Errorf("set auth deadline: %w", err)
	}

	var reply [2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return fmt.Errorf("read reply: %w", err)
	}

	if string(reply[:]) != "OK" {
		return errors.New("ticket rejected")
	}

	return conn.SetReadDeadline(time.Time{})
}

// completeProxmoxVNCAuth finishes the RFB handshake, leaving the connection ready for byte relay.
func completeProxmoxVNCAuth(conn io.ReadWriter, ticket string) error {
	if err := rfbClientVersionHandshake(conn); err != nil {
		return fmt.Errorf("version handshake: %w", err)
	}

	secType, err := rfbChooseSecurityType(conn)
	if err != nil {
		return fmt.Errorf("security type negotiation: %w", err)
	}

	if _, err := conn.Write([]byte{secType}); err != nil {
		return fmt.Errorf("select security type %d: %w", secType, err)
	}

	if secType == rfbSecTypeVNCAuth {
		if err := rfbAnswerVNCAuthChallenge(conn, ticket); err != nil {
			return fmt.Errorf("vnc-auth challenge: %w", err)
		}
	}

	return rfbReadSecurityResult(conn)
}

// presentNoAuthToPeer plays the RFB server role with a security-None facade,
// hiding Proxmox's ticket authentication from the browser.
func presentNoAuthToPeer(peer io.ReadWriter) error {
	if err := rfbServerVersionHandshake(peer); err != nil {
		return fmt.Errorf("version handshake: %w", err)
	}

	if _, err := peer.Write([]byte{1, rfbSecTypeNone}); err != nil {
		return fmt.Errorf("offer security type none: %w", err)
	}

	var chosen [1]byte
	if _, err := io.ReadFull(peer, chosen[:]); err != nil {
		return fmt.Errorf("read browser security type selection: %w", err)
	}

	if chosen[0] != rfbSecTypeNone {
		return fmt.Errorf("browser selected unexpected security type %d", chosen[0])
	}

	if _, err := peer.Write([]byte{0, 0, 0, 0}); err != nil {
		return fmt.Errorf("write security result: %w", err)
	}

	return nil
}

// rfbClientVersionHandshake reads Proxmox's banner before replying because the server speaks first.
func rfbClientVersionHandshake(conn io.ReadWriter) error {
	banner := make([]byte, 12)
	if _, err := io.ReadFull(conn, banner); err != nil {
		return fmt.Errorf("read version banner: %w", err)
	}

	if !bytes.HasPrefix(banner, []byte("RFB ")) {
		return fmt.Errorf("unexpected version banner %q", banner)
	}

	if _, err := conn.Write([]byte(rfbClientVersion)); err != nil {
		return fmt.Errorf("write version reply: %w", err)
	}

	return nil
}

// rfbServerVersionHandshake writes before reading; reversing that order deadlocks both sides.
func rfbServerVersionHandshake(conn io.ReadWriter) error {
	if _, err := conn.Write([]byte(rfbClientVersion)); err != nil {
		return fmt.Errorf("write version banner: %w", err)
	}

	reply := make([]byte, 12)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return fmt.Errorf("read version reply: %w", err)
	}

	if !bytes.HasPrefix(reply, []byte("RFB ")) {
		return fmt.Errorf("unexpected version reply %q", reply)
	}

	return nil
}

// rfbChooseSecurityType prefers VNC Authentication and falls back to None.
func rfbChooseSecurityType(conn io.ReadWriter) (byte, error) {
	var count [1]byte
	if _, err := io.ReadFull(conn, count[:]); err != nil {
		return 0, fmt.Errorf("read security type count: %w", err)
	}

	if count[0] == 0 {
		reason, _ := rfbReadReasonString(conn)
		return 0, fmt.Errorf("server rejected connection: %s", reason)
	}

	types := make([]byte, count[0])
	if _, err := io.ReadFull(conn, types); err != nil {
		return 0, fmt.Errorf("read security types: %w", err)
	}

	if slices.Contains(types, byte(rfbSecTypeVNCAuth)) {
		return rfbSecTypeVNCAuth, nil
	}

	if slices.Contains(types, byte(rfbSecTypeNone)) {
		return rfbSecTypeNone, nil
	}

	return 0, fmt.Errorf("no supported security type in %v", types)
}

// rfbAnswerVNCAuthChallenge answers the DES challenge required by the legacy RFB security type.
func rfbAnswerVNCAuthChallenge(conn io.ReadWriter, password string) error {
	challenge := make([]byte, 16)
	if _, err := io.ReadFull(conn, challenge); err != nil {
		return fmt.Errorf("read challenge: %w", err)
	}

	block, err := des.NewCipher(vncDESKey(password)) //nolint:gosec // RFB spec mandates DES for this legacy security type
	if err != nil {
		return fmt.Errorf("build des cipher: %w", err)
	}

	response := make([]byte, 16)
	block.Encrypt(response[0:8], challenge[0:8])
	block.Encrypt(response[8:16], challenge[8:16])

	if _, err := conn.Write(response); err != nil {
		return fmt.Errorf("write challenge response: %w", err)
	}

	return nil
}

// rfbReadSecurityResult reads the 4-byte SecurityResult and, on failure,
// the RFB-3.8-style reason string that follows it.
func rfbReadSecurityResult(conn io.ReadWriter) error {
	var result [4]byte
	if _, err := io.ReadFull(conn, result[:]); err != nil {
		return fmt.Errorf("read security result: %w", err)
	}

	if binary.BigEndian.Uint32(result[:]) != 0 {
		reason, _ := rfbReadReasonString(conn)
		return fmt.Errorf("authentication failed: %s", reason)
	}

	return nil
}

// rfbReadReasonString enriches an already-failing authentication path with the server reason.
func rfbReadReasonString(conn io.ReadWriter) (string, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		return "", err
	}

	n := binary.BigEndian.Uint32(lenBuf[:])

	const maxReasonLen = 4096 // guard against a malicious/broken length prefix
	if n > maxReasonLen {
		n = maxReasonLen
	}

	reason := make([]byte, n)
	if _, err := io.ReadFull(conn, reason); err != nil {
		return "", err
	}

	return string(reason), nil
}

// vncDESKey uses the first 8 password bytes with bits reversed, an RFB-specific DES quirk.
func vncDESKey(password string) []byte {
	key := make([]byte, 8)
	pw := []byte(password)

	for i := range key {
		if i < len(pw) {
			key[i] = reverseByte(pw[i])
		}
	}

	return key
}

func reverseByte(b byte) byte {
	var r byte
	for range 8 {
		r = r<<1 | b&1
		b >>= 1
	}

	return r
}

// buildProxmoxVNCWebSocketURL converts a Proxmox HTTP(S) base URL to the vncwebsocket URL.
func buildProxmoxVNCWebSocketURL(baseURL, node string, vmid, port int, vncticket string) string {
	base := strings.TrimSpace(baseURL)
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "https://" + base
	}

	parsed, err := url.Parse(base)
	if err != nil {
		return base
	}

	if parsed.Scheme == "https" {
		parsed.Scheme = "wss"
	} else {
		parsed.Scheme = "ws"
	}

	parsed.Path = fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/vncwebsocket", url.PathEscape(node), vmid)
	q := parsed.Query()
	q.Set("port", strconv.Itoa(port))
	q.Set("vncticket", vncticket)
	parsed.RawQuery = q.Encode()

	return parsed.String()
}

// newProxmoxVNCClient constructs a client honoring the cluster certificate verification policy.
func newProxmoxVNCClient(baseURL, tokenName, tokenValue string, insecureSkipVerify bool) proxmoxVNCClient {
	cfg, _ := BuildTLSConfig(store.ClusterTLS{}, insecureSkipVerify)

	return newProxmoxVNCClientTLS(baseURL, tokenName, tokenValue, cfg)
}

// vncClient builds the VNC client with the cluster's TLS material.
func (p Proxmox) vncClient() proxmoxVNCClient {
	cfg, err := BuildTLSConfig(p.TLS, p.TLSInsecureSkipVerify)
	if err != nil {
		cfg = &tls.Config{MinVersion: tls.VersionTLS12}
	}

	return newProxmoxVNCClientTLS(p.BaseURL, p.APITokenName, p.APITokenValue, cfg)
}

func newProxmoxVNCClientTLS(baseURL, tokenName, tokenValue string, cfg *tls.Config) proxmoxVNCClient {
	// Force HTTP/1.1 because Proxmox does not speak the h2 extended-CONNECT upgrade;
	// negotiated h2 makes the WebSocket handshake hang instead of erroring.
	cfg = cfg.Clone()
	cfg.NextProtos = []string{"http/1.1"}
	// Each ticket or relay gets its own transport, so no later call can reuse an idle socket.
	transport := &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true}

	return proxmoxVNCClient{
		baseURL:      baseURL,
		apiTokenName: tokenName,
		apiTokenVal:  tokenValue,
		httpClient:   &http.Client{Timeout: 15 * time.Second, Transport: transport},
	}
}
