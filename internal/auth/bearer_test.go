package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/oidctest"
)

const apiAudience = "myfi-api"

// bearerReply is the part of a response the bearer tests read.
type bearerReply struct {
	StatusCode int
	Header     http.Header
}

// bearerGet calls GET /api/v1/me with an Authorization header and no cookies.
func (a *app) bearerGet(header string, cookie *http.Cookie) (*bearerReply, string) {
	a.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, a.TS.URL+"/api/v1/me", nil)
	if err != nil {
		a.t.Fatal(err)
	}
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := a.bareClient().Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return &bearerReply{StatusCode: resp.StatusCode, Header: resp.Header}, sb.String()
}

// assertUnauthorized checks the 401 shape: challenge header and a problem body
// that holds neither the token nor any verification error text.
func assertUnauthorized(t *testing.T, resp *bearerReply, body, token string) {
	t.Helper()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401: %s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("WWW-Authenticate"); got != "Bearer" {
		t.Errorf("WWW-Authenticate = %q, want Bearer", got)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q", ct)
	}
	if token != "" && strings.Contains(body, token) {
		t.Error("the token reached the response body")
	}
	for _, leak := range []string{"oidc:", "signature", "expired", "audience", "issuer", "failed to verify"} {
		if strings.Contains(strings.ToLower(body), leak) {
			t.Errorf("body leaks verification detail %q: %s", leak, body)
		}
	}
}

// personWithRow signs name in so the person row exists, then returns.
func (a *app) personWithRow(name string) {
	a.t.Helper()
	a.signIn(a.newClient(), "", name)
}

func TestBearerReadsMe(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	tok := a.P.AccessToken(oidctest.Jordan, apiAudience, "read:splits")
	resp, body := a.bearerGet("Bearer "+tok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var me map[string]any
	if err := json.Unmarshal([]byte(body), &me); err != nil {
		t.Fatal(err)
	}
	person, _ := me["person"].(map[string]any)
	if me["kind"] != "person" || person["name"] != "Jordan" {
		t.Errorf("me = %v", me)
	}
	// The scheme name is case-insensitive.
	if resp, body := a.bearerGet("bEaReR "+tok, nil); resp.StatusCode != http.StatusOK {
		t.Errorf("lowercase scheme: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(a.Logs.String(), tok) {
		t.Error("the token reached the log")
	}
}

func TestBearerMissingScope(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	for name, tok := range map[string]string{
		"other scope": a.P.AccessToken(oidctest.Jordan, apiAudience, "write:splits"),
		"no scope":    a.P.AccessToken(oidctest.Jordan, apiAudience),
	} {
		if resp, body := a.bearerGet("Bearer "+tok, nil); resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403: %s", name, resp.StatusCode, body)
		}
	}
}

func TestBearerWrongAudience(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	tok := a.P.AccessToken(oidctest.Jordan, "someone-else", "read:splits")
	resp, body := a.bearerGet("Bearer "+tok, nil)
	assertUnauthorized(t, resp, body, tok)
}

func TestBearerExpired(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	tok := a.P.AccessTokenAt(oidctest.Jordan, apiAudience, time.Now().Add(-time.Hour), "read:splits")
	resp, body := a.bearerGet("Bearer "+tok, nil)
	assertUnauthorized(t, resp, body, tok)
}

func TestBearerWrongIssuer(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	other := oidctest.Start(t)
	tok := other.AccessToken(oidctest.Jordan, apiAudience, "read:splits")
	resp, body := a.bearerGet("Bearer "+tok, nil)
	assertUnauthorized(t, resp, body, tok)
}

func TestBearerUnknownSub(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	tok := a.P.AccessToken(oidctest.Casey, apiAudience, "read:splits")
	resp, body := a.bearerGet("Bearer "+tok, nil)
	assertUnauthorized(t, resp, body, tok)
}

func TestRemovedAccessTokenRejected(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	tok := a.P.AccessToken(oidctest.Jordan, apiAudience, "read:splits")
	if resp, body := a.bearerGet("Bearer "+tok, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("before removal: %d %s", resp.StatusCode, body)
	}
	a.exec(`update people set access_removed_at = now() where sub = 'jordan'`)
	resp, body := a.bearerGet("Bearer "+tok, nil)
	assertUnauthorized(t, resp, body, tok)
}

func TestAdminSubTokenRejected(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.signIn(a.newClient(), "", "Admin Avery")
	if n := a.count(`select count(*) from people`); n != 0 {
		t.Fatalf("%d person rows for an admin", n)
	}
	tok := a.P.AccessToken(oidctest.AdminAvery, apiAudience, "read:splits")
	resp, body := a.bearerGet("Bearer "+tok, nil)
	assertUnauthorized(t, resp, body, tok)
}

func TestBearerMalformedHeader(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	for _, h := range []string{"Bearer", "Bearer ", "Bearer not-a-jwt", "Basic dXNlcjpwYXNz", "Bearer a b"} {
		resp, body := a.bearerGet(h, nil)
		assertUnauthorized(t, resp, body, "")
		if t.Failed() {
			t.Fatalf("header %q", h)
		}
	}
}

func TestBearerIgnoresCookie(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.signIn(a.Client, "", "Jordan")
	if status, _ := a.me(a.Client); status != http.StatusOK {
		t.Fatalf("cookie alone: %d", status)
	}
	ck := a.cookie(a.Client, sessionCookie)
	if ck == nil {
		t.Fatal("no session cookie")
	}
	resp, body := a.bearerGet("Bearer garbage", ck)
	assertUnauthorized(t, resp, body, "")
}

func TestBearerNeedsNoOrigin(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	tok := a.P.AccessToken(oidctest.Jordan, apiAudience, "read:splits")

	var got auth.Principal
	reached := false
	h := a.Auth.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reached = true
		got, _ = auth.FromContext(r.Context())
	}))
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/anything", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !reached || rec.Code != http.StatusOK {
		t.Fatalf("bearer POST without Origin: reached=%v status=%d", reached, rec.Code)
	}
	if got.Kind != auth.KindPerson || got.Via != auth.ViaToken || got.Sub != "jordan" || got.Name != "Jordan" ||
		got.PersonID == 0 || len(got.Scopes) != 1 || got.Scopes[0] != "read:splits" {
		t.Errorf("principal = %+v", got)
	}

	// A cookie POST without Origin still gets 403.
	req = httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/anything", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "x", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cookie POST without Origin: %d", rec.Code)
	}

	// An empty Authorization header is no header: the cookie POST still
	// gets the Origin check.
	req = httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/anything", nil)
	req.Header["Authorization"] = []string{""}
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "x", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cookie POST with an empty Authorization header and no Origin: %d", rec.Code)
	}
}

func TestBearerFailureLogsFixedReason(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	tok := a.P.AccessToken(oidctest.Jordan, "someone-else", "read:splits")
	a.bearerGet("Bearer "+tok, nil)
	logs := a.Logs.String()
	if !strings.Contains(logs, `"level":"DEBUG"`) || !strings.Contains(logs, "bearer token rejected") {
		t.Errorf("no debug line for the rejection: %s", logs)
	}
	if strings.Contains(logs, tok) {
		t.Error("the token reached the log")
	}
}
