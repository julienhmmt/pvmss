package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"pvmss/server/internal/config"
	"pvmss/server/internal/store"
	"strings"
	"testing"
	"time"
)

const (
	testSecret = "0123456789abcdef-signing"
	testPath   = "/services/T0KEN"
)

func TestCheckAddress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		addr            string
		public, private bool // allowed without, and with, the LAN option
	}{
		{"93.184.216.34", true, true},
		{"2606:4700::1111", true, true},
		{"10.0.0.5", false, true},
		{"172.20.0.1", false, true},
		{"192.168.1.10", false, true},
		{"100.64.0.1", false, true},
		{"fd12:3456::1", false, true},
		{"::ffff:10.0.0.5", false, true},
		{"127.0.0.1", false, false},
		{"::1", false, false},
		{"::", false, false},
		{"0.0.0.0", false, false},
		{"169.254.169.254", false, false},
		{"::ffff:169.254.169.254", false, false},
		{"64:ff9b::a9fe:a9fe", false, false},
		{"64:ff9b::7f00:1", false, false},
		{"fd00:ec2::254", false, false},
		{"100.100.100.200", false, false},
		{"168.63.129.16", false, false},
		{"fe80::1%eth0", false, false},
		{"224.0.0.1", false, false},
		{"255.255.255.255", false, false},
		{"2002:7f00:1::", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.addr, func(t *testing.T) {
			t.Parallel()

			addr := netip.MustParseAddr(tt.addr)
			if got := checkAddress(addr, false) == nil; got != tt.public {
				t.Errorf("default: allowed = %v, want %v", got, tt.public)
			}

			if got := checkAddress(addr, true) == nil; got != tt.private {
				t.Errorf("lan: allowed = %v, want %v", got, tt.private)
			}
		})
	}
}

func TestValidateURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		url  string
		lan  bool
		want error
	}{
		{"https://hooks.example.com/x", false, nil},
		{"http://hooks.example.com/x", false, ErrInvalidURL},
		{"http://receiver.lan/x", true, nil},
		{"https://user:pw@example.com/", false, ErrInvalidURL},
		{"https://example.com/#x", false, ErrInvalidURL},
		{"ftp://example.com", true, ErrInvalidURL},
		{"https://", false, ErrInvalidURL},
		{"https://exa mple.com", false, ErrInvalidURL},
		{"https://192.168.1.4/x", false, ErrBlockedAddress},
		{"https://192.168.1.4/x", true, nil},
		{"https://[::1]:8443/x", true, ErrBlockedAddress},
	}

	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			t.Parallel()

			err := ValidateURL(tt.url, tt.lan)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}

			if err != nil && strings.Contains(err.Error(), "example") {
				t.Fatal("error quotes the url")
			}
		})
	}
}

// localSender may reach the loopback test server; production senders cannot.
func localSender() *Sender {
	return &Sender{
		check: func(netip.Addr, bool) error { return nil },
		now:   func() time.Time { return time.Unix(1700000000, 0) },
	}
}

func codeOf(t *testing.T, err error) SendError {
	t.Helper()

	var failure *SendError
	if !errors.As(err, &failure) {
		t.Fatalf("err = %v, want a SendError", err)
	}

	if strings.Contains(err.Error(), "T0KEN") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("error leaks the url: %v", err)
	}

	return *failure
}

func TestSend_SignedJSON(t *testing.T) {
	t.Parallel()

	var (
		got    *http.Request
		body   []byte
		server = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got = r
			body, _ = io.ReadAll(r.Body)
		}))
	)
	defer server.Close()

	delivery := store.Delivery{EventID: "abc", Event: store.EventClusterUnreachable, CreatedAt: time.Unix(0, 0), Data: store.NotificationData{Cluster: "c1"}}

	err := localSender().Send(t.Context(), store.WebhookTarget{Format: FormatJSON, URL: server.URL + testPath, Secret: testSecret}, delivery)
	if err != nil {
		t.Fatal(err)
	}

	if want := `{"id":"abc","event":"cluster.unreachable","createdAt":"1970-01-01T00:00:00Z","data":{"cluster":"c1"}}`; string(body) != want {
		t.Errorf("body = %s", body)
	}

	if got.Method != http.MethodPost || got.Header.Get("X-PVMSS-Delivery") != "abc" || got.Header.Get("X-PVMSS-Event") != delivery.Event {
		t.Errorf("headers = %v", got.Header)
	}

	if sig := got.Header.Get("X-PVMSS-Signature"); sig != sign(testSecret, 1700000000, body) {
		t.Errorf("signature = %q", sig)
	}
}

// A fixed vector, so the documented signature cannot change by accident.
func TestSign_KnownVector(t *testing.T) {
	t.Parallel()

	// printf '1700000000.{}' | openssl dgst -sha256 -hmac 0123456789abcdef-signing
	const want = "t=1700000000,v1=45c6b06c090b32154330c6e65fd69f015ef2c43e1b377a7b45c93a50a3a55e63"
	if got := sign(testSecret, 1700000000, []byte("{}")); got != want {
		t.Fatalf("sign = %q", got)
	}
}

func TestSend_Statuses(t *testing.T) {
	t.Parallel()

	hits := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++

		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/busy":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/down":
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	for path, want := range map[string]SendError{
		"/redirect": {Code: "http_302"},
		"/busy":     {Code: "http_429", Retry: true},
		"/down":     {Code: "http_502", Retry: true},
		testPath:    {Code: "http_404"},
	} {
		err := localSender().Send(t.Context(), store.WebhookTarget{Format: FormatJSON, URL: server.URL + path}, store.Delivery{})
		if got := codeOf(t, err); got != want {
			t.Errorf("%s: %+v, want %+v", path, got, want)
		}
	}

	if hits != 4 {
		t.Errorf("requests = %d, want 4: a redirect was followed", hits)
	}
}

// The real sender refuses a name that resolves to loopback, even with the LAN
// option: the check runs on the resolved address.
func TestSend_BlocksResolvedLoopback(t *testing.T) {
	t.Parallel()

	hit := false

	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer server.Close()

	target := store.WebhookTarget{Format: FormatJSON, URL: strings.Replace(server.URL, "127.0.0.1", "localhost", 1) + testPath, AllowPrivate: true}

	if got := codeOf(t, NewSender().Send(t.Context(), target, store.Delivery{})); got != (SendError{Code: "blocked_address"}) {
		t.Fatalf("got %+v", got)
	}

	if hit {
		t.Fatal("request reached loopback")
	}
}

func TestSend_NetworkFailures(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.NotFoundHandler())
	untrusted := localSender().Send(t.Context(), store.WebhookTarget{Format: FormatJSON, URL: server.URL + testPath}, store.Delivery{})
	server.Close()

	if got := codeOf(t, untrusted); got != (SendError{Code: "tls_failed", Retry: true}) {
		t.Errorf("untrusted certificate: %+v", got)
	}

	refused := localSender().Send(t.Context(), store.WebhookTarget{Format: FormatJSON, URL: server.URL + testPath}, store.Delivery{})
	if got := codeOf(t, refused); got != (SendError{Code: "connection_failed", Retry: true}) {
		t.Errorf("refused: %+v", got)
	}

	if got := codeOf(t, localSender().Send(t.Context(), store.WebhookTarget{Format: "fax"}, store.Delivery{})); got.Code != "invalid_config" {
		t.Errorf("unknown format: %+v", got)
	}

	expired, cancel := context.WithTimeout(t.Context(), -time.Second)
	defer cancel()

	if got := codeOf(t, localSender().Send(expired, store.WebhookTarget{Format: FormatJSON, URL: server.URL}, store.Delivery{})); got.Code != "timeout" {
		t.Errorf("deadline: %+v", got)
	}
}

func TestRender_ChatFormatsEscapeUserText(t *testing.T) {
	t.Parallel()

	unlimited, five := -1, 5
	delivery := store.Delivery{Event: store.EventQuotaDecided, Data: store.NotificationData{
		User: "alice@pve", VMID: 100, VMName: "web", Status: "approved", CurrentQuota: &five, GrantedQuota: &unlimited,
		Reason: "<!channel> [click](https://evil.test)\nComment: fake", Failure: "cap_reached",
	}}

	tests := map[string]struct{ want, absent []string }{
		FormatSlack:   {[]string{"&lt;!channel&gt;", "*Quota request decided*", "Granted quota: unlimited", "web (100)"}, []string{"<!channel>", "\nComment"}},
		FormatDiscord: {[]string{`\[click\]\(https`, "Quota request decided"}, []string{"[click]("}},
		FormatTeams:   {[]string{"[click](https://evil.test) Comment: fake", "snapshot limit reached"}, nil},
	}

	for format, tt := range tests {
		t.Run(format, func(t *testing.T) {
			t.Parallel()

			body, err := render(format, delivery)
			if err != nil {
				t.Fatal(err)
			}

			// Decode first: JSON escapes <, > and & on its own.
			var decoded any
			if err := json.Unmarshal(body, &decoded); err != nil {
				t.Fatal(err)
			}

			text := strings.Join(texts(decoded), "\x00")
			for _, want := range tt.want {
				if !strings.Contains(text, want) {
					t.Errorf("%q missing from %q", want, text)
				}
			}

			for _, absent := range tt.absent {
				if strings.Contains(text, absent) {
					t.Errorf("%q present in %q", absent, text)
				}
			}
		})
	}

	discord, _ := render(FormatDiscord, delivery)
	if !strings.Contains(string(discord), `"allowed_mentions":{"parse":[]}`) {
		t.Error("discord mentions not disabled")
	}
}

func TestRender_LeaseEvents(t *testing.T) {
	t.Parallel()

	stopped := store.Delivery{Event: store.EventLeaseExpired, Data: store.NotificationData{
		VMID: 100, VMName: "<web>", ExpiresAt: "2030-01-10T12:00:00Z", Action: "stopped", DeletesAt: "2030-01-17T12:00:00Z",
	}}
	deleted := store.Delivery{Event: store.EventLeaseExpired, Data: store.NotificationData{VMID: 100, Action: "deleted"}}
	expiring := store.Delivery{Event: store.EventLeaseExpiring, Data: store.NotificationData{VMID: 100, ExpiresAt: "2030-01-10T12:00:00Z"}}

	tests := map[string]struct {
		delivery store.Delivery
		want     string
	}{
		"stopped":  {stopped, "*VM lease expired*\nVM: &lt;web&gt; (100)\nLease expiry: 2030-01-10T12:00:00Z\nAction: VM stopped\nDeleted after: 2030-01-17T12:00:00Z"},
		"deleted":  {deleted, "*VM lease expired*\nVM: (100)\nAction: VM deleted"},
		"expiring": {expiring, "*VM lease expiring soon*\nVM: (100)\nLease expiry: 2030-01-10T12:00:00Z"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			body, err := render(FormatSlack, tt.delivery)
			if err != nil {
				t.Fatal(err)
			}

			var decoded struct{ Text string }
			if err := json.Unmarshal(body, &decoded); err != nil {
				t.Fatal(err)
			}

			if decoded.Text != tt.want {
				t.Errorf("text = %q, want %q", decoded.Text, tt.want)
			}
		})
	}
}

func texts(node any) []string {
	var out []string

	switch value := node.(type) {
	case string:
		out = append(out, value)
	case []any:
		for _, item := range value {
			out = append(out, texts(item)...)
		}
	case map[string]any:
		for _, item := range value {
			out = append(out, texts(item)...)
		}
	}

	return out
}

type fakeSender struct {
	err  error
	sent []store.Delivery
}

func (f *fakeSender) Send(_ context.Context, _ store.WebhookTarget, d store.Delivery) error {
	f.sent = append(f.sent, d)

	return f.err
}

type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

func newDispatcher(t *testing.T, sender WebhookSender) (Dispatcher, *clock) {
	t.Helper()

	st, err := store.Open(config.Configuration{DBPath: filepath.Join(t.TempDir(), "n.db"), SessionSecret: strings.Repeat("k", 32)})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = st.Close() })

	if _, err := st.SaveWebhook(t.Context(), store.WebhookUpdate{Enabled: true, Format: FormatJSON, URL: "https://hooks.example.test/x", Secret: testSecret, Events: store.NotificationEvents()}); err != nil {
		t.Fatal(err)
	}

	c := &clock{at: time.Now().Add(time.Second)}

	return Dispatcher{Store: st, Sender: sender, Log: slog.New(slog.DiscardHandler), Now: c.now}, c
}

func lastDelivery(t *testing.T, d Dispatcher) store.Delivery {
	t.Helper()

	rows, err := d.Store.RecentDeliveries(t.Context(), 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %v, err = %v", rows, err)
	}

	return rows[0]
}

func TestDispatcher_RetriesThenGivesUp(t *testing.T) {
	t.Parallel()

	sender := &fakeSender{err: &SendError{Code: "http_503", Retry: true}}
	d, c := newDispatcher(t, sender)
	d.Store.EnqueueNotification(t.Context(), store.Notification{Key: "k", Event: store.EventSnapshotFailed})

	for range 10 {
		d.deliverDue(t.Context())

		c.at = c.at.Add(2 * time.Hour)
	}

	if len(sender.sent) != len(retryDelays)+1 {
		t.Fatalf("attempts = %d, want %d", len(sender.sent), len(retryDelays)+1)
	}

	if row := lastDelivery(t, d); row.Status != store.DeliveryFailed || row.Error != "http_503" {
		t.Fatalf("row = %+v", row)
	}
}

func TestDispatcher_PermanentFailureAndSuccess(t *testing.T) {
	t.Parallel()

	sender := &fakeSender{err: &SendError{Code: "blocked_address"}}
	d, _ := newDispatcher(t, sender)
	d.Store.EnqueueNotification(t.Context(), store.Notification{Key: "a", Event: store.EventSnapshotFailed})
	d.deliverDue(t.Context())

	if row := lastDelivery(t, d); row.Status != store.DeliveryFailed || row.Attempts != 1 {
		t.Fatalf("row = %+v", row)
	}

	sender.err = nil

	d.Store.EnqueueNotification(t.Context(), store.Notification{Key: "b", Event: store.EventSnapshotFailed})
	d.deliverDue(t.Context())
	d.deliverDue(t.Context())

	if row := lastDelivery(t, d); row.Status != store.DeliverySent || len(sender.sent) != 2 {
		t.Fatalf("row = %+v, sent = %d", row, len(sender.sent))
	}
}

func TestDispatcher_ClusterOutage(t *testing.T) {
	t.Parallel()

	sender := &fakeSender{}
	d, c := newDispatcher(t, sender)
	fresh := false
	d.Clusters = func() []string { return []string{"c1"} }
	d.Fresh = func(string) bool { return fresh }

	pass := func(before map[string]time.Time) map[string]time.Time {
		down := d.watchClusters(t.Context(), before)
		d.deliverDue(t.Context())

		return down
	}

	down := pass(nil)

	if len(sender.sent) != 0 {
		t.Fatal("reported before the grace period")
	}

	c.at = c.at.Add(outageGrace)

	pass(pass(down))

	// A restart during the outage: the dispatcher forgot, the store did not.
	down = pass(nil)
	c.at = c.at.Add(outageGrace)

	pass(down)

	if len(sender.sent) != 1 {
		t.Fatalf("sent = %d, want 1 per outage", len(sender.sent))
	}

	fresh = true

	if down = pass(down); len(down) != 0 {
		t.Fatalf("down = %v", down)
	}

	fresh = false
	down = pass(down)
	c.at = c.at.Add(outageGrace)

	pass(down)

	if len(sender.sent) != 2 {
		t.Fatalf("sent = %d after a second outage, want 2", len(sender.sent))
	}
}

func TestDispatcher_RunStopsAndMarksInterrupted(t *testing.T) {
	t.Parallel()

	d, _ := newDispatcher(t, &fakeSender{})
	d.Store.EnqueueNotification(t.Context(), store.Notification{Key: "k", Event: store.EventSnapshotFailed})

	if _, ok, err := d.Store.ClaimDelivery(t.Context(), d.Now()); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() { d.Run(ctx); close(done) }()

	deadline := time.Now().Add(5 * time.Second)
	for lastDelivery(t, d).Status == store.DeliverySending && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	<-done

	if row := lastDelivery(t, d); row.Error != "interrupted" {
		t.Fatalf("row = %+v", row)
	}
}
