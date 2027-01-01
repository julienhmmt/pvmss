package httpapi_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/store"
	"regexp"
	"strings"
	"testing"
)

const setupOwnerBody = `{"username":"owner","password":"correct horse battery"}`

func TestSetupCode_RequiredForAnonymousCreation(t *testing.T) {
	t.Parallel()

	st := newSetupStore(t)
	handler := httpapi.NewSetup(st, false, io.Discard, slog.Default())

	for name, body := range map[string]string{
		"missing": setupOwnerBody,
		"empty":   withSetupCode(setupOwnerBody, ""),
		"wrong":   withSetupCode(setupOwnerBody, "AAAA-AAAA-AAAA"),
	} {
		code, decoded := postSetupAdmin(handler, body)
		if code != http.StatusForbidden || decoded["code"] != "invalid_setup_code" {
			t.Fatalf("%s: status = %d code = %q, want 403 invalid_setup_code", name, code, decoded["code"])
		}
	}

	if count, err := st.CountLocalAccounts(t.Context()); err != nil || count != 0 {
		t.Fatalf("accounts = %d (%v), want none", count, err)
	}
}

func TestSetupCode_IgnoresCaseSpacesAndDashes(t *testing.T) {
	t.Parallel()

	handler := httpapi.NewSetup(newSetupStore(t), false, io.Discard, slog.Default())
	typed := " " + strings.ToLower(strings.ReplaceAll(handler.CodeForTest(), "-", " ")) + " "

	if code, body := postSetupAdmin(handler, withSetupCode(setupOwnerBody, typed)); code != http.StatusCreated {
		t.Fatalf("status = %d body = %v, want 201", code, body)
	}
}

func TestSetupCode_PrintedOnce(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	handler := httpapi.NewSetup(newSetupStore(t), false, &out, slog.Default())
	for range 2 {
		if err := handler.AnnounceCode(t.Context()); err != nil {
			t.Fatalf("AnnounceCode: %v", err)
		}
	}

	codes := regexp.MustCompile(`[A-Z2-7]{4}(-[A-Z2-7]{4}){2}`).FindAllString(out.String(), -1)
	if len(codes) != 1 || codes[0] != handler.CodeForTest() {
		t.Fatalf("printed codes = %v, want the setup code once", codes)
	}
}

func TestSetupCode_NotPrintedWhenSomebodyCanSignIn(t *testing.T) {
	t.Parallel()

	withCluster := newSetupStore(t)
	if err := withCluster.CreateCluster(t.Context(), store.ClusterRow{Name: "code-cluster", URL: "https://setup-code.test:8006", TokenID: "code@pve!t", TokenSecret: "s"}); err != nil {
		t.Fatalf("CreateCluster: %v", err)
	}

	for name, setup := range map[string]struct {
		st           *store.Store
		hasBootstrap bool
	}{
		"bootstrap hash":     {newSetupStore(t), true},
		"cluster registered": {withCluster, false},
	} {
		var out bytes.Buffer
		if err := httpapi.NewSetup(setup.st, setup.hasBootstrap, &out, slog.Default()).AnnounceCode(t.Context()); err != nil {
			t.Fatalf("%s: AnnounceCode: %v", name, err)
		}

		if out.Len() != 0 {
			t.Fatalf("%s: printed %q, want nothing", name, out.String())
		}
	}
}
