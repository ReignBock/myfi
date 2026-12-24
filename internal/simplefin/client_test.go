package simplefin_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/simplefintest"
)

func tok(u string) string { return base64.StdEncoding.EncodeToString([]byte(u)) }

func TestClaim(t *testing.T) {
	srv := simplefintest.NewServer(t)
	c := &simplefin.Client{}
	token := srv.SetupToken()
	access, err := c.Claim(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	if access != srv.AccessURL() {
		t.Fatalf("access = %q", access)
	}
	if _, err := c.Claim(context.Background(), token); !errors.Is(err, simplefin.ErrTokenUsed) {
		t.Fatalf("second claim err = %v", err)
	}
	unknown := tok(srv.URL + "/claim/nope")
	if _, err := c.Claim(context.Background(), unknown); !errors.Is(err, simplefin.ErrTokenUsed) {
		t.Fatalf("unknown err = %v", err)
	}
}

func TestClaimRejectsHTTPRemote(t *testing.T) {
	c := &simplefin.Client{}
	for _, u := range []string{"http://bank.example/claim/x", "ftp://127.0.0.1/x", "not a url", "https:///x"} {
		if _, err := c.Claim(context.Background(), tok(u)); !errors.Is(err, simplefin.ErrBadSetupToken) {
			t.Errorf("%q: err = %v", u, err)
		}
	}
	if _, err := c.Claim(context.Background(), "!!!not base64!!!"); !errors.Is(err, simplefin.ErrBadSetupToken) {
		t.Errorf("garbage: err = %v", err)
	}
	// Loopback http is allowed: it reaches the server and gets a 403.
	srv := simplefintest.NewServer(t)
	if _, err := c.Claim(context.Background(), tok(srv.URL+"/claim/x")); !errors.Is(err, simplefin.ErrTokenUsed) {
		t.Errorf("loopback err = %v", err)
	}
}

func TestClaimRejectsRemoteAccessURL(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("http://u:p@bank.example/x"))
	}))
	defer hs.Close()
	_, err := (&simplefin.Client{}).Claim(context.Background(), tok(hs.URL+"/c"))
	if err == nil || strings.Contains(err.Error(), "bank.example") {
		t.Fatalf("err = %v", err)
	}
}

func seeded(t *testing.T) (*simplefintest.Server, string) {
	srv := simplefintest.NewServer(t)
	srv.AddConnection(simplefin.Connection{ID: "c1", Name: "Test Bank", OrgID: "org1", OrgURL: "https://bank.example"})
	av := money.Cents(5000)
	srv.AddAccount(simplefin.Account{ID: "a1", ConnID: "c1", Name: "Checking", Currency: "USD",
		Balance: 123456, Available: &av, BalanceDate: time.Unix(1700000000, 0)})
	srv.AddTransaction("a1", simplefin.Transaction{ID: "t1", Posted: time.Unix(1699000000, 0), Amount: -50, Description: "Coffee"})
	srv.AddTransaction("a1", simplefin.Transaction{ID: "t2", Posted: time.Unix(1600000000, 0), Amount: 1000, Description: "Old"})
	srv.AddTransaction("a1", simplefin.Transaction{ID: "t3", Amount: -1999, Description: "Pending thing", Pending: true})
	return srv, srv.AccessURL()
}

func TestAccountsParses(t *testing.T) {
	srv, access := seeded(t)
	c := &simplefin.Client{}
	set, err := c.Accounts(context.Background(), access, simplefin.Query{
		Start: time.Unix(1650000000, 0), End: time.Unix(1750000000, 0), Pending: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if srv.Requests() != 1 {
		t.Fatalf("requests = %d", srv.Requests())
	}
	if len(set.Accounts) != 1 || set.Accounts[0].Balance != 123456 {
		t.Fatalf("accounts = %+v", set.Accounts)
	}
	a := set.Accounts[0]
	if a.Available == nil || *a.Available != 5000 || a.BalanceDate.Unix() != 1700000000 || a.ConnID != "c1" {
		t.Fatalf("account = %+v", a)
	}
	if len(set.Connections) != 1 || set.Connections[0].Name != "Test Bank" || set.Connections[0].OrgID != "org1" ||
		set.Connections[0].OrgURL != "https://bank.example" {
		t.Fatalf("connections = %+v", set.Connections)
	}
	if len(a.Transactions) != 2 {
		t.Fatalf("transactions = %+v", a.Transactions)
	}
	if tx := a.Transactions[0]; tx.ID != "t1" || tx.Amount != -50 || tx.Pending || tx.Posted.Unix() != 1699000000 {
		t.Fatalf("t1 = %+v", tx)
	}
	if tx := a.Transactions[1]; tx.ID != "t3" || !tx.Pending || tx.Amount != -1999 {
		t.Fatalf("t3 = %+v", tx)
	}
	// Without pending=1 the pending one is left out.
	set, err = c.Accounts(context.Background(), access, simplefin.Query{Start: time.Unix(1650000000, 0), End: time.Unix(1750000000, 0)})
	if err != nil || len(set.Accounts[0].Transactions) != 1 {
		t.Fatalf("no pending: %+v %v", set, err)
	}
	// balances-only and account filter.
	set, err = c.Accounts(context.Background(), access, simplefin.Query{BalancesOnly: true, Accounts: []string{"a1"}})
	if err != nil || len(set.Accounts) != 1 || len(set.Accounts[0].Transactions) != 0 {
		t.Fatalf("balances only: %+v %v", set, err)
	}
	set, err = c.Accounts(context.Background(), access, simplefin.Query{Accounts: []string{"zzz"}})
	if err != nil || len(set.Accounts) != 0 {
		t.Fatalf("filter: %+v %v", set, err)
	}
}

func TestAccountsQueryParams(t *testing.T) {
	var got url.Values
	var user, pass string
	var path string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, path = r.URL.Query(), r.URL.Path
		user, pass, _ = r.BasicAuth()
		_, _ = w.Write([]byte(`{"errlist":[],"accounts":[]}`))
	}))
	defer hs.Close()
	access := "http://me:secret@" + strings.TrimPrefix(hs.URL, "http://") + "/sf/"
	_, err := (&simplefin.Client{}).Accounts(context.Background(), access, simplefin.Query{
		Start: time.Unix(100, 0), End: time.Unix(200, 0), Pending: true, BalancesOnly: true, Accounts: []string{"a", "b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/sf/accounts" || user != "me" || pass != "secret" {
		t.Fatalf("path %q user %q pass %q", path, user, pass)
	}
	want := url.Values{"version": {"2"}, "start-date": {"100"}, "end-date": {"200"}, "pending": {"1"}, "balances-only": {"1"}, "account": {"a", "b"}}
	if got.Encode() != want.Encode() {
		t.Fatalf("query = %v", got)
	}
}

func TestAccountsStatusErrors(t *testing.T) {
	srv, access := seeded(t)
	c := &simplefin.Client{}
	srv.Status(402)
	if _, err := c.Accounts(context.Background(), access, simplefin.Query{}); !errors.Is(err, simplefin.ErrPaymentRequired) {
		t.Fatalf("402: %v", err)
	}
	srv.Status(403)
	if _, err := c.Accounts(context.Background(), access, simplefin.Query{}); !errors.Is(err, simplefin.ErrAccessRevoked) {
		t.Fatalf("403: %v", err)
	}
	srv.Status(500)
	if _, err := c.Accounts(context.Background(), access, simplefin.Query{}); err == nil {
		t.Fatal("500: want error")
	}
	srv.Status(0)
	wrong := strings.Replace(access, "bridge-pass", "wrong", 1)
	if _, err := c.Accounts(context.Background(), wrong, simplefin.Query{}); !errors.Is(err, simplefin.ErrAccessRevoked) {
		t.Fatalf("wrong password: %v", err)
	}
}

func TestErrlistKept(t *testing.T) {
	srv, access := seeded(t)
	srv.AddError(simplefin.Error{Code: "con.auth", Message: "Sign in again", ConnID: "c1"})
	srv.AddError(simplefin.Error{Code: "act.missing", Message: "Gone", AccountID: "a1"})
	set, err := (&simplefin.Client{}).Accounts(context.Background(), access, simplefin.Query{})
	if err != nil {
		t.Fatal(err)
	}
	want := []simplefin.Error{
		{Code: "con.auth", Message: "Sign in again", ConnID: "c1"},
		{Code: "act.missing", Message: "Gone", AccountID: "a1"},
	}
	if len(set.Errors) != 2 || set.Errors[0] != want[0] || set.Errors[1] != want[1] {
		t.Fatalf("errors = %+v", set.Errors)
	}
}

func TestDeprecatedErrorsRead(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"errors":["old style"],"accounts":[]}`))
	}))
	defer hs.Close()
	set, err := (&simplefin.Client{}).Accounts(context.Background(), "http://u:p@"+strings.TrimPrefix(hs.URL, "http://"), simplefin.Query{})
	if err != nil || len(set.Errors) != 1 || set.Errors[0].Message != "old style" {
		t.Fatalf("%+v %v", set, err)
	}
}

func TestParseCents(t *testing.T) {
	good := map[string]money.Cents{
		"1234.56": 123456, "-0.5": -50, "0": 0, "12": 1200, "+3.1": 310, "-0.05": -5, "100.00": 10000, "-12.3": -1230,
	}
	for in, want := range good {
		if got, err := simplefin.ParseCents(in); err != nil || got != want {
			t.Errorf("%q = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"12.345", "", "-", ".5", "5.", "1e3", "abc", "1,000.00", " 1", "--1", "1.2.3", "NaN", "99999999999999999999"} {
		if _, err := simplefin.ParseCents(in); err == nil {
			t.Errorf("%q: want error", in)
		}
	}
}

func TestBadAmountIsError(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"accounts":[{"id":"a","balance":"1.00","transactions":[{"id":"x","posted":5,"amount":"12.345"}]}]}`))
	}))
	defer hs.Close()
	_, err := (&simplefin.Client{}).Accounts(context.Background(), "http://u:p@"+strings.TrimPrefix(hs.URL, "http://"), simplefin.Query{})
	if err == nil {
		t.Fatal("want error for 12.345")
	}
}

func TestPendingWhenPostedZero(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"accounts":[{"id":"a","balance":"1.00","transactions":[{"id":"x","posted":0,"amount":"-1.00"}]}]}`))
	}))
	defer hs.Close()
	set, err := (&simplefin.Client{}).Accounts(context.Background(), "http://u:p@"+strings.TrimPrefix(hs.URL, "http://"), simplefin.Query{})
	if err != nil || !set.Accounts[0].Transactions[0].Pending {
		t.Fatalf("%+v %v", set, err)
	}
}

func TestAccessURLNeverInErrors(t *testing.T) {
	const user, pass = "uniqueuser", "uniquepass"
	check := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s: want error", name)
			return
		}
		for _, s := range []string{user, pass} {
			if strings.Contains(err.Error(), s) {
				t.Errorf("%s: error leaks %q: %v", name, s, err)
			}
		}
	}
	// Connection refused: a closed server.
	hs := httptest.NewServer(http.NotFoundHandler())
	host := strings.TrimPrefix(hs.URL, "http://")
	hs.Close()
	access := "http://" + user + ":" + pass + "@" + host + "/path"
	c := &simplefin.Client{}
	_, err := c.Accounts(context.Background(), access, simplefin.Query{})
	check("refused", err)
	// Bad responses.
	for name, h := range map[string]http.HandlerFunc{
		"500":     func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) },
		"badjson": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{")) },
		"badamt": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"accounts":[{"balance":"x"}]}`))
		},
	} {
		s := httptest.NewServer(h)
		_, err := c.Accounts(context.Background(), "http://"+user+":"+pass+"@"+strings.TrimPrefix(s.URL, "http://"), simplefin.Query{})
		check(name, err)
		s.Close()
	}
	// Invalid URLs.
	_, err = c.Accounts(context.Background(), "http://"+user+":"+pass+"@bank.example/x", simplefin.Query{})
	check("remote http", err)
	_, err = c.Accounts(context.Background(), "http://"+user+":"+pass+"@127.0.0.1:99999/\x7f", simplefin.Query{})
	check("bad url", err)
	// Timeout.
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer slow.Close()
	tc := &simplefin.Client{HTTP: &http.Client{Timeout: 50 * time.Millisecond}}
	_, err = tc.Accounts(context.Background(), "http://"+user+":"+pass+"@"+strings.TrimPrefix(slow.URL, "http://"), simplefin.Query{})
	check("timeout", err)
	// Claim transport error.
	_, err = c.Claim(context.Background(), tok("http://"+host+"/claim/"+pass))
	if err == nil || strings.Contains(err.Error(), pass) {
		t.Errorf("claim error: %v", err)
	}
}

// redirectTarget counts the requests a redirect target gets and keeps their
// Authorization headers.
type redirectTarget struct {
	hits  int
	auths []string
}

// redirectPair starts a server that redirects every request to a new
// target.
func redirectPair(t *testing.T) (from string, target *redirectTarget) {
	t.Helper()
	target = &redirectTarget{}
	to := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target.hits++
		target.auths = append(target.auths, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"accounts":[]}`))
	}))
	t.Cleanup(to.Close)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, to.URL+"/landing", http.StatusFound)
	}))
	t.Cleanup(src.Close)
	return src.URL, target
}

func TestRedirectNotFollowed(t *testing.T) {
	from, target := redirectPair(t)
	for _, c := range []*simplefin.Client{{}, {HTTP: &http.Client{Timeout: 5 * time.Second}}} {
		_, err := c.Accounts(context.Background(), "http://ruser:rpass@"+strings.TrimPrefix(from, "http://")+"/simplefin", simplefin.Query{})
		if err == nil {
			t.Fatal("Accounts followed a redirect")
		}
		if _, err := c.Claim(context.Background(), tok(from+"/claim/x")); err == nil {
			t.Fatal("Claim followed a redirect")
		}
	}
	if target.hits != 0 {
		t.Fatalf("the redirect target got %d requests, with Authorization %q", target.hits, target.auths)
	}
}

func TestClaimTransportErrorIsFixed(t *testing.T) {
	hs := httptest.NewServer(http.NotFoundHandler())
	base := hs.URL
	hs.Close() // nothing listens there now
	_, err := (&simplefin.Client{}).Claim(context.Background(), tok(base+"/claim/secretclaimid42"))
	if err == nil || err.Error() != "simplefin: claim request failed" {
		t.Fatalf("err = %v, want the fixed claim error", err)
	}
	for _, part := range []string{"secretclaimid42", strings.TrimPrefix(base, "http://")} {
		if strings.Contains(err.Error(), part) {
			t.Fatalf("error %q contains %q", err, part)
		}
	}
}
