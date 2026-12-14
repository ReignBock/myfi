// Package apitest runs the API against a fresh database for tests. Requests
// carry a test principal in place of real sign-in.
package apitest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/admin"
	"github.com/ReignBock/myfi/internal/api"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/secret"
	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/simplefintest"
	"github.com/ReignBock/myfi/internal/splits"
	"github.com/ReignBock/myfi/internal/testdb"
)

const principalHeader = "X-Test-Principal"

// UserGroups and AdminGroups are the OIDC groups the test API is configured
// with. Person stores people in "family".
var (
	UserGroups  = []string{"family"}
	AdminGroups = []string{"admins"}
)

// Env is a running API with its own database, a fixed clock, and a fake
// SimpleFIN Bridge.
type Env struct {
	t      *testing.T
	DB     *pgxpool.Pool
	Server *api.Server
	HTTP   *httptest.Server
	Bank   *simplefintest.Server
	// Log holds everything the API and the accounts service logged.
	Log *LogBuffer
}

// LogBuffer is a log destination that is safe for concurrent use.
type LogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *LogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns what was logged so far.
func (b *LogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// New starts the API over a fresh migrated database. The zone is UTC and the
// clock reads 2026-11-15 12:00 UTC. Bank sync has an encryption key and
// reaches Bank.
func New(t *testing.T) *Env {
	t.Helper()
	pool := testdb.New(t)
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	sp := splits.NewService(pool, time.UTC, clock).WithAccessGroups(UserGroups, AdminGroups)
	box, err := secret.New(bytes.Repeat([]byte("k"), 32))
	if err != nil {
		t.Fatal(err)
	}
	bank := simplefintest.NewServer(t)
	logs := &LogBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv := &api.Server{
		Splits:   sp,
		Admin:    admin.New(pool, auth.NewSessions(pool)),
		Accounts: accounts.NewService(pool, box, &simplefin.Client{}, time.UTC, clock).WithSplits(sp).WithLogger(log),
	}
	h := api.NewHandler(srv, log)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if raw := r.Header.Get(principalHeader); raw != "" {
			var p auth.Principal
			if err := json.Unmarshal([]byte(raw), &p); err != nil {
				http.Error(w, "bad test principal", http.StatusInternalServerError)
				return
			}
			r = r.WithContext(auth.WithPrincipal(r.Context(), p))
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return &Env{t: t, DB: pool, Server: srv, HTTP: ts, Bank: bank, Log: logs}
}

// Person inserts a person in the family group and returns the ID.
func (e *Env) Person(name string) money.PersonID {
	e.t.Helper()
	var id int64
	err := e.DB.QueryRow(context.Background(),
		`insert into people (sub, display_name, groups) values ($1, $2, '{family}') returning id`,
		"test|"+name, name).Scan(&id)
	if err != nil {
		e.t.Fatalf("insert person %s: %v", name, err)
	}
	return money.PersonID(id)
}

func (e *Env) name(p money.PersonID) string {
	e.t.Helper()
	var n string
	if err := e.DB.QueryRow(context.Background(), `select display_name from people where id = $1`, int64(p)).Scan(&n); err != nil {
		e.t.Fatalf("load person %d: %v", p, err)
	}
	return n
}

// As returns a client signed in as the person through a session.
func (e *Env) As(p money.PersonID) *Client {
	e.t.Helper()
	return e.client(auth.Principal{Kind: auth.KindPerson, Via: auth.ViaSession, PersonID: p, Sub: "test|" + e.name(p), Name: e.name(p)})
}

// AsToken returns a client for the person that holds a bearer token with scopes.
func (e *Env) AsToken(p money.PersonID, scopes ...string) *Client {
	e.t.Helper()
	return e.client(auth.Principal{Kind: auth.KindPerson, Via: auth.ViaToken, PersonID: p, Sub: "test|" + e.name(p), Name: e.name(p), Scopes: scopes})
}

// AsAdmin returns a client signed in as an administrator through a session.
func (e *Env) AsAdmin() *Client {
	return e.client(auth.Principal{Kind: auth.KindAdmin, Via: auth.ViaSession, Sub: "admin|avery", Name: "Admin Avery"})
}

// Anonymous returns a client with no principal.
func (e *Env) Anonymous() *Client { return &Client{env: e} }

// AsPrincipal returns a client that sends exactly p, valid or not.
func (e *Env) AsPrincipal(p auth.Principal) *Client { return e.client(p) }

func (e *Env) client(p auth.Principal) *Client {
	return &Client{env: e, principal: p, signedIn: true}
}

// Client sends requests as one principal.
type Client struct {
	env       *Env
	principal auth.Principal
	signedIn  bool
}

// Response is a finished reply.
type Response struct {
	Status      int
	ContentType string
	Body        []byte
}

// Decode reads the JSON body into v.
func (r *Response) Decode(v any) {
	if err := json.Unmarshal(r.Body, v); err != nil {
		panic("apitest: decode " + string(r.Body) + ": " + err.Error())
	}
}

// Do sends method and path (for example "/api/v1/me") with body as JSON.
func (c *Client) Do(method, path string, body any) *Response {
	t := c.env.t
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encode body: %v", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, c.env.HTTP.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.signedIn {
		raw, err := json.Marshal(c.principal)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(principalHeader, string(raw))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return &Response{Status: resp.StatusCode, ContentType: resp.Header.Get("Content-Type"), Body: b}
}
