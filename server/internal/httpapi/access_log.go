package httpapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"pvmss/server/internal/logctx"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	routeHealth    = "/health"
	routeSPA       = "/"
	routeUnmatched = "unmatched"
	routeMe        = "/api/v1/auth/me"
)

// logWriter records what the access log needs (status, bytes, attached error,
// hijack) while staying transparent: Flush and Hijack are forwarded and
// Unwrap lets http.ResponseController reach the real writer.
type logWriter struct {
	http.ResponseWriter
	status   int
	bytes    int
	err      error
	hijacked bool
	onHijack func()
}

func (w *logWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}

	w.ResponseWriter.WriteHeader(code)
}

func (w *logWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}

	n, err := w.ResponseWriter.Write(p)
	w.bytes += n

	return n, err
}

func (w *logWriter) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func (w *logWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.hijacked = true
		w.status = http.StatusSwitchingProtocols

		w.onHijack()
	}

	return conn, rw, err
}

func (w *logWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// SetError attaches the cause of a failed response to the access-log wrapper
// without logging it; the access-log line carries it as "error". Handlers call
// it instead of logging an error they also turn into a response. It is a no-op
// when w is not (or does not wrap) the access-log writer.
func SetError(w http.ResponseWriter, err error) {
	if lw := accessLogWriter(w); lw != nil {
		lw.err = err
	}
}

// accessLogWriter finds the access-log writer under w, or nil without one.
func accessLogWriter(w http.ResponseWriter) *logWriter {
	for w != nil {
		if lw, ok := w.(*logWriter); ok {
			return lw
		}

		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil
		}

		w = u.Unwrap()
	}

	return nil
}

// accessLevel maps a finished request to its log level. Health and the SPA
// shell are capped at Debug: they are noise, not application activity.
func accessLevel(method, route string, status int) slog.Level {
	if route == routeHealth || route == routeSPA {
		return slog.LevelDebug
	}

	switch {
	case status >= http.StatusInternalServerError:
		return slog.LevelError
	case status == http.StatusUnauthorized && route == routeMe:
		return slog.LevelDebug
	case status >= http.StatusBadRequest:
		return slog.LevelWarn
	case method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions:
		if status == http.StatusSwitchingProtocols {
			return slog.LevelInfo
		}

		return slog.LevelDebug
	default:
		return slog.LevelInfo
	}
}

// routeOf returns the mux pattern without its method prefix, never the URL.
func routeOf(r *http.Request) string {
	if r.Pattern == "" {
		return routeUnmatched
	}

	if _, path, ok := strings.Cut(r.Pattern, " "); ok {
		return path
	}

	return r.Pattern
}

// accessLogAttrs builds the attribute list for one access-log line. Route
// path values stand in for the cluster/vmid attrs handlers no longer repeat
// on their own error logs.
func accessLogAttrs(r *http.Request, lw *logWriter, route string, start time.Time) []slog.Attr {
	attrs := []slog.Attr{
		slog.String("method", r.Method),
		slog.String("route", route),
		slog.Int("status", lw.status),
		slog.Int("bytes", lw.bytes),
		slog.Int64("durationMs", time.Since(start).Milliseconds()),
	}

	if c := r.PathValue("cluster"); c != "" {
		attrs = append(attrs, slog.String("cluster", c))
	}

	if v, err := strconv.Atoi(r.PathValue("vmid")); err == nil {
		attrs = append(attrs, slog.Int("vmid", v))
	}

	if lw.err != nil {
		attrs = append(attrs, slog.Any("error", lw.err))
	}

	return attrs
}

// withAccessLog writes one line per request (two for a hijacked WebSocket:
// upgrade and close). Place it inside withRequestID so the line carries
// requestId and, once auth resolves, user.
func withAccessLog(trustedProxyHops int, next http.Handler) http.Handler {
	var proxyWarning sync.Once

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// Behind an unconfigured proxy every client shares the proxy's IP, so
		// the per-IP login limits would throttle everyone as one client.
		if trustedProxyHops == 0 && r.Header.Get("X-Forwarded-For") != "" {
			proxyWarning.Do(func() {
				logctx.From(r.Context()).WarnContext(r.Context(), "forwarded request with no trusted proxy configured", "component", "httpapi", "hint", "set PVMSS_TRUSTED_PROXY_HOPS")
			})
		}

		// Put clientIp on the request logger so every later line (handler,
		// audit mirror, access log) carries it without repeating the lookup.
		logctx.AddAttrs(r.Context(), slog.String("clientIp", clientIP(r, trustedProxyHops)))

		emit := func(msg string, lw *logWriter) {
			route := routeOf(r)
			attrs := accessLogAttrs(r, lw, route, start)

			level := accessLevel(r.Method, route, lw.status)
			if errors.Is(lw.err, errMaintenance) {
				level = slog.LevelDebug
			}

			// The client left (page change, closed tab): the status reached
			// nobody and nothing is broken, so it is a diagnostic only.
			if errors.Is(r.Context().Err(), context.Canceled) {
				level = slog.LevelDebug

				attrs = append(attrs, slog.String("result", "canceled"))
			}

			logctx.From(r.Context()).LogAttrs(r.Context(), level, msg, attrs...) //nolint:sloglint // msg is one of two fixed access-log messages
		}

		lw := &logWriter{ResponseWriter: w}
		lw.onHijack = func() { emit("websocket upgraded", lw) }

		next.ServeHTTP(lw, r)

		if lw.status == 0 {
			lw.status = http.StatusOK
		}

		if lw.hijacked {
			emit("websocket closed", lw)
			return
		}

		emit("http request", lw)
	})
}

// SetErrorMsg is SetError with the handler's failure message kept as context:
// the access-log "error" reads "msg: cause".
func SetErrorMsg(w http.ResponseWriter, msg string, err error) {
	SetError(w, fmt.Errorf("%s: %w", msg, err))
}
