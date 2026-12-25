package cluster

import (
	"bytes"
	"context"
	"crypto/des" //nolint:gosec // the test verifies the RFB-mandated DES challenge answer
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// sharedVNCPasswordServer copies what Proxmox does on every vncwebsocket
// connection: it sets the VM's only VNC password to that connection's ticket,
// then checks the DES answer against whatever the password is by then. It
// reports one verdict per connection.
func sharedVNCPasswordServer(t *testing.T, verdicts chan<- error) *httptest.Server {
	t.Helper()

	var (
		mu       sync.Mutex
		password string
	)

	check := func(conn net.Conn, ticket string) error {
		mu.Lock()
		password = ticket
		mu.Unlock()

		// The time Proxmox takes between setting the password and the handshake.
		time.Sleep(20 * time.Millisecond)

		chosen, err := proxmoxRFBHandshake(conn, []byte{rfbSecTypeVNCAuth})
		if err != nil {
			return err
		}

		obs := rfbHandshakeObserved{challenge: [16]byte{1, 2, 3}}
		if err := vncAuthExchange(conn, chosen, obs.challenge, &obs); err != nil {
			return err
		}

		mu.Lock()
		current := password
		mu.Unlock()

		block, err := des.NewCipher(vncDESKey(current)) //nolint:gosec // the test verifies the RFB-mandated DES challenge answer
		if err != nil {
			return err
		}

		want := make([]byte, 16)
		block.Encrypt(want[0:8], obs.challenge[0:8])
		block.Encrypt(want[8:16], obs.challenge[8:16])

		if !bytes.Equal(obs.response[:], want) {
			return fmt.Errorf("%s answered while the VM password was %s", ticket, current)
		}

		return nil
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			verdicts <- err
			return
		}
		defer func() { _ = ws.CloseNow() }()

		verdicts <- check(websocket.NetConn(r.Context(), ws, websocket.MessageBinary), r.URL.Query().Get("vncticket"))

		_, _, _ = ws.Read(r.Context()) // until the relay hangs up
	}))
	t.Cleanup(srv.Close)

	return srv
}

// The browsers never answer here: a console waiting on its browser must not
// hold back the next one either.
func TestProxmoxRelayConsole_SameVMOpenedAtOnce(t *testing.T) {
	t.Parallel()

	const consoles = 5

	verdicts := make(chan error, consoles)
	p := Proxmox{BaseURL: sharedVNCPasswordServer(t, verdicts).URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)

	var relays sync.WaitGroup

	for i := range consoles {
		browser, relaySide := net.Pipe()

		t.Cleanup(func() { _ = browser.Close() })
		context.AfterFunc(ctx, func() { _ = browser.Close() })

		relays.Go(func() {
			_ = p.RelayConsole(ctx, "cluster-a", testVMID, ConsoleProxyTicket{Ticket: fmt.Sprintf("ticket-%d", i), Port: 5900 + i, Node: testNodeName}, relaySide)
		})
	}

	for range consoles {
		select {
		case err := <-verdicts:
			if err != nil {
				t.Errorf("console refused: %v", err)
			}
		case <-ctx.Done():
			t.Fatal("a console never reached Proxmox")
		}
	}

	cancel()
	relays.Wait()
}

func TestKeyedGate(t *testing.T) {
	t.Parallel()

	var gate keyedGate

	release, err := gate.acquire(t.Context(), "a")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}

	if _, err := gate.acquire(t.Context(), "b"); err != nil {
		t.Fatalf("another key must not wait: %v", err)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := gate.acquire(canceled, "a"); err == nil {
		t.Fatal("a held key was given twice")
	}

	release()
	release() // must not free the next holder's turn

	if _, err := gate.acquire(t.Context(), "a"); err != nil {
		t.Fatalf("released key: %v", err)
	}
}
