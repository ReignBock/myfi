// Package httpserver builds the HTTP handler: health endpoints, the API and
// sign-in routes, the web pages, and the middleware around them.
package httpserver

import (
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/config"
)

// Deps holds what the handler needs. A nil API or Auth makes its prefix
// answer 404. MCP serves /mcp and the protected resource metadata paths; a
// nil MCP makes them answer 404. Pages holds the built web app; a nil Pages
// makes every other path answer 404.
type Deps struct {
	Config config.Config
	DB     *pgxpool.Pool
	Logger *slog.Logger
	API    http.Handler
	Auth   http.Handler
	MCP    http.Handler
	Pages  fs.FS
}

// New returns the handler. Middleware order, outermost first: recover, trusted
// proxies, request log, security headers.
func New(d Deps) http.Handler {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("GET /readyz", readyz(d.DB))
	// The exact paths would otherwise redirect to the subtree. They answer
	// the API's JSON 404 instead.
	mux.HandleFunc("/api", notFoundProblem)
	mux.HandleFunc("/auth", notFoundProblem)
	mux.Handle("/api/", orNotFound(d.API))
	mux.Handle("/auth/", orNotFound(d.Auth))
	// Exact paths: /mcp/ and anything below the metadata paths are not MCP.
	mcp := orNotFound(d.MCP)
	mux.Handle("/mcp", mcp)
	mux.Handle("/.well-known/oauth-protected-resource", mcp)
	mux.Handle("/.well-known/oauth-protected-resource/mcp", mcp)
	if d.Pages != nil {
		mux.Handle("/", pagesHandler(d.Pages))
	}
	var h http.Handler = mux
	h = withSecurityHeaders(h)
	h = withRequestLog(logger, h)
	h = withProxies(d.Config.TrustedProxies, h)
	h = withRecover(logger, h)
	return h
}

// orNotFound returns h, or a JSON 404 handler when h is nil.
func orNotFound(h http.Handler) http.Handler {
	if h == nil {
		return http.HandlerFunc(notFoundProblem)
	}
	return h
}
