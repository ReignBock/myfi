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
	// errorsUser is the access user of a claim from an errors token. Only its
	// accounts responses carry the scoped errors.
	errorsUser = "bridge-user-errors"
)

// Server is a fake Bridge. It is safe for concurrent use.
type Server struct {
	// URL is the base URL when the server came from NewServer.
	URL string

	hts *httptest.Server

	mu       sync.Mutex
	next     int
	tokens   map[string]bool // claim id to used
	withErrs map[string]bool // claim ids of errors tokens
	accounts []simplefin.Account
	errs     []simplefin.Error
	scoped   []simplefin.Error // only for connections from errors tokens
	conns    []simplefin.Connection
	status   int
	requests int
	// ignoreDates serves every posted transaction, whatever the window.
	ignoreDates bool
}

// New returns a Server with no listener. Serve its Handler.
func New() *Server { return &Server{tokens: map[string]bool{}, withErrs: map[string]bool{}} }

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

// ErrorsSetupToken returns a fresh errors token for a server from NewServer.
func (s *Server) ErrorsSetupToken() string { return s.ErrorsTokenFor(s.URL) }

// TokenFor returns a fresh unused setup token whose claim URL is under base.
func (s *Server) TokenFor(base string) string { return s.token(base, false) }

// ErrorsTokenFor is TokenFor for an errors token: the connection it makes
// also gets the scoped errors (AddScopedError). Other connections do not.
func (s *Server) ErrorsTokenFor(base string) string { return s.token(base, true) }

func (s *Server) token(base string, withErrs bool) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	id := "claim" + strconv.Itoa(s.next)
	s.tokens[id] = false
	if withErrs {
		s.withErrs[id] = true
	}
	return base64.StdEncoding.EncodeToString([]byte(strings.TrimRight(base, "/") + "/claim/" + id))
}

// AccessURL is the URL a claim returns, for a server from NewServer.
func (s *Server) AccessURL() string { return accessURLFor(strings.TrimPrefix(s.URL, "http://")) }

func accessURLFor(host string) string { return accessURLAs(accessUser, host) }

func accessURLAs(user, host string) string {
	return "http://" + user + ":" + accessPass + "@" + host + accessPath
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

// SetAccounts replaces every account, with its transactions, in one step.
func (s *Server) SetAccounts(as []simplefin.Account) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts = as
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

// AddScopedError adds an entry to the errlist of accounts responses for
// connections made with an errors token only.
func (s *Server) AddScopedError(e simplefin.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scoped = append(s.scoped, e)
}

// ClearErrors removes every scripted error, scoped ones too.
func (s *Server) ClearErrors() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errs = nil
	s.scoped = nil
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
	user := accessUser
	if s.withErrs[id] {
		user = errorsUser
	}
	s.mu.Unlock()
	if !ok || used {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(accessURLAs(user, r.Host))) //nolint:gosec // plain text, dev fake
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
	u, p, ok := r.BasicAuth()
	if !ok || (u != accessUser && u != errorsUser) || p != accessPass {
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
		OrgURL string `json:"org_url,omitempty"`
	}
	out := struct {
		ErrList     []errEntry `json:"errlist"`
		Connections []conn     `json:"connections"`
		Accounts    []acct     `json:"accounts"`
	}{ErrList: []errEntry{}, Connections: []conn{}, Accounts: []acct{}}
	errs := s.errs
	if u == errorsUser {
		errs = append(append([]simplefin.Error{}, s.errs...), s.scoped...)
	}
	for _, e := range errs {
		out.ErrList = append(out.ErrList, errEntry{e.Code, e.Message, e.ConnID, e.AccountID})
	}
	for _, c := range s.conns {
		out.Connections = append(out.Connections, conn{c.ID, c.Name, c.OrgID, c.OrgURL})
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
