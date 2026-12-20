package cluster

import (
	"errors"
	"net/http"
	"testing"
)

func TestProxmox_EnrollTOTP(t *testing.T) {
	t.Parallel()

	var sent string

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("POST /api2/json/access/ticket", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"ticket":"PVE:bob@pve:x","CSRFPreventionToken":"c"}}`))
		})
		mux.HandleFunc("POST /api2/json/access/tfa/{user}", func(w http.ResponseWriter, r *http.Request) {
			if r.FormValue("type") == "recovery" {
				_, _ = w.Write([]byte(`{"data":{"id":"recovery","recovery":["1a2b-3c4d-5e6f-7a8b"]}}`))
				return
			}

			sent = r.PathValue("user") + "|" + r.FormValue("type") + "|" + r.FormValue("value") + "|" + r.FormValue("totp")
			if r.FormValue("value") != "123456" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}

			_, _ = w.Write([]byte(`{"data":{"id":"totp:1"}}`))
		})
	})
	p := Proxmox{BaseURL: srv.URL}

	if _, err := p.EnrollTOTP(t.Context(), "bob@pve", "secret123", "ABCD", "123456"); err != nil {
		t.Fatal(err)
	}

	want := "bob@pve|totp|123456|" + TOTPURI("bob@pve", "ABCD")
	if sent != want {
		t.Fatalf("sent %q, want %q", sent, want)
	}

	if _, err := p.EnrollTOTP(t.Context(), "bob@pve", "secret123", "ABCD", "000000"); !errors.Is(err, ErrInvalidTOTPCode) {
		t.Fatalf("wrong code: %v", err)
	}
}

func TestProxmox_ResetTOTP_DeletesEveryFactor(t *testing.T) {
	t.Parallel()

	var (
		deleted  []string
		unlocked string
	)

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("POST /api2/json/access/ticket", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"ticket":"PVE:boss@pve:x","CSRFPreventionToken":"c"}}`))
		})
		mux.HandleFunc("GET /api2/json/access/tfa/{user}", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"id":"totp:1","type":"totp"},{"id":"recovery","type":"recovery"}]}`))
		})
		mux.HandleFunc("DELETE /api2/json/access/tfa/{user}/{id}", func(w http.ResponseWriter, r *http.Request) {
			deleted = append(deleted, r.PathValue("id")+":"+r.URL.Query().Get("password"))
			_, _ = w.Write([]byte(`{"data":null}`))
		})
		mux.HandleFunc("PUT /api2/json/access/users/{user}/unlock-tfa", func(w http.ResponseWriter, r *http.Request) {
			// Proxmox forgets the account once its last factor is gone.
			if len(deleted) > 0 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}

			unlocked = r.PathValue("user")
			_, _ = w.Write([]byte(`{"data":false}`))
		})
	})

	if err := (Proxmox{BaseURL: srv.URL}).ResetTOTP(t.Context(), "boss@pve", "rootpass", "", "bob@pve"); err != nil {
		t.Fatal(err)
	}

	if len(deleted) != 2 || deleted[0] != "totp:1:rootpass" || deleted[1] != "recovery:rootpass" || unlocked != "bob@pve" {
		t.Fatalf("deleted %v", deleted)
	}
}
