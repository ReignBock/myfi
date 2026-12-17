package auth_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/config"
	"github.com/ReignBock/myfi/internal/httpserver"
	"github.com/ReignBock/myfi/internal/oidctest"
	"github.com/ReignBock/myfi/internal/splits"
	"github.com/ReignBock/myfi/internal/testdb"
)

const (
	sessionCookie = "__Host-myfi_session"
	loginCookie   = "__Host-myfi_login"
	day           = 24 * time.Hour
)

// lockedBuffer collects log output written from server goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// clock is a settable time source shared with the server goroutines.
type clock struct {
	mu     sync.Mutex
	offset time.Duration
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.offset)
}

// Set puts the clock at d after the real time.
func (c *clock) Set(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.offset = d
}

// app is the server under test on https, signed in through the fake provider.
type app struct {
	t          *testing.T
	P          *oidctest.Provider
	DB         *pgxpool.Pool
	TS         *httptest.Server
	Auth       *auth.Auth
	Client     *http.Client
	Clock      *clock
	Logs       *lockedBuffer
	setCookies []*http.Cookie // from every redirect response, in order
}

func newApp(t *testing.T, users ...oidctest.User) *app {
	t.Helper()
	p := oidctest.Start(t, users...)
	pool := testdb.New(t)
	ts := httptest.NewUnstartedServer(nil)
	ts.StartTLS()
	t.Cleanup(ts.Close)
	pub, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		PublicURL: pub,
		OIDC: config.OIDC{
			Issuer:       p.URL,
			ClientID:     p.ClientID,
			ClientSecret: p.ClientSecret,
			GroupsClaim:  "groups",
			UserGroups:   []string{"family"},
			AdminGroups:  []string{"admins"},
			APIAudience:  "myfi-api",
		},
		TimeZone: time.UTC,
	}
	logs := &lockedBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	a, err := auth.New(context.Background(), cfg, pool)
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	a.Logger = logger
	clk := &clock{}
	auth.SetNow(a, clk.Now)
	sp := splits.NewService(pool, time.UTC, time.Now).WithAccessGroups(cfg.OIDC.UserGroups, cfg.OIDC.AdminGroups)
	ts.Config.Handler = httpserver.New(httpserver.Deps{
		Config: cfg,
		DB:     pool,
		Logger: logger,
		API:    a.Middleware(api.NewHandler(&api.Server{Splits: sp, Accounts: accounts.NewService(pool, nil, nil, time.UTC, time.Now).WithSplits(sp)}, logger)),
		Auth:   a.Routes(),
	})
	ap := &app{t: t, P: p, DB: pool, TS: ts, Auth: a, Clock: clk, Logs: logs}
	ap.Client = ap.newClient()
	return ap
}

// newClient trusts the test server, keeps cookies, and records the
// cookies each redirect response sets, so tests can check their attributes.
func (a *app) newClient() *http.Client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		a.t.Fatal(err)
	}
	c := a.bareClient()
	c.Jar = jar
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		a.setCookies = append(a.setCookies, req.Response.Cookies()...)
		if len(via) > 10 {
			return fmt.Errorf("too many redirects")
		}
		return nil
	}
	return c
}

func (a *app) get(c *http.Client, raw string) (*reply, string) {
	a.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, raw, nil)
	if err != nil {
		a.t.Fatal(err)
	}
	return a.do(c, req)
}

func (a *app) do(c *http.Client, req *http.Request) (*reply, string) {
	a.t.Helper()
	resp, err := c.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		a.t.Fatal(err)
	}
	return &reply{StatusCode: resp.StatusCode, URL: resp.Request.URL, Header: resp.Header}, string(b)
}

// startLogin opens /auth/login and returns the provider's link for the
// person named name.
func (a *app) startLogin(c *http.Client, ret, name string) string {
	a.t.Helper()
	target := a.TS.URL + "/auth/login"
	if ret != "" {
		target += "?return=" + url.QueryEscape(ret)
	}
	resp, body := a.get(c, target)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.URL.String(), a.P.URL+"/authorize") {
		a.t.Fatalf("login landed on %s with %d", resp.URL, resp.StatusCode)
	}
	re := regexp.MustCompile(`<a href="([^"]*)">` + regexp.QuoteMeta(html.EscapeString(name)) + `</a>`)
	m := re.FindStringSubmatch(body)
	if m == nil {
		a.t.Fatalf("no link for %q on the provider page", name)
	}
	return a.P.URL + html.UnescapeString(m[1])
}

// signIn runs the whole flow as name and returns the final response.
func (a *app) signIn(c *http.Client, ret, name string) *reply {
	a.t.Helper()
	link := a.startLogin(c, ret, name)
	resp, _ := a.get(c, link)
	return resp
}

// landed reports the path of the page the flow ended on, on the app's host.
func (a *app) landed(resp *reply) string {
	a.t.Helper()
	u := resp.URL
	if u.Scheme+"://"+u.Host != a.TS.URL {
		a.t.Fatalf("flow left the app: ended on %s", u)
	}
	return u.RequestURI()
}

// cookie returns the named cookie the jar holds for the app, if any.
func (a *app) cookie(c *http.Client, name string) *http.Cookie {
	u, _ := url.Parse(a.TS.URL)
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == name {
			return ck
		}
	}
	return nil
}

// setCookie returns the last Set-Cookie for name in any recorded redirect.
func (a *app) setCookie(name string) *http.Cookie {
	var out *http.Cookie
	for _, ck := range a.setCookies {
		if ck.Name == name {
			out = ck
		}
	}
	return out
}

func (a *app) me(c *http.Client) (int, map[string]any) {
	a.t.Helper()
	resp, body := a.get(c, a.TS.URL+"/api/v1/me")
	var out map[string]any
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			a.t.Fatalf("decode me: %v", err)
		}
	}
	return resp.StatusCode, out
}

func (a *app) count(query string, args ...any) int {
	a.t.Helper()
	var n int
	if err := a.DB.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		a.t.Fatalf("%s: %v", query, err)
	}
	return n
}

func (a *app) exec(query string, args ...any) {
	a.t.Helper()
	if _, err := a.DB.Exec(context.Background(), query, args...); err != nil {
		a.t.Fatalf("%s: %v", query, err)
	}
}

func TestSignInPerson(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	resp := a.signIn(a.Client, "/splits?month=2026-11", "Jordan")
	if got := a.landed(resp); got != "/splits?month=2026-11" {
		t.Fatalf("landed on %s", got)
	}

	var id int64
	var name string
	var groups []string
	var lastSignIn *time.Time
	err := a.DB.QueryRow(context.Background(),
		`select id, display_name, groups, last_sign_in_at from people where sub = 'jordan'`).
		Scan(&id, &name, &groups, &lastSignIn)
	if err != nil {
		t.Fatalf("person row: %v", err)
	}
	if name != "Jordan" || !slices.Equal(groups, []string{"family"}) || lastSignIn == nil {
		t.Errorf("person = %q %v %v", name, groups, lastSignIn)
	}

	ck := a.setCookie(sessionCookie)
	if ck == nil {
		t.Fatal("no session cookie set")
	}
	if !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" || ck.Domain != "" {
		t.Errorf("cookie attributes: %+v", ck)
	}
	if want := int((90 * day).Seconds()); ck.MaxAge < want-10 || ck.MaxAge > want {
		t.Errorf("Max-Age %d, want about %d", ck.MaxAge, want)
	}
	raw, err := base64.RawURLEncoding.DecodeString(ck.Value)
	if err != nil || len(raw) != 32 {
		t.Fatalf("cookie value is not 32 base64url bytes: len %d err %v", len(raw), err)
	}
	sum := sha256.Sum256(raw)
	if n := a.count(`select count(*) from sessions where id_hash = $1 and kind = 'person' and person_id = $2
		and extract(epoch from expires_at - created_at) = 7776000`, sum[:], id); n != 1 {
		t.Errorf("sessions with the cookie's hash: %d", n)
	}
	if lc := a.setCookie(loginCookie); lc == nil || lc.MaxAge >= 0 {
		t.Errorf("login cookie not deleted at callback: %+v", lc)
	}

	status, me := a.me(a.Client)
	if status != http.StatusOK || me["kind"] != "person" {
		t.Fatalf("me: %d %v", status, me)
	}
	if person, _ := me["person"].(map[string]any); person["name"] != "Jordan" || person["id"] != float64(id) {
		t.Errorf("me person = %v", me["person"])
	}

	// A second sign-in keeps the person's ID.
	other := a.newClient()
	a.signIn(other, "", "Jordan")
	if n := a.count(`select count(*) from people where sub = 'jordan' and id = $1`, id); n != 1 {
		t.Errorf("person ID changed on a second sign-in")
	}
	if strings.Contains(a.Logs.String(), ck.Value) {
		t.Error("the session cookie value reached the log")
	}
}

func TestSignInAdminOnly(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	resp := a.signIn(a.Client, "/splits", "Admin Avery")
	if got := a.landed(resp); got != "/admin" {
		t.Fatalf("landed on %s, want /admin", got)
	}
	if n := a.count(`select count(*) from people`); n != 0 {
		t.Errorf("%d person rows for an administrator", n)
	}
	if n := a.count(`select count(*) from sessions where kind = 'admin' and admin_sub = 'admin-avery'
		and admin_name = 'Admin Avery' and person_id is null`); n != 1 {
		t.Errorf("admin sessions: %d", n)
	}
	status, me := a.me(a.Client)
	if status != http.StatusOK || me["kind"] != "admin" || me["person"] != nil {
		t.Fatalf("me: %d %v", status, me)
	}
}

func assertNoSession(t *testing.T, a *app, c *http.Client) {
	t.Helper()
	if ck := a.cookie(c, sessionCookie); ck != nil {
		t.Errorf("session cookie set: %+v", ck)
	}
	if n := a.count(`select count(*) from sessions`); n != 0 {
		t.Errorf("%d sessions", n)
	}
	if status, _ := a.me(c); status != http.StatusUnauthorized {
		t.Errorf("me: %d, want 401", status)
	}
}

func TestOutsiderNoAccess(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	resp := a.signIn(a.Client, "/splits", "Outsider")
	if got := a.landed(resp); got != "/no-access" {
		t.Fatalf("landed on %s, want /no-access", got)
	}
	assertNoSession(t, a, a.Client)
	if n := a.count(`select count(*) from people`); n != 0 {
		t.Errorf("%d person rows for an outsider", n)
	}
}

func TestRemovedAccessNoAccess(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.exec(`insert into people (sub, display_name, groups, access_removed_at)
		values ('jordan', 'Before', '{family}', now())`)
	resp := a.signIn(a.Client, "/", "Jordan")
	if got := a.landed(resp); got != "/no-access" {
		t.Fatalf("landed on %s, want /no-access", got)
	}
	assertNoSession(t, a, a.Client)
	if n := a.count(`select count(*) from people where sub = 'jordan' and display_name = 'Before'
		and last_sign_in_at is null`); n != 1 {
		t.Error("a removed person's row changed at sign-in")
	}
}

func TestGroupsFromUserinfo(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.P.SetGroupsInIDToken(false)
	resp := a.signIn(a.Client, "/", "Jordan")
	if got := a.landed(resp); got != "/" {
		t.Fatalf("landed on %s", got)
	}
	if a.P.UserinfoCalls() == 0 {
		t.Error("userinfo not called")
	}
	if n := a.count(`select count(*) from people where sub = 'jordan' and groups = '{family}'`); n != 1 {
		t.Error("person groups not from userinfo")
	}
	if status, _ := a.me(a.Client); status != http.StatusOK {
		t.Errorf("me: %d", status)
	}
}

func TestGroupsFromAccessTokenJWT(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.P.SetGroupsInIDToken(false)
	a.P.SetJWTAccessTokens(true)
	resp := a.signIn(a.Client, "/", "Admin Avery")
	if got := a.landed(resp); got != "/admin" {
		t.Fatalf("landed on %s, want /admin", got)
	}
	if n := a.P.UserinfoCalls(); n != 0 {
		t.Errorf("userinfo called %d times; the access token had the groups", n)
	}
}

func TestGroupsClaimNotAnArray(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	// A string is not a list of groups. Read as a list, it would make
	// Jordan an administrator. It counts as absent, so userinfo decides.
	a.P.SetIDTokenClaim("groups", "admins")
	resp := a.signIn(a.Client, "/", "Jordan")
	if got := a.landed(resp); got != "/" {
		t.Fatalf("landed on %s, want /", got)
	}
	if a.P.UserinfoCalls() == 0 {
		t.Error("userinfo not called after a malformed groups claim")
	}
	if status, me := a.me(a.Client); status != http.StatusOK || me["kind"] != "person" {
		t.Errorf("me: %d %v", status, me)
	}
}

func TestPictureMustBeHTTPS(t *testing.T) {
	t.Parallel()
	secure := oidctest.User{Sub: "sam", Name: "Sam", Picture: "https://pictures.example/sam.png", Groups: []string{"family"}}
	plain := oidctest.User{Sub: "lee", Name: "Lee", Picture: "http://pictures.example/lee.png", Groups: []string{"family"}}
	script := oidctest.User{Sub: "kai", Name: "Kai", Picture: "javascript:alert(1)", Groups: []string{"family"}}
	a := newApp(t, secure, plain, script)
	for _, u := range []oidctest.User{secure, plain, script} {
		a.signIn(a.newClient(), "/", u.Name)
	}
	pictures := map[string]*string{}
	rows, err := a.DB.Query(context.Background(), `select sub, picture_url from people`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var sub string
		var pic *string
		if err := rows.Scan(&sub, &pic); err != nil {
			t.Fatal(err)
		}
		pictures[sub] = pic
	}
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}
	if p := pictures["sam"]; p == nil || *p != secure.Picture {
		t.Errorf("https picture not stored: %v", p)
	}
	for _, sub := range []string{"lee", "kai"} {
		if p, ok := pictures[sub]; !ok || p != nil {
			t.Errorf("%s: picture %v, want null (row present %v)", sub, p, ok)
		}
	}
}

func TestNameFallback(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.P.SetIDTokenClaim("name", "")
	a.P.SetIDTokenClaim("preferred_username", "jordan.p")
	a.signIn(a.Client, "/", "Jordan")
	a.P.SetIDTokenClaim("preferred_username", nil)
	a.signIn(a.newClient(), "/", "Casey")
	if n := a.count(`select count(*) from people where sub = 'jordan' and display_name = 'jordan.p'`); n != 1 {
		t.Error("preferred_username not used when name is empty")
	}
	if n := a.count(`select count(*) from people where sub = 'casey' and display_name = 'Unnamed'`); n != 1 {
		t.Error("Unnamed not used when both names are missing")
	}
}

func TestReturnPathOpenRedirect(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	for ret, want := range map[string]string{
		"//evil.example":       "/",
		"/\\evil.example":      "/",
		"https://evil.example": "/",
		"evil.example":         "/",
		"/\t/evil.example":     "/",
		"/./\\evil.example":    "/",
		"/bills/7?view=all":    "/bills/7?view=all",
	} {
		resp := a.signIn(a.newClient(), ret, "Jordan")
		if got := a.landed(resp); got != want {
			t.Errorf("return %q landed on %s, want %s", ret, got, want)
		}
	}
}

func TestStateMismatch(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	link := a.startLogin(a.Client, "/", "Jordan")
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("state", "not-the-state")
	u.RawQuery = q.Encode()
	resp, body := a.get(a.Client, u.String())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", resp.StatusCode)
	}
	if !strings.Contains(body, `<a href="/auth/login">Sign in again</a>`) {
		t.Errorf("error page has no link to sign in again: %q", body)
	}
	if strings.Contains(body, "not-the-state") || strings.Contains(body, resp.URL.Query().Get("code")) {
		t.Errorf("error page echoes request values: %q", body)
	}
	if ck := a.cookie(a.Client, loginCookie); ck != nil {
		t.Error("login cookie kept after a failed callback")
	}
	assertNoSession(t, a, a.Client)

	// No login cookie at all.
	resp, body = a.get(a.newClient(), a.TS.URL+"/auth/callback?state=x&code=y")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("callback without login cookie: %d, want 400", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("expired-login page content type %q, want HTML", ct)
	}
	if !strings.Contains(body, `<a href="/auth/login">Sign in again</a>`) {
		t.Errorf("expired-login page has no link to sign in again: %q", body)
	}
}

func TestProviderErrorGoesHome(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	link := a.startLogin(a.Client, "/splits", "Jordan")
	u, _ := url.Parse(link)
	state := u.Query().Get("state")
	resp, _ := a.get(a.Client, a.TS.URL+"/auth/callback?error=access_denied&state="+url.QueryEscape(state))
	if got := a.landed(resp); got != "/" {
		t.Fatalf("landed on %s, want /", got)
	}
	assertNoSession(t, a, a.Client)
}

func TestExchangeFailure(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	link := a.startLogin(a.Client, "/", "Jordan")
	u, _ := url.Parse(link)
	state := u.Query().Get("state")
	resp, _ := a.get(a.Client, a.TS.URL+"/auth/callback?code=bogus-code-value&state="+url.QueryEscape(state))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", resp.StatusCode)
	}
	logs := a.Logs.String()
	if !strings.Contains(logs, `"level":"WARN"`) {
		t.Errorf("no warning logged: %s", logs)
	}
	if strings.Contains(logs, "bogus-code-value") {
		t.Error("the authorization code reached the log")
	}
	assertNoSession(t, a, a.Client)
}

func TestLoginCookie(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.startLogin(a.Client, "/splits", "Jordan")
	ck := a.setCookie(loginCookie)
	if ck == nil {
		t.Fatal("no login cookie")
	}
	if !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" || ck.MaxAge != 600 {
		t.Errorf("login cookie attributes: %+v", ck)
	}
	raw, err := base64.RawURLEncoding.DecodeString(ck.Value)
	if err != nil {
		t.Fatalf("login cookie is not base64url: %v", err)
	}
	var v map[string]string
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("login cookie is not JSON: %v", err)
	}
	for _, k := range []string{"state", "nonce", "verifier"} {
		if len(v[k]) < 32 {
			t.Errorf("%s too short: %d", k, len(v[k]))
		}
	}
	if v["return"] != "/splits" {
		t.Errorf("return = %q", v["return"])
	}
}

// discoveryServer answers discovery with issuer exactly as given.
func discoveryServer(t *testing.T, issuer *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 *issuer,
			"authorization_endpoint": *issuer + "authorize",
			"token_endpoint":         *issuer + "token",
			"jwks_uri":               *issuer + "jwks",
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestIssuerUsedVerbatim(t *testing.T) {
	t.Parallel()
	var discovered string
	srv := discoveryServer(t, &discovered)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	// Every host name dials the discovery server, so LOCALHOST resolves.
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}}
	ctx := oidc.ClientContext(context.Background(), client)
	pub, _ := url.Parse("https://myfi.example")
	for _, tc := range []struct {
		configured, discovered string
		ok                     bool
	}{
		{"http://127.0.0.1:" + port + "/", "http://127.0.0.1:" + port + "/", true},
		{"http://127.0.0.1:" + port, "http://127.0.0.1:" + port + "/", false},
		{"http://127.0.0.1:" + port + "/", "http://127.0.0.1:" + port, false},
		{"http://LOCALHOST:" + port, "http://LOCALHOST:" + port, true},
		{"http://LOCALHOST:" + port, "http://localhost:" + port, false},
	} {
		discovered = tc.discovered
		cfg := config.Config{PublicURL: pub, OIDC: config.OIDC{
			Issuer: tc.configured, ClientID: "myfi", ClientSecret: "s", GroupsClaim: "groups",
			UserGroups: []string{"family"},
		}}
		_, err := auth.New(ctx, cfg, nil)
		if (err == nil) != tc.ok {
			t.Errorf("configured %q, discovered %q: err %v, want ok %v", tc.configured, tc.discovered, err, tc.ok)
		}
	}
}

// bareClient trusts the test server and has no cookie jar. Each call returns
// a new client: httptest's Client() is shared, so setting its jar would leak.
func (a *app) bareClient() *http.Client {
	return &http.Client{Transport: a.TS.Client().Transport}
}

// reply is a finished response: its status and the address it came from
// after redirects. The body is read and closed by the helper that made it.
type reply struct {
	StatusCode int
	URL        *url.URL
	Header     http.Header
}

func TestAuthorizeAsksForGroupsScope(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	resp, _ := a.get(a.Client, a.TS.URL+"/auth/login")
	if !strings.HasPrefix(resp.URL.String(), a.P.URL+"/authorize") {
		t.Fatalf("login landed on %s", resp.URL)
	}
	scopes := strings.Fields(resp.URL.Query().Get("scope"))
	for _, want := range []string{"openid", "profile", "groups"} {
		if !slices.Contains(scopes, want) {
			t.Errorf("scope %v lacks %q", scopes, want)
		}
	}
}

func TestLongNameAndPictureLimits(t *testing.T) {
	t.Parallel()
	pic := "https://pictures.example/"
	long := oidctest.User{Sub: "long", Name: strings.Repeat("é", 100), Picture: pic + strings.Repeat("a", 2048-len(pic)), Groups: []string{"family"}}
	huge := oidctest.User{Sub: "huge", Name: "Huge", Picture: pic + strings.Repeat("a", 2049-len(pic)), Groups: []string{"family"}}
	a := newApp(t, long, huge)
	a.signIn(a.newClient(), "/", long.Name)
	a.signIn(a.newClient(), "/", huge.Name)
	if n := a.count(`select count(*) from people where sub = 'long' and display_name = $1 and picture_url = $2`,
		strings.Repeat("é", 80), long.Picture); n != 1 {
		t.Error("name not cut to 80 runes, or a 2048-byte picture URL not kept")
	}
	if n := a.count(`select count(*) from people where sub = 'huge' and picture_url is null`); n != 1 {
		t.Error("picture URL over 2048 bytes kept")
	}
}
