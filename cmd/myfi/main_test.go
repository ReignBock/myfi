package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/testdb"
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
	code := run(context.Background(), nil, func(k string) string { return env[k] }, &out, &errOut)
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
