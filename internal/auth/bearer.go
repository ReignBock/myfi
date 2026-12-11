package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// bearerDetail is the only text a rejected token gets back. It never names
// the reason, so a caller learns nothing about keys, claims, or people.
const bearerDetail = "The access token is not valid."

// Reasons logged at Debug when a token is rejected. They hold no token text.
const (
	reasonMalformed    = "malformed Authorization header"
	reasonVerification = "token failed verification"
	reasonNoPerson     = "no person with access for the token subject"
)

// bearerToken extracts the token from an Authorization header value. It
// reports false for any value that is not "Bearer <one token>". The scheme
// name is case-insensitive.
func bearerToken(header string) (string, bool) {
	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
}

// bearerPrincipal checks a provider JWT access token and returns the person
// it acts as. The token is verified offline against the provider's signing
// keys: signature, iss, aud (the API audience), and exp. The sub must belong
// to a person who still has person access (see personAccess). A token never
// acts as an administrator: an administrator has no person row, or one whose
// stored groups include an admin group. The reason is fixed text when the
// token is refused. A non-nil error is a server fault.
func (a *Auth) bearerPrincipal(ctx context.Context, token string) (p Principal, reason string, err error) {
	idt, verr := a.apiVerifier.Verify(ctx, token)
	if verr != nil {
		return Principal{}, reasonVerification, nil
	}
	var claims struct {
		Scope any `json:"scope"`
	}
	if cerr := idt.Claims(&claims); cerr != nil {
		return Principal{}, reasonVerification, nil
	}
	var scopes []string
	if s, ok := claims.Scope.(string); ok {
		scopes = strings.Fields(s)
	}

	var (
		id     int64
		name   string
		access bool
	)
	qerr := a.pool.QueryRow(ctx, `
		select p.id, p.display_name, `+personAccess+`
		from people p where p.sub = $1`,
		idt.Subject, orEmpty(a.cfg.UserGroups), orEmpty(a.cfg.AdminGroups)).Scan(&id, &name, &access)
	if errors.Is(qerr, pgx.ErrNoRows) || (qerr == nil && !access) {
		return Principal{}, reasonNoPerson, nil
	}
	if qerr != nil {
		return Principal{}, "", fmt.Errorf("load person for token: %w", qerr)
	}
	return Principal{
		Kind:     KindPerson,
		Via:      ViaToken,
		PersonID: money.PersonID(id),
		Sub:      idt.Subject,
		Name:     name,
		Scopes:   scopes,
	}, "", nil
}

// bearer handles a request that carries an Authorization header. It reports
// true when it answered the request itself.
func (a *Auth) bearer(w http.ResponseWriter, r *http.Request, header string) (*http.Request, bool) {
	token, ok := bearerToken(header)
	reason := reasonMalformed
	if ok {
		p, why, err := a.bearerPrincipal(r.Context(), token)
		if err != nil {
			a.log().LogAttrs(r.Context(), slog.LevelError, "bearer lookup", slog.Any("error", err))
			problem(w, http.StatusInternalServerError, "")
			return r, true
		}
		if why == "" {
			return r.WithContext(WithPrincipal(r.Context(), p)), false
		}
		reason = why
	}
	a.log().LogAttrs(r.Context(), slog.LevelDebug, "bearer token rejected", slog.String("reason", reason))
	w.Header().Set("WWW-Authenticate", "Bearer")
	problem(w, http.StatusUnauthorized, bearerDetail)
	return r, true
}
