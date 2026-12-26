package pvemock

import (
	"bufio"
	"bytes"
	"context"
	"crypto/des" //nolint:gosec // RFB VNC authentication mandates DES
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net/http"
	"strconv"
	"strings"

	"github.com/coder/websocket"
)

const (
	vncWidth  = 640
	vncHeight = 480
	vncName   = "PVMSS mock console"

	// maxFrame caps one client message, like the 128 KiB limit of Proxmox's websocket proxy.
	maxFrame = 128 * 1024
)

// console is an open vncproxy or termproxy, waiting for its websocket.
type console struct {
	node, vmid, port, user string
	serial                 bool
}

func (s *Server) consoleRoutes() {
	const guest = "/nodes/{node}/qemu/{vmid}"

	s.handle("POST "+guest+"/vncproxy", s.onGuest(s.openVNC), "websocket", "generate-password")
	s.handle("POST "+guest+"/termproxy", s.onGuest(s.openSerial), "serial")
	s.mux.HandleFunc("GET "+apiPrefix+guest+"/vncwebsocket", s.consoleSocket)
}

func (s *Server) openVNC(c call, g *Guest) (any, error) {
	return s.openConsole(c, g, false)
}

func (s *Server) openSerial(c call, g *Guest) (any, error) {
	if g.Config["serial0"] == "" {
		return nil, dief("unable to find a serial interface")
	}

	return s.openConsole(c, g, true)
}

func (s *Server) openConsole(c call, g *Guest, serial bool) (any, error) {
	kind, ticket := "vncproxy", "PVEVNC:"+strings.ToUpper(randomHex(4))+"::"+randomHex(32)
	proxy := console{node: g.Node, vmid: strconv.Itoa(g.VMID), port: strconv.Itoa(5900 + len(s.consoles)%100), user: c.user, serial: serial}
	s.consoles[ticket] = proxy

	if serial {
		kind = "termproxy"
	}

	return map[string]any{"ticket": ticket, "port": proxy.port, "user": c.user, "upid": s.startTask(c, g.Node, kind, g.VMID, "", nil, nil)}, nil
}

func (s *Server) consoleSocket(w http.ResponseWriter, r *http.Request) {
	ticket := r.URL.Query().Get("vncticket")

	s.mu.Lock()
	_, _, err := s.authenticate(r)
	proxy, ok := s.consoles[ticket]
	delete(s.consoles, ticket)
	s.mu.Unlock()

	if err == nil && (!ok || proxy.node != r.PathValue("node") || proxy.vmid != r.PathValue("vmid") || proxy.port != r.URL.Query().Get("port")) {
		err = failf(http.StatusUnauthorized, "permission denied - invalid PVEVNC ticket")
	}

	if err != nil {
		writeError(w, err)

		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"binary"}})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()

	conn.SetReadLimit(maxFrame)

	peer := &socket{ctx: r.Context(), conn: conn}

	if proxy.serial {
		_ = serveSerial(peer, proxy.user, ticket)
	} else {
		_ = serveVNC(peer, ticket)
	}
}

// socket is a byte stream over a websocket. Like Proxmox's proxy it accepts
// text and binary frames, and always answers with binary ones.
type socket struct {
	ctx     context.Context //nolint:containedctx // bound to the lifetime of one websocket request
	conn    *websocket.Conn
	pending bytes.Reader
}

func (s *socket) Read(p []byte) (int, error) {
	for s.pending.Len() == 0 {
		_, message, err := s.conn.Read(s.ctx)
		if err != nil {
			return 0, err
		}

		s.pending.Reset(message)
	}

	return s.pending.Read(p)
}

func (s *socket) Write(p []byte) (int, error) {
	return len(p), s.conn.Write(s.ctx, websocket.MessageBinary, p)
}

// serveSerial plays termproxy: it checks "<user>:<ticket>\n", answers "OK",
// then echoes the keystrokes of the input frames as raw terminal output.
func serveSerial(peer io.ReadWriter, user, ticket string) error {
	reader := bufio.NewReader(peer)

	login, err := reader.ReadString('\n')
	if err != nil {
		return err
	}

	if login != user+":"+ticket+"\n" {
		return errors.New("termproxy authentication failed")
	}

	if _, err := io.WriteString(peer, "OK"); err != nil {
		return err
	}

	for {
		data, err := serialFrame(reader)
		if err != nil {
			return err
		}

		if len(data) == 0 {
			continue
		}

		if _, err := peer.Write(data); err != nil {
			return err
		}
	}
}

// serialFrame reads "0:<len>:<keys>", "1:<cols>:<rows>:" or "2" and returns the keys.
func serialFrame(reader *bufio.Reader) ([]byte, error) {
	kind, err := reader.ReadByte()
	if err != nil || (kind != '0' && kind != '1') {
		return nil, err
	}

	if _, err := reader.Discard(1); err != nil {
		return nil, err
	}

	size, err := serialNumber(reader)
	if err != nil {
		return nil, err
	}

	if kind == '1' {
		_, err := serialNumber(reader)

		return nil, err
	}

	data := make([]byte, size)
	_, err = io.ReadFull(reader, data)

	return data, err
}

func serialNumber(reader *bufio.Reader) (int, error) {
	field, err := reader.ReadString(':')
	if err != nil {
		return 0, err
	}

	number, err := strconv.Atoi(strings.TrimSuffix(field, ":"))
	if err != nil || number < 0 || number > maxFrame {
		return 0, fmt.Errorf("invalid serial frame number %q", field)
	}

	return number, nil
}

// serveVNC is a minimal RFB 3.8 server (RFC 6143) with VNC authentication,
// showing a checkerboard and ignoring keyboard and mouse input.
func serveVNC(peer io.ReadWriter, password string) error {
	if err := vncHandshake(peer, password); err != nil {
		return err
	}

	// ClientInit: one shared-flag byte.
	if _, err := io.CopyN(io.Discard, peer, 1); err != nil {
		return err
	}

	// 32 bits per pixel, depth 24, little endian, true color, 8 bits per channel.
	format := []byte{32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0}
	init := binary.BigEndian.AppendUint16(nil, vncWidth)
	init = binary.BigEndian.AppendUint16(init, vncHeight)
	init = append(init, format...)
	init = binary.BigEndian.AppendUint32(init, uint32(len(vncName)))

	if _, err := peer.Write(append(init, vncName...)); err != nil {
		return err
	}

	const clipboard = "hello from the mock console"

	// ServerCutText: type 3, three padding bytes, length, text.
	cut := binary.BigEndian.AppendUint32([]byte{3, 0, 0, 0}, uint32(len(clipboard)))
	if _, err := peer.Write(append(cut, clipboard...)); err != nil {
		return err
	}

	for {
		if err := vncMessage(peer); err != nil {
			return err
		}
	}
}

func vncHandshake(peer io.ReadWriter, password string) error {
	const protocol = "RFB 003.008\n"

	if _, err := io.WriteString(peer, protocol); err != nil {
		return err
	}

	if _, err := io.CopyN(io.Discard, peer, int64(len(protocol))); err != nil {
		return err
	}

	const vncAuth = 2

	if _, err := peer.Write([]byte{1, vncAuth}); err != nil {
		return err
	}

	if _, err := io.CopyN(io.Discard, peer, 1); err != nil {
		return err
	}

	challenge, answer := make([]byte, 16), make([]byte, 16)
	_, _ = rand.Read(challenge)

	if _, err := peer.Write(challenge); err != nil {
		return err
	}

	if _, err := io.ReadFull(peer, answer); err != nil {
		return err
	}

	want, err := vncResponse(challenge, password)
	if err != nil {
		return err
	}

	if !bytes.Equal(answer, want) {
		const reason = "Authentication failed"

		failure := binary.BigEndian.AppendUint32([]byte{0, 0, 0, 1}, uint32(len(reason)))
		_, _ = peer.Write(append(failure, reason...))

		return errors.New("vnc authentication failed")
	}

	_, err = peer.Write([]byte{0, 0, 0, 0})

	return err
}

// vncResponse encrypts challenge with the first eight password bytes, each bit-reversed.
func vncResponse(challenge []byte, password string) ([]byte, error) {
	key := make([]byte, 8)
	copy(key, password)

	for i := range key {
		key[i] = bits.Reverse8(key[i])
	}

	block, err := des.NewCipher(key) //nolint:gosec // RFB VNC authentication mandates DES
	if err != nil {
		return nil, err
	}

	response := make([]byte, 16)
	block.Encrypt(response[:8], challenge[:8])
	block.Encrypt(response[8:], challenge[8:])

	return response, nil
}

// vncMessage reads one client message and answers framebuffer requests.
func vncMessage(peer io.ReadWriter) error {
	kind := make([]byte, 1)
	if _, err := io.ReadFull(peer, kind); err != nil {
		return err
	}

	skip := func(size int64) error {
		_, err := io.CopyN(io.Discard, peer, size)

		return err
	}

	switch kind[0] {
	case 0: // SetPixelFormat
		return skip(19)
	case 2: // SetEncodings: padding, count, count*4 bytes
		header := make([]byte, 3)
		if _, err := io.ReadFull(peer, header); err != nil {
			return err
		}

		return skip(4 * int64(binary.BigEndian.Uint16(header[1:])))
	case 3: // FramebufferUpdateRequest
		if err := skip(9); err != nil {
			return err
		}

		_, err := peer.Write(checkerboard)

		return err
	case 4: // KeyEvent
		return skip(7)
	case 5: // PointerEvent
		return skip(5)
	case 6: // ClientCutText: padding, length, text
		header := make([]byte, 7)
		if _, err := io.ReadFull(peer, header); err != nil {
			return err
		}

		return skip(int64(binary.BigEndian.Uint32(header[3:])))
	default:
		return fmt.Errorf("unknown RFB message type %d", kind[0])
	}
}

// checkerboard is one FramebufferUpdate with a raw rectangle covering the screen.
var checkerboard = func() []byte {
	update := []byte{0, 0, 0, 1, 0, 0, 0, 0}
	update = binary.BigEndian.AppendUint16(update, vncWidth)
	update = binary.BigEndian.AppendUint16(update, vncHeight)
	update = binary.BigEndian.AppendUint32(update, 0) // raw encoding

	for y := range vncHeight {
		for x := range vncWidth {
			if (x/32+y/32)%2 == 0 {
				update = append(update, 255, 255, 255, 0)
			} else {
				update = append(update, 0, 0, 0, 0)
			}
		}
	}

	return update
}()
