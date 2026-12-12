package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/testdb"
)

func TestRunVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), context.Background(), []string{"version"}, func(string) string { return "" }, &out, &errOut)
	if code != 0 || out.String() != "dev\n" {
		t.Fatalf("code %d out %q err %q", code, out.String(), errOut.String())
	}
}

func TestRunUnknownArgument(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), context.Background(), []string{"bogus"}, func(string) string { return "" }, &out, &errOut)
	if code != 2 || errOut.Len() == 0 || out.Len() != 0 {
		t.Fatalf("code %d out %q err %q", code, out.String(), errOut.String())
	}
}

func TestStartupFailsWithoutProviderDiscovery(t *testing.T) {
	dbURL := testdb.NewURL(t)
	gone := httptest.NewServer(nil)
	gone.Close()
	env := map[string]string{
		"MYFI_LISTEN_ADDR":        "127.0.0.1:0",
		"MYFI_PUBLIC_URL":         "https://myfi.example",
		"MYFI_DATABASE_URL":       dbURL,
		"MYFI_OIDC_ISSUER":        gone.URL,
		"MYFI_OIDC_CLIENT_ID":     "myfi",
		"MYFI_OIDC_CLIENT_SECRET": "test-secret",
		"MYFI_API_AUDIENCE":       "myfi-api",
		"MYFI_OIDC_USER_GROUPS":   "family",
	}
	var out, errOut bytes.Buffer
	code := run(context.Background(), context.Background(), nil, func(k string) string { return env[k] }, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit code %d, want 1; log %s", code, out.String())
	}
	if !strings.Contains(out.String(), "load sign-in provider") {
		t.Errorf("log does not name the provider: %s", out.String())
	}
	if strings.Contains(out.String(), "test-secret") {
		t.Error("the client secret reached the log")
	}
}

type listened struct {
	addr string
	err  error
}

// dialOnListening dials the logged address the moment "listening" is
// written, so a log line that comes before the bind fails the test.
type dialOnListening chan listened

func (w dialOnListening) Write(p []byte) (int, error) {
	var rec struct {
		Msg  string `json:"msg"`
		Addr string `json:"addr"`
	}
	if json.Unmarshal(p, &rec) == nil && rec.Msg == "listening" {
		conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", rec.Addr)
		if err == nil {
			_ = conn.Close()
		}
		w <- listened{rec.Addr, err}
	}
	return len(p), nil
}

func startServer(ctx, force context.Context, h http.Handler) (string, chan int, error) {
	w := make(dialOnListening, 1)
	srv := &http.Server{Addr: "127.0.0.1:0", Handler: h, ReadHeaderTimeout: time.Second}
	done := make(chan int, 1)
	go func() { done <- listenAndServe(ctx, force, srv, slog.New(slog.NewJSONHandler(w, nil))) }()
	select {
	case l := <-w:
		return l.addr, done, l.err
	case code := <-done:
		return "", done, fmt.Errorf("returned %d without a listening log", code)
	case <-time.After(5 * time.Second):
		return "", done, errors.New("no listening log")
	}
}

func TestListeningLoggedAfterBind(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	_, done, err := startServer(ctx, context.Background(), http.NotFoundHandler())
	if err != nil {
		t.Fatalf("the logged address does not accept connections: %v", err)
	}
	cancel()
	if code := <-done; code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
}

func TestListenFailureIsReported(t *testing.T) {
	taken, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	var out bytes.Buffer
	srv := &http.Server{Addr: taken.Addr().String(), ReadHeaderTimeout: time.Second}
	code := listenAndServe(context.Background(), context.Background(), srv, slog.New(slog.NewJSONHandler(&out, nil)))
	if code != 1 || strings.Contains(out.String(), `"msg":"listening"`) {
		t.Errorf("code %d log %s", code, out.String())
	}
}

func TestSecondSignalEndsDrain(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	force, forceNow := context.WithCancel(context.Background())
	defer forceNow()
	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	addr, done, err := startServer(ctx, force, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(entered)
		<-release
	}))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+addr, nil)
		if err != nil {
			return
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-entered
	cancel() // first signal: the drain waits for the open request
	select {
	case code := <-done:
		t.Fatalf("returned %d while a request was open", code)
	case <-time.After(200 * time.Millisecond):
	}
	start := time.Now()
	forceNow() // second signal
	select {
	case code := <-done:
		if code != 1 {
			t.Errorf("exit code %d, want 1", code)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("took %v after the second signal", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second signal did not end the drain")
	}
}

func TestSignalRelay(t *testing.T) {
	sigs := make(chan os.Signal)
	var calls []string
	var mu sync.Mutex
	record := func(s string) func() {
		return func() { mu.Lock(); calls = append(calls, s); mu.Unlock() }
	}
	done := make(chan struct{})
	go func() {
		relaySignals(sigs, record("cancel"), record("force"), record("stop"))
		close(done)
	}()
	sigs <- syscall.SIGTERM
	sigs <- syscall.SIGINT
	<-done
	// stop comes before force, so a third signal gets the default action
	// (the process dies) even while the forced exit is under way.
	if got := strings.Join(calls, ","); got != "cancel,stop,force" {
		t.Errorf("calls = %s, want cancel,stop,force", got)
	}
}

func TestSignalBeforeBindExitsCleanly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	srv := &http.Server{Addr: "127.0.0.1:0", Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}
	code := listenAndServe(ctx, context.Background(), srv, slog.New(slog.NewJSONHandler(&out, nil)))
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if strings.Contains(out.String(), `"msg":"listen"`) || strings.Contains(out.String(), `"msg":"listening"`) {
		t.Errorf("log after a signal before the bind: %s", out.String())
	}
}
