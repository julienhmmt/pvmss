package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/store"
	"strings"
	"testing"
)

// An administrator's change is audited under their name and the address the
// trusted proxy reported, whichever handler made it.
func TestAdminAudit_ActorAndForwardedClientIP(t *testing.T) {
	t.Parallel()

	authHandler, accounts, st := newAccountsFixture(t, 5)
	authHandler.SetTrustedProxyHops(1)

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/admin/accounts", strings.NewReader(`{"username":"albert","password":"s3cret-passphrase"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Forwarded-For", "198.51.100.7, 203.0.113.9")
	request.AddCookie(ownerCookie(t, authHandler))

	response := httptest.NewRecorder()
	accounts.ServeCreate(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}

	page, err := st.ListAuditLog(t.Context(), store.AuditFilter{Action: "admin.accounts.create", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListAuditLog: %v", err)
	}

	if len(page.Items) != 1 {
		t.Fatalf("entries = %d, want 1", len(page.Items))
	}

	entry := page.Items[0]
	if entry.Actor == "" || entry.IPAddress.String != "203.0.113.9" || entry.TargetType.String != "local_account" || entry.TargetID.String != "albert" {
		t.Errorf("entry = %+v, want the signed-in actor, the forwarded address and the account as target", entry)
	}

	if !strings.HasPrefix(entry.Detail.String, `{"changes":[{`) || !strings.Contains(entry.Detail.String, `"summary":"local admin account created"`) {
		t.Errorf("detail = %s", entry.Detail.String)
	}
}
