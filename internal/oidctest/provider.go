// Package oidctest is a fake OpenID Connect provider for tests and local
// development. It signs in made-up people and is never part of the shipped
// image.
package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"html"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

const (
	codeLifetime  = 60 * time.Second
	tokenLifetime = time.Hour
	keyID         = "fake-oidc-key"
)

// Provider is a running fake provider.
type Provider struct {
	URL          string
	ClientID     string
	ClientSecret string

	h *handler
}

type authCode struct {
	user        User
	redirectURI string
	challenge   string
	nonce       string
	expires     time.Time
}

type handler struct {
	issuer       string
	clientID     string
	clientSecret string
	users        []User
	key          *rsa.PrivateKey
	signer       jose.Signer
	mux          *http.ServeMux

	mu           sync.Mutex
	groupsID     bool
	jwtAccess    bool
	groupsAccess bool
	idExtra      map[string]any
	userinfos    int
	codes        map[string]authCode
	tokens       map[string]User
	now          func() time.Time
}

// Start runs a provider on a local test server. With no users it knows all
// six made-up people.
func Start(t testing.TB, users ...User) *Provider {
	t.Helper()
	if len(users) == 0 {
		users = allUsers()
	}
	srv := httptest.NewUnstartedServer(nil)
	srv.Start()
	t.Cleanup(srv.Close)
	h := newHandler(srv.URL, users)
	srv.Config.Handler = h
	return &Provider{URL: srv.URL, ClientID: h.clientID, ClientSecret: h.clientSecret, h: h}
}

// NewHandler returns a provider that puts issuer in tokens and discovery.
func NewHandler(issuer string, users []User) http.Handler {
	if len(users) == 0 {
		users = allUsers()
	}
	return newHandler(issuer, users)
}

func newHandler(issuer string, users []User) *handler {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic("oidctest: generate key: " + err.Error())
	}
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: keyID}},
		(&jose.SignerOptions{}).WithType("JWT"),
	)
	if err != nil {
		panic("oidctest: signer: " + err.Error())
	}
	h := &handler{
		issuer:       strings.TrimSuffix(issuer, "/"),
		clientID:     "myfi",
		clientSecret: "test-secret",
		users:        slices.Clone(users),
		key:          key,
		signer:       signer,
		groupsID:     true,
		codes:        map[string]authCode{},
		tokens:       map[string]User{},
		now:          time.Now,
		mux:          http.NewServeMux(),
	}
	h.mux.HandleFunc("GET /.well-known/openid-configuration", h.discovery)
	h.mux.HandleFunc("GET /authorize", h.authorize)
	h.mux.HandleFunc("GET /authorize/pick", h.pick)
	h.mux.HandleFunc("POST /token", h.token)
	h.mux.HandleFunc("GET /jwks", h.jwks)
	h.mux.HandleFunc("GET /userinfo", h.userinfo)
	return h
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

// SetGroupsInIDToken turns the groups claim in ID tokens on or off. When off,
// groups come only from the userinfo endpoint.
func (p *Provider) SetGroupsInIDToken(on bool) {
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	p.h.groupsID = on
}

// SetJWTAccessTokens makes the token endpoint issue signed JWT access tokens
// that carry the groups claim, in place of opaque ones. Userinfo accepts both.
func (p *Provider) SetJWTAccessTokens(on bool) {
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	p.h.jwtAccess = on
}

// SetGroupsInAccessTokens puts the user's groups claim in every access
// token AccessToken signs after the call, as a provider that sends groups in
// access tokens does. Off by default.
func (p *Provider) SetGroupsInAccessTokens(on bool) {
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	p.h.groupsAccess = on
}

// SetIDTokenClaim puts claim with value in every ID token issued after the
// call, replacing any claim of that name. Tests use it for malformed claims.
func (p *Provider) SetIDTokenClaim(claim string, value any) {
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	if p.h.idExtra == nil {
		p.h.idExtra = map[string]any{}
	}
	p.h.idExtra[claim] = value
}

// SetGroups replaces the groups of the user with sub for every sign-in after
// the call, as when the provider's administrator changes a membership.
func (p *Provider) SetGroups(sub string, groups ...string) {
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	for i, u := range p.h.users {
		if u.Sub == sub {
			p.h.users[i].Groups = append([]string{}, groups...)
		}
	}
}

// UserinfoCalls returns how many userinfo requests the provider answered.
func (p *Provider) UserinfoCalls() int {
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	return p.h.userinfos
}

// AccessToken returns a signed JWT access token for u, valid for one hour.
func (p *Provider) AccessToken(u User, aud string, scopes ...string) string {
	return p.AccessTokenAt(u, aud, p.h.now().Add(tokenLifetime), scopes...)
}

// AccessTokenAt is AccessToken with a chosen expiry, for example one in the past.
func (p *Provider) AccessTokenAt(u User, aud string, exp time.Time, scopes ...string) string {
	return p.h.accessToken(u, aud, exp, scopes)
}

func (h *handler) sign(claims map[string]any) string {
	raw, err := jwt.Signed(h.signer).Claims(claims).Serialize()
	if err != nil {
		panic("oidctest: sign: " + err.Error())
	}
	return raw
}

func (h *handler) accessToken(u User, aud string, exp time.Time, scopes []string) string {
	claims := map[string]any{
		"iss":   h.issuer,
		"sub":   u.Sub,
		"aud":   aud,
		"iat":   h.now().Unix(),
		"exp":   exp.Unix(),
		"scope": strings.Join(scopes, " "),
	}
	h.mu.Lock()
	if h.groupsAccess {
		claims["groups"] = nonNil(u.Groups)
	}
	h.mu.Unlock()
	return h.sign(claims)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func (h *handler) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                h.issuer,
		"authorization_endpoint":                h.issuer + "/authorize",
		"token_endpoint":                        h.issuer + "/token",
		"jwks_uri":                              h.issuer + "/jwks",
		"userinfo_endpoint":                     h.issuer + "/userinfo",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
		"grant_types_supported":                 []string{"authorization_code"},
		"scopes_supported":                      []string{"openid", "profile", "groups"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"},
	})
}

func (h *handler) jwks(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
		{Key: &h.key.PublicKey, KeyID: keyID, Algorithm: string(jose.RS256), Use: "sig"},
	}})
}

// validateAuthorize returns a message for the first problem in an authorize
// request, or "" when the request is valid. Both /authorize and /authorize/pick use it.
func (h *handler) validateAuthorize(q url.Values) string {
	switch {
	case q.Get("response_type") != "code":
		return "response_type must be code"
	case q.Get("client_id") != h.clientID:
		return "unknown client_id"
	case q.Get("redirect_uri") == "":
		return "redirect_uri is required"
	case q.Get("state") == "":
		return "state is required"
	case q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256":
		return "code_challenge with method S256 is required"
	}
	return ""
}

// authorizeParams are the authorize request parameters pick needs again.
var authorizeParams = []string{"response_type", "client_id", "redirect_uri", "state", "nonce", "code_challenge", "code_challenge_method"}

// authorize checks the request and renders one link per user, then a form
// for someone new.
func (h *handler) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if msg := h.validateAuthorize(q); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	var b strings.Builder
	b.WriteString("<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\">" +
		"<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">" +
		// An empty icon, so a browser does not ask for /favicon.ico and log a 404.
		"<link rel=\"icon\" href=\"data:,\">" +
		"<title>Fake sign-in (development only)</title></head><body>" +
		"<h1>Fake sign-in</h1><p>Development provider. Pick a made-up person.</p><ul>")
	h.mu.Lock()
	users := slices.Clone(h.users)
	h.mu.Unlock()
	for _, u := range users {
		v := url.Values{}
		for _, k := range authorizeParams {
			v.Set(k, q.Get(k))
		}
		v.Set("sub", u.Sub)
		b.WriteString("<li><a href=\"/authorize/pick?" + html.EscapeString(v.Encode()) + "\">" +
			html.EscapeString(u.Name) + "</a></li>")
	}
	b.WriteString("</ul>")
	// Someone new: any name signs in as a family member whose sub is "new:"
	// and the name. An end-to-end test that needs a person of its own uses it.
	b.WriteString(`<form method="get" action="/authorize/pick">`)
	for _, k := range authorizeParams {
		b.WriteString(`<input type="hidden" name="` + k + `" value="` + html.EscapeString(q.Get(k)) + `">`)
	}
	b.WriteString(`<label>Name <input name="name" maxlength="60" required></label> ` +
		`<button type="submit">Sign in as someone new</button></form></body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(b.String()))
}

func randomString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("oidctest: random: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func (h *handler) user(sub string) (User, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, u := range h.users {
		if u.Sub == sub {
			return u, true
		}
	}
	return User{}, false
}

// pick issues a code for the chosen user, or for someone new named by the
// name parameter, and redirects back.
func (h *handler) pick(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	u, ok := h.user(q.Get("sub"))
	if name := strings.TrimSpace(q.Get("name")); q.Get("sub") == "" && name != "" && len([]rune(name)) <= 60 {
		u, ok = User{Sub: "new:" + name, Name: name, Groups: []string{"family"}}, true
	}
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if msg := h.validateAuthorize(q); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	if !ok || err != nil {
		http.Error(w, "unknown user or bad redirect_uri", http.StatusBadRequest)
		return
	}
	code := randomString(32)
	h.mu.Lock()
	h.codes[code] = authCode{
		user:        u,
		redirectURI: q.Get("redirect_uri"),
		challenge:   q.Get("code_challenge"),
		nonce:       q.Get("nonce"),
		expires:     h.now().Add(codeLifetime),
	}
	h.mu.Unlock()
	rq := redirect.Query()
	rq.Set("code", code)
	rq.Set("state", q.Get("state"))
	redirect.RawQuery = rq.Encode()
	// Any redirect_uri is accepted on purpose: this is a test fake.
	http.Redirect(w, r, redirect.String(), http.StatusFound) //nolint:gosec // open redirect is the fake's contract
}

func (h *handler) clientAuthOK(r *http.Request) bool {
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	} else if un, err := url.QueryUnescape(id); err == nil {
		id = un
		if sn, err := url.QueryUnescape(secret); err == nil {
			secret = sn
		}
	}
	idOK := subtle.ConstantTimeCompare([]byte(id), []byte(h.clientID)) == 1
	secretOK := subtle.ConstantTimeCompare([]byte(secret), []byte(h.clientSecret)) == 1
	return idOK && secretOK
}

func (h *handler) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "unreadable form")
		return
	}
	if !h.clientAuthOK(r) {
		w.Header().Set("WWW-Authenticate", `Basic realm="fake-oidc"`)
		oauthError(w, http.StatusUnauthorized, "invalid_client", "wrong client credentials")
		return
	}
	if r.PostForm.Get("grant_type") != "authorization_code" {
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "only authorization_code")
		return
	}
	// Take the code out first, so every attempt uses it up.
	h.mu.Lock()
	ac, ok := h.codes[r.PostForm.Get("code")]
	delete(h.codes, r.PostForm.Get("code"))
	groups := h.groupsID
	jwtAccess := h.jwtAccess
	extra := maps.Clone(h.idExtra)
	h.mu.Unlock()
	if !ok || h.now().After(ac.expires) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "unknown, used, or expired code")
		return
	}
	if r.PostForm.Get("redirect_uri") != ac.redirectURI {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "redirect_uri differs from the authorize request")
		return
	}
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(got), []byte(ac.challenge)) != 1 {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "PKCE verifier does not match")
		return
	}
	now := h.now()
	claims := map[string]any{
		"iss":   h.issuer,
		"sub":   ac.user.Sub,
		"aud":   h.clientID,
		"iat":   now.Unix(),
		"exp":   now.Add(tokenLifetime).Unix(),
		"nonce": ac.nonce,
		"name":  ac.user.Name,
	}
	if ac.user.Picture != "" {
		claims["picture"] = ac.user.Picture
	}
	if groups {
		claims["groups"] = nonNil(ac.user.Groups)
	}
	maps.Copy(claims, extra)
	access := randomString(32)
	if jwtAccess {
		access = h.sign(map[string]any{
			"iss":    h.issuer,
			"sub":    ac.user.Sub,
			"aud":    h.clientID,
			"iat":    now.Unix(),
			"exp":    now.Add(tokenLifetime).Unix(),
			"jti":    randomString(16),
			"groups": nonNil(ac.user.Groups),
		})
	}
	h.mu.Lock()
	h.tokens[access] = ac.user
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access,
		"token_type":   "Bearer",
		"expires_in":   int(tokenLifetime.Seconds()),
		"id_token":     h.sign(claims),
	})
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (h *handler) userinfo(w http.ResponseWriter, r *http.Request) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	h.mu.Lock()
	u, found := h.tokens[tok]
	h.userinfos++
	h.mu.Unlock()
	if !ok || !found {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		oauthError(w, http.StatusUnauthorized, "invalid_token", "unknown access token")
		return
	}
	out := map[string]any{"sub": u.Sub, "name": u.Name, "groups": nonNil(u.Groups)}
	if u.Picture != "" {
		out["picture"] = u.Picture
	}
	writeJSON(w, http.StatusOK, out)
}
