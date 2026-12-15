package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"

	"github.com/ReignBock/myfi/internal/config"
)

const (
	loginCookie   = "__Host-myfi_login"
	loginLifetime = 10 * time.Minute
	// providerTimeout bounds each sign-in's calls to the provider.
	providerTimeout = 30 * time.Second
	maxReturnLen    = 2048
	// maxPictureURLLen is the longest picture URL kept, in bytes.
	maxPictureURLLen = 2048
	// maxNameRunes is the longest display name kept. A longer name is cut.
	maxNameRunes = 80
)

// Auth signs people and administrators in through the OIDC provider, keeps
// their sessions, and turns a request's session into a Principal.
type Auth struct {
	// Logger receives sign-in events. Nil means slog.Default().
	Logger *slog.Logger

	cfg        config.OIDC
	publicURL  *url.URL
	pool       *pgxpool.Pool
	sessions   *Sessions
	provider   *oidc.Provider
	idVerifier *oidc.IDTokenVerifier
	atVerifier *oidc.IDTokenVerifier
	// apiVerifier checks bearer tokens for the API audience.
	apiVerifier *oidc.IDTokenVerifier
	// mcpVerifier checks bearer tokens for the MCP audience (MCPResource).
	mcpVerifier *oidc.IDTokenVerifier
	oauth       oauth2.Config
	now         func() time.Time
}

// New loads the provider's discovery document and returns an Auth. It fails
// when discovery cannot be loaded or names a different issuer. The issuer is
// used exactly as configured, because the discovered issuer must match it.
func New(ctx context.Context, cfg config.Config, pool *pgxpool.Pool) (*Auth, error) {
	if cfg.PublicURL == nil {
		return nil, errors.New("auth: public URL is not set")
	}
	// Each audience must be its own, or a token for one door would open
	// another. An ID token's aud is the client ID.
	mcpAudience := MCPResource(cfg.PublicURL)
	if mcpAudience == cfg.OIDC.APIAudience || mcpAudience == cfg.OIDC.ClientID {
		return nil, fmt.Errorf("auth: the MCP audience %s must differ from the API audience and the client ID", mcpAudience)
	}
	prov, err := oidc.NewProvider(ctx, cfg.OIDC.Issuer)
	if err != nil {
		return nil, fmt.Errorf("load OIDC discovery: %w", err)
	}
	scopes := []string{oidc.ScopeOpenID, "profile"}
	var meta struct {
		ScopesSupported []string `json:"scopes_supported"`
	}
	// Some providers send groups only when asked with a groups scope. Ask
	// only when the provider lists it, since others refuse unknown scopes.
	if err := prov.Claims(&meta); err == nil && slices.Contains(meta.ScopesSupported, "groups") {
		scopes = append(scopes, "groups")
	}
	return &Auth{
		cfg:         cfg.OIDC,
		publicURL:   cfg.PublicURL,
		pool:        pool,
		sessions:    NewSessions(pool),
		provider:    prov,
		idVerifier:  prov.Verifier(&oidc.Config{ClientID: cfg.OIDC.ClientID}),
		atVerifier:  prov.Verifier(&oidc.Config{SkipClientIDCheck: true}),
		apiVerifier: prov.Verifier(&oidc.Config{ClientID: cfg.OIDC.APIAudience}),
		mcpVerifier: prov.Verifier(&oidc.Config{ClientID: mcpAudience}),
		oauth: oauth2.Config{
			ClientID:     cfg.OIDC.ClientID,
			ClientSecret: cfg.OIDC.ClientSecret,
			Endpoint:     prov.Endpoint(),
			RedirectURL:  cfg.PublicURL.String() + "/auth/callback",
			Scopes:       scopes,
		},
		now: time.Now,
	}, nil
}

func (a *Auth) log() *slog.Logger {
	if a.Logger == nil {
		return slog.Default()
	}
	return a.Logger
}

// Routes serves GET /auth/login, GET /auth/callback, and POST /auth/logout.
// Mount it at /auth/ without stripping the prefix.
func (a *Auth) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/login", a.login)
	mux.HandleFunc("GET /auth/callback", a.callback)
	mux.HandleFunc("POST /auth/logout", a.logout)
	return mux
}

// loginState travels in the login cookie from /auth/login to the callback.
type loginState struct {
	State    string `json:"state"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
	Return   string `json:"return"`
}

func randomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never fails; it aborts the program instead.
	return base64.RawURLEncoding.EncodeToString(b)
}

// safeReturn keeps a return path only when it stays on this site: it must
// start with one slash, and hold no backslash or control character, which
// browsers rewrite or drop (so "/\t/x" would become "//x").
func safeReturn(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || len(p) > maxReturnLen {
		return "/"
	}
	for _, c := range p {
		if c < 0x20 || c == 0x7f || c == '\\' {
			return "/"
		}
	}
	return p
}

// redirect sends a 302 to a local path as given. http.Redirect would clean
// the path first, which can turn a safe path into an unsafe one.
func redirect(w http.ResponseWriter, path string) {
	w.Header().Set("Location", path)
	w.WriteHeader(http.StatusFound)
}

func setLoginCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     loginCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

// signInError answers a failed sign-in with a small HTML page that links back
// to the start of sign-in. The message is fixed text, and it is escaped anyway.
func signInError(w http.ResponseWriter, msg string, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>myFi</title></head><body><p>%s</p><p><a href=\"/auth/login\">Sign in again</a></p></body></html>\n", html.EscapeString(msg))
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	st := loginState{
		State:    randomString(),
		Nonce:    randomString(),
		Verifier: oauth2.GenerateVerifier(),
		Return:   safeReturn(r.URL.Query().Get("return")),
	}
	raw, err := json.Marshal(st)
	if err != nil {
		signInError(w, "Sign-in could not start.", http.StatusInternalServerError)
		return
	}
	setLoginCookie(w, base64.RawURLEncoding.EncodeToString(raw), int(loginLifetime.Seconds()))
	w.Header().Set("Cache-Control", "no-store")
	target := a.oauth.AuthCodeURL(st.State, oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier))
	http.Redirect(w, r, target, http.StatusFound)
}

func readLogin(r *http.Request) (loginState, bool) {
	var st loginState
	ck, err := r.Cookie(loginCookie)
	if err != nil {
		return st, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(ck.Value)
	if err != nil || json.Unmarshal(raw, &st) != nil {
		return st, false
	}
	if st.State == "" || st.Nonce == "" || st.Verifier == "" {
		return st, false
	}
	return st, true
}

// identity is what sign-in learned about the account.
type identity struct {
	sub     string
	name    string
	picture *string
	groups  []string
}

func (a *Auth) callback(w http.ResponseWriter, r *http.Request) {
	st, ok := readLogin(r)
	setLoginCookie(w, "", -1)
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	if q.Get("error") != "" {
		a.log().LogAttrs(r.Context(), slog.LevelInfo, "sign-in ended at the provider")
		redirect(w, "/")
		return
	}
	if !ok {
		signInError(w, "Sign-in expired or started in another browser. Start again.", http.StatusBadRequest)
		return
	}
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(st.State)) != 1 {
		signInError(w, "Sign-in could not be checked. Start again.", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), providerTimeout)
	defer cancel()
	id, reason := a.verify(ctx, q.Get("code"), st)
	if reason != "" {
		a.log().LogAttrs(r.Context(), slog.LevelWarn, "sign-in failed", slog.String("reason", reason))
		signInError(w, "Sign-in failed. Start again.", http.StatusBadRequest)
		return
	}
	a.finish(w, r, id, st.Return)
}

// verify exchanges the code and checks the ID token. It returns a fixed
// reason on failure, never a token, a code, or a claim value.
func (a *Auth) verify(ctx context.Context, code string, st loginState) (identity, string) {
	tok, err := a.oauth.Exchange(ctx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) {
			status := 0
			if re.Response != nil {
				status = re.Response.StatusCode
			}
			return identity{}, fmt.Sprintf("code exchange refused: HTTP %d %s", status, oauthErrorCode(re.ErrorCode))
		}
		return identity{}, "code exchange failed: " + exchangeFailure(err)
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		return identity{}, "token response has no ID token"
	}
	idt, err := a.idVerifier.Verify(ctx, rawID)
	if err != nil {
		return identity{}, "ID token not valid: " + verifyFailure(err)
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(st.Nonce)) != 1 {
		return identity{}, "ID token nonce does not match"
	}
	if idt.AccessTokenHash != "" {
		if err := idt.VerifyAccessToken(tok.AccessToken); err != nil {
			return identity{}, "access token does not match the ID token's at_hash"
		}
	}
	var idClaims map[string]json.RawMessage
	if err := idt.Claims(&idClaims); err != nil {
		return identity{}, "ID token claims unreadable"
	}

	// Groups: ID token, then a JWT access token, then userinfo.
	var infoClaims map[string]json.RawMessage
	groups, found := groupsClaim(idClaims, a.cfg.GroupsClaim)
	if !found {
		groups, found = a.accessTokenGroups(ctx, tok.AccessToken)
	}
	if !found {
		info, err := a.provider.UserInfo(ctx, oauth2.StaticTokenSource(tok))
		if err != nil {
			return identity{}, "userinfo request failed"
		}
		if info.Subject != idt.Subject {
			return identity{}, "userinfo subject differs from the ID token"
		}
		if err := info.Claims(&infoClaims); err != nil {
			return identity{}, "userinfo claims unreadable"
		}
		groups, _ = groupsClaim(infoClaims, a.cfg.GroupsClaim)
	}

	name := firstString([]map[string]json.RawMessage{idClaims, infoClaims}, "name", "preferred_username")
	if name == "" {
		name = "Unnamed"
	}
	name = cutName(name)
	pic := firstString([]map[string]json.RawMessage{idClaims, infoClaims}, "picture")
	return identity{sub: idt.Subject, name: name, picture: httpsURL(pic), groups: groups}, ""
}

// oauthErrorCode keeps an OAuth error code only when it has the standard
// shape, so a provider's free text never reaches the log.
func oauthErrorCode(code string) string {
	if len(code) > 64 {
		return ""
	}
	for _, c := range code {
		if (c < 'a' || c > 'z') && c != '_' {
			return ""
		}
	}
	return code
}

func exchangeFailure(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "provider timed out"
	case errors.Is(err, context.Canceled):
		return "request canceled"
	default:
		return "provider unreachable or sent an unreadable answer"
	}
}

// verifyFailure names why go-oidc refused a token without quoting the
// token's claims, which go-oidc's messages include.
func verifyFailure(err error) string {
	var expired *oidc.TokenExpiredError
	if errors.As(err, &expired) {
		return "expired"
	}
	msg := err.Error()
	for _, c := range []struct{ match, reason string }{
		{"issued by a different provider", "issuer does not match the configured issuer"},
		{"expected audience", "audience does not include the client ID"},
		{"malformed jwt", "malformed"},
		{"failed to verify signature", "signature not valid"},
		{"before the nbf", "not yet valid"},
		{"signing algorithm", "unexpected signing algorithm"},
	} {
		if strings.Contains(msg, c.match) {
			return c.reason
		}
	}
	return "verification failed"
}

// accessTokenGroups reads the groups claim from the access token when it is
// a JWT signed by the provider. An opaque or unverifiable token has none.
func (a *Auth) accessTokenGroups(ctx context.Context, raw string) ([]string, bool) {
	if strings.Count(raw, ".") != 2 {
		return nil, false
	}
	at, err := a.atVerifier.Verify(ctx, raw)
	if err != nil {
		a.log().LogAttrs(ctx, slog.LevelDebug, "access token not used for groups", slog.String("reason", verifyFailure(err)))
		return nil, false
	}
	var claims map[string]json.RawMessage
	if err := at.Claims(&claims); err != nil {
		return nil, false
	}
	return groupsClaim(claims, a.cfg.GroupsClaim)
}

// groupsClaim returns the named claim when it is a JSON array of strings.
// A missing claim, null, or any other shape counts as absent.
func groupsClaim(claims map[string]json.RawMessage, name string) ([]string, bool) {
	raw, ok := claims[name]
	if !ok {
		return nil, false
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return nil, false
	}
	var groups []string
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, false
	}
	return groups, true
}

// firstString returns the first non-blank string among keys, looking
// through each claim set in order.
func firstString(sets []map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		for _, set := range sets {
			var s string
			if raw, ok := set[key]; ok && json.Unmarshal(raw, &s) == nil {
				if s = strings.TrimSpace(s); s != "" {
					return s
				}
			}
		}
	}
	return ""
}

// httpsURL returns s when it is an absolute https URL, else nil.
func httpsURL(s string) *string {
	if s == "" || len(s) > maxPictureURLLen {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil
	}
	return &s
}

func intersects(a, b []string) bool {
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
}

// finish decides access for a verified identity and starts its session.
// Every sign-in also ends access the provider's groups no longer give: a
// login that is not an administrator loses its admin sessions, and one that
// is not a person (an administrator, or in no user group) loses its person
// sessions.
func (a *Auth) finish(w http.ResponseWriter, r *http.Request, id identity, ret string) {
	ctx := r.Context()
	log := a.log()
	fail := func(what string, err error) {
		log.LogAttrs(ctx, slog.LevelError, what, slog.String("sub", id.sub), slog.Any("error", err))
		signInError(w, "Sign-in failed. Start again.", http.StatusInternalServerError)
	}
	if intersects(id.groups, a.cfg.AdminGroups) {
		if err := a.endPersonAccess(ctx, id); err != nil {
			fail("end person access", err)
			return
		}
		if err := a.startSession(ctx, w, r, newSession{kind: kindAdmin, adminSub: id.sub, adminName: id.name}); err != nil {
			fail("start admin session", err)
			return
		}
		log.LogAttrs(ctx, slog.LevelInfo, "signed in", slog.String("kind", kindAdmin), slog.String("sub", id.sub))
		redirect(w, "/admin")
		return
	}
	if err := a.sessions.deleteAdmin(ctx, id.sub); err != nil {
		fail("end admin sessions", err)
		return
	}
	if !intersects(id.groups, a.cfg.UserGroups) {
		if err := a.endPersonAccess(ctx, id); err != nil {
			fail("end person access", err)
			return
		}
		log.LogAttrs(ctx, slog.LevelInfo, "sign-in refused: not in a user or admin group", slog.String("sub", id.sub))
		redirect(w, "/no-access")
		return
	}
	personID, ok, err := a.upsertPerson(ctx, id)
	if err != nil {
		fail("save person", err)
		return
	}
	if !ok {
		log.LogAttrs(ctx, slog.LevelInfo, "sign-in refused: access removed", slog.String("sub", id.sub))
		redirect(w, "/no-access")
		return
	}
	if err := a.startSession(ctx, w, r, newSession{kind: kindPerson, personID: personID}); err != nil {
		fail("start session", err)
		return
	}
	log.LogAttrs(ctx, slog.LevelInfo, "signed in", slog.String("kind", kindPerson), slog.String("sub", id.sub))
	redirect(w, safeReturn(ret))
}

// endPersonAccess stores the new groups on the person row for id.sub, if
// there is one, and ends that person's sessions. The stored groups no longer
// give person access, so the person's bearer tokens stop working too.
func (a *Auth) endPersonAccess(ctx context.Context, id identity) error {
	return a.sessions.endPersonAccess(ctx, id.sub, id.groups)
}

// orEmpty returns s, or an empty list when s is nil, so PostgreSQL gets an
// empty array and not null.
func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// upsertPerson creates or updates the person with id.sub and returns their
// ID. It reports false, and changes nothing, when their access was removed.
func (a *Auth) upsertPerson(ctx context.Context, id identity) (int64, bool, error) {
	var personID int64
	err := a.pool.QueryRow(ctx, `
		insert into people (sub, display_name, picture_url, groups, last_sign_in_at)
		values ($1, $2, $3, $4, $5)
		on conflict (sub) do update set
			display_name = excluded.display_name,
			picture_url = excluded.picture_url,
			groups = excluded.groups,
			last_sign_in_at = excluded.last_sign_in_at
		where people.access_removed_at is null
		returning id`,
		id.sub, id.name, id.picture, orEmpty(id.groups), a.now()).Scan(&personID)
	switch {
	case err == nil:
		return personID, true, nil
	case errors.Is(err, pgx.ErrNoRows):
		return 0, false, nil
	default:
		return 0, false, err
	}
}

// cutName keeps the first maxNameRunes characters of name, without spaces
// left at the end by the cut.
func cutName(name string) string {
	if utf8.RuneCountInString(name) <= maxNameRunes {
		return name
	}
	return strings.TrimSpace(string([]rune(name)[:maxNameRunes]))
}
