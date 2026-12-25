package cluster

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestProxmoxRelaySerial_AuthenticatesFirst - termproxy drops a connection
// whose first frame is not "<user>:<ticket>\n"; the relay must send it before
// piping any browser bytes, swallow the "OK" reply, then relay the binary
// frames of Proxmox's websocket proxy.
func TestProxmoxRelaySerial_AuthenticatesFirst(t *testing.T) {
	t.Parallel()

	firstFrame := make(chan string, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()

		_, msg, err := conn.Read(r.Context())
		if err != nil {
			return
		}

		firstFrame <- string(msg)

		_ = conn.Write(r.Context(), websocket.MessageBinary, []byte("OK"))
		_ = conn.Write(r.Context(), websocket.MessageBinary, []byte("login: "))
	}))
	t.Cleanup(srv.Close)

	browser, relaySide := net.Pipe()
	c := proxmoxVNCClient{baseURL: srv.URL, apiTokenName: testTokenName, apiTokenVal: testTokenVal, httpClient: srv.Client()}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	go func() {
		_ = proxmoxRelaySerial(ctx, c, testVMID,
			ConsoleProxyTicket{Ticket: "PVEVNC:abc", Port: 5900, Node: testNodeName}, relaySide)
	}()

	select {
	case got := <-firstFrame:
		if got != testTokenName+":PVEVNC:abc\n" {
			t.Fatalf("first frame = %q, want auth line", got)
		}
	case <-ctx.Done():
		t.Fatal("no frame reached proxmox")
	}

	buf := make([]byte, 7)
	_ = browser.SetReadDeadline(time.Now().Add(3 * time.Second))

	if _, err := io.ReadFull(browser, buf); err != nil || string(buf) != "login: " {
		t.Fatalf("browser read = %q, %v; want the terminal output only", buf, err)
	}
}

// TestProxmoxRelaySerial_RejectedTicket - termproxy closes the tunnel without
// an "OK" when the ticket is refused; the relay must report it.
func TestProxmoxRelaySerial_RejectedTicket(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}

		_, _, _ = conn.Read(r.Context())
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}))
	t.Cleanup(srv.Close)

	browser, relaySide := net.Pipe()
	defer func() { _ = browser.Close() }()

	c := proxmoxVNCClient{baseURL: srv.URL, apiTokenName: testTokenName, apiTokenVal: testTokenVal, httpClient: srv.Client()}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := proxmoxRelaySerial(ctx, c, testVMID, ConsoleProxyTicket{Ticket: "PVEVNC:abc", Port: 5900, Node: testNodeName}, relaySide)
	if err == nil || !strings.Contains(err.Error(), "authenticate serial tunnel") {
		t.Fatalf("err = %v, want an authentication error", err)
	}
}
