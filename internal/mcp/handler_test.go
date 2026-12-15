package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/oidctest"
)

// problemDetail reads the detail of a problem body.
func problemDetail(t *testing.T, r reply) string {
	t.Helper()
	if ct := r.Header.Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
	var p struct {
		Status int    `json:"status"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal([]byte(r.Body), &p); err != nil {
		t.Fatalf("problem body %q: %v", r.Body, err)
	}
	if p.Status != r.Status {
		t.Errorf("problem status %d, response %d", p.Status, r.Status)
	}
	return p.Detail
}

func TestNoTokenGets401WithMetadata(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, false)
	want := `Bearer resource_metadata="` + h.TS.URL + `/.well-known/oauth-protected-resource/mcp", ` +
		`scope="read:splits write:splits read:accounts write:accounts"`
	for name, token := range map[string]string{
		"no token":        "",
		"not a JWT":       "not-a-jwt",
		"expired":         h.P.AccessTokenAt(oidctest.Jordan, h.resource(), h.Splits.Now().AddDate(-1, 0, 0), allScopes...),
		"unknown subject": h.token(oidctest.Riley, allScopes...),
	} {
		r := h.post(token, "", toolsList)
		if r.Status != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401: %s", name, r.Status, r.Body)
			continue
		}
		if got := r.Header.Get("WWW-Authenticate"); got != want {
			t.Errorf("%s: WWW-Authenticate = %q, want %q", name, got, want)
		}
		problemDetail(t, r)
		if token != "" && strings.Contains(r.Body, token) {
			t.Errorf("%s: the token reached the body", name)
		}
	}
	if strings.Contains(h.Logs.String(), "not-a-jwt") {
		t.Error("the token reached the log")
	}
}

func TestMetadataDocument(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource"} {
		r := h.do(http.MethodGet, path, "", nil)
		if r.Status != http.StatusOK {
			t.Fatalf("%s: status %d: %s", path, r.Status, r.Body)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("%s: Content-Type = %q", path, ct)
		}
		var doc struct {
			Resource      string   `json:"resource"`
			AuthServers   []string `json:"authorization_servers"`
			Scopes        []string `json:"scopes_supported"`
			BearerMethods []string `json:"bearer_methods_supported"`
			ResourceName  string   `json:"resource_name"`
		}
		if err := json.Unmarshal([]byte(r.Body), &doc); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if doc.Resource != h.resource() || !slices.Equal(doc.AuthServers, []string{h.P.URL}) ||
			!slices.Equal(doc.Scopes, allScopes) || !slices.Equal(doc.BearerMethods, []string{"header"}) ||
			doc.ResourceName != "myFi" {
			t.Errorf("%s: document = %s", path, r.Body)
		}
	}
}

// Review Focus 4: a token for one door is refused by the other.
func TestAudiencesDoNotCross(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, false)

	apiTok := h.P.AccessToken(oidctest.Jordan, apiAudience, allScopes...)
	if r := h.post(apiTok, "", toolsList); r.Status != http.StatusUnauthorized {
		t.Errorf("API token on /mcp: %d, want 401: %s", r.Status, r.Body)
	}
	mcpTok := h.token(oidctest.Jordan, allScopes...)
	if r := h.do(http.MethodGet, "/api/v1/me", "", map[string]string{"Authorization": "Bearer " + mcpTok}); r.Status != http.StatusUnauthorized {
		t.Errorf("MCP token on /api/v1/me: %d, want 401: %s", r.Status, r.Body)
	}
	// Each works at its own door.
	if r := h.post(mcpTok, "", toolsList); r.Status != http.StatusOK {
		t.Errorf("MCP token on /mcp: %d: %s", r.Status, r.Body)
	}
	if r := h.do(http.MethodGet, "/api/v1/me", "", map[string]string{"Authorization": "Bearer " + apiTok}); r.Status != http.StatusOK {
		t.Errorf("API token on /api/v1/me: %d: %s", r.Status, r.Body)
	}
}

// Review Focus 2: a switch turned off while the AI holds a valid token.
func TestAccessOffRefusesValidToken(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, false, false)
	tok := h.token(oidctest.Jordan, allScopes...)
	const off = "AI access is off. Turn it on in myFi under Profile, AI access."

	r := h.post(tok, "", toolsList)
	if r.Status != http.StatusForbidden || problemDetail(t, r) != off {
		t.Fatalf("access never turned on: %d %s", r.Status, r.Body)
	}
	h.setAI(jordan, true, false)
	if r := h.post(tok, "", toolsList); r.Status != http.StatusOK {
		t.Fatalf("access on: %d %s", r.Status, r.Body)
	}
	h.setAI(jordan, false, false)
	r = h.post(tok, "", toolsList)
	if r.Status != http.StatusForbidden || problemDetail(t, r) != off {
		t.Fatalf("access turned off: %d %s", r.Status, r.Body)
	}
}

func TestForeignOriginGets403(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, false)
	tok := h.token(oidctest.Jordan, allScopes...)
	for _, origin := range []string{"https://evil.example", "null", h.TS.URL + ".evil.example"} {
		r := h.post(tok, origin, toolsList)
		if r.Status != http.StatusForbidden {
			t.Errorf("Origin %q: %d, want 403", origin, r.Status)
			continue
		}
		problemDetail(t, r)
	}
	// The check runs before the token: no token, foreign origin is 403 too.
	if r := h.post("", "https://evil.example", toolsList); r.Status != http.StatusForbidden {
		t.Errorf("no token, foreign Origin: %d, want 403", r.Status)
	}
	for _, origin := range []string{"", h.TS.URL} {
		if r := h.post(tok, origin, toolsList); r.Status != http.StatusOK {
			t.Errorf("Origin %q: %d, want 200: %s", origin, r.Status, r.Body)
		}
	}
}

func TestAdminTokenGets403(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	// Avery has an administrator session and no person row.
	h.exec(`insert into sessions (id_hash, kind, admin_sub, admin_name, expires_at)
		values ('\x01', 'admin', $1, $2, now() + interval '1 day')`, oidctest.AdminAvery.Sub, oidctest.AdminAvery.Name)
	r := h.post(h.token(oidctest.AdminAvery, allScopes...), "", toolsList)
	if r.Status != http.StatusForbidden {
		t.Fatalf("administrator: %d, want 403: %s", r.Status, r.Body)
	}
	if d := problemDetail(t, r); d == "" {
		t.Error("no detail")
	}
	if r.Header.Get("WWW-Authenticate") != "" {
		t.Error("a 403 sends a sign-in challenge")
	}

	// A person whose access was removed is not an administrator: 401.
	h.person(oidctest.Casey, true, false)
	h.exec(`update people set access_removed_at = now() where sub = $1`, oidctest.Casey.Sub)
	if r := h.post(h.token(oidctest.Casey, allScopes...), "", toolsList); r.Status != http.StatusUnauthorized {
		t.Errorf("removed person: %d, want 401", r.Status)
	}
}

func TestSessionCookieNotAccepted(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	cookie := auth.SessionCookie + "=" + h.sessionCookie(jordan)
	// The session is real: the API accepts it.
	if r := h.do(http.MethodGet, "/api/v1/me", "", map[string]string{"Cookie": cookie}); r.Status != http.StatusOK {
		t.Fatalf("session on the API: %d %s", r.Status, r.Body)
	}
	r := h.do(http.MethodPost, "/mcp", toolsList, map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json, text/event-stream",
		"Cookie":       cookie,
		"Origin":       h.TS.URL,
	})
	if r.Status != http.StatusUnauthorized {
		t.Errorf("session cookie on /mcp: %d, want 401: %s", r.Status, r.Body)
	}
}

func TestGetAndDeleteGet405(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, false)
	tok := h.token(oidctest.Jordan, allScopes...)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		r := h.do(method, "/mcp", "", map[string]string{
			"Authorization": "Bearer " + tok,
			"Accept":        "text/event-stream",
		})
		if r.Status != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d, want 405", method, r.Status)
		}
		if allow := r.Header.Get("Allow"); allow != http.MethodPost {
			t.Errorf("%s: Allow = %q", method, allow)
		}
	}
}

// M7: a tool the token cannot fully use is not listed.
func TestToolNeedsEveryScopeOfItsOperations(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, false)
	if names := toolNames(t, h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))); !slices.Contains(names, "overview") {
		t.Errorf("both read keys: tools %v", names)
	}
	if names := toolNames(t, h.connect(h.token(oidctest.Jordan, "read:splits"))); slices.Contains(names, "overview") {
		t.Errorf("read:splits only: tools %v", names)
	}
}

// The token's groups claim decides access when the provider sends one: a
// person whose stored groups are {family} but whose token says otherwise is
// refused on /mcp and on the API, and an admin group gets 403 on /mcp.
func TestTokenGroupsClaim(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, true)
	h.person(oidctest.Casey, true, true)
	h.P.SetGroupsInAccessTokens(true)
	if r := h.post(h.token(oidctest.Jordan, allScopes...), "", toolsList); r.Status != http.StatusOK {
		t.Fatalf("family token: %d %s", r.Status, r.Body)
	}

	moved := oidctest.Jordan
	moved.Groups = []string{"other"}
	if r := h.post(h.token(moved, allScopes...), "", toolsList); r.Status != http.StatusUnauthorized {
		t.Errorf("groups [other] on /mcp: %d, want 401: %s", r.Status, r.Body)
	}
	apiTok := h.P.AccessToken(moved, apiAudience, "read:splits")
	if r := h.do(http.MethodGet, "/api/v1/me", "", map[string]string{"Authorization": "Bearer " + apiTok}); r.Status != http.StatusUnauthorized {
		t.Errorf("groups [other] on the API: %d, want 401: %s", r.Status, r.Body)
	}

	admin := oidctest.Casey
	admin.Groups = []string{"admins"}
	r := h.post(h.token(admin, allScopes...), "", toolsList)
	if r.Status != http.StatusForbidden {
		t.Errorf("admin groups on /mcp: %d, want 403: %s", r.Status, r.Body)
	}
	if r.Header.Get("WWW-Authenticate") != "" {
		t.Error("a 403 sends a sign-in challenge")
	}
}

// A tool call may outlast the server's write timeout: sync_now waits up to
// api.SyncTimeout. The handler extends the write deadline for /mcp, so the
// result still reaches the client.
func TestSlowToolOutlastsWriteTimeout(t *testing.T) {
	t.Parallel()
	slow := Tool{Name: "slow_read", Ops: []string{"getMe"}}
	slow.Register = func(s *sdk.Server, e env, t Tool) {
		readTool(s, e, t, &sdk.Tool{Description: "Waits, then answers. Test only."},
			func(context.Context, struct{}) (struct{}, error) {
				time.Sleep(600 * time.Millisecond)
				return struct{}{}, nil
			})
	}
	h := newHarness(t, slow)
	h.person(oidctest.Jordan, true, false)
	// The same app behind a server with a short write timeout.
	short := httptest.NewUnstartedServer(h.TS.Config.Handler)
	short.Config.WriteTimeout = 200 * time.Millisecond
	short.Start()
	t.Cleanup(short.Close)

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slow_read","arguments":{}}}`
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, short.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+h.token(oidctest.Jordan, allScopes...))
	resp, err := short.Client().Do(req)
	if err != nil {
		t.Fatalf("slow tool call: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read the result: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), `"result"`) {
		t.Errorf("status %d: %s", resp.StatusCode, b)
	}
}
