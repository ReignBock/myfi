// Command fake-oidc serves a fake OpenID Connect provider for local
// development and end-to-end tests. It is never part of the shipped image.
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/ReignBock/myfi/internal/oidctest"
)

func main() {
	addr := flag.String("addr", ":9999", "listen address")
	issuer := flag.String("issuer", "http://localhost:9999", "issuer URL placed in tokens and discovery")
	flag.Parse()

	log.Printf("fake-oidc: development-only OIDC provider, issuer %s, listening on %s", *issuer, *addr)
	srv := &http.Server{
		Addr:              *addr,
		Handler:           oidctest.NewHandler(*issuer, nil),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}
