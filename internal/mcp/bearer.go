package mcp

import (
	"log/slog"
	"net/http"

	"github.com/ReignBock/myfi/internal/auth"
)

// signIn checks the request's bearer token for the MCP audience (M3). It
// reads only the Authorization header: a session cookie never signs in to
// /mcp. On success it returns the person. Otherwise it has answered: 401 with
// the challenge for a missing or refused token, 403 for an administrator, and
// 500 for a server fault.
func (h *handler) signIn(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	ctx := r.Context()
	reason := "no Authorization header"
	if header := r.Header.Get("Authorization"); header != "" {
		reason = "malformed Authorization header"
		if token, ok := auth.BearerToken(header); ok {
			p, why, err := h.d.Auth.MCPPrincipal(ctx, token)
			switch {
			case err != nil:
				h.log.LogAttrs(ctx, slog.LevelError, "mcp sign-in", slog.Any("error", err))
				problem(w, http.StatusInternalServerError, "")
				return auth.Principal{}, false
			case why == auth.ReasonAdmin:
				h.log.LogAttrs(ctx, slog.LevelDebug, "mcp token refused", slog.String("reason", why))
				problem(w, http.StatusForbidden, "An administrator account cannot use AI access.")
				return auth.Principal{}, false
			case why == "":
				return p, true
			}
			reason = why
		}
	}
	h.log.LogAttrs(ctx, slog.LevelDebug, "mcp token refused", slog.String("reason", reason))
	w.Header().Set("WWW-Authenticate", h.challenge)
	problem(w, http.StatusUnauthorized, "Sign in to continue.")
	return auth.Principal{}, false
}
