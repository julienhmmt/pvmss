package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/cluster"
	"testing"
	"time"
)

type unsupportedTFAClient struct{ cluster.Client }

func (unsupportedTFAClient) Authenticate(context.Context, string, string) (cluster.Identity, error) {
	return cluster.Identity{}, cluster.ErrUnsupportedTFA
}

func (unsupportedTFAClient) VerifyTOTP(context.Context, *cluster.TOTPChallengeError, string) (cluster.Identity, error) {
	return cluster.Identity{}, cluster.ErrUnsupportedTFA
}

func TestTOTPFailuresKeepCause(t *testing.T) {
	t.Parallel()

	h := NewAuthWithRegistry(nil, nil, nil, "", slog.Default())
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/login", nil)

	for name, pending := range map[string]pendingLogin{
		"password step": {username: "carol"},
		"code step":     {username: "carol", challenge: &cluster.TOTPChallengeError{}, expires: time.Now().Add(time.Minute)},
	} {
		w := &logWriter{ResponseWriter: httptest.NewRecorder()}
		h.authenticateLogin(w, request, unsupportedTFAClient{}, loginRequest{}, pending, "key")

		if !errors.Is(w.err, cluster.ErrUnsupportedTFA) {
			t.Errorf("%s: logged cause = %v", name, w.err)
		}
	}
}

func TestTOTPDeadline(t *testing.T) {
	t.Parallel()

	var challenges challengeStore

	deadline := time.Now().Add(2 * time.Minute)

	id := challenges.add(pendingLogin{expires: deadline})
	if _, ok := challenges.take(id, deadline); ok {
		t.Fatal("accepted expired challenge")
	}
}
