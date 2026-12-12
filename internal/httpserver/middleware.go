package httpserver

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strings"
	"time"
)

type ctxKey int

const (
	clientIPKey ctxKey = iota
	httpsKey
)

// ClientIP returns the client address that the trusted proxy middleware stored
// in the request context. It returns the zero Addr outside that middleware.
func ClientIP(r *http.Request) netip.Addr {
	ip, _ := r.Context().Value(clientIPKey).(netip.Addr)
	return ip
}

// IsHTTPS reports whether the client reached the server over https, either
// directly or through a trusted proxy that said so.
func IsHTTPS(r *http.Request) bool {
	if v, ok := r.Context().Value(httpsKey).(bool); ok {
		return v
	}
	return r.TLS != nil
}

func isTrusted(proxies []netip.Prefix, ip netip.Addr) bool {
	for _, p := range proxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func peerAddr(remoteAddr string) netip.Addr {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return ip.WithZone("").Unmap()
}

// forwardedClient walks X-Forwarded-For from the right and returns the first
// address that is not a trusted proxy. It returns the zero Addr when the header
// is missing or malformed, or when every address is a trusted proxy.
func forwardedClient(proxies []netip.Prefix, values []string) netip.Addr {
	if len(values) == 0 {
		return netip.Addr{}
	}
	parts := strings.Split(strings.Join(values, ","), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
		if err != nil {
			return netip.Addr{}
		}
		ip = ip.WithZone("").Unmap()
		if !isTrusted(proxies, ip) {
			return ip
		}
	}
	return netip.Addr{}
}

// withProxies stores the client address and scheme in the request context.
// It honors X-Forwarded-For and X-Forwarded-Proto only from a trusted peer.
func withProxies(proxies []netip.Prefix, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer := peerAddr(r.RemoteAddr)
		client := peer
		https := r.TLS != nil
		if peer.IsValid() && isTrusted(proxies, peer) {
			if ip := forwardedClient(proxies, r.Header.Values("X-Forwarded-For")); ip.IsValid() {
				client = ip
			}
			switch r.Header.Get("X-Forwarded-Proto") {
			case "https":
				https = true
			case "http":
				https = false
			}
		}
		ctx := context.WithValue(r.Context(), clientIPKey, client)
		ctx = context.WithValue(ctx, httpsKey, https)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// statusWriter records the final status for the request log. It passes Flush
// and ReadFrom through, and Unwrap lets http.ResponseController reach the rest
// of the underlying writer.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	// A 1xx other than 101 is informational: the final status comes later.
	if w.status == 0 && (code >= 200 || code == http.StatusSwitchingProtocols) {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Flush sends buffered data. Flushing before any write sends a 200.
func (w *statusWriter) Flush() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// ReadFrom lets io.Copy use the underlying writer's ReadFrom (sendfile on a
// plain connection). io.Copy falls back to a buffer when it has none.
func (w *statusWriter) ReadFrom(r io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return io.Copy(w.ResponseWriter, r)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// withRequestLog writes one line per request. It never logs the query string,
// headers, or body. Health probes log at Debug.
func withRequestLog(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		panicked := true
		// A panic skips the code after next.ServeHTTP. This deferred call still
		// writes the request line, with status 500 because the recover
		// middleware outside this one answers 500, and the panic goes on up.
		defer func() {
			status := sw.status
			if panicked {
				status = http.StatusInternalServerError
			} else if status == 0 {
				status = http.StatusOK
			}
			level := slog.LevelInfo
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				level = slog.LevelDebug
			}
			logger.LogAttrs(r.Context(), level, "request",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", status),
				slog.Int64("duration_ms", time.Since(start).Milliseconds()),
				slog.String("client_ip", ClientIP(r).String()),
			)
		}()
		next.ServeHTTP(sw, r)
		panicked = false
	})
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		if IsHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// withRecover turns a handler panic into a 500 with a fixed body. The panic
// value goes to the log only.
func withRecover(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			logger.LogAttrs(r.Context(), slog.LevelError, "panic",
				slog.String("path", r.URL.Path),
				slog.Any("panic", rec),
				slog.String("stack", string(debug.Stack())),
			)
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}
