package httpapi

import (
	"errors"
	"net/http"
)

// errCrossOriginRefused is attached to the access-log line of a refused request.
var errCrossOriginRefused = errors.New("cross-origin request refused")

// newCrossOriginProtection guards the credential-taking POST routes (login,
// admin login, first-admin creation) against cross-site browser posts such as
// a text/plain form auto-submitted from another site. It relies on the
// Sec-Fetch-Site header and falls back to Origin host versus Host. Requests
// carrying neither header (curl, Playwright APIRequest, same-origin tools)
// pass. Behind a reverse proxy, Sec-Fetch-Site is computed by the browser
// against the public origin, so proxied deployments are unaffected; only
// pre-2023 browsers that fall back to the Origin check depend on the proxy
// forwarding the original Host.
func newCrossOriginProtection() *http.CrossOriginProtection {
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		SetError(w, errCrossOriginRefused)
		_ = writeError(w, http.StatusForbidden, errCrossOriginRefused.Error())
	}))

	return protection
}
