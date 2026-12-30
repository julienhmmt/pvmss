package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"pvmss/server/internal/store"
	"strconv"
	"strings"
	"time"
)

var errMuted = errors.New("email disabled by user")

// ValidMailbox accepts one bare email address without display names or headers.
func ValidMailbox(raw string) bool {
	a, err := mail.ParseAddress(raw)
	return err == nil && a.Address == raw && len(raw) <= 254 && !strings.ContainsAny(raw, "<>\r\n\x00")
}

// ValidSMTP checks relay settings before saving or connecting.
func ValidSMTP(c store.SMTP) bool {
	if !ValidMailbox(c.From) || !ValidMailbox(c.Admin) || c.Port < 1 || c.Port > 65535 || len(c.Username) > 254 || strings.ContainsAny(c.Username, "\x00\r\n") {
		return false
	}

	if ip, err := netip.ParseAddr(c.Host); err == nil {
		return ip.Zone() == "" && checkAddress(ip, c.AllowPrivate) == nil
	}

	return len(c.Host) > 0 && len(c.Host) <= 253 && strings.Trim(c.Host, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-") == ""
}

// SendSMTP never exposes a server response or an address to logs or the API.
func SendSMTP(ctx context.Context, c store.SMTP, password, to string, d store.Delivery) error {
	if !ValidSMTP(c) || !ValidMailbox(to) {
		return &SendError{Code: invalidConfig}
	}

	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()

	dialer := guardedDialer(func(ip netip.Addr) error { return checkAddress(ip, c.AllowPrivate) })

	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(c.Host, strconv.Itoa(c.Port)))
	if err != nil {
		return classify(err)
	}

	defer func() { _ = conn.Close() }()

	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return &SendError{Code: connectionFailed, Retry: true}
	}

	err = submitSMTP(conn, c, password, to, d, &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12})
	if err == nil {
		return nil
	}

	if reply, ok := errors.AsType[*textproto.Error](err); ok {
		return &SendError{Code: "smtp_rejected", Retry: reply.Code/100 == 4}
	}

	return &SendError{Code: connectionFailed, Retry: true}
}

func submitSMTP(conn net.Conn, c store.SMTP, password, to string, d store.Delivery, config *tls.Config) error {
	if c.Port == 465 {
		conn = tls.Client(conn, config)
	}

	client, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		return err
	}

	if c.Port != 465 {
		if err := client.StartTLS(config); err != nil {
			return err
		}
	}

	if c.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", c.Username, password, c.Host)); err != nil {
			return err
		}
	}

	if err := client.Mail(c.From); err != nil {
		return err
	}

	if err := client.Rcpt(to); err != nil {
		return err
	}

	writer, err := client.Data()
	if err != nil {
		return err
	}

	title, facts := describe(d)

	var msg strings.Builder
	fmt.Fprintf(&msg, "From: %s\r\nTo: %s\r\nDate: %s\r\nSubject: PVMSS - %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n", c.From, to, time.Now().Format(time.RFC1123Z), title)

	for _, f := range facts {
		fmt.Fprintf(&msg, "%s: %s\r\n", f.label, f.value)
	}

	if _, err := writer.Write([]byte(msg.String())); err != nil {
		return err
	}
	// DATA acceptance is final. A disconnect after this must not trigger a retry.
	return writer.Close()
}

func (d Dispatcher) send(ctx context.Context, item store.Delivery) error {
	if item.Channel != "smtp" {
		target, err := d.Store.WebhookTarget(ctx, item.WebhookID)
		if err != nil {
			return &SendError{Code: invalidConfig}
		}

		return d.Sender.Send(ctx, target, item)
	}

	c, password, err := d.Store.SMTP(ctx)
	if err != nil || !c.Enabled {
		return &SendError{Code: invalidConfig}
	}

	to, err := d.destination(ctx, item, c.Admin)
	if err != nil {
		return err
	}

	return SendSMTP(ctx, c, password, to, item)
}

func (d Dispatcher) destination(ctx context.Context, item store.Delivery, admin string) (string, error) {
	if item.Event == store.EventQuotaRequested || item.Event == store.EventClusterUnreachable {
		return admin, nil
	}

	recipient, lookupErr := d.Store.EmailRecipient(ctx, item)
	if lookupErr != nil {
		return "", &SendError{Code: "recipient_unavailable", Retry: true}
	}

	if recipient.Muted {
		return "", errMuted
	}

	to := recipient.Address

	var err error
	if to == "" && recipient.Username != "" {
		to, err = d.UserEmail(ctx, item.Data.Cluster, recipient.Username)
		if err != nil {
			return "", &SendError{Code: "recipient_unavailable", Retry: true}
		}
	}

	if !ValidMailbox(to) {
		return "", &SendError{Code: "missing_email"}
	}

	return to, nil
}
