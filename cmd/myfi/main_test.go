package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRunVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"version"}, func(string) string { return "" }, &out, &errOut)
	if code != 0 || out.String() != "dev\n" {
		t.Fatalf("code %d out %q err %q", code, out.String(), errOut.String())
	}
}

func TestRunUnknownArgument(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"bogus"}, func(string) string { return "" }, &out, &errOut)
	if code != 2 || errOut.Len() == 0 || out.Len() != 0 {
		t.Fatalf("code %d out %q err %q", code, out.String(), errOut.String())
	}
}

func TestAPIHandlerAnswers401UntilSignInExists(t *testing.T) {
	h := apiHandler(nil, time.UTC, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), "GET", "/api/v1/me", nil))
	if rec.Code != 401 || rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}
