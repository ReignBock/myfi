// Command fake-simplefin serves a fake SimpleFIN Bridge for local development
// and end-to-end tests. It is never part of the shipped image.
//
// GET /setup-token returns a fresh setup token as plain text. Claiming it
// returns an http loopback access URL that points back at this server.
// GET /setup-token?errors=1 returns an errors token: only the connection it
// makes also gets the seed's "scoped_errors", so one test can see an error
// while every other connection syncs clean. "errors" go to every connection.
//
// The -seed file is JSON. Amounts are decimal strings and times are Unix
// seconds, as on the real Bridge. Every field is optional. A transaction with
// posted 0, or "pending": true, is pending. The file matches the Add methods
// of internal/simplefintest.
//
//	{
//	  "connections": [{"id": "c1", "name": "Example Bank", "org_id": "o1"}],
//	  "accounts": [{
//	    "id": "a1", "conn_id": "c1", "name": "Checking", "currency": "USD",
//	    "balance": "1234.56", "available": "1200.00", "balance_date": 1700000000,
//	    "transactions": [
//	      {"id": "t1", "posted": 1699000000, "amount": "-4.50", "description": "Coffee"},
//	      {"id": "t2", "posted": 0, "amount": "-20.00", "description": "Pending", "pending": true}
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
	"time"

	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/simplefintest"
)

type seedFile struct {
	Connections []struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		OrgID string `json:"org_id"`
	} `json:"connections"`
	Accounts []struct {
		ID           string  `json:"id"`
		ConnID       string  `json:"conn_id"`
		Name         string  `json:"name"`
		Currency     string  `json:"currency"`
		Balance      string  `json:"balance"`
		Available    *string `json:"available"`
		BalanceDate  int64   `json:"balance_date"`
		Transactions []struct {
			ID          string `json:"id"`
			Posted      int64  `json:"posted"`
			Amount      string `json:"amount"`
			Description string `json:"description"`
			Pending     bool   `json:"pending"`
		} `json:"transactions"`
	} `json:"accounts"`
	Errors []struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		ConnID    string `json:"conn_id"`
		AccountID string `json:"account_id"`
	} `json:"errors"`
	ScopedErrors []struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		ConnID    string `json:"conn_id"`
		AccountID string `json:"account_id"`
	} `json:"scoped_errors"`
}

func load(srv *simplefintest.Server, path string) error {
	data, err := os.ReadFile(path) //nolint:gosec // a path the developer passes on the command line
	if err != nil {
		return err
	}
	var f seedFile
	if err := json.Unmarshal(data, &f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, c := range f.Connections {
		srv.AddConnection(simplefin.Connection{ID: c.ID, Name: c.Name, OrgID: c.OrgID})
	}
	for _, a := range f.Accounts {
		bal, err := simplefin.ParseCents(a.Balance)
		if err != nil {
			return fmt.Errorf("account %s balance: %w", a.ID, err)
		}
		acct := simplefin.Account{ID: a.ID, ConnID: a.ConnID, Name: a.Name, Currency: a.Currency, Balance: bal, BalanceDate: time.Unix(a.BalanceDate, 0)}
		if a.Available != nil {
			av, err := simplefin.ParseCents(*a.Available)
			if err != nil {
				return fmt.Errorf("account %s available: %w", a.ID, err)
			}
			acct.Available = &av
		}
		srv.AddAccount(acct)
		for _, t := range a.Transactions {
			amt, err := simplefin.ParseCents(t.Amount)
			if err != nil {
				return fmt.Errorf("transaction %s: %w", t.ID, err)
			}
			srv.AddTransaction(a.ID, simplefin.Transaction{ID: t.ID, Posted: time.Unix(t.Posted, 0), Pending: t.Pending, Amount: amt, Description: t.Description})
		}
	}
	for _, e := range f.Errors {
		srv.AddError(simplefin.Error{Code: e.Code, Message: e.Message, ConnID: e.ConnID, AccountID: e.AccountID})
	}
	for _, e := range f.ScopedErrors {
		srv.AddScopedError(simplefin.Error{Code: e.Code, Message: e.Message, ConnID: e.ConnID, AccountID: e.AccountID})
	}
	return nil
}

func main() {
	addr := flag.String("addr", "localhost:9997", "listen address")
	seed := flag.String("seed", "", "JSON seed file (format at the top of main.go)")
	flag.Parse()

	srv := simplefintest.New()
	if *seed != "" {
		if err := load(srv, *seed); err != nil {
			log.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	mux.Handle("/", srv.Handler())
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
