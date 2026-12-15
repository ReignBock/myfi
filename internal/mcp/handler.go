// Package mcp serves myFi to AI apps over the Model Context Protocol, at
// /mcp, with Streamable HTTP. Each request signs in with a bearer token for
// the MCP audience and acts as one person, who has turned AI access on.
// Tools call the same service functions as the API handlers.
package mcp

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/origin"
	"github.com/ReignBock/myfi/internal/splits"
)

// Deps holds what the endpoint needs. PublicURL is MYFI_PUBLIC_URL; the MCP
// resource is that URL with /mcp appended (M2). Issuer is the OIDC issuer,
// named in the metadata as the authorization server. A nil Log means
// slog.Default().
type Deps struct {
	Auth      *auth.Auth
	Splits    *splits.Service
	Accounts  *accounts.Service
	PublicURL *url.URL
	Issuer    string
	Log       *slog.Logger
}

// maxBody bounds a request body (M1).
const maxBody = 1 << 20

// writeDeadline is how long a signed-in request may take to answer: the
// longest tool, sync_now, with room to write its result.
const writeDeadline = api.SyncTimeout + 30*time.Second

// accessOff is the M6 refusal while the person's AI access is off.
const accessOff = "AI access is off. Turn it on in myFi under Profile, AI access."

type handler struct {
	d         Deps
	log       *slog.Logger
	challenge string
	tools     []Tool
	sdk       http.Handler
}

// New returns the handler for /mcp and the two protected resource metadata
// paths. Mount it at those three exact paths.
func New(d Deps) http.Handler {
	return newHandler(d, registry)
}

// newHandler is New with the tools given. Tests add tools of their own.
func newHandler(d Deps, tools []Tool) http.Handler {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	h := &handler{d: d, log: d.Log, challenge: challenge(d), tools: tools}
	// One server is built per request, with that person's tools, so the
	// schemas are cached across requests.
	cache := sdk.NewSchemaCache()
	h.sdk = sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server { return h.server(r, cache) },
		&sdk.StreamableHTTPOptions{
			Stateless:           true,
			JSONResponse:        true,
			MaxRequestBodyBytes: maxBody,
			// The SDK's own check refuses a request that reaches a loopback
			// address with another Host, which breaks a reverse proxy on the
			// same machine. It guards against DNS rebinding; here the Origin
			// check and the bearer token already do, since a browser page
			// can neither send our Origin nor hold the token.
			DisableLocalhostProtection: true,
		})
	mux := http.NewServeMux()
	mux.Handle("/mcp", h)
	meta := metadataHandler(d)
	mux.Handle("GET "+metadataPath, meta)
	mux.Handle("GET "+metadataRootPath, meta)
	return mux
}

// ServeHTTP checks, in order, the Origin (M5), the bearer token (M3), and
// the person's AI access switch (M6), read on every request. The request
// then reaches the SDK as the person, marked as an AI request.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if o := r.Header.Get("Origin"); o != "" && !auth.SameOrigin(h.d.PublicURL, o) {
		problem(w, http.StatusForbidden, "The request did not come from this site.")
		return
	}
	p, ok := h.signIn(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	access, err := h.d.Accounts.AIAccess(ctx, p.PersonID)
	if err != nil {
		h.log.LogAttrs(ctx, slog.LevelError, "mcp read AI access", slog.Any("error", err))
		problem(w, http.StatusInternalServerError, "")
		return
	}
	if !access.Access {
		problem(w, http.StatusForbidden, accessOff)
		return
	}
	// A tool call may take longer than the server's write timeout: sync_now
	// waits up to api.SyncTimeout. Only a signed-in person with AI access gets
	// the longer deadline. A writer that cannot set one has none to extend.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(writeDeadline))
	ctx = origin.WithAI(auth.WithPrincipal(ctx, p))
	ctx = context.WithValue(ctx, envKey{}, env{d: h.d, log: h.log, p: p, access: access})
	h.sdk.ServeHTTP(w, r.WithContext(ctx))
}

// problem writes an RFC 9457 problem, like the API's own errors.
func problem(w http.ResponseWriter, status int, detail string) {
	body := map[string]any{"type": "about:blank", "title": http.StatusText(status), "status": status}
	if detail != "" {
		body["detail"] = detail
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
