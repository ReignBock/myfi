package auth_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/money"
)

// signedIn returns an app with Jordan signed in on a.Client.
func signedIn(t *testing.T) *app {
	t.Helper()
	a := newApp(t)
	a.signIn(a.Client, "/", "Jordan")
	if status, _ := a.me(a.Client); status != http.StatusOK {
		t.Fatalf("me after sign-in: %d", status)
	}
	return a
}

func (a *app) post(path, origin string) int {
	a.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, a.TS.URL+path, strings.NewReader("{}"))
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, _ := a.do(a.Client, req)
	return resp.StatusCode
}

// meWith sends GET /api/v1/me with only a session cookie of the given value.
func (a *app) meWith(value string) int {
	a.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, a.TS.URL+"/api/v1/me", nil)
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("Cookie", sessionCookie+"="+value)
	resp, _ := a.do(a.bareClient(), req)
	return resp.StatusCode
}

func TestLogout(t *testing.T) {
	t.Parallel()
	a := signedIn(t)
	old := a.cookie(a.Client, sessionCookie)
	if old == nil {
		t.Fatal("no session cookie")
	}
	if status := a.post("/auth/logout", a.TS.URL); status != http.StatusNoContent {
		t.Fatalf("logout: %d, want 204", status)
	}
	if ck := a.cookie(a.Client, sessionCookie); ck != nil {
		t.Errorf("cookie still in the jar after logout: %+v", ck)
	}
	if status := a.meWith(old.Value); status != http.StatusUnauthorized {
		t.Errorf("old cookie after logout: %d, want 401", status)
	}
	if n := a.count(`select count(*) from sessions`); n != 0 {
		t.Errorf("%d sessions after logout", n)
	}
}

func TestSessionIdleExpiry(t *testing.T) {
	t.Parallel()
	a := signedIn(t)
	a.Clock.Set(29 * day)
	if status, _ := a.me(a.Client); status != http.StatusOK {
		t.Fatalf("29 days idle: %d, want 200", status)
	}
	// Last seen at day 29. Day 60 is 31 days idle.
	a.Clock.Set(60 * day)
	if status, _ := a.me(a.Client); status != http.StatusUnauthorized {
		t.Fatalf("31 days idle: %d, want 401", status)
	}
}

func TestSessionIdleExpiryFromStoredLastSeen(t *testing.T) {
	t.Parallel()
	a := signedIn(t)
	a.exec(`update sessions set last_seen_at = now() - interval '31 days'`)
	if status, _ := a.me(a.Client); status != http.StatusUnauthorized {
		t.Fatalf("last seen 31 days ago: %d, want 401", status)
	}
}

func TestSessionAbsoluteExpiry(t *testing.T) {
	t.Parallel()
	a := signedIn(t)
	for _, d := range []time.Duration{29, 58, 87} {
		a.Clock.Set(d * day)
		if status, _ := a.me(a.Client); status != http.StatusOK {
			t.Fatalf("day %d: %d, want 200", d, status)
		}
	}
	a.Clock.Set(91 * day)
	if status, _ := a.me(a.Client); status != http.StatusUnauthorized {
		t.Fatalf("day 91: %d, want 401", status)
	}
}

func TestLastSeenRefreshedAtMostHourly(t *testing.T) {
	t.Parallel()
	a := signedIn(t)
	lastSeen := func() time.Time {
		var ts time.Time
		if err := a.DB.QueryRow(context.Background(), `select last_seen_at from sessions`).Scan(&ts); err != nil {
			t.Fatal(err)
		}
		return ts
	}
	first := lastSeen()
	a.Clock.Set(30 * time.Minute)
	a.me(a.Client)
	if got := lastSeen(); !got.Equal(first) {
		t.Errorf("last_seen_at moved after 30 minutes: %v to %v", first, got)
	}
	a.Clock.Set(2 * time.Hour)
	a.me(a.Client)
	if got := lastSeen(); got.Sub(first) < 2*time.Hour-time.Minute {
		t.Errorf("last_seen_at not refreshed after 2 hours: %v to %v", first, got)
	}
}

func TestUnsafeMethodNeedsOrigin(t *testing.T) {
	t.Parallel()
	a := signedIn(t)
	for _, origin := range []string{"", "null", "https://evil.example", strings.Replace(a.TS.URL, "https://", "http://", 1)} {
		if status := a.post("/api/v1/me", origin); status != http.StatusForbidden {
			t.Errorf("POST /api/v1/me with Origin %q: %d, want 403", origin, status)
		}
		if status := a.post("/auth/logout", origin); status != http.StatusForbidden {
			t.Errorf("POST /auth/logout with Origin %q: %d, want 403", origin, status)
		}
	}
	if status, _ := a.me(a.Client); status != http.StatusOK {
		t.Fatalf("session lost after refused logouts: %d", status)
	}
	// The right Origin passes the check and reaches the API (no such operation).
	if status := a.post("/api/v1/me", a.TS.URL); status == http.StatusForbidden {
		t.Errorf("POST with the right Origin: 403")
	}
}

func TestOriginNormalization(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		public, origin string
		ok             bool
	}{
		{"https://myfi.example:443", "https://myfi.example", true},
		{"https://myfi.example", "https://myfi.example:443", true},
		{"https://myfi.example", "HTTPS://MyFi.Example", true},
		{"http://localhost:80", "http://localhost", true},
		{"https://myfi.example:8443", "https://myfi.example:8443", true},
		{"https://myfi.example:8443", "https://myfi.example", false},
		{"https://myfi.example", "http://myfi.example", false},
		{"https://myfi.example", "https://evil.example", false},
		{"https://myfi.example", "https://myfi.example.evil.example", false},
		{"https://myfi.example", "null", false},
		{"https://myfi.example", "", false},
		{"https://myfi.example", "https://myfi.example/path", false},
	} {
		pub, err := url.Parse(tc.public)
		if err != nil {
			t.Fatal(err)
		}
		if got := auth.SameOrigin(pub, tc.origin); got != tc.ok {
			t.Errorf("public %s, Origin %q: %v, want %v", tc.public, tc.origin, got, tc.ok)
		}
	}
}

func TestRemovedPersonSessionRejected(t *testing.T) {
	t.Parallel()
	a := signedIn(t)
	a.exec(`update people set access_removed_at = now() where sub = 'jordan'`)
	if status, _ := a.me(a.Client); status != http.StatusUnauthorized {
		t.Fatalf("me after access removed: %d, want 401", status)
	}
}

func TestDeleteSessionsFor(t *testing.T) {
	t.Parallel()
	a := signedIn(t)
	var id int64
	if err := a.DB.QueryRow(context.Background(), `select id from people where sub = 'jordan'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	other := a.newClient()
	a.signIn(other, "/", "Casey")
	if err := a.Auth.DeleteSessionsFor(context.Background(), money.PersonID(id)); err != nil {
		t.Fatal(err)
	}
	if status, _ := a.me(a.Client); status != http.StatusUnauthorized {
		t.Errorf("Jordan after DeleteSessionsFor: %d, want 401", status)
	}
	if status, _ := a.me(other); status != http.StatusOK {
		t.Errorf("Casey after Jordan's sessions were deleted: %d, want 200", status)
	}
}

// NewSessions needs only the database, so package admin can end sessions
// without loading the provider.
func TestNewSessionsDeletesSessionsFor(t *testing.T) {
	t.Parallel()
	a := signedIn(t)
	var id int64
	if err := a.DB.QueryRow(context.Background(), `select id from people where sub = 'jordan'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := auth.NewSessions(a.DB).DeleteSessionsFor(context.Background(), money.PersonID(id)); err != nil {
		t.Fatal(err)
	}
	if status, _ := a.me(a.Client); status != http.StatusUnauthorized {
		t.Errorf("Jordan after NewSessions.DeleteSessionsFor: %d, want 401", status)
	}
}

func TestMalformedCookieIsAnonymous(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	for _, v := range []string{"x", "not base64!", strings.Repeat("A", 43)} {
		if status := a.meWith(v); status != http.StatusUnauthorized {
			t.Errorf("cookie %q: %d, want 401", v, status)
		}
	}
}
