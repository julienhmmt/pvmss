package notify

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http/httptest"
	"net/textproto"
	"pvmss/server/internal/store"
	"strings"
	"testing"
	"time"
)

func TestSMTPStartTLS(t *testing.T) {
	t.Parallel()

	fixture := httptest.NewTLSServer(nil)
	defer fixture.Close()

	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())

	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	defer func() { _ = server.Close() }()

	if err := client.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}

	done := make(chan string, 1)

	go func() {
		defer func() { _ = server.Close() }()

		peer := textproto.NewConn(server)

		_ = peer.PrintfLine("220 localhost")

		steps := [][2]string{
			{"EHLO ", "250-localhost\r\n250 STARTTLS"},
			{"STARTTLS", "220 ready"},
			{"EHLO ", "250-localhost\r\n250 AUTH PLAIN"},
			{"AUTH PLAIN ", "235 authenticated"},
			{"MAIL FROM:<sender@example.org>", "250 ok"},
			{"RCPT TO:<ops@example.org>", "250 ok"},
			{"DATA", "354 go"},
		}
		for _, step := range steps {
			line, err := peer.ReadLine()
			if err != nil || !strings.HasPrefix(line, step[0]) {
				return
			}

			_ = peer.PrintfLine("%s", step[1])
			if line == "STARTTLS" {
				peer = textproto.NewConn(tls.Server(server, fixture.TLS))
			}
		}

		body, err := peer.ReadDotBytes()
		if err != nil {
			return
		}

		done <- string(body)

		_ = peer.PrintfLine("250 accepted")
	}()

	err := submitSMTP(client, store.SMTP{Host: "127.0.0.1", Port: 587, From: "sender@example.org", Username: "mailer"}, "fixture-password", "ops@example.org", store.Delivery{Event: store.EventQuotaRequested}, &tls.Config{ServerName: "127.0.0.1", RootCAs: roots, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}

	if body := <-done; !strings.Contains(body, "To: ops@example.org") || !strings.Contains(body, "Subject:") {
		t.Fatal("missing message headers")
	}
}
