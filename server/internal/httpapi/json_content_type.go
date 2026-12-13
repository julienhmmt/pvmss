package httpapi

import (
	"errors"
	"mime"
	"net/http"
)

// errUnsupportedMediaType is attached to the access-log line of a refused request.
var errUnsupportedMediaType = errors.New("content type must be application/json")

const jsonMediaType = "application/json"

// requireJSONContentType guards the credential-taking POST routes (login,
// admin login, first-admin creation). A cross-site page cannot send
// application/json without a CORS preflight, which PVMSS never grants, so
// form and text/plain posts are refused without relying on Sec-Fetch-Site or
// Origin, which reverse proxies that rewrite Host can break.
func requireJSONContentType(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isJSONContentType(r.Header.Get("Content-Type")) {
			SetError(w, errUnsupportedMediaType)
			_ = writeError(w, http.StatusUnsupportedMediaType, errUnsupportedMediaType.Error())

			return
		}

		next.ServeHTTP(w, r)
	})
}

// isJSONContentType accepts application/json with optional parameters such as
// charset. mime.ParseMediaType lowercases the media type.
func isJSONContentType(value string) bool {
	mediaType, _, err := mime.ParseMediaType(value)

	return err == nil && mediaType == jsonMediaType
}
