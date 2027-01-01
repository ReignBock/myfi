// Command fake-simplefin serves a fake SimpleFIN Bridge for local development
// and end-to-end tests. It is never part of the shipped image.
//
// GET /setup-token returns a fresh setup token as plain text. Claiming it
// returns an http loopback access URL that points back at this server.
// GET /setup-token?errors=1 returns an errors token: only the connection it
// makes also gets the seed's "scoped_errors", so one test can see an error
// while every other connection syncs clean. "errors" go to every connection.
//
// The -seed file is JSON. Amounts are decimal strings, as on the real Bridge.
// Every field is optional. The file matches the Add methods of
// internal/simplefintest.
//
// Times are relative, so the seed never ages out of the sync window:
// "balance_days_ago" and "posted_days_ago" count whole days back from the
// day the fake serves the data, and resolve to noon UTC on that day. 0 is
// today. "balance_date" and "posted" take fixed Unix seconds instead, as on
// the real Bridge. A transaction with neither posted time, or with
// "pending": true, is pending.
//
// "days_of_month" makes a transaction that repeats: one on each of those days
// of the last 90 days, today included, with the date added to its ID. Such an
// account never stops at the day its data was made. With -since, days ago
// count back from that date instead of today, so one-off transactions keep
// their dates from one sync to the next. "days_of_month" ignores it.
//
//	{
//	  "connections": [{"id": "c1", "name": "Example Bank", "org_id": "o1",
//	    "org_url": "https://bank.example"}],
//	  "accounts": [{
//	    "id": "a1", "conn_id": "c1", "name": "Checking", "currency": "USD",
//	    "balance": "1234.56", "available": "1200.00", "balance_days_ago": 1,
//	    "transactions": [
//	      {"id": "t1", "posted_days_ago": 3, "amount": "-4.50", "description": "Coffee"},
//	      {"id": "t2", "amount": "-20.00", "description": "Pending", "pending": true}
//	    ]
//	  }],
//	  "errors": [{"code": "con.auth", "message": "Sign in again", "conn_id": "c1"}],
//	  "scoped_errors": [{"code": "con.auth", "message": "Sign in again", "conn_id": "c2"}]
//	}
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/simplefintest"
)

type seedError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	ConnID    string `json:"conn_id"`
	AccountID string `json:"account_id"`
}

type seedFile struct {
	Connections []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		OrgID  string `json:"org_id"`
		OrgURL string `json:"org_url"`
	} `json:"connections"`
	Accounts []struct {
		ID             string  `json:"id"`
		ConnID         string  `json:"conn_id"`
		Name           string  `json:"name"`
		Currency       string  `json:"currency"`
		Balance        string  `json:"balance"`
		Available      *string `json:"available"`
		BalanceDate    int64   `json:"balance_date"`
		BalanceDaysAgo *int    `json:"balance_days_ago"`
		Transactions   []struct {
			ID            string `json:"id"`
			Posted        int64  `json:"posted"`
			PostedDaysAgo *int   `json:"posted_days_ago"`
			DaysOfMonth   []int  `json:"days_of_month"`
			Amount        string `json:"amount"`
			Description   string `json:"description"`
			Pending       bool   `json:"pending"`
		} `json:"transactions"`
	} `json:"accounts"`
	Errors       []seedError `json:"errors"`
	ScopedErrors []seedError `json:"scoped_errors"`

	since time.Time // what one-off days ago count from; zero is the current day
}

// repeatDays is how far back "days_of_month" goes.
const repeatDays = 90

// readSeed reads and checks a seed file.
func readSeed(path string, since time.Time) (*seedFile, error) {
	data, err := os.ReadFile(path) //nolint:gosec // a path the developer passes on the command line
	if err != nil {
		return nil, err
	}
	var f seedFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	f.since = since
	if _, err := f.accountsAt(time.Now()); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &f, nil
}

// at is a seed time: days back from now's UTC day at noon, else fixed Unix
// seconds.
func at(now time.Time, daysAgo *int, unix int64) time.Time {
	if daysAgo == nil {
		return time.Unix(unix, 0)
	}
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d-*daysAgo, 12, 0, 0, 0, time.UTC)
}

// accountsAt is the seed's accounts with every relative time resolved
// against now.
func (f *seedFile) accountsAt(now time.Time) ([]simplefin.Account, error) {
	out := make([]simplefin.Account, 0, len(f.Accounts))
	since := now
	if !f.since.IsZero() {
		since = f.since
	}
	for _, a := range f.Accounts {
		bal, err := simplefin.ParseCents(a.Balance)
		if err != nil {
			return nil, fmt.Errorf("account %s balance: %w", a.ID, err)
		}
		acct := simplefin.Account{ID: a.ID, ConnID: a.ConnID, Name: a.Name, Currency: a.Currency, Balance: bal,
			BalanceDate: at(now, a.BalanceDaysAgo, a.BalanceDate)}
		if a.Available != nil {
			av, err := simplefin.ParseCents(*a.Available)
			if err != nil {
				return nil, fmt.Errorf("account %s available: %w", a.ID, err)
			}
			acct.Available = &av
		}
		for _, t := range a.Transactions {
			amt, err := simplefin.ParseCents(t.Amount)
			if err != nil {
				return nil, fmt.Errorf("transaction %s: %w", t.ID, err)
			}
			if len(t.DaysOfMonth) > 0 {
				for ago := repeatDays; ago >= 0; ago-- {
					on := at(now, &ago, 0)
					if slices.Contains(t.DaysOfMonth, on.Day()) {
						acct.Transactions = append(acct.Transactions, simplefin.Transaction{ID: t.ID + on.Format("-2006-01-02"),
							Posted: on, Amount: amt, Description: t.Description})
					}
				}
				continue
			}
			acct.Transactions = append(acct.Transactions, simplefin.Transaction{ID: t.ID,
				Posted: at(since, t.PostedDaysAgo, t.Posted), Pending: t.Pending, Amount: amt, Description: t.Description})
		}
		out = append(out, acct)
	}
	return out, nil
}

// load adds the seed's connections and errors to srv. The accounts follow on
// every accounts request, so their relative times are always current.
func (f *seedFile) load(srv *simplefintest.Server) {
	for _, c := range f.Connections {
		srv.AddConnection(simplefin.Connection{ID: c.ID, Name: c.Name, OrgID: c.OrgID, OrgURL: c.OrgURL})
	}
	for _, e := range f.Errors {
		srv.AddError(simplefin.Error{Code: e.Code, Message: e.Message, ConnID: e.ConnID, AccountID: e.AccountID})
	}
	for _, e := range f.ScopedErrors {
		srv.AddScopedError(simplefin.Error{Code: e.Code, Message: e.Message, ConnID: e.ConnID, AccountID: e.AccountID})
	}
}

// fresh sets the seed's accounts, resolved against the current time, before
// each accounts request.
func fresh(srv *simplefintest.Server, f *seedFile, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f != nil && strings.HasSuffix(r.URL.Path, "/accounts") {
			as, err := f.accountsAt(time.Now())
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			srv.SetAccounts(as)
		}
		next.ServeHTTP(w, r)
	})
}

func main() {
	addr := flag.String("addr", "localhost:9997", "listen address")
	seed := flag.String("seed", "", "JSON seed file (format at the top of main.go)")
	since := flag.String("since", "", "the date, YYYY-MM-DD, that days ago count back from (default today)")
	flag.Parse()
	var from time.Time
	if *since != "" {
		var err error
		if from, err = time.Parse(time.DateOnly, *since); err != nil {
			log.Fatal(err)
		}
	}

	srv := simplefintest.New()
	var f *seedFile
	if *seed != "" {
		var err error
		if f, err = readSeed(*seed, from); err != nil {
			log.Fatal(err)
		}
		f.load(srv)
	}
	mux := http.NewServeMux()
	mux.Handle("/", fresh(srv, f, srv.Handler()))
	mux.HandleFunc("GET /setup-token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		token := srv.TokenFor
		if r.URL.Query().Get("errors") == "1" {
			token = srv.ErrorsTokenFor
		}
		_, _ = w.Write([]byte(token("http://" + r.Host))) //nolint:gosec // plain text, dev fake
	})
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("fake-simplefin: development-only SimpleFIN Bridge, listening on %s", ln.Addr())
	s := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(s.Serve(ln))
}
