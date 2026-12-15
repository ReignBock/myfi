package oidctest_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/oidctest"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// get issues a GET with the test context.
func get(t testing.TB, c *http.Client, u string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func getJSON(t *testing.T, u string, into any) {
	t.Helper()
	resp := get(t, http.DefaultClient, u)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d", u, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryListsEndpoints(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	var d map[string]any
	getJSON(t, p.URL+"/.well-known/openid-configuration", &d)
	want := map[string]string{
		"issuer":                 p.URL,
		"authorization_endpoint": p.URL + "/authorize",
		"token_endpoint":         p.URL + "/token",
		"jwks_uri":               p.URL + "/jwks",
		"userinfo_endpoint":      p.URL + "/userinfo",
	}
	for k, v := range want {
		if d[k] != v {
			t.Errorf("%s = %v, want %s", k, d[k], v)
		}
	}
	lists := map[string][]any{
		"scopes_supported":                      {"openid", "profile", "groups"},
		"token_endpoint_auth_methods_supported": {"client_secret_basic", "client_secret_post"},
	}
	for k, v := range lists {
		if got, _ := d[k].([]any); !slices.Equal(got, v) {
			t.Errorf("%s = %v, want %v", k, d[k], v)
		}
	}
}

func TestTokenRejectsPKCEMismatch(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	code := authorizeAs(t, p, "Jordan", "right-verifier-right-verifier-right-verifier-1", "n1")
	resp := exchange(t, p, code, "wrong-verifier-wrong-verifier-wrong-verifier-1")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestAccessTokenVerifiesAgainstJWKS(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	raw := p.AccessToken(oidctest.Jordan, "myfi-api", "read:splits", "write:splits")
	tok, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		t.Fatal(err)
	}
	var keys jose.JSONWebKeySet
	getJSON(t, p.URL+"/jwks", &keys)
	var claims struct {
		Iss   string          `json:"iss"`
		Sub   string          `json:"sub"`
		Aud   jwt.Audience    `json:"aud"`
		Scope string          `json:"scope"`
		Extra json.RawMessage `json:"-"`
	}
	kid := tok.Headers[0].KeyID
	found := keys.Key(kid)
	if len(found) != 1 {
		t.Fatalf("kid %q not in JWKS", kid)
	}
	if err := tok.Claims(found[0], &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Iss != p.URL || claims.Sub != "jordan" {
		t.Errorf("iss/sub = %s/%s", claims.Iss, claims.Sub)
	}
	if len(claims.Aud) != 1 || claims.Aud[0] != "myfi-api" {
		t.Errorf("aud = %v", claims.Aud)
	}
	if claims.Scope != "read:splits write:splits" {
		t.Errorf("scope = %q", claims.Scope)
	}
}

// helpers shared by later tests

func challenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func noRedirect() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

const testRedirect = "http://app.test/callback"

func authorizeURL(p *oidctest.Provider, verifier, nonce string) string {
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {p.ClientID},
		"redirect_uri":          {testRedirect},
		"state":                 {"st1"},
		"nonce":                 {nonce},
		"scope":                 {"openid profile"},
		"code_challenge":        {challenge(verifier)},
		"code_challenge_method": {"S256"},
	}
	return p.URL + "/authorize?" + q.Encode()
}

// authorizeAs loads the user list, follows the link whose text is name, and returns the code.
func authorizeAs(t *testing.T, p *oidctest.Provider, name, verifier, nonce string) string {
	t.Helper()
	c := noRedirect()
	resp := get(t, c, authorizeURL(p, verifier, nonce))
	body := new(strings.Builder)
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		body.Write(buf[:n])
		if err != nil {
			break
		}
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorize status %d: %s", resp.StatusCode, body)
	}
	page := body.String()
	marker := ">" + name + "</a>"
	i := strings.Index(page, marker)
	if i < 0 {
		t.Fatalf("no link for %q in %s", name, page)
	}
	start := strings.LastIndex(page[:i], `href="`)
	href := page[start+len(`href="`) : strings.Index(page[start+6:], `"`)+start+6]
	href = strings.ReplaceAll(href, "&amp;", "&")
	resp = get(t, c, p.URL+href)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("link status %d", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if loc.Query().Get("state") != "st1" {
		t.Errorf("state = %q", loc.Query().Get("state"))
	}
	return loc.Query().Get("code")
}

func exchange(t *testing.T, p *oidctest.Provider, code, verifier string) *http.Response {
	t.Helper()
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {testRedirect},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, p.URL+"/token", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(p.ClientID, p.ClientSecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestSomeoneNewSignsIn(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	verifier := "new-person-verifier-new-person-verifier-new-person-1"
	c := noRedirect()

	resp := get(t, c, authorizeURL(p, verifier, "n1"))
	page := new(strings.Builder)
	if _, err := io.Copy(page, resp.Body); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !strings.Contains(page.String(), `<form method="get" action="/authorize/pick">`) {
		t.Fatalf("no form for someone new in %s", page)
	}

	u, err := url.Parse(authorizeURL(p, verifier, "n1"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("name", " Bank phone-dark ")
	resp = get(t, c, p.URL+"/authorize/pick?"+q.Encode())
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("pick status %d", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	resp = exchange(t, p, loc.Query().Get("code"), verifier)
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, p.URL+"/userinfo", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var info struct {
		Sub    string   `json:"sub"`
		Name   string   `json:"name"`
		Groups []string `json:"groups"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	if info.Sub != "new:Bank phone-dark" || info.Name != "Bank phone-dark" || !slices.Equal(info.Groups, []string{"family"}) {
		t.Errorf("userinfo = %+v", info)
	}
}

func TestSomeoneNewNeedsAName(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	u, err := url.Parse(authorizeURL(p, "blank-name-verifier-blank-name-verifier-blank-1", "n1"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("name", "  ")
	resp := get(t, noRedirect(), p.URL+"/authorize/pick?"+q.Encode())
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", resp.StatusCode)
	}
}

func TestAccessTokenGroups(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	groups := func(raw string) ([]string, bool) {
		t.Helper()
		tok, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256})
		if err != nil {
			t.Fatal(err)
		}
		var claims map[string]any
		if err := tok.UnsafeClaimsWithoutVerification(&claims); err != nil {
			t.Fatal(err)
		}
		raw2, ok := claims["groups"].([]any)
		var out []string
		for _, g := range raw2 {
			s, _ := g.(string)
			out = append(out, s)
		}
		return out, ok
	}
	if _, ok := groups(p.AccessToken(oidctest.Jordan, "myfi-api")); ok {
		t.Error("groups claim before SetGroupsInAccessTokens")
	}
	p.SetGroupsInAccessTokens(true)
	u := oidctest.Jordan
	u.Groups = []string{"other"}
	if got, ok := groups(p.AccessToken(u, "myfi-api")); !ok || len(got) != 1 || got[0] != "other" {
		t.Errorf("groups = %v, %v", got, ok)
	}
}
