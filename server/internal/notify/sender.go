package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"pvmss/server/internal/store"
	"strconv"
	"time"
)

const (
	invalidConfig    = "invalid_config"
	connectionFailed = "connection_failed"
)

// sendTimeout bounds one attempt, below the HTTP server's 10 s write timeout
// so the test button can always answer.
const sendTimeout = 8 * time.Second

// Request headers, part of the webhook contract (docs/configuration.md).
const (
	headerSignature = "X-PVMSS-Signature"
	headerEvent     = "X-PVMSS-Event"
	headerID        = "X-PVMSS-Delivery"
)

// SendError is a failed attempt. It carries a short code only: Go's own
// errors quote the URL, which can hold a token.
type SendError struct {
	Code string
	// Retry reports whether a later attempt may work.
	Retry bool
}

func (e *SendError) Error() string { return "webhook delivery failed: " + e.Code }

// Sender posts notifications to a webhook.
type Sender struct {
	check func(addr netip.Addr, allowPrivate bool) error
	now   func() time.Time
}

// NewSender returns a Sender that refuses internal addresses.
func NewSender() *Sender { return &Sender{check: checkAddress, now: time.Now} }

// Send makes one attempt. Every error is a *SendError.
func (s *Sender) Send(ctx context.Context, target store.WebhookTarget, d store.Delivery) error {
	body, err := render(target.Format, d)
	if err != nil {
		return &SendError{Code: invalidConfig}
	}

	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.URL, bytes.NewReader(body))
	if err != nil {
		return &SendError{Code: invalidConfig}
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "PVMSS")
	req.Header.Set(headerEvent, d.Event)
	req.Header.Set(headerID, d.EventID)

	if target.Secret != "" {
		req.Header.Set(headerSignature, sign(target.Secret, s.now().Unix(), body))
	}

	response, err := s.client(target.AllowPrivate).Do(req)
	if err != nil {
		return classify(err)
	}

	_ = response.Body.Close()

	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}

	return &SendError{Code: "http_" + strconv.Itoa(response.StatusCode), Retry: retryableStatus(response.StatusCode)}
}

// client is built per attempt: no proxy from the environment, which would hide
// the real address from the check, and no redirect.
func (s *Sender) client(allowPrivate bool) *http.Client {
	dialer := guardedDialer(func(addr netip.Addr) error { return s.check(addr, allowPrivate) })

	return &http.Client{
		Transport: &http.Transport{
			DialContext:         dialer.DialContext,
			DisableKeepAlives:   true,
			TLSHandshakeTimeout: sendTimeout,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// sign returns "t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<body>">". The
// time is signed so a receiver can refuse a replayed request.
func sign(secret string, at int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "%d.", at)
	_, _ = mac.Write(body)

	return fmt.Sprintf("t=%d,v1=%s", at, hex.EncodeToString(mac.Sum(nil)))
}

func retryableStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
}

func classify(err error) *SendError {
	var (
		dns     *net.DNSError
		cert    *tls.CertificateVerificationError
		timeout net.Error
	)

	switch {
	case errors.Is(err, ErrBlockedAddress):
		return &SendError{Code: "blocked_address"}
	case errors.As(err, &cert):
		return &SendError{Code: "tls_failed", Retry: true}
	case errors.As(err, &timeout) && timeout.Timeout():
		return &SendError{Code: "timeout", Retry: true}
	case errors.As(err, &dns):
		return &SendError{Code: "dns_failed", Retry: true}
	default:
		return &SendError{Code: connectionFailed, Retry: true}
	}
}
