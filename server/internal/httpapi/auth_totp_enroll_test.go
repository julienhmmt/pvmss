package httpapi_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"strings"
	"testing"
)

//nolint:paralleltest // serial: shared fake identities
func TestEnrollTOTPThenSignIn(t *testing.T) {
	clustertest.New(t)

	sessions, err := auth.NewSessionManager(newSessionRepository(), testSessionSecret, false)
	if err != nil {
		t.Fatal(err)
	}

	_, st := newAuthHandlerWithStore(t)
	h := httpapi.NewAuthWithRegistry(singleClientProvider(clustertest.For(t)), st, sessions, "", slog.Default())

	const secret = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

	code := clustertest.TOTPCode(t, secret)

	const login = `{"username":"alice","password":"pvmss-alice"}`

	enroll := `{"username":"alice","password":"pvmss-alice","secret":"` + secret + `","code":"` + code + `"}`

	expect := func(handler http.HandlerFunc, body string, status int, code string) {
		t.Helper()

		res := serveJSON(handler, "/api/v1/auth/totp/enroll", body)
		if res.Code != status || !strings.Contains(res.Body.String(), code) {
			t.Fatalf("got %d %s, want %d %s", res.Code, res.Body.String(), status, code)
		}
	}

	expect(h.EnrollTOTP, enroll, http.StatusForbidden, "forbidden")

	if err := st.SetClusterTOTP(t.Context(), auditTestCluster, true); err != nil {
		t.Fatal(err)
	}

	expect(h.Login, login, http.StatusUnauthorized, "totp_required")
	expect(h.EnrollTOTP, strings.Replace(enroll, "pvmss-alice", "wrong-password", 1), http.StatusUnauthorized, "invalid_credentials")
	expect(h.EnrollTOTP, strings.Replace(enroll, "ABCDEF", "abcdef", 1), http.StatusBadRequest, "invalid_request")
	expect(h.EnrollTOTP, enroll, http.StatusOK, "recoveryKeys")
	expect(h.EnrollTOTP, enroll, http.StatusConflict, "totp_already_enabled")
	expect(h.Login, login, http.StatusAccepted, "challengeId")

	var challenge struct {
		ChallengeID string `json:"challengeId"`
	}
	if err := json.Unmarshal(serveJSON(h.Login, "/api/v1/auth/login", login).Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}

	signedIn := serveJSON(h.Login, "/api/v1/auth/login", `{"challengeId":"`+challenge.ChallengeID+`","code":"`+code+`"}`)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/auth/totp", nil)
	request.AddCookie(signedIn.Result().Cookies()[0])

	status := httptest.NewRecorder()
	h.OwnTOTPStatus(status, request)

	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"enabled":true`) {
		t.Fatalf("status = %d %s", status.Code, status.Body.String())
	}

	regenerate := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/totp/recovery", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(signedIn.Result().Cookies()[0])

		res := httptest.NewRecorder()
		h.GenerateRecoveryKeys(res, req)

		return res
	}

	if res := regenerate(`{"password":"pvmss-alice","code":"000000"}`); res.Code != http.StatusUnauthorized {
		t.Fatalf("wrong code = %d %s", res.Code, res.Body.String())
	}

	var added struct {
		RecoveryKeys []string `json:"recoveryKeys"`
	}
	if err := json.Unmarshal(regenerate(`{"password":"pvmss-alice","code":"`+code+`"}`).Body.Bytes(), &added); err != nil || len(added.RecoveryKeys) != 10 {
		t.Fatalf("keys = %v %v", added.RecoveryKeys, err)
	}

	if err := json.Unmarshal(serveJSON(h.Login, "/api/v1/auth/login", login).Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}

	res := serveJSON(h.Login, "/api/v1/auth/login", `{"challengeId":"`+challenge.ChallengeID+`","code":"`+added.RecoveryKeys[0]+`"}`)
	if res.Code != http.StatusOK {
		t.Fatalf("recovery sign-in = %d %s", res.Code, res.Body.String())
	}
}
