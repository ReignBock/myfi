package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/config"
	"github.com/ReignBock/myfi/internal/httpserver"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/oidctest"
	"github.com/ReignBock/myfi/internal/secret"
	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/simplefintest"
	"github.com/ReignBock/myfi/internal/splits"
	"github.com/ReignBock/myfi/internal/testdb"
)

const apiAudience = "myfi-api"

// allScopes are the four permission keys.
var allScopes = []string{"read:splits", "write:splits", "read:accounts", "write:accounts"}

// lockedBuffer is a log sink safe for the server's goroutines.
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

// harness serves the whole app, /mcp included, over a fresh database, with a
// fake provider and a fake SimpleFIN Bridge. The zone is UTC and the clock
// reads 2026-11-15 12:00 UTC.
type harness struct {
	t        *testing.T
	P        *oidctest.Provider
	DB       *pgxpool.Pool
	TS       *httptest.Server
	Public   *url.URL
	Splits   *splits.Service
	Accounts *accounts.Service
	Bank     *simplefintest.Server
	// aiSince is the last history row ID per table before the first writer
	// session; wantAI checks the rows after it.
	aiSince map[string]int64
	Logs    *lockedBuffer
}

// Tools in extra are served after the registry's.
func newHarness(t *testing.T, extra ...Tool) *harness {
	t.Helper()
	p := oidctest.Start(t)
	pool := testdb.New(t)
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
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
			APIAudience:  apiAudience,
		},
		TimeZone: time.UTC,
	}
	logs := &lockedBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	a, err := auth.New(context.Background(), cfg, pool)
	if err != nil {
		t.Fatal(err)
	}
	a.Logger = log
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	sp := splits.NewService(pool, time.UTC, clock).WithAccessGroups(cfg.OIDC.UserGroups, cfg.OIDC.AdminGroups)
	box, err := secret.New(bytes.Repeat([]byte("k"), 32))
	if err != nil {
		t.Fatal(err)
	}
	bank := simplefintest.NewServer(t)
	acc := accounts.NewService(pool, box, &simplefin.Client{}, time.UTC, clock).WithSplits(sp).WithLogger(log)
	ts.Config.Handler = httpserver.New(httpserver.Deps{
		Config: cfg,
		DB:     pool,
		Logger: log,
		API:    a.Middleware(api.NewHandler(&api.Server{Splits: sp, Accounts: acc}, log)),
		Auth:   a.Routes(),
		MCP: newHandler(Deps{Auth: a, Splits: sp, Accounts: acc, PublicURL: pub, Issuer: p.URL,
			Log: log}, append(slices.Clone(registry), extra...)),
	})
	return &harness{t: t, P: p, DB: pool, TS: ts, Public: pub, Splits: sp, Accounts: acc, Bank: bank, Logs: logs}
}

// resource is the MCP audience.
func (h *harness) resource() string { return h.TS.URL + "/mcp" }

// person inserts a person in the family group, with AI access as given.
func (h *harness) person(u oidctest.User, access, changes bool) money.PersonID {
	h.t.Helper()
	var id int64
	if err := h.DB.QueryRow(context.Background(),
		`insert into people (sub, display_name, groups) values ($1, $2, '{family}') returning id`,
		u.Sub, u.Name).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	if access || changes {
		h.setAI(money.PersonID(id), access, changes)
	}
	return money.PersonID(id)
}

func (h *harness) setAI(p money.PersonID, access, changes bool) {
	h.t.Helper()
	if err := h.Accounts.SetAIAccess(context.Background(), p, accounts.AIAccess{Access: access, Changes: changes}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) exec(query string, args ...any) {
	h.t.Helper()
	if _, err := h.DB.Exec(context.Background(), query, args...); err != nil {
		h.t.Fatalf("%s: %v", query, err)
	}
}

// token is an MCP-audience token for u.
func (h *harness) token(u oidctest.User, scopes ...string) string {
	return h.P.AccessToken(u, h.resource(), scopes...)
}

// reply is a response with its body read.
type reply struct {
	Status int
	Header http.Header
	Body   string
}

// toolsList is a JSON-RPC tools/list request.
const toolsList = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`

// do sends a request to path. header values that are empty are not sent.
func (h *harness) do(method, path, body string, header map[string]string) reply {
	h.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, h.TS.URL+path, rd)
	if err != nil {
		h.t.Fatal(err)
	}
	for k, v := range header {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := h.TS.Client().Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	return reply{Status: resp.StatusCode, Header: resp.Header, Body: string(b)}
}

// post sends a JSON-RPC body to /mcp the way an MCP client does. An empty
// token sends no Authorization header; an empty origin sends no Origin.
func (h *harness) post(token, origin, body string) reply {
	h.t.Helper()
	hdr := map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json, text/event-stream",
		"Origin":       origin,
	}
	if token != "" {
		hdr["Authorization"] = "Bearer " + token
	}
	return h.do(http.MethodPost, "/mcp", body, hdr)
}

// bearerTransport adds the bearer header to every request.
type bearerTransport struct {
	token string
	next  http.RoundTripper
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

// connect opens an MCP client session with token.
func (h *harness) connect(token string) *sdk.ClientSession {
	h.t.Helper()
	c := sdk.NewClient(&sdk.Implementation{Name: "myfi-test", Version: "1"}, nil)
	tr := &sdk.StreamableClientTransport{
		Endpoint:             h.TS.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: bearerTransport{token: token, next: h.TS.Client().Transport}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}
	cs, err := c.Connect(context.Background(), tr, nil)
	if err != nil {
		h.t.Fatalf("connect: %v", err)
	}
	h.t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// toolNames lists the tools the session sees.
func toolNames(t *testing.T, cs *sdk.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// sessionCookie makes a real person session and returns its cookie value.
func (h *harness) sessionCookie(p money.PersonID) string {
	h.t.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		h.t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	h.exec(`insert into sessions (id_hash, kind, person_id, expires_at) values ($1, 'person', $2, now() + interval '1 day')`,
		sum[:], int64(p))
	return base64.RawURLEncoding.EncodeToString(raw)
}
