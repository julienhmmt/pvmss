package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var errClientGone = errors.New("client gone")

type failingWriter struct{ *httptest.ResponseRecorder }

func (failingWriter) Write([]byte) (int, error) { return 0, errClientGone }

func TestWriteAPIError(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	writeAPIError(rec, http.StatusConflict, "taken", "name is taken")

	if rec.Code != http.StatusConflict || rec.Header().Get("Content-Type") != contentTypeJSON {
		t.Fatalf("status = %d, content type = %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	if got := rec.Body.String(); got != `{"code":"taken","message":"name is taken"}` {
		t.Fatalf("body = %s", got)
	}
}

// A value that cannot be encoded must not reach the client as a success.
func TestWriteJSON_UnencodableValueIsA500(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	lw := &logWriter{ResponseWriter: rec}
	writeJSON(lw, http.StatusOK, func() {})

	if rec.Code != http.StatusInternalServerError || rec.Body.String() != `{"code":"internal_error","message":"internal server error"}` {
		t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
	}

	if lw.err == nil {
		t.Fatal("the cause is missing from the access log")
	}
}

func TestWriteInternalError_KeepsTheCauseOutOfTheBody(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	lw := &logWriter{ResponseWriter: rec}
	writeInternalError(lw, "read pools", errClientGone)

	if strings.Contains(rec.Body.String(), "gone") {
		t.Fatalf("body leaks the cause: %s", rec.Body.String())
	}

	if !errors.Is(lw.err, errClientGone) {
		t.Fatalf("access log error = %v", lw.err)
	}
}

// A failed write is logged, but never hides why the request itself failed.
func TestWriteJSON_FailedWrite(t *testing.T) {
	t.Parallel()

	lw := &logWriter{ResponseWriter: failingWriter{httptest.NewRecorder()}}
	writeJSON(lw, http.StatusOK, "x")

	if !errors.Is(lw.err, errClientGone) {
		t.Fatalf("access log error = %v, want the write failure", lw.err)
	}

	cause := errors.New("database locked")
	lw = &logWriter{ResponseWriter: failingWriter{httptest.NewRecorder()}}
	writeInternalError(lw, "read pools", cause)

	if !errors.Is(lw.err, cause) {
		t.Fatalf("access log error = %v, want the original cause", lw.err)
	}
}
