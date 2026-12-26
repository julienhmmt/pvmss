package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/store"
	"testing"
)

type totpRealmClient struct{ *clustertest.Cluster }

func (totpRealmClient) Authenticate(context.Context, string, string) (cluster.Identity, error) {
	return cluster.Identity{}, &cluster.TOTPChallengeError{Username: "sam@corp"}
}

func (totpRealmClient) VerifyTOTP(context.Context, *cluster.TOTPChallengeError, string) (cluster.Identity, error) {
	return cluster.Identity{Username: "sam@corp", Pool: poolOK}, nil
}

func switchCorpOffAndOn(t *testing.T, st *store.Store) {
	t.Helper()

	for _, enabled := range []bool{false, true} {
		if _, err := st.SetRealmEnabled(t.Context(), auditTestCluster, "corp", enabled); err != nil {
			t.Fatal(err)
		}
	}
}

func newTOTPRealmHandler(t *testing.T) (*httpapi.Auth, *store.Store) {
	t.Helper()

	_, st := newAuthHandlerWithStore(t)
	openRealms(t, st, auditTestCluster, "corp")

	if err := st.RegisterSSOPool(t.Context(), auditTestCluster, poolOK, "sam@corp"); err != nil {
		t.Fatal(err)
	}

	sessions, err := auth.NewSessionManager(st, testSessionSecret, false)
	if err != nil {
		t.Fatal(err)
	}

	return httpapi.NewAuthWithRegistry(singleClientProvider(totpRealmClient{clustertest.For(t)}), st, sessions, "", slog.Default()), st
}

func startTOTP(t *testing.T, handler *httpapi.Auth) string {
	t.Helper()

	response := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"sam@corp","password":"secret"}`)

	var body struct{ ChallengeID string }
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.ChallengeID == "" {
		t.Fatalf("no challenge: %d %s", response.Code, response.Body.String())
	}

	return body.ChallengeID
}

func finishTOTP(handler *httpapi.Auth, challenge string) *httptest.ResponseRecorder {
	return serveJSON(handler.Login, "/api/v1/auth/login", `{"challengeId":"`+challenge+`","code":"123456"}`)
}

func TestTOTPLoginWorksAfterRealmWasSwitched(t *testing.T) {
	t.Parallel()

	handler, st := newTOTPRealmHandler(t)
	switchCorpOffAndOn(t, st)

	if response := finishTOTP(handler, startTOTP(t, handler)); response.Code != http.StatusOK {
		t.Fatalf("totp login = %d: %s", response.Code, response.Body.String())
	}
}

func TestTOTPChallengeGoesStaleWhenRealmSwitches(t *testing.T) {
	t.Parallel()

	handler, st := newTOTPRealmHandler(t)
	challenge := startTOTP(t, handler)
	switchCorpOffAndOn(t, st)

	response := finishTOTP(handler, challenge)
	if response.Code != http.StatusUnauthorized || findCookie(response, auth.SessionCookieName) != nil {
		t.Fatalf("stale challenge = %d: %s", response.Code, response.Body.String())
	}
}
