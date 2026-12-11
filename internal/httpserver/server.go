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
// answer 404. A nil Pages makes every other path answer 404.
type Deps struct {
	Config config.Config
	DB     *pgxpool.Pool
	Logger *slog.Logger
	API    http.Handler
	Auth   http.Handler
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
	if d.API != nil {
		mux.Handle("/api/", d.API)
	}
	if d.Auth != nil {
		mux.Handle("/auth/", d.Auth)
	}
	if d.Pages != nil {
		mux.Handle("/", http.FileServerFS(d.Pages))
	}
	var h http.Handler = mux
	h = withSecurityHeaders(h)
	h = withRequestLog(logger, h)
	h = withProxies(d.Config.TrustedProxies, h)
	h = withRecover(logger, h)
	return h
}
