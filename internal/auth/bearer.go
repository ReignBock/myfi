package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// bearerDetail is the only text a rejected token gets back. It never names
// the reason, so a caller learns nothing about keys, claims, or people.
const bearerDetail = "The access token is not valid."

// Reasons a token is refused. They are logged at Debug and hold no token
// text. Only ReasonAdmin changes the answer: /mcp answers it with 403,
// since the token is good but an administrator has no access, and every other reason with 401.
const (
	reasonMalformed    = "malformed Authorization header"
	reasonVerification = "token failed verification"
	// reasonNoPerson: no person row has the token's subject.
	reasonNoPerson = "no person for the token subject"
	// reasonAccessRemoved: the person's access was removed, or their last
	// sign-in or the token's groups claim put them in no user group.
	reasonAccessRemoved = "person access removed or not in a user group"
	// ReasonAdmin: the token's subject is an administrator. That is known
	// from the token's groups claim when the provider sends one, from the
	// groups stored at the person's last sign-in, or from an administrator
	// session row. An administrator with none of these is reasonNoPerson.
	ReasonAdmin = "token subject is an administrator"
)

// MCPResource is the MCP endpoint's resource identifier and token audience:
// the public URL with /mcp appended, with no trailing slash.
func MCPResource(public *url.URL) string {
	return strings.TrimSuffix(public.String(), "/") + "/mcp"
}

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

// BearerToken extracts the token from an Authorization header value, as the
// API reads it.
func BearerToken(header string) (string, bool) { return bearerToken(header) }

// bearerPrincipal checks a provider JWT access token for the API audience
// and returns the person it acts as, with Via ViaToken. See tokenPrincipal.
func (a *Auth) bearerPrincipal(ctx context.Context, token string) (Principal, string, error) {
	return a.tokenPrincipal(ctx, a.apiVerifier, ViaToken, token)
}

// MCPPrincipal checks a provider JWT access token for the MCP audience
// (MCPResource) and returns the person it acts as, with Via ViaMCP. The
// checks are the API's: see tokenPrincipal. A refused token gets a non-empty
// reason; ReasonAdmin marks an administrator. A non-nil error is a server
// fault.
func (a *Auth) MCPPrincipal(ctx context.Context, token string) (Principal, string, error) {
	return a.tokenPrincipal(ctx, a.mcpVerifier, ViaMCP, token)
}

// tokenPrincipal checks a provider JWT access token and returns the person
// it acts as. The token is verified offline against the provider's signing
// keys by v: signature, iss, aud, and exp. When the token carries the groups
// claim, those groups must give person access too. The sub must belong to a
// person who still has person access (see personAccess). A token never acts
// as an administrator. The reason is fixed text when the token is refused. A
// non-nil error is a server fault.
func (a *Auth) tokenPrincipal(ctx context.Context, v *oidc.IDTokenVerifier, via Via, token string) (p Principal, reason string, err error) {
	idt, verr := v.Verify(ctx, token)
	if verr != nil {
		return Principal{}, reasonVerification, nil
	}
	var claims map[string]json.RawMessage
	if cerr := idt.Claims(&claims); cerr != nil {
		return Principal{}, reasonVerification, nil
	}
	var scopes []string
	var scope string
	if json.Unmarshal(claims["scope"], &scope) == nil {
		scopes = strings.Fields(scope)
	}
	if groups, ok := groupsClaim(claims, a.cfg.GroupsClaim); ok {
		// The provider's groups now, when the token carries them, decide
		// as a sign-in does: an admin group makes an administrator, and no
		// user group ends person access. Either way the groups are stored
		// and the person's app sessions end, so a person taken out of the
		// user groups in the provider loses access at once, not at their
		// next sign-in to the app.
		why := ""
		switch {
		case intersects(groups, a.cfg.AdminGroups):
			why = ReasonAdmin
		case !intersects(groups, a.cfg.UserGroups):
			why = reasonAccessRemoved
		}
		if why != "" {
			if err := a.sessions.endPersonAccess(ctx, idt.Subject, groups); err != nil {
				return Principal{}, "", fmt.Errorf("end person access for token: %w", err)
			}
			return Principal{}, why, nil
		}
	}

	var (
		id            int64
		name          string
		access, admin bool
	)
	qerr := a.pool.QueryRow(ctx, `
		select p.id, p.display_name, `+personAccess+`, p.groups && $3::text[]
		from people p where p.sub = $1`,
		idt.Subject, orEmpty(a.cfg.UserGroups), orEmpty(a.cfg.AdminGroups)).Scan(&id, &name, &access, &admin)
	switch {
	case errors.Is(qerr, pgx.ErrNoRows):
		return a.noPersonReason(ctx, idt.Subject)
	case qerr != nil:
		return Principal{}, "", fmt.Errorf("load person for token: %w", qerr)
	case admin:
		return Principal{}, ReasonAdmin, nil
	case !access:
		return Principal{}, reasonAccessRemoved, nil
	}
	return Principal{
		Kind:     KindPerson,
		Via:      via,
		PersonID: money.PersonID(id),
		Sub:      idt.Subject,
		Name:     name,
		Scopes:   scopes,
	}, "", nil
}

// noPersonReason tells an administrator from a stranger when no person row
// has sub. An administrator has session rows, kept until they are swept or
// the administrator signs in as a person.
func (a *Auth) noPersonReason(ctx context.Context, sub string) (Principal, string, error) {
	var admin bool
	if err := a.pool.QueryRow(ctx,
		`select exists (select 1 from sessions where kind = 'admin' and admin_sub = $1)`, sub).Scan(&admin); err != nil {
		return Principal{}, "", fmt.Errorf("look up administrator for token: %w", err)
	}
	if admin {
		return Principal{}, ReasonAdmin, nil
	}
	return Principal{}, reasonNoPerson, nil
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
