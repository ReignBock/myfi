package httpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ReignBock/myfi/internal/config"
	"github.com/ReignBock/myfi/internal/httpserver"
	"github.com/ReignBock/myfi/internal/testdb"
)

func newHandler(t *testing.T, proxies []string, logBuf *bytes.Buffer, mod func(*httpserver.Deps)) http.Handler {
	t.Helper()
	var prefixes []netip.Prefix
	for _, p := range proxies {
		prefixes = append(prefixes, netip.MustParsePrefix(p))
	}
	if logBuf == nil {
		logBuf = &bytes.Buffer{}
	}
	d := httpserver.Deps{
		Config: config.Config{TrustedProxies: prefixes},
		Logger: slog.New(slog.NewJSONHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	if mod != nil {
		mod(&d)
	}
	return httpserver.New(d)
}

func do(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthz(t *testing.T) {
	h := newHandler(t, nil, nil, nil)
	rec := do(h, newReq("GET", "/healthz", nil))
	if rec.Code != 200 || rec.Body.String() != "ok" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

func TestReadyzOK(t *testing.T) {
	pool := testdb.New(t)
	h := newHandler(t, nil, nil, func(d *httpserver.Deps) { d.DB = pool })
	rec := do(h, newReq("GET", "/readyz", nil))
	if rec.Code != 200 || rec.Body.String() != "ok" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

func TestReadyzDatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	pool.Close()
	h := newHandler(t, nil, nil, func(d *httpserver.Deps) { d.DB = pool })
	rec := do(h, newReq("GET", "/readyz", nil))
	if rec.Code != 503 || rec.Body.String() != "database unavailable" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

// clientIPHandler returns a handler whose API route echoes ClientIP and IsHTTPS.
func clientIPHandler(t *testing.T, proxies []string) http.Handler {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(httpserver.ClientIP(r).String())) //nolint:gosec // test echo of a parsed IP, not user markup
		if httpserver.IsHTTPS(r) {
			_, _ = w.Write([]byte(" https"))
		}
	})
	return newHandler(t, proxies, nil, func(d *httpserver.Deps) { d.API = api })
}

func fromPeer(peer, xff string) *http.Request {
	req := newReq("GET", "/api/x", nil)
	req.RemoteAddr = peer
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	return req
}

func TestForwardedForIgnoredFromUntrusted(t *testing.T) {
	h := clientIPHandler(t, []string{"10.0.0.0/8"})
	rec := do(h, fromPeer("203.0.113.9:4000", "198.51.100.1"))
	if got := rec.Body.String(); got != "203.0.113.9" {
		t.Fatalf("client = %q", got)
	}
}

func TestForwardedForHonoredFromTrusted(t *testing.T) {
	h := clientIPHandler(t, []string{"10.0.0.0/8"})
	rec := do(h, fromPeer("10.1.2.3:4000", "198.51.100.1"))
	if got := rec.Body.String(); got != "198.51.100.1" {
		t.Fatalf("client = %q", got)
	}
}

func TestForwardedForTrustedChain(t *testing.T) {
	h := clientIPHandler(t, []string{"10.0.0.0/8"})
	// The leftmost entry is client-supplied spoofing; the right-most untrusted wins.
	rec := do(h, fromPeer("10.1.2.3:4000", "1.2.3.4, 198.51.100.1, 10.9.9.9"))
	if got := rec.Body.String(); got != "198.51.100.1" {
		t.Fatalf("client = %q", got)
	}
	rec = do(h, fromPeer("10.1.2.3:4000", "10.5.5.5, 10.9.9.9"))
	if got := rec.Body.String(); got != "10.1.2.3" {
		t.Fatalf("all trusted: client = %q", got)
	}
	rec = do(h, fromPeer("10.1.2.3:4000", "not-an-ip"))
	if got := rec.Body.String(); got != "10.1.2.3" {
		t.Fatalf("malformed: client = %q", got)
	}
}

func TestForwardedForMappedIPv4Peer(t *testing.T) {
	h := clientIPHandler(t, []string{"10.0.0.0/8"})
	rec := do(h, fromPeer("[::ffff:10.1.2.3]:4000", "198.51.100.1"))
	if got := rec.Body.String(); got != "198.51.100.1" {
		t.Fatalf("client = %q", got)
	}
}

func TestForwardedProto(t *testing.T) {
	h := clientIPHandler(t, []string{"10.0.0.0/8"})
	req := fromPeer("10.1.2.3:4000", "")
	req.Header.Set("X-Forwarded-Proto", "https")
	if got := do(h, req).Body.String(); !strings.HasSuffix(got, " https") {
		t.Fatalf("trusted peer: %q", got)
	}
	req = fromPeer("203.0.113.9:4000", "")
	req.Header.Set("X-Forwarded-Proto", "https")
	if got := do(h, req).Body.String(); strings.HasSuffix(got, " https") {
		t.Fatalf("untrusted peer honored: %q", got)
	}
	req = fromPeer("10.1.2.3:4000", "")
	req.Header.Set("X-Forwarded-Proto", "gopher")
	if got := do(h, req).Body.String(); strings.HasSuffix(got, " https") {
		t.Fatalf("bad value honored: %q", got)
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newHandler(t, []string{"10.0.0.0/8"}, nil, nil)
	rec := do(h, newReq("GET", "/healthz", nil))
	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "same-origin",
		"X-Frame-Options":        "DENY",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if got := rec.Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("HSTS over http = %q", got)
	}
	req := fromPeer("10.1.2.3:4000", "")
	req.URL.Path = "/healthz"
	req.Header.Set("X-Forwarded-Proto", "https")
	rec = do(h, req)
	if got := rec.Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("HSTS over https = %q", got)
	}
}

func TestLogHasNoQueryString(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(t, nil, &buf, func(d *httpserver.Deps) {
		d.API = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(201) })
	})
	req := newReq("GET", "/api/things?token=secret123", strings.NewReader("body-secret"))
	do(h, req)
	out := buf.String()
	if strings.Contains(out, "secret123") || strings.Contains(out, "body-secret") || strings.Contains(out, "token=") {
		t.Fatalf("log leaks request data: %s", out)
	}
	for _, want := range []string{`"msg":"request"`, `"method":"GET"`, `"path":"/api/things"`, `"status":201`, `"duration_ms"`, `"client_ip"`, `"level":"INFO"`} {
		if !strings.Contains(out, want) {
			t.Errorf("log missing %s: %s", want, out)
		}
	}
}

func TestHealthLogsAtDebug(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(t, nil, &buf, nil)
	do(h, newReq("GET", "/healthz", nil))
	if !strings.Contains(buf.String(), `"level":"DEBUG"`) {
		t.Fatalf("got %s", buf.String())
	}
}

func TestRecoverReturns500(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(t, nil, &buf, func(d *httpserver.Deps) {
		d.API = http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { panic("kaboom-secret") })
	})
	rec := do(h, newReq("GET", "/api/x", nil))
	if rec.Code != 500 {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "kaboom-secret") {
		t.Fatalf("panic value in response: %q", rec.Body.String())
	}
	if !strings.Contains(buf.String(), `"level":"ERROR"`) || !strings.Contains(buf.String(), "/api/x") {
		t.Fatalf("panic not logged: %s", buf.String())
	}
}

func TestPanicLogsStackAndRequestLine(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(t, nil, &buf, func(d *httpserver.Deps) {
		d.API = http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { panic("kaboom-secret") })
	})
	do(h, newReq("GET", "/api/x", nil))
	var sawStack, sawRequest bool
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("bad log line %q: %v", line, err)
		}
		switch rec["msg"] {
		case "panic":
			stack, _ := rec["stack"].(string)
			sawStack = strings.Contains(stack, "goroutine") && strings.Contains(stack, "server_test.go")
		case "request":
			sawRequest = rec["status"] == float64(500) && rec["path"] == "/api/x"
		}
	}
	if !sawStack || !sawRequest {
		t.Fatalf("stack logged = %v, request line with 500 = %v:\n%s", sawStack, sawRequest, buf.String())
	}
}

func TestRouting(t *testing.T) {
	mk := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(name)) })
	}
	pages := fstest.MapFS{"index.html": {Data: []byte("pages-index")}}
	h := newHandler(t, nil, nil, func(d *httpserver.Deps) { d.API, d.Auth, d.Pages = mk("api"), mk("auth"), pages })
	for path, want := range map[string]string{"/api/x": "api", "/auth/login": "auth", "/": "pages-index"} {
		rec := do(h, newReq("GET", path, nil))
		if rec.Code != 200 || rec.Body.String() != want {
			t.Errorf("%s: got %d %q, want %q", path, rec.Code, rec.Body.String(), want)
		}
	}
	h = newHandler(t, nil, nil, nil)
	for _, path := range []string{"/api/x", "/auth/login", "/", "/other"} {
		if rec := do(h, newReq("GET", path, nil)); rec.Code != 404 {
			t.Errorf("%s with nil handlers: %d", path, rec.Code)
		}
	}
}

func newReq(method, target string, body io.Reader) *http.Request {
	return httptest.NewRequestWithContext(context.Background(), method, target, body)
}

func TestUnwiredPrefixesNotServedFromPages(t *testing.T) {
	pages := fstest.MapFS{"index.html": {Data: []byte("pages-index")}}
	h := newHandler(t, nil, nil, func(d *httpserver.Deps) { d.Pages = pages })
	for _, path := range []string{"/api/x", "/auth/x"} {
		rec := do(h, newReq("GET", path, nil))
		if rec.Code != 404 || strings.Contains(rec.Body.String(), "pages-index") {
			t.Errorf("%s: got %d %q", path, rec.Code, rec.Body.String())
		}
	}
}

func TestForwardedForZoneAndPort(t *testing.T) {
	h := clientIPHandler(t, []string{"10.0.0.0/8"})
	rec := do(h, fromPeer("10.1.2.3:4000", "fe80::1%eth0"))
	if got := rec.Body.String(); got != "fe80::1" {
		t.Fatalf("zone kept: %q", got)
	}
	rec = do(h, fromPeer("10.1.2.3:4000", "1.2.3.4:80"))
	if got := rec.Body.String(); got != "10.1.2.3" {
		t.Fatalf("port entry: %q", got)
	}
	rec = do(h, fromPeer("[fe80::2%eth0]:4000", ""))
	if got := rec.Body.String(); got != "fe80::2" {
		t.Fatalf("peer zone kept: %q", got)
	}
}

// requestStatus returns the status of the one request line in a JSON log.
func requestStatus(t *testing.T, log string) float64 {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("bad log line %q: %v", line, err)
		}
		if rec["msg"] == "request" {
			s, _ := rec["status"].(float64)
			return s
		}
	}
	t.Fatalf("no request line: %s", log)
	return 0
}

func TestRequestLogPassesFlush(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(t, nil, &buf, func(d *httpserver.Deps) {
		d.API = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			f, ok := w.(http.Flusher)
			if !ok {
				t.Error("writer is not an http.Flusher")
				return
			}
			_, _ = w.Write([]byte("part"))
			f.Flush()
		})
	})
	rec := do(h, newReq("GET", "/api/stream", nil))
	if !rec.Flushed {
		t.Fatal("Flush did not reach the underlying writer")
	}
	if got := requestStatus(t, buf.String()); got != 200 {
		t.Fatalf("logged status %v", got)
	}
}

func TestRequestLogFlushBeforeWriteIs200(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(t, nil, &buf, func(d *httpserver.Deps) {
		d.API = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("ResponseController.Flush: %v", err)
			}
		})
	})
	rec := do(h, newReq("GET", "/api/stream", nil))
	if !rec.Flushed || rec.Code != 200 {
		t.Fatalf("flushed %v, code %d", rec.Flushed, rec.Code)
	}
	if got := requestStatus(t, buf.String()); got != 200 {
		t.Fatalf("logged status %v", got)
	}
}

func TestRequestLogKeepsReaderFrom(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(t, nil, &buf, func(d *httpserver.Deps) {
		d.API = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			rf, ok := w.(io.ReaderFrom)
			if !ok {
				t.Error("writer is not an io.ReaderFrom")
				return
			}
			if _, err := rf.ReadFrom(strings.NewReader("copied")); err != nil {
				t.Error(err)
			}
		})
	})
	rec := do(h, newReq("GET", "/api/file", nil))
	if rec.Body.String() != "copied" {
		t.Fatalf("body %q", rec.Body.String())
	}
	if got := requestStatus(t, buf.String()); got != 200 {
		t.Fatalf("logged status %v", got)
	}
}

func TestRequestLogSkipsInformationalStatus(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(t, nil, &buf, func(d *httpserver.Deps) {
		d.API = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.WriteHeader(http.StatusAccepted)
		})
	})
	do(h, newReq("GET", "/api/hints", nil))
	if got := requestStatus(t, buf.String()); got != 202 {
		t.Fatalf("logged status %v, want 202", got)
	}
}
