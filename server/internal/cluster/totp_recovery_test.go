package cluster

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"testing"
)

func TestTFAResponse(t *testing.T) {
	t.Parallel()

	for code, want := range map[string]string{
		"012345":              "totp:012345",
		"1a2b-3c4d-5e6f-7a8b": "recovery:1a2b-3c4d-5e6f-7a8b",
	} {
		if got := tfaResponse(code); got != want {
			t.Errorf("tfaResponse(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestOffersCode(t *testing.T) {
	t.Parallel()

	for payload, want := range map[string]bool{
		`{"totp":true}`:     true,
		`{"recovery":[0]}`:  true,
		`{"recovery":[]}`:   false,
		`{"webauthn":true}`: false,
	} {
		if got := offersCode("PVE:!tfa!" + url.QueryEscape(payload) + ":sig"); got != want {
			t.Errorf("offersCode(%s) = %v", payload, got)
		}
	}
}

func TestProxmox_GenerateRecoveryKeys_ReplacesTheOldSet(t *testing.T) {
	t.Parallel()

	var calls []string

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("POST /api2/json/access/ticket", func(w http.ResponseWriter, r *http.Request) {
			if r.FormValue("tfa-challenge") == "" {
				_, _ = w.Write([]byte(`{"data":{"NeedTFA":1,"ticket":"PVE:!tfa!%7B%22totp%22%3Atrue%7D:sig","CSRFPreventionToken":"c"}}`))
				return
			}

			calls = append(calls, r.FormValue("password"))
			_, _ = w.Write([]byte(`{"data":{"ticket":"PVE:bob@pve:x","CSRFPreventionToken":"c"}}`))
		})
		mux.HandleFunc("GET /api2/json/access/tfa/{user}", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"id":"totp:1","type":"totp"},{"id":"recovery","type":"recovery"}]}`))
		})
		mux.HandleFunc("DELETE /api2/json/access/tfa/{user}/{id}", func(w http.ResponseWriter, r *http.Request) {
			calls = append(calls, "delete "+r.PathValue("id"))
			_, _ = w.Write([]byte(`{"data":null}`))
		})
		mux.HandleFunc("POST /api2/json/access/tfa/{user}", func(w http.ResponseWriter, r *http.Request) {
			calls = append(calls, "add "+r.FormValue("type"))
			_, _ = w.Write([]byte(`{"data":{"id":"recovery","recovery":["1a2b-3c4d-5e6f-7a8b"]}}`))
		})
	})
	p := Proxmox{BaseURL: srv.URL}

	if _, err := p.GenerateRecoveryKeys(t.Context(), "bob@pve", "secret123", ""); !errors.Is(err, ErrTOTPCodeRequired) {
		t.Fatalf("without a code: %v", err)
	}

	keys, err := p.GenerateRecoveryKeys(t.Context(), "bob@pve", "secret123", "123456")
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(keys, []string{"1a2b-3c4d-5e6f-7a8b"}) {
		t.Fatalf("keys %v", keys)
	}

	if want := []string{"totp:123456", "delete recovery", "add recovery"}; !slices.Equal(calls, want) {
		t.Fatalf("calls %v, want %v", calls, want)
	}
}

func TestFake_RecoveryKeyWorksOnce(t *testing.T) {
	t.Parallel()

	fake := NewFake("")
	ctx := t.Context()

	keys, err := fake.EnrollTOTP(ctx, "alice@pve", "pvmss-alice", "", "123456")
	if err != nil || len(keys) != 10 {
		t.Fatalf("enroll: %d keys, %v", len(keys), err)
	}

	challenge := &TOTPChallengeError{Username: "alice@pve"}
	if _, err := fake.VerifyTOTP(ctx, challenge, keys[0]); err != nil {
		t.Fatal(err)
	}

	if _, err := fake.VerifyTOTP(ctx, challenge, keys[0]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reused key: %v", err)
	}
}

func TestProxmox_GenerateRecoveryKeys_NeedsAFactor(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("POST /api2/json/access/ticket", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"ticket":"PVE:bob@pve:x","CSRFPreventionToken":"c"}}`))
		})
		mux.HandleFunc("GET /api2/json/access/tfa/{user}", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[]}`))
		})
	})

	if _, err := (Proxmox{BaseURL: srv.URL}).GenerateRecoveryKeys(t.Context(), "bob@pve", "secret123", "123456"); !errors.Is(err, ErrNoTOTP) {
		t.Fatalf("got %v", err)
	}
}
