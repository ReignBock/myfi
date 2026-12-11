package oidctest_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/oidctest"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// signIn drives the flow the way the app will: go-oidc discovery, oauth2 with PKCE.
func signIn(t *testing.T, p *oidctest.Provider, name string) (*oauth2.Token, *oidc.IDToken, *oidc.Provider) {
	t.Helper()
	ctx := context.Background()
	prov, err := oidc.NewProvider(ctx, p.URL)
	if err != nil {
		t.Fatal(err)
	}
	conf := oauth2.Config{
		ClientID:     p.ClientID,
		ClientSecret: p.ClientSecret,
		Endpoint:     prov.Endpoint(),
		RedirectURL:  testRedirect,
		Scopes:       []string{oidc.ScopeOpenID, "profile"},
	}
	verifier := oauth2.GenerateVerifier()
	// authorizeAs builds its own request; reuse its URL shape with the library's verifier.
	code := authorizeAs(t, p, name, verifier, "nonce-1")
	tok, err := conf.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := tok.Extra("id_token").(string)
	idt, err := prov.Verifier(&oidc.Config{ClientID: p.ClientID}).Verify(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	return tok, idt, prov
}

func TestFullCodeFlow(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	_, idt, _ := signIn(t, p, "Admin Avery")
	var c struct {
		Name   string   `json:"name"`
		Nonce  string   `json:"nonce"`
		Groups []string `json:"groups"`
	}
	if err := idt.Claims(&c); err != nil {
		t.Fatal(err)
	}
	if idt.Subject != "admin-avery" || c.Name != "Admin Avery" || c.Nonce != "nonce-1" {
		t.Errorf("claims = %+v, sub %s", c, idt.Subject)
	}
	if !slices.Equal(c.Groups, []string{"admins", "family"}) {
		t.Errorf("groups = %v", c.Groups)
	}
}

func TestCodeIsSingleUse(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	v := "verifier-verifier-verifier-verifier-verifier-1"
	code := authorizeAs(t, p, "Casey", v, "n")
	first := exchange(t, p, code, v)
	_ = first.Body.Close()
	if first.StatusCode != http.StatusOK {
		t.Fatalf("first exchange status %d", first.StatusCode)
	}
	second := exchange(t, p, code, v)
	_ = second.Body.Close()
	if second.StatusCode != http.StatusBadRequest {
		t.Fatalf("second exchange status %d, want 400", second.StatusCode)
	}
}

func TestWrongClientSecret(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	v := "verifier-verifier-verifier-verifier-verifier-1"
	code := authorizeAs(t, p, "Casey", v, "n")
	p.ClientSecret = "nope"
	resp := exchange(t, p, code, v)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", resp.StatusCode)
	}
}

func TestUserinfoCarriesGroupsWhenIDTokenDoesNot(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	p.SetGroupsInIDToken(false)
	tok, idt, prov := signIn(t, p, "Riley")
	var c map[string]any
	if err := idt.Claims(&c); err != nil {
		t.Fatal(err)
	}
	if _, has := c["groups"]; has {
		t.Errorf("ID token has groups: %v", c["groups"])
	}
	ui, err := prov.UserInfo(context.Background(), oauth2.StaticTokenSource(tok))
	if err != nil {
		t.Fatal(err)
	}
	var u struct {
		Groups []string `json:"groups"`
	}
	if err := ui.Claims(&u); err != nil {
		t.Fatal(err)
	}
	if ui.Subject != "riley" || !slices.Equal(u.Groups, []string{"family"}) {
		t.Errorf("userinfo = %s %v", ui.Subject, u.Groups)
	}
}

func TestAuthorizeRejectsMissingPKCE(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	u := strings.Replace(authorizeURL(p, "v", "n"), "code_challenge_method=S256", "code_challenge_method=plain", 1)
	resp := get(t, http.DefaultClient, u)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", resp.StatusCode)
	}
}

func TestAccessTokenAtExpired(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	raw := p.AccessTokenAt(oidctest.Jordan, "api", time.Now().Add(-time.Minute), "read:splits")
	prov, err := oidc.NewProvider(context.Background(), p.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = prov.Verifier(&oidc.Config{ClientID: "api"}).Verify(context.Background(), raw)
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("err = %v, want expired", err)
	}
}

func TestPickRevalidatesAuthorizeRules(t *testing.T) {
	t.Parallel()
	p := oidctest.Start(t)
	good := url.Values{
		"response_type":         {"code"},
		"client_id":             {p.ClientID},
		"redirect_uri":          {testRedirect},
		"state":                 {"st1"},
		"code_challenge":        {challenge("v")},
		"code_challenge_method": {"S256"},
		"sub":                   {"jordan"},
	}
	cases := map[string]func(url.Values){
		"missing state":   func(v url.Values) { v.Del("state") },
		"wrong client_id": func(v url.Values) { v.Set("client_id", "other") },
		"plain method":    func(v url.Values) { v.Set("code_challenge_method", "plain") },
		"wrong response":  func(v url.Values) { v.Set("response_type", "token") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			v := url.Values{}
			for k, vs := range good {
				v[k] = vs
			}
			mutate(v)
			resp := get(t, noRedirect(), p.URL+"/authorize/pick?"+v.Encode())
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status %d, want 400", resp.StatusCode)
			}
			if loc := resp.Header.Get("Location"); loc != "" {
				t.Errorf("redirected to %s, so a code was issued", loc)
			}
		})
	}
	resp := get(t, noRedirect(), p.URL+"/authorize/pick?"+good.Encode())
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("valid pick status %d, want 302", resp.StatusCode)
	}
}
