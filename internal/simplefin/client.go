// Package simplefin is the only code that talks to SimpleFIN Bridge. It
// claims setup tokens and reads accounts. It never logs, returns, or puts
// in an error the access URL or its credentials.
package simplefin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ReignBock/myfi/internal/money"
)

// Errors a caller can test with errors.Is.
var (
	ErrPaymentRequired = errors.New("simplefin: payment required")
	ErrAccessRevoked   = errors.New("simplefin: access revoked or credentials wrong")
	ErrTokenUsed       = errors.New("simplefin: setup token already used or unknown")
	ErrBadSetupToken   = errors.New("simplefin: setup token is not valid")
)

const (
	timeout      = 30 * time.Second
	maxBody      = 64 << 20
	maxClaimBody = 4 << 10
)

// Client talks to SimpleFIN Bridge. The zero value works.
type Client struct {
	HTTP *http.Client // nil means a client with a 30 second timeout
}

// Query selects what Accounts asks the Bridge for.
type Query struct {
	Start, End   time.Time
	Pending      bool
	BalancesOnly bool
	Accounts     []string
}

// Set is one Accounts response.
type Set struct {
	Accounts    []Account
	Errors      []Error
	Connections []Connection
}

// Account is one bank account with the transactions in the queried window.
type Account struct {
	ID, ConnID, Name, Currency string
	Balance                    money.Cents
	Available                  *money.Cents
	BalanceDate                time.Time
	Transactions               []Transaction
}

// Transaction is one transaction. Amount is positive for money in.
type Transaction struct {
	ID          string
	Posted      time.Time
	Pending     bool
	Amount      money.Cents
	Description string
}

// Connection names the institution behind accounts. OrgURL is its website or
// bare domain name, as sent, and is empty when the Bridge sends none.
type Connection struct{ ID, Name, OrgID, OrgURL string }

// Error is one entry of the Bridge errlist, kept for the caller to show.
type Error struct{ Code, Message, ConnID, AccountID string }

// client returns a copy of the configured client, or a default one, that
// never follows a redirect: a 3xx answer is a failed status, so credentials
// never reach another address.
func (c *Client) client() *http.Client {
	h := http.Client{Timeout: timeout}
	if c != nil && c.HTTP != nil {
		h = *c.HTTP
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &h
}

// checkScheme applies the MYFI_PUBLIC_URL rule: https, or http for loopback.
func checkScheme(u *url.URL) bool {
	if u.Host == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		h := u.Hostname()
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	}
	return false
}

// Claim exchanges a setup token for an access URL.
func (c *Client) Claim(ctx context.Context, setupToken string) (string, error) {
	raw, err := decodeToken(strings.TrimSpace(setupToken))
	if err != nil {
		return "", ErrBadSetupToken
	}
	claim, err := url.Parse(raw)
	if err != nil || !checkScheme(claim) || claim.User != nil {
		return "", ErrBadSetupToken
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, claim.String(), nil)
	if err != nil {
		return "", ErrBadSetupToken
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return "", claimFailed(err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden:
		return "", ErrTokenUsed
	case http.StatusPaymentRequired:
		return "", ErrPaymentRequired
	default:
		return "", fmt.Errorf("simplefin: claim failed with status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxClaimBody))
	if err != nil {
		return "", claimFailed(err)
	}
	access := strings.TrimSpace(string(body))
	u, err := url.Parse(access)
	if err != nil || !checkScheme(u) || u.User == nil {
		return "", errors.New("simplefin: claim returned an unusable access URL")
	}
	return access, nil
}

func decodeToken(s string) (string, error) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return string(b), nil
		}
	}
	return "", errors.New("not base64")
}

// Accounts reads accounts, and optionally transactions, from the Bridge.
func (c *Client) Accounts(ctx context.Context, accessURL string, q Query) (Set, error) {
	u, err := url.Parse(accessURL)
	if err != nil || !checkScheme(u) || u.User == nil {
		return Set{}, errors.New("simplefin: access URL is not valid")
	}
	user := u.User.Username()
	pass, _ := u.User.Password()
	base := *u
	base.User = nil
	base.Path = strings.TrimRight(base.Path, "/") + "/accounts"
	base.RawPath = ""
	vals := url.Values{"version": {"2"}}
	if !q.Start.IsZero() {
		vals.Set("start-date", strconv.FormatInt(q.Start.Unix(), 10))
	}
	if !q.End.IsZero() {
		vals.Set("end-date", strconv.FormatInt(q.End.Unix(), 10))
	}
	if q.Pending {
		vals.Set("pending", "1")
	}
	if q.BalancesOnly {
		vals.Set("balances-only", "1")
	}
	for _, a := range q.Accounts {
		vals.Add("account", a)
	}
	base.RawQuery = vals.Encode()

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return Set{}, errors.New("simplefin: access URL is not valid")
	}
	req.SetBasicAuth(user, pass)
	resp, err := c.client().Do(req)
	if err != nil {
		return Set{}, redact(err, u, &base)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusPaymentRequired:
		return Set{}, ErrPaymentRequired
	case http.StatusForbidden:
		return Set{}, ErrAccessRevoked
	default:
		return Set{}, fmt.Errorf("simplefin: accounts request failed with status %d", resp.StatusCode)
	}
	var w wireSet
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&w); err != nil {
		return Set{}, errors.New("simplefin: response is not valid JSON")
	}
	return w.convert()
}

// claimFailed turns a claim transport error into a fixed error. The claim
// URL is the setup token, so no part of the error text is kept.
func claimFailed(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("simplefin: request timed out")
	case errors.Is(err, context.Canceled):
		return context.Canceled
	}
	return errors.New("simplefin: claim request failed")
}

// redact drops the URL, user, and password from a transport error.
func redact(err error, urls ...*url.URL) error {
	var ue *url.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("simplefin: request timed out")
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.As(err, &ue):
		msg := ue.Err.Error()
		for _, u := range urls {
			msg = scrub(msg, u)
		}
		return fmt.Errorf("simplefin: %s request failed: %s", ue.Op, msg)
	}
	msg := err.Error()
	for _, u := range urls {
		msg = scrub(msg, u)
	}
	return errors.New("simplefin: request failed: " + msg)
}

func scrub(s string, u *url.URL) string {
	if u.User != nil {
		if n := u.User.Username(); n != "" {
			s = strings.ReplaceAll(s, n, "[redacted]")
		}
		if p, ok := u.User.Password(); ok && p != "" {
			s = strings.ReplaceAll(s, p, "[redacted]")
		}
	}
	return s
}

type wireSet struct {
	ErrList []struct {
		Code      string `json:"code"`
		Msg       string `json:"msg"`
		ConnID    string `json:"conn_id"`
		AccountID string `json:"account_id"`
	} `json:"errlist"`
	Errors      []string `json:"errors"`
	Connections []struct {
		ConnID string `json:"conn_id"`
		Name   string `json:"name"`
		OrgID  string `json:"org_id"`
		OrgURL string `json:"org_url"`
	} `json:"connections"`
	Accounts []struct {
		ID           string  `json:"id"`
		Name         string  `json:"name"`
		ConnID       string  `json:"conn_id"`
		Currency     string  `json:"currency"`
		Balance      string  `json:"balance"`
		Available    *string `json:"available-balance"`
		BalanceDate  int64   `json:"balance-date"`
		Transactions []struct {
			ID          string `json:"id"`
			Posted      int64  `json:"posted"`
			Amount      string `json:"amount"`
			Description string `json:"description"`
			Pending     bool   `json:"pending"`
		} `json:"transactions"`
	} `json:"accounts"`
}

func (w wireSet) convert() (Set, error) {
	var s Set
	for _, e := range w.ErrList {
		s.Errors = append(s.Errors, Error{Code: e.Code, Message: e.Msg, ConnID: e.ConnID, AccountID: e.AccountID})
	}
	for _, e := range w.Errors {
		s.Errors = append(s.Errors, Error{Message: e})
	}
	for _, c := range w.Connections {
		s.Connections = append(s.Connections, Connection{ID: c.ConnID, Name: c.Name, OrgID: c.OrgID, OrgURL: c.OrgURL})
	}
	for _, a := range w.Accounts {
		bal, err := ParseCents(a.Balance)
		if err != nil {
			return Set{}, fmt.Errorf("simplefin: account balance: %w", err)
		}
		out := Account{ID: a.ID, ConnID: a.ConnID, Name: a.Name, Currency: a.Currency, Balance: bal, BalanceDate: time.Unix(a.BalanceDate, 0).UTC()}
		if a.Available != nil {
			av, err := ParseCents(*a.Available)
			if err != nil {
				return Set{}, fmt.Errorf("simplefin: available balance: %w", err)
			}
			out.Available = &av
		}
		for _, t := range a.Transactions {
			amt, err := ParseCents(t.Amount)
			if err != nil {
				return Set{}, fmt.Errorf("simplefin: transaction amount: %w", err)
			}
			out.Transactions = append(out.Transactions, Transaction{
				ID: t.ID, Posted: time.Unix(t.Posted, 0).UTC(), Pending: t.Pending || t.Posted == 0,
				Amount: amt, Description: t.Description,
			})
		}
		s.Accounts = append(s.Accounts, out)
	}
	return s, nil
}

// ParseCents reads a decimal string: optional sign, digits, and an optional
// point followed by one or two digits. It uses no floating point.
func ParseCents(s string) (money.Cents, error) {
	orig := s
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	whole, frac, _ := strings.Cut(s, ".")
	hasPoint := strings.Contains(s, ".")
	if whole == "" || !digits(whole) || len(whole) > 15 || (hasPoint && (len(frac) < 1 || len(frac) > 2 || !digits(frac))) {
		return 0, fmt.Errorf("invalid amount %q", orig)
	}
	for len(frac) < 2 {
		frac += "0"
	}
	w, _ := strconv.ParseInt(whole, 10, 64)
	f, _ := strconv.ParseInt(frac, 10, 64)
	c := w*100 + f
	if neg {
		c = -c
	}
	return money.Cents(c), nil
}

func digits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
