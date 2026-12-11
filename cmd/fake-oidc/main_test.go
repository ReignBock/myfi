package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ReignBock/myfi/internal/oidctest"
)

func TestHandlerServesDiscovery(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(oidctest.NewHandler("http://localhost:9999", nil))
	defer srv.Close()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/.well-known/openid-configuration", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
}
