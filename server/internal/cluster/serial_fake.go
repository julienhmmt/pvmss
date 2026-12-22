// Package cluster echoes fake serial input as raw terminal output for offline xterm.js sessions.
package cluster

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// maxSerialFrame caps one input frame, like the 128 KiB limit of Proxmox's websocket proxy.
const maxSerialFrame = 128 * 1024

// serialFakeServe plays Proxmox's termproxy: it parses the browser's input
// frames ("0:len:data" keystrokes, "1:cols:rows:" resize, "2" keepalive) and
// echoes the keystrokes back as raw bytes, the way a terminal returns output.
// It blocks until peer closes or the context is cancelled.
func serialFakeServe(ctx context.Context, peer io.ReadWriteCloser) error {
	defer func() { _ = peer.Close() }()

	// A blocked Read never sees ctx: closing the peer on cancel unblocks it.
	stop := context.AfterFunc(ctx, func() { _ = peer.Close() })
	defer stop()

	reader := bufio.NewReader(peer)

	for {
		data, err := readSerialFrame(reader)
		if err != nil {
			return readError(ctx, err)
		}

		if len(data) == 0 {
			continue
		}

		if _, err := peer.Write(data); err != nil {
			return readError(ctx, err)
		}
	}
}

// readSerialFrame consumes one input frame and returns its keystrokes, nil for
// a resize or a keepalive. Unknown bytes are skipped, as termproxy does.
func readSerialFrame(reader *bufio.Reader) ([]byte, error) {
	kind, err := reader.ReadByte()
	if err != nil {
		return nil, err
	}

	switch kind {
	case '0':
		if _, err := reader.Discard(1); err != nil {
			return nil, err
		}

		size, err := readSerialNumber(reader)
		if err != nil {
			return nil, err
		}

		data := make([]byte, size)
		_, err = io.ReadFull(reader, data)

		return data, err
	case '1':
		if _, err := reader.Discard(1); err != nil {
			return nil, err
		}

		for range 2 {
			if _, err := readSerialNumber(reader); err != nil {
				return nil, err
			}
		}
	}

	return nil, nil
}

// readSerialNumber reads a decimal number and the ':' that ends it.
func readSerialNumber(reader *bufio.Reader) (int, error) {
	field, err := reader.ReadString(':')
	if err != nil {
		return 0, err
	}

	number, err := strconv.Atoi(strings.TrimSuffix(field, ":"))
	if err != nil || number < 0 || number > maxSerialFrame {
		return 0, fmt.Errorf("invalid serial frame number %q", field)
	}

	return number, nil
}

// readError maps a peer read failure to the serve result: a cancellation wins
// over EOF and real errors so a blocked read ends cleanly.
func readError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	if errors.Is(err, io.EOF) {
		return nil
	}

	return err
}
