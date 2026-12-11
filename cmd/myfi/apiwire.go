package main

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/api"
)

// withAuth is the seam for sign-in. It will resolve the session cookie or the
// bearer token into a principal and store it with auth.WithPrincipal. Until
// then it sets none, so every operation answers 401.
func withAuth(next http.Handler) http.Handler { return next }

// apiHandler builds the API handler behind the sign-in seam.
func apiHandler(pool *pgxpool.Pool, loc *time.Location, logger *slog.Logger) http.Handler {
	return withAuth(api.NewHandler(&api.Server{DB: pool, Loc: loc, Now: time.Now}, logger))
}
