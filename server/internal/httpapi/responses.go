package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
)

const contentTypeJSON = "application/json"

// writeJSON answers with value as JSON. A value that cannot be encoded
// becomes a 500 and its cause goes to the access log.
func writeJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		SetErrorMsg(w, "failed to marshal response", err)

		status = http.StatusInternalServerError
		body = []byte(`{"code":"internal_error","message":"` + msgInternalServerError + `"}`)
	}

	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(status)

	if _, err := w.Write(body); err != nil {
		setWriteError(w, err)
	}
}

// writeAPIError answers with the {code, message} envelope the web app reads.
func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, clusterErrorEnvelope{Code: code, Message: message})
}

// writeInternalError answers a generic 500. message and err only reach the
// access log.
func writeInternalError(w http.ResponseWriter, message string, err error) {
	SetErrorMsg(w, message, err)
	writeAPIError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
}

// writeDetail answers with the {detail} shape of /health and the public docs.
func writeDetail(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, errorResponse{Detail: detail})
}

// setWriteError records a failed response write, usually a client that left.
// It never replaces the cause of the response itself.
func setWriteError(w http.ResponseWriter, err error) {
	if lw := accessLogWriter(w); lw != nil && lw.err == nil {
		lw.err = fmt.Errorf("write response: %w", err)
	}
}
