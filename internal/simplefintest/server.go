// Package simplefintest is a scripted fake SimpleFIN Bridge. Tests use
// NewServer. cmd/fake-simplefin uses New and Handler.
package simplefintest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
)

const (
	accessUser = "bridge-user"
	accessPass = "bridge-pass"
	accessPath = "/simplefin"
)

// Server is a fake Bridge. It is safe for concurrent use.
type Server struct {
	// URL is the base URL when the server came from NewServer.
	URL string

	hts *httptest.Server

	mu       sync.Mutex
	next     int
	tokens   map[string]bool // claim id to used
	accounts []simplefin.Account
	errs     []simplefin.Error
	conns    []simplefin.Connection
	status   int
	requests int
	// ignoreDates serves every posted transaction, whatever the window.
	ignoreDates bool
}

// New returns a Server with no listener. Serve its Handler.
func New() *Server { return &Server{tokens: map[string]bool{}} }

// NewServer starts a Server on a loopback port and stops it with the test.
func NewServer(t testing.TB) *Server {
	s := New()
	s.hts = httptest.NewServer(s.Handler())
	s.URL = s.hts.URL
	t.Cleanup(s.hts.Close)
	return s
}

// SetupToken returns a fresh unused setup token for a server from NewServer.
func (s *Server) SetupToken() string { return s.TokenFor(s.URL) }

// TokenFor returns a fresh unused setup token whose claim URL is under base.
func (s *Server) TokenFor(base string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	id := "claim" + strconv.Itoa(s.next)
	s.tokens[id] = false
	return base64.StdEncoding.EncodeToString([]byte(strings.TrimRight(base, "/") + "/claim/" + id))
}

// AccessURL is the URL a claim returns, for a server from NewServer.
func (s *Server) AccessURL() string { return accessURLFor(strings.TrimPrefix(s.URL, "http://")) }

func accessURLFor(host string) string {
	return "http://" + accessUser + ":" + accessPass + "@" + host + accessPath
}

// AddConnection adds a connection to every accounts response.
func (s *Server) AddConnection(c simplefin.Connection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conns = append(s.conns, c)
}

// AddAccount adds an account. Its Transactions are served too.
func (s *Server) AddAccount(a simplefin.Account) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts = append(s.accounts, a)
}

// AddTransaction appends a transaction to the account with the given ID.
func (s *Server) AddTransaction(accountID string, t simplefin.Transaction) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.accounts {
		if s.accounts[i].ID == accountID {
			s.accounts[i].Transactions = append(s.accounts[i].Transactions, t)
			return
		}
	}
	panic("simplefintest: no account " + accountID)
}

// RemoveTransaction removes a transaction by ID from the account with the
// given ID.
func (s *Server) RemoveTransaction(accountID, txID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.accounts {
		if s.accounts[i].ID != accountID {
			continue
		}
		kept := s.accounts[i].Transactions[:0]
		for _, t := range s.accounts[i].Transactions {
			if t.ID != txID {
				kept = append(kept, t)
			}
		}
		s.accounts[i].Transactions = kept
		return
	}
	panic("simplefintest: no account " + accountID)
}

// RemoveAccount stops serving the account with the given ID.
func (s *Server) RemoveAccount(accountID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.accounts {
		if s.accounts[i].ID == accountID {
			s.accounts = append(s.accounts[:i], s.accounts[i+1:]...)
			return
		}
	}
	panic("simplefintest: no account " + accountID)
}

// SetBalance changes the balance of the account with the given ID.
func (s *Server) SetBalance(accountID string, balance money.Cents) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.accounts {
		if s.accounts[i].ID == accountID {
			s.accounts[i].Balance = balance
			return
		}
	}
	panic("simplefintest: no account " + accountID)
}

// AddError adds an entry to the errlist of every accounts response.
func (s *Server) AddError(e simplefin.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errs = append(s.errs, e)
}

// ClearErrors removes every scripted error.
func (s *Server) ClearErrors() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errs = nil
}

// IgnoreDates makes every later accounts response include every posted
// transaction, whatever start-date and end-date ask for, as a careless bank
// might.
func (s *Server) IgnoreDates() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ignoreDates = true
}

// Status makes every later accounts request answer with code. Zero restores
// normal answers.
func (s *Server) Status(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = code
}

// Requests counts every request to /accounts, including failed ones.
func (s *Server) Requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

// Handler serves the claim and accounts endpoints.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /claim/{id}", s.claim)
	mux.HandleFunc("GET "+accessPath+"/accounts", s.listAccounts)
	return mux
}

func (s *Server) claim(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	id := r.PathValue("id")
	used, ok := s.tokens[id]
	if ok && !used {
		s.tokens[id] = true
	}
	s.mu.Unlock()
	if !ok || used {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(accessURLFor(r.Host))) //nolint:gosec // plain text, dev fake
}

func dec(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s%d.%02d", sign, c/100, c%100)
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests++
	if u, p, ok := r.BasicAuth(); !ok || u != accessUser || p != accessPass {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if s.status != 0 {
		http.Error(w, http.StatusText(s.status), s.status)
		return
	}
	q := r.URL.Query()
	var start, end int64
	hasStart, hasEnd := q.Get("start-date") != "", q.Get("end-date") != ""
	start, _ = strconv.ParseInt(q.Get("start-date"), 10, 64)
	end, _ = strconv.ParseInt(q.Get("end-date"), 10, 64)
	wantIDs := map[string]bool{}
	for _, id := range q["account"] {
		wantIDs[id] = true
	}
	balancesOnly := q.Get("balances-only") == "1"
	pending := q.Get("pending") == "1"

	type tx struct {
		ID          string `json:"id"`
		Posted      int64  `json:"posted"`
		Amount      string `json:"amount"`
		Description string `json:"description"`
		Pending     bool   `json:"pending,omitempty"`
	}
	type acct struct {
		ID           string  `json:"id"`
		Name         string  `json:"name"`
		ConnID       string  `json:"conn_id"`
		Currency     string  `json:"currency"`
		Balance      string  `json:"balance"`
		Available    *string `json:"available-balance,omitempty"`
		BalanceDate  int64   `json:"balance-date"`
		Transactions []tx    `json:"transactions"`
	}
	type errEntry struct {
		Code      string `json:"code"`
		Msg       string `json:"msg"`
		ConnID    string `json:"conn_id,omitempty"`
		AccountID string `json:"account_id,omitempty"`
	}
	type conn struct {
		ConnID string `json:"conn_id"`
		Name   string `json:"name"`
		OrgID  string `json:"org_id"`
	}
	out := struct {
		ErrList     []errEntry `json:"errlist"`
		Connections []conn     `json:"connections"`
		Accounts    []acct     `json:"accounts"`
	}{ErrList: []errEntry{}, Connections: []conn{}, Accounts: []acct{}}
	for _, e := range s.errs {
		out.ErrList = append(out.ErrList, errEntry{e.Code, e.Message, e.ConnID, e.AccountID})
	}
	for _, c := range s.conns {
		out.Connections = append(out.Connections, conn{c.ID, c.Name, c.OrgID})
	}
	for _, a := range s.accounts {
		if len(wantIDs) > 0 && !wantIDs[a.ID] {
			continue
		}
		oa := acct{ID: a.ID, Name: a.Name, ConnID: a.ConnID, Currency: a.Currency, Balance: dec(int64(a.Balance)),
			BalanceDate: a.BalanceDate.Unix(), Transactions: []tx{}}
		if a.Available != nil {
			v := dec(int64(*a.Available))
			oa.Available = &v
		}
		if !balancesOnly {
			for _, t := range a.Transactions {
				isPending := t.Pending || t.Posted.IsZero() || t.Posted.Unix() == 0
				if isPending && !pending {
					continue
				}
				if !isPending && !s.ignoreDates {
					p := t.Posted.Unix()
					if hasStart && p < start || hasEnd && p >= end {
						continue
					}
				}
				var posted int64
				if !isPending {
					posted = t.Posted.Unix()
				}
				oa.Transactions = append(oa.Transactions, tx{t.ID, posted, dec(int64(t.Amount)), t.Description, isPending})
			}
		}
		out.Accounts = append(out.Accounts, oa)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
