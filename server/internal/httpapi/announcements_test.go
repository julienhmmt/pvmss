package httpapi_test

import (
	"encoding/json"
	"net/http"
	"pvmss/server/internal/store"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	announcementsPath      = "/api/v1/announcements"
	adminAnnouncementsPath = "/api/v1/admin/announcements"
)

//nolint:paralleltest // serial: shared fake identities
func TestAnnouncements_AdminLifecycle(t *testing.T) {
	handler, st := newAuthHandlerWithStore(t)
	router := maintenanceRouter(t, handler, st)

	user := call(t, router, http.MethodPost, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`, nil).Result().Cookies()
	admin := call(t, router, http.MethodPost, "/api/v1/auth/admin-login", `{"password":"pvmss-local-admin"}`, nil).Result().Cookies()

	if res := call(t, router, http.MethodPost, adminAnnouncementsPath, `{"message":"x","severity":"info"}`, user); res.Code != http.StatusForbidden {
		t.Fatalf("user create = %d", res.Code)
	}

	created := call(t, router, http.MethodPost, adminAnnouncementsPath, `{"message":" Works tonight ","severity":"info","enabled":true}`, admin)

	var row struct {
		ID      int64  `json:"id"`
		Message string `json:"message"`
		Active  bool   `json:"active"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &row); err != nil || created.Code != http.StatusCreated || row.Message != "Works tonight" || !row.Active {
		t.Fatalf("create = %d %s", created.Code, created.Body.String())
	}

	if res := call(t, router, http.MethodGet, "/api/v1/auth/me", "", user); res.Code != http.StatusOK {
		t.Fatalf("a plain banner signed the user out: %d", res.Code)
	}

	path := adminAnnouncementsPath + "/" + strconv.FormatInt(row.ID, 10)

	// Turning the block on signs users out at once and keeps the administrator in.
	if res := call(t, router, http.MethodPut, path, `{"message":"Works now","severity":"critical","enabled":true,"blocksAccess":true}`, admin); res.Code != http.StatusOK {
		t.Fatalf("update = %d %s", res.Code, res.Body.String())
	}

	if res := call(t, router, http.MethodPut, path, `{"message":"Works now","severity":"critical","enabled":false,"blocksAccess":true}`, admin); res.Code != http.StatusOK {
		t.Fatalf("switch off = %d %s", res.Code, res.Body.String())
	}

	if res := call(t, router, http.MethodGet, "/api/v1/auth/me", "", user); res.Code != http.StatusUnauthorized {
		t.Fatalf("user session after the maintenance = %d, want 401", res.Code)
	}

	if res := call(t, router, http.MethodDelete, path, "", admin); res.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", res.Code)
	}

	if res := call(t, router, http.MethodDelete, path, "", admin); res.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d", res.Code)
	}

	assertAnnouncementAudit(t, st)
}

func assertAnnouncementAudit(t *testing.T, st *store.Store) {
	t.Helper()

	entries, err := st.QueryAudit(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	counts := map[string]int{}
	for _, entry := range entries {
		counts[entry.Action]++
	}

	if counts["announcement.created"] != 1 || counts["announcement.updated"] != 2 || counts["announcement.deleted"] != 1 {
		t.Fatalf("audit rows = %v", counts)
	}
}

//nolint:paralleltest // serial: shared fake identities
func TestAnnouncements_Validation(t *testing.T) {
	handler, st := newAuthHandlerWithStore(t)
	router := maintenanceRouter(t, handler, st)
	admin := call(t, router, http.MethodPost, "/api/v1/auth/admin-login", `{"password":"pvmss-local-admin"}`, nil).Result().Cookies()

	for name, body := range map[string]string{
		"empty message":    `{"message":"  ","severity":"info"}`,
		"long message":     `{"message":"` + strings.Repeat("é", 501) + `","severity":"info"}`,
		"unknown severity": `{"message":"x","severity":"loud"}`,
		"end before start": `{"message":"x","severity":"info","startsAt":"2027-01-02T10:00:00Z","endsAt":"2027-01-02T10:00:00Z"}`,
		"bad date":         `{"message":"x","severity":"info","startsAt":"tomorrow"}`,
		"unknown field":    `{"message":"x","severity":"info","color":"red"}`,
	} {
		if res := call(t, router, http.MethodPost, adminAnnouncementsPath, body, admin); res.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", name, res.Code, res.Body.String())
		}
	}

	if res := call(t, router, http.MethodPost, adminAnnouncementsPath, `{"message":"`+strings.Repeat("é", 500)+`","severity":"info"}`, admin); res.Code != http.StatusCreated {
		t.Errorf("500 characters = %d %s", res.Code, res.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake identities
func TestAnnouncements_Visibility(t *testing.T) {
	handler, st := newAuthHandlerWithStore(t)
	router := maintenanceRouter(t, handler, st)
	user := call(t, router, http.MethodPost, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`, nil).Result().Cookies()
	now := time.Now()

	for _, row := range []store.Announcement{
		{Message: "public", Enabled: true, ShowOnLogin: true},
		{Message: "members", Enabled: true},
		{Message: "off", ShowOnLogin: true},
		{Message: "future", Enabled: true, ShowOnLogin: true, StartsAt: now.Add(time.Hour)},
		{Message: "past", Enabled: true, ShowOnLogin: true, EndsAt: now.Add(-time.Hour)},
	} {
		row.Severity = "warning"
		row.UpdatedBy = "secret-author"

		if _, err := st.CreateAnnouncement(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}

	messages := func(cookies []*http.Cookie) string {
		res := call(t, router, http.MethodGet, announcementsPath, "", cookies)

		var body struct {
			Announcements []struct {
				Message string `json:"message"`
			} `json:"announcements"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != http.StatusOK || strings.Contains(res.Body.String(), "secret-author") {
			t.Fatalf("active = %d %s", res.Code, res.Body.String())
		}

		var out []string
		for _, item := range body.Announcements {
			out = append(out, item.Message)
		}

		return strings.Join(out, ",")
	}

	if got := messages(nil); got != "public" {
		t.Errorf("anonymous sees %q", got)
	}

	if got := messages(user); got != "members,public" {
		t.Errorf("user sees %q", got)
	}

	startMaintenance(t, st)

	if res := call(t, router, http.MethodGet, announcementsPath, "", nil); !strings.Contains(res.Body.String(), `"maintenance":{"message":"Upgrading Proxmox","endsAt":null,"overridden":false}`) {
		t.Errorf("maintenance = %s", res.Body.String())
	}
}
