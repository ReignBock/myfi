package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/apitest"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
)

type accountBody struct {
	ID            int64   `json:"id"`
	OwnerID       int64   `json:"ownerId"`
	OwnerName     string  `json:"ownerName"`
	BankName      string  `json:"bankName"`
	Name          string  `json:"name"`
	DisplayName   *string `json:"displayName"`
	ShownName     string  `json:"shownName"`
	Kind          string  `json:"kind"`
	KindConfirmed bool    `json:"kindConfirmed"`
	Currency      string  `json:"currency"`
	Manual        bool    `json:"manual"`
	Hidden        bool    `json:"hidden"`
	Balance       int64   `json:"balanceCents"`
	Predicted     *bool   `json:"predicted"`
	Available     *int64  `json:"availableCents"`
	BalanceOn     string  `json:"balanceOn"`
	Starting      *int64  `json:"startingBalanceCents"`
	StartingOn    string  `json:"startingOn"`
	Earlier       *int64  `json:"earlierBalanceCents"`
	EarlierOn     string  `json:"earlierOn"`
	LastSyncedAt  *string `json:"lastSyncedAt"`
	Rights        string  `json:"rights"`
	BankSite      string  `json:"bankSite"`
	LoginLink     string  `json:"loginLink"`
}

type linkSummaryBody struct {
	Kind            string `json:"kind"`
	TargetName      string `json:"targetName"`
	Automatic       bool   `json:"automatic"`
	GroupID         *int64 `json:"groupId"`
	BillID          *int64 `json:"billId"`
	CanSplit        *bool  `json:"canSplit"`
	TargetAccountID *int64 `json:"targetAccountId"`
}

type txBody struct {
	ID          int64             `json:"id"`
	AccountID   int64             `json:"accountId"`
	PostedOn    string            `json:"postedOn"`
	Amount      int64             `json:"amountCents"`
	Description string            `json:"description"`
	Source      string            `json:"source"`
	Pending     bool              `json:"pending"`
	Links       []linkSummaryBody `json:"links"`
	Match       *matchBody        `json:"match"`
	Interest    *bool             `json:"interest"`
	BillDue     *bool             `json:"billDue"`
	BillID      *int64            `json:"billId"`
	ScheduledOn string            `json:"scheduledOn"`
}

type txPageBody struct {
	Transactions []txBody `json:"transactions"`
	NextCursor   *string  `json:"nextCursor"`
}

type dueBody struct {
	AccountID  int64  `json:"accountId"`
	DueOn      string `json:"dueOn"`
	FinanceDay string `json:"financeDay"`
	Amount     int64  `json:"amountCents"`
	Paid       int64  `json:"paidCents"`
	Covered    bool   `json:"covered"`
	Overdue    bool   `json:"overdue"`
	Handled    bool   `json:"handled"`
	Settled    *bool  `json:"settled"`
	Moved      *bool  `json:"moved"`
	Movable    *bool  `json:"movable"`
	Predicted  *bool  `json:"predicted"`
	SinceOn    string `json:"sinceOn"`
	Planned    *int64 `json:"plannedCents"`
}

func at(path string, args ...any) string { return fmt.Sprintf("/api/v1"+path, args...) }

func wantStatus(t *testing.T, res *apitest.Response, status int) {
	t.Helper()
	if res.Status != status {
		t.Fatalf("status = %d, want %d: %s", res.Status, status, res.Body)
	}
}

// createManual adds a manual account through the API. Its created_at is set
// to 2026-11-01, so its due dates fit the test clock (2026-11-15).
func createManual(t *testing.T, e *apitest.Env, who money.PersonID, name, kind string, start int64, on string) accountBody {
	t.Helper()
	res := e.As(who).Do("POST", at("/accounts"), map[string]any{"name": name, "kind": kind,
		"startingBalanceCents": start, "startingOn": on})
	wantStatus(t, res, 201)
	var a accountBody
	res.Decode(&a)
	scalar(t, e, `update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1 returning 0`, a.ID)
	return a
}

func scalar(t *testing.T, e *apitest.Env, sql string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := e.DB.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// syncedAccount stores a synced account for who, as a sync would.
func syncedAccount(t *testing.T, e *apitest.Env, who money.PersonID, name, kind string, balance int64) int64 {
	t.Helper()
	conn := scalar(t, e, `select coalesce((select id from simplefin_connections where person_id = $1),
		(select 0))`, int64(who))
	if conn == 0 {
		conn = scalar(t, e, `insert into simplefin_connections (person_id, access_url_enc, sync_minute) values ($1, '\x00', 5) returning id`, int64(who))
	}
	acct := scalar(t, e, `insert into accounts (owner_id, connection_id, simplefin_id, bank_name, name, kind, kind_confirmed, created_at)
		values ($1, $2, $3, 'Test Bank', $3, $4, true, '2026-10-01T00:00:00Z') returning id`, int64(who), conn, name, kind)
	scalar(t, e, `insert into account_balances (account_id, day, balance_cents) values ($1, '2026-11-14', $2) returning 0`, acct, balance)
	return acct
}

// syncedTx stores a synced transaction. amount keeps the bank's sign.
func syncedTx(t *testing.T, e *apitest.Env, acct int64, on string, amount int64, desc string) int64 {
	t.Helper()
	return scalar(t, e, `insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source)
		values ($1, 'sf' || nextval('transactions_id_seq'), $2::date, $3, $4, 'synced') returning id`, acct, on, amount, desc)
}

func TestManualAccountFlow(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	a := createManual(t, e, jordan, " Cash box ", "checking", 12345, "2026-11-01")
	if a.Name != "Cash box" || a.ShownName != "Cash box" || a.BankName != "Manual" || !a.Manual || a.Kind != "checking" ||
		!a.KindConfirmed || a.Currency != "USD" || a.Balance != 12345 || a.Predicted == nil || *a.Predicted ||
		a.BalanceOn != "2026-11-01" || a.Rights != "owner" || a.OwnerID != int64(jordan) || a.OwnerName != "Jordan" ||
		a.LastSyncedAt != nil || a.DisplayName != nil || a.Starting == nil || *a.Starting != 12345 ||
		a.StartingOn != "2026-11-01" {
		t.Fatalf("created = %+v", a)
	}
	one := at("/accounts/%d", a.ID)

	var list []accountBody
	e.As(jordan).Do("GET", at("/accounts?view=mine"), nil).Decode(&list)
	if len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("mine = %+v", list)
	}
	if p := wantProblem(t, e.As(jordan).Do("GET", at("/accounts?view=theirs"), nil), 422); p.Field != "view" {
		t.Fatalf("bad view: %+v", p)
	}
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/accounts"), map[string]any{"name": "", "kind": "checking",
		"startingBalanceCents": 1, "startingOn": "2026-11-01"}), 422); p.Field != "name" || p.Detail == "" {
		t.Fatalf("empty name: %+v", p)
	}
	wantProblem(t, e.As(jordan).Do("POST", at("/accounts"), json.RawMessage(`{"name": "X", "kind": "checking",
		"startingBalanceCents": 1.5, "startingOn": "2026-11-01"}`)), 400)

	var got accountBody
	res := e.As(jordan).Do("PATCH", one, map[string]any{"displayName": "Box"})
	res.Decode(&got)
	if res.Status != 200 || got.ShownName != "Box" || got.DisplayName == nil || *got.DisplayName != "Box" || got.Name != "Cash box" {
		t.Fatalf("rename: %d %s", res.Status, res.Body)
	}

	wantProblem(t, e.As(casey).Do("GET", one, nil), 404)
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", a.ID, casey), map[string]any{"rights": "view"}), 204)
	res = e.As(casey).Do("GET", one, nil)
	res.Decode(&got)
	if res.Status != 200 || got.Rights != "view" {
		t.Fatalf("shared get: %d %s", res.Status, res.Body)
	}
	e.As(casey).Do("GET", at("/accounts"), nil).Decode(&list)
	if len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("Casey ours = %+v", list)
	}
	e.As(casey).Do("GET", at("/accounts?view=mine"), nil).Decode(&list)
	if len(list) != 0 {
		t.Fatalf("Casey mine = %+v", list)
	}
	wantProblem(t, e.As(casey).Do("PATCH", one, map[string]any{"displayName": "Mine now"}), 403)
	wantProblem(t, e.As(casey).Do("GET", at("/accounts/%d/shares", a.ID), nil), 403)
	wantProblem(t, e.As(casey).Do("DELETE", one, nil), 403)
	wantProblem(t, e.As(riley).Do("GET", one, nil), 404)

	var shares []struct {
		PersonID   int64  `json:"personId"`
		PersonName string `json:"personName"`
		Rights     string `json:"rights"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/shares", a.ID), nil).Decode(&shares)
	if len(shares) != 1 || shares[0].PersonID != int64(casey) || shares[0].PersonName != "Casey" || shares[0].Rights != "view" {
		t.Fatalf("shares = %+v", shares)
	}
	if p := wantProblem(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", a.ID, casey), map[string]any{"rights": "all"}), 422); p.Field != "rights" {
		t.Fatalf("bad rights: %+v", p)
	}
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", a.ID, casey), map[string]any{"rights": "none"}), 204)
	wantProblem(t, e.As(casey).Do("GET", one, nil), 404)

	var hist []struct {
		Action string         `json:"action"`
		Actor  *personBody    `json:"actor"`
		Before map[string]any `json:"before"`
		After  map[string]any `json:"after"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/history", a.ID), nil).Decode(&hist)
	if len(hist) < 3 || hist[0].Action != accounts.ActionCreated || hist[0].Actor == nil || hist[0].Actor.ID != int64(jordan) ||
		hist[0].Before != nil || hist[0].After["startingBalanceCents"] != float64(12345) {
		t.Fatalf("history = %+v", hist)
	}

	wantStatus(t, e.As(jordan).Do("DELETE", one, nil), 204)
	wantProblem(t, e.As(jordan).Do("GET", one, nil), 404)
}

type personBody struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// TestPrivateAccountIs404: someone the account is not shared with gets 404
// from every operation on it or its transactions, the same as for a missing
// account.
func TestPrivateAccountIs404(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, riley := e.Person("Jordan"), e.Person("Riley")
	a := createManual(t, e, jordan, "Private", "card", -5000, "2026-11-01")
	tx := syncedTx(t, e, syncedAccount(t, e, jordan, "Everyday", "checking", 1000), "2026-11-10", -500, "Coffee")
	entry := scalar(t, e, `insert into transactions (account_id, posted_on, amount_cents, description, source, created_by)
		values ($1, '2026-11-05', -100, 'Snack', 'manual', $2) returning id`, a.ID, int64(jordan))
	entryBody := map[string]any{"postedOn": "2026-11-05", "amountCents": -100, "description": "Snack"}
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{"GET", at("/accounts/%d", a.ID), nil},
		{"PATCH", at("/accounts/%d", a.ID), map[string]any{"displayName": "Mine"}},
		{"DELETE", at("/accounts/%d", a.ID), nil},
		{"GET", at("/accounts/%d/shares", a.ID), nil},
		{"PUT", at("/accounts/%d/shares/%d", a.ID, riley), map[string]any{"rights": "edit"}},
		{"GET", at("/accounts/%d/details", a.ID), nil},
		{"PUT", at("/accounts/%d/details", a.ID), map[string]any{"dueDay": 10, "rateBp": 2499, "minPaymentCents": 3500}},
		{"GET", at("/accounts/%d/promotions", a.ID), nil},
		{"POST", at("/accounts/%d/promotions", a.ID), map[string]any{"name": "Sofa", "purchaseOn": "2026-10-01",
			"endOn": "2027-10-01", "paymentCents": 5000, "postPromoRateBp": 2999, "balanceCents": 60000}},
		{"GET", at("/accounts/%d/due", a.ID), nil},
		{"PUT", at("/accounts/%d/planned-payments/2026-12-10", a.ID), map[string]any{"amountCents": 100}},
		{"DELETE", at("/accounts/%d/planned-payments/2026-12-10", a.ID), nil},
		{"POST", at("/accounts/%d/handled/2026-11-10", a.ID), nil},
		{"GET", at("/accounts/%d/handled/2026-11-10", a.ID), nil},
		{"DELETE", at("/accounts/%d/handled/2026-11-10", a.ID), nil},
		{"GET", at("/accounts/%d/transactions", a.ID), nil},
		{"POST", at("/accounts/%d/entries", a.ID), entryBody},
		{"POST", at("/accounts/%d/expected", a.ID), entryBody},
		{"GET", at("/accounts/%d/predictions", a.ID), nil},
		{"POST", at("/accounts/%d/confirmations", a.ID), map[string]any{"onDay": "2026-11-10", "balanceCents": -100}},
		{"GET", at("/accounts/%d/payments", a.ID), nil},
		{"GET", at("/accounts/%d/history", a.ID), nil},
		{"PATCH", at("/entries/%d", entry), entryBody},
		{"DELETE", at("/entries/%d", entry), nil},
		{"GET", at("/transactions/%d/comments", tx), nil},
		{"POST", at("/transactions/%d/comments", tx), map[string]any{"body": "Hi"}},
		{"POST", at("/transactions/%d/links", tx), map[string]any{"kind": "payment", "targetAccountId": a.ID}},
		{"DELETE", at("/transactions/%d/links", tx), nil},
		{"GET", at("/auto-confirm/account/%d", a.ID), nil},
		{"PUT", at("/auto-confirm/account/%d", a.ID), map[string]any{"on": false}},
	} {
		res := e.As(riley).Do(r.method, r.path, r.body)
		if res.Status != 404 || res.ContentType != "application/problem+json" {
			t.Errorf("%s %s: %d %s", r.method, r.path, res.Status, res.Body)
		}
	}
	if n := scalar(t, e, `select count(*) from account_history where actor_id = $1`, int64(riley)); n != 0 {
		t.Fatalf("Riley changed something: %d history rows", n)
	}
}

func TestEntriesAndTransactionPages(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	a := createManual(t, e, jordan, "Cash box", "checking", 10000, "2026-11-01")
	base := at("/accounts/%d/entries", a.ID)

	var tx txBody
	res := e.As(jordan).Do("POST", base, map[string]any{"postedOn": "2026-11-03", "amountCents": -2500, "description": " Groceries "})
	res.Decode(&tx)
	if res.Status != 201 || tx.Amount != -2500 || tx.Description != "Groceries" || tx.Source != "manual" || tx.Pending ||
		tx.PostedOn != "2026-11-03" || tx.AccountID != a.ID || tx.Links == nil || len(tx.Links) != 0 {
		t.Fatalf("add: %d %s", res.Status, res.Body)
	}
	if p := wantProblem(t, e.As(jordan).Do("POST", base, map[string]any{"postedOn": "2026-11-03", "amountCents": 0, "description": "X"}), 422); p.Field != "amountCents" {
		t.Fatalf("zero amount: %+v", p)
	}
	res = e.As(jordan).Do("PATCH", at("/entries/%d", tx.ID), map[string]any{"postedOn": "2026-11-04", "amountCents": -3000, "description": "Market"})
	res.Decode(&tx)
	if res.Status != 200 || tx.Amount != -3000 || tx.PostedOn != "2026-11-04" {
		t.Fatalf("update: %d %s", res.Status, res.Body)
	}
	var exp txBody
	res = e.As(jordan).Do("POST", at("/accounts/%d/expected", a.ID), map[string]any{"postedOn": "2026-12-01", "amountCents": 9000, "description": "Refund"})
	res.Decode(&exp)
	if res.Status != 201 || exp.Source != "expected" || exp.ID == 0 || exp.BillID != nil {
		t.Fatalf("expected: %d %s", res.Status, res.Body)
	}
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/expected", a.ID), map[string]any{"postedOn": "2026-12-01", "amountCents": -9000,
		"description": "Rent"}), 422); p.Field != "amountCents" || p.Detail != "Money out is a bill. Add a bill for it." {
		t.Fatalf("expected money out: %+v", p)
	}
	var acct accountBody
	e.As(jordan).Do("GET", at("/accounts/%d", a.ID), nil).Decode(&acct)
	if acct.Balance != 7000 {
		t.Fatalf("balance = %d, want 7000: the expected row changes no total", acct.Balance)
	}

	// A synced account takes no manually added transactions, and synced ones
	// are never changed.
	synced := syncedAccount(t, e, jordan, "Everyday", "checking", 1000)
	stx := syncedTx(t, e, synced, "2026-11-10", -500, "Coffee")
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/entries", synced), map[string]any{"postedOn": "2026-11-03",
		"amountCents": -1, "description": "X"}), 422); p.Field != "accountId" {
		t.Fatalf("entry on synced: %+v", p)
	}
	wantProblem(t, e.As(jordan).Do("PATCH", at("/entries/%d", stx), map[string]any{"postedOn": "2026-11-10", "amountCents": -1, "description": "X"}), 422)
	wantProblem(t, e.As(jordan).Do("DELETE", at("/entries/%d", stx), nil), 422)

	// A viewer reads but does not write.
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", a.ID, casey), map[string]any{"rights": "view"}), 204)
	wantProblem(t, e.As(casey).Do("POST", base, map[string]any{"postedOn": "2026-11-03", "amountCents": -1, "description": "X"}), 403)
	wantProblem(t, e.As(casey).Do("DELETE", at("/entries/%d", tx.ID), nil), 403)

	// A page can end with the bill's due date, which has ID 0.
	rent := newBill(t, e, jordan, billFrom(a.ID, "Rent", "2026-12-02", 9000, "monthly"))
	var top, rest txPageBody
	e.As(jordan).Do("GET", at("/accounts/%d/transactions?limit=1", a.ID), nil).Decode(&top)
	if len(top.Transactions) != 1 || top.Transactions[0].BillID == nil || *top.Transactions[0].BillID != rent.ID || top.NextCursor == nil {
		t.Fatalf("page of the due date: %+v", top)
	}
	e.As(jordan).Do("GET", at("/accounts/%d/transactions?cursor=%s", a.ID, *top.NextCursor), nil).Decode(&rest)
	if len(rest.Transactions) != 2 || rest.Transactions[0].ID != exp.ID || rest.Transactions[1].ID != tx.ID || rest.Transactions[0].BillID != nil || rest.NextCursor != nil {
		t.Fatalf("page after the due date: %+v", rest)
	}
	wantStatus(t, e.As(jordan).Do("DELETE", at("/entries/%d", tx.ID), nil), 204)
	wantProblem(t, e.As(jordan).Do("DELETE", at("/entries/%d", tx.ID), nil), 404)

	// 102 transactions make two pages: 100, then 2.
	for i := range 102 {
		syncedTx(t, e, synced, time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format(time.DateOnly), int64(-100-i), "Row")
	}
	var page txPageBody
	wantStatus(t, e.As(jordan).Do("GET", at("/accounts/%d/transactions", synced), nil), 200)
	e.As(jordan).Do("GET", at("/accounts/%d/transactions", synced), nil).Decode(&page)
	if len(page.Transactions) != 100 || page.NextCursor == nil || page.Transactions[0].PostedOn != "2026-11-10" {
		t.Fatalf("first page: %d rows, cursor %v", len(page.Transactions), page.NextCursor)
	}
	seen := map[int64]bool{}
	for _, x := range page.Transactions {
		seen[x.ID] = true
	}
	var second txPageBody
	e.As(jordan).Do("GET", at("/accounts/%d/transactions?cursor=%s", synced, *page.NextCursor), nil).Decode(&second)
	if len(second.Transactions) != 3 || second.NextCursor != nil {
		t.Fatalf("second page: %d rows, cursor %v", len(second.Transactions), second.NextCursor)
	}
	for _, x := range second.Transactions {
		if seen[x.ID] {
			t.Fatalf("row %d on both pages", x.ID)
		}
	}
	var since txPageBody
	e.As(jordan).Do("GET", at("/accounts/%d/transactions?since=2026-11-10", synced), nil).Decode(&since)
	if len(since.Transactions) != 2 || since.NextCursor != nil {
		t.Fatalf("since: %+v", since)
	}
	for _, bad := range []string{"nope", "MjAyNi0xMS0wMQ", "x!y"} {
		if p := wantProblem(t, e.As(jordan).Do("GET", at("/accounts/%d/transactions?cursor=%s", synced, bad), nil), 422); p.Field != "cursor" {
			t.Fatalf("cursor %q: %+v", bad, p)
		}
	}
	wantProblem(t, e.As(jordan).Do("GET", at("/accounts/%d/transactions?since=2026-13-01", synced), nil), 400)
	// since and until give one stretch of days, limit the page's size.
	var stretch txPageBody
	e.As(jordan).Do("GET", at("/accounts/%d/transactions?since=2026-09-01&until=2026-09-30&limit=20", synced), nil).Decode(&stretch)
	if len(stretch.Transactions) != 20 || stretch.NextCursor == nil || stretch.Transactions[0].PostedOn != "2026-09-30" {
		t.Fatalf("September: %d rows, cursor %v", len(stretch.Transactions), stretch.NextCursor)
	}
	for _, bad := range []string{"0", "101"} {
		if p := wantProblem(t, e.As(jordan).Do("GET", at("/accounts/%d/transactions?limit=%s", synced, bad), nil), 422); p.Field != "limit" {
			t.Fatalf("limit %s: %+v", bad, p)
		}
	}
}

// The unpaid months of a card paid in full are one item, which says since when, wherever it
// is listed.
func TestOverdueCardSaysSinceWhen(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	card := syncedAccount(t, e, jordan, "Visa", "card", -50000)
	scalar(t, e, `update accounts set created_at = '2026-09-01T00:00:00Z' where id = $1 returning 0`, card)
	for _, on := range []string{"2026-08-10", "2026-09-10", "2026-10-10", "2026-11-10"} {
		scalar(t, e, `insert into account_balances (account_id, day, balance_cents) values ($1, $2, -50000) on conflict (account_id, day) do update set balance_cents = -50000 returning 0`, card, on)
	}
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", card), map[string]any{"dueDay": 10, "rateBp": 2499, "minPaymentCents": 3500}), 204)

	type item struct {
		Kind, DueOn, On, OverdueSince string
		Overdue                       bool
		AmountCents                   int64
	}
	var due, attention []item
	e.As(jordan).Do("GET", at("/accounts/%d/due", card), nil).Decode(&due)
	e.As(jordan).Do("GET", at("/attention"), nil).Decode(&attention)
	due = slices.DeleteFunc(due, func(d item) bool { return !d.Overdue })
	attention = slices.DeleteFunc(attention, func(d item) bool { return d.Kind != "due" })
	if len(due) != 1 || due[0].DueOn != "2026-11-10" || due[0].OverdueSince != "2026-09-10" || due[0].AmountCents != 50000 {
		t.Errorf("amounts due = %+v", due)
	}
	if len(attention) != 1 || attention[0].On != "2026-11-10" || attention[0].OverdueSince != "2026-09-10" || attention[0].AmountCents != 50000 {
		t.Errorf("attention = %+v", attention)
	}
}

func TestDetailsDueAndPlannedPayments(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	card := syncedAccount(t, e, jordan, "Visa", "card", -50000)
	scalar(t, e, `insert into account_balances (account_id, day, balance_cents) values ($1, '2026-11-01', -40000) returning 0`, card)
	scalar(t, e, `insert into account_balances (account_id, day, balance_cents) values ($1, '2026-10-05', -30000) returning 0`, card)

	var view struct {
		Details *map[string]any `json:"details"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/details", card), nil).Decode(&view)
	if view.Details != nil {
		t.Fatalf("details before set: %+v", view)
	}
	if p := wantProblem(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", card), map[string]any{"dueDay": 10, "rateBp": 2499,
		"minPaymentCents": 3500, "paymentCents": 100}), 422); p.Field != "paymentCents" {
		t.Fatalf("loan field on a card: %+v", p)
	}
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", card), map[string]any{"dueDay": 10, "rateBp": 2499, "minPaymentCents": 3500}), 204)
	e.As(jordan).Do("GET", at("/accounts/%d/details", card), nil).Decode(&view)
	if view.Details == nil || (*view.Details)["dueDay"] != float64(10) || (*view.Details)["minPaymentCents"] != float64(3500) ||
		(*view.Details)["paymentCents"] != nil {
		t.Fatalf("details = %+v", view.Details)
	}

	var due []dueBody
	e.As(jordan).Do("GET", at("/accounts/%d/due", card), nil).Decode(&due)
	find := func(on string) dueBody {
		t.Helper()
		for _, d := range due {
			if d.DueOn == on {
				return d
			}
		}
		t.Fatalf("no item on %s in %+v", on, due)
		return dueBody{}
	}
	// November's $300 is overdue, and December has the rest of the $400.
	if d := find("2026-12-10"); d.Amount != 10000 || d.Predicted == nil || *d.Predicted || d.FinanceDay != "" || d.Covered ||
		d.SinceOn != "2026-11-10" || d.Planned != nil {
		t.Fatalf("Dec 10 item = %+v", d)
	}

	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/planned-payments/2026-12-10", card), map[string]any{"amountCents": 7000}), 204)
	e.As(jordan).Do("GET", at("/accounts/%d/due", card), nil).Decode(&due)
	if d := find("2026-12-10"); d.Amount != 7000 || *d.Predicted || d.Planned == nil || *d.Planned != 7000 {
		t.Fatalf("planned item = %+v", d)
	}
	if p := wantProblem(t, e.As(jordan).Do("PUT", at("/accounts/%d/planned-payments/2026-12-11", card), map[string]any{"amountCents": 1}), 422); p.Field != "dueOn" {
		t.Fatalf("not a due date: %+v", p)
	}
	wantStatus(t, e.As(jordan).Do("DELETE", at("/accounts/%d/planned-payments/2026-12-10", card), nil), 204)
	e.As(jordan).Do("GET", at("/accounts/%d/due", card), nil).Decode(&due)
	if d := find("2026-12-10"); d.Amount != 10000 {
		t.Fatalf("after removing the plan = %+v", d)
	}

	if d := find("2026-11-10"); !d.Overdue {
		t.Fatalf("Nov 10 item = %+v, want overdue", d)
	}
	wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/handled/2026-11-10", card), nil), 204)
	e.As(jordan).Do("GET", at("/accounts/%d/due", card), nil).Decode(&due)
	if d := find("2026-11-10"); !d.Handled || d.Overdue {
		t.Fatalf("handled item = %+v", d)
	}
	for range 2 { // twice is fine
		wantStatus(t, e.As(jordan).Do("DELETE", at("/accounts/%d/handled/2026-11-10", card), nil), 204)
		e.As(jordan).Do("GET", at("/accounts/%d/due", card), nil).Decode(&due)
		if d := find("2026-11-10"); d.Handled || !d.Overdue {
			t.Fatalf("item after the undo = %+v", d)
		}
	}
	wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/handled/2026-12-10", card), nil), 422)

	checking := createManual(t, e, jordan, "Cash", "checking", 1, "2026-11-01")
	wantProblem(t, e.As(jordan).Do("PUT", at("/accounts/%d/planned-payments/2026-12-10", checking.ID), map[string]any{"amountCents": 1}), 409)

	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", card, casey), map[string]any{"rights": "view"}), 204)
	wantProblem(t, e.As(casey).Do("PUT", at("/accounts/%d/details", card), map[string]any{"dueDay": 11, "rateBp": 0, "minPaymentCents": 1}), 403)
	wantStatus(t, e.As(casey).Do("GET", at("/accounts/%d/due", card), nil), 200)
}

func TestPromotionsPredictionsAndConfirm(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	card := createManual(t, e, jordan, "Store card", "card", -100000, "2026-11-01")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", card.ID), map[string]any{"dueDay": 10, "rateBp": 0, "minPaymentCents": 100}), 204)
	var promo struct {
		ID      int64  `json:"id"`
		Balance int64  `json:"balanceCents"`
		On      string `json:"balanceOn"`
		Payment int64  `json:"paymentCents"`
	}
	res := e.As(jordan).Do("POST", at("/accounts/%d/promotions", card.ID), map[string]any{"name": "Sofa", "purchaseOn": "2026-10-01",
		"endOn": "2027-10-01", "paymentCents": 5000, "postPromoRateBp": 2999, "balanceCents": 60000, "purchaseCents": 70000})
	res.Decode(&promo)
	if res.Status != 201 || promo.Balance != -60000 || promo.On != "2026-11-15" || promo.Payment != 5000 {
		t.Fatalf("promotion: %d %s", res.Status, res.Body)
	}
	var promos []map[string]any
	e.As(jordan).Do("GET", at("/accounts/%d/promotions", card.ID), nil).Decode(&promos)
	if len(promos) != 1 {
		t.Fatalf("promotions = %+v", promos)
	}
	checking := createManual(t, e, jordan, "Cash", "checking", 1, "2026-11-01")
	wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/promotions", checking.ID), map[string]any{"name": "Sofa", "purchaseOn": "2026-10-01",
		"endOn": "2027-10-01", "paymentCents": 5000, "postPromoRateBp": 2999, "balanceCents": 60000, "purchaseCents": 70000}), 409)

	loan := createManual(t, e, jordan, "Car loan", "loan", -841200, "2026-11-01")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", loan.ID), map[string]any{"dueDay": 10, "rateBp": 600,
		"paymentCents": 33430, "termMonths": 60}), 204)
	var preds []struct {
		AccountID     int64  `json:"accountId"`
		PromotionID   *int64 `json:"promotionId"`
		OnDay         string `json:"onDay"`
		Balance       int64  `json:"balanceCents"`
		Predicted     *bool  `json:"predicted"`
		LastConfirmed int64  `json:"lastConfirmedCents"`
		LastOn        string `json:"lastConfirmedOn"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/predictions", loan.ID), nil).Decode(&preds)
	if len(preds) != 1 || preds[0].OnDay != "2026-11-10" || preds[0].Predicted == nil || !*preds[0].Predicted ||
		preds[0].LastConfirmed != -841200 || preds[0].LastOn != "2026-11-01" || preds[0].PromotionID != nil || preds[0].Balance >= 0 {
		t.Fatalf("predictions = %+v", preds)
	}
	var acct accountBody
	e.As(jordan).Do("GET", at("/accounts/%d", loan.ID), nil).Decode(&acct)
	if acct.Predicted == nil || !*acct.Predicted || acct.Balance != preds[0].Balance {
		t.Fatalf("loan account = %+v, want the predicted balance %d", acct, preds[0].Balance)
	}
	wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/confirmations", loan.ID), map[string]any{"onDay": "2026-11-10",
		"balanceCents": preds[0].Balance}), 204)
	e.As(jordan).Do("GET", at("/accounts/%d/predictions", loan.ID), nil).Decode(&preds)
	if len(preds) != 0 {
		t.Fatalf("predictions after confirm = %+v", preds)
	}
	e.As(jordan).Do("GET", at("/accounts/%d", loan.ID), nil).Decode(&acct)
	if *acct.Predicted {
		t.Fatalf("confirmed loan = %+v", acct)
	}
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/confirmations", loan.ID), map[string]any{"onDay": "2026-12-01",
		"balanceCents": -1}), 422); p.Field != "onDay" {
		t.Fatalf("future day: %+v", p)
	}
	synced := syncedAccount(t, e, jordan, "Everyday", "checking", 1000)
	wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/confirmations", synced), map[string]any{"onDay": "2026-11-10", "balanceCents": 1}), 422)
	wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/confirmations", card.ID), map[string]any{"promotionId": promo.ID,
		"onDay": "2026-11-15", "balanceCents": -55000}), 204)
}

// linkSetup is Jordan and Casey in House with an Electric bill, Jordan's
// synced Everyday checking with a transaction, and Jordan's synced Visa.
type linkSetup struct {
	e                    *apitest.Env
	jordan, casey, riley money.PersonID
	group, billType      int64
	bill                 oneBillBody
	everyday, visa       int64
	tx                   int64
}

func newLinkSetup(t *testing.T) linkSetup {
	t.Helper()
	e := apitest.New(t)
	s := linkSetup{e: e, jordan: e.Person("Jordan"), casey: e.Person("Casey"), riley: e.Person("Riley")}
	g := createHouse(t, e, s.jordan, s.casey)
	s.group = g.ID
	var bt billTypeBody
	e.As(s.jordan).Do("POST", at("/groups/%d/bill-types", g.ID), halfBody("Electric", int64(s.jordan), int64(s.casey))).Decode(&bt)
	s.billType = bt.ID
	s.bill = newBill(t, e, s.casey, paidBill(g.ID, bt.ID, s.casey, "Utility Co", "2026-11-10", 10000))
	s.everyday = syncedAccount(t, e, s.jordan, "Everyday", "checking", 100000)
	s.visa = syncedAccount(t, e, s.jordan, "Visa", "card", -50000)
	s.tx = syncedTx(t, e, s.everyday, "2026-11-10", -12000, "UTILITY CO")
	return s
}

type entryDetailBody struct {
	Entry struct {
		entryBody
		Date          string  `json:"date"`
		Comment       string  `json:"comment"`
		BillTypeID    int64   `json:"billTypeId"`
		BillID        *int64  `json:"billId"`
		ScheduledOn   *string `json:"scheduledOn"`
		TransactionID *int64  `json:"transactionId"`
		AccountID     *int64  `json:"accountId"`
	} `json:"entry"`
	Transactions []struct {
		PostedOn      string `json:"postedOn"`
		Amount        int64  `json:"amountCents"`
		Description   string `json:"description"`
		AccountName   string `json:"accountName"`
		TransactionID *int64 `json:"transactionId"`
	} `json:"transactions"`
	Settled bool            `json:"settled"`
	Can     map[string]bool `json:"can"`
}

func TestLinkToBillAndEntryLinks(t *testing.T) {
	t.Parallel()
	s := newLinkSetup(t)
	e := s.e
	links := at("/transactions/%d/links", s.tx)
	link := map[string]any{"kind": "bill", "billId": s.bill.ID, "scheduledOn": "2026-11-10"}
	entryPath := at("/groups/%d/entries/%d", s.group, s.readBill(t, s.casey, s.bill.ID).Dues[0].Entry.EntryID)
	read := func(who money.PersonID) entryDetailBody {
		t.Helper()
		var b entryDetailBody
		res := e.As(who).Do("GET", entryPath, nil)
		wantStatus(t, res, 200)
		res.Decode(&b)
		if b.Transactions == nil {
			t.Fatalf("entry without its list: %s", res.Body)
		}
		return b
	}
	if b := read(s.casey); len(b.Transactions) != 0 || b.Entry.BillID == nil || *b.Entry.BillID != s.bill.ID || *b.Entry.ScheduledOn != "2026-11-10" || canDo(b.Can) != "" {
		t.Fatalf("entry before = %+v", b)
	}
	if p := wantProblem(t, e.As(s.jordan).Do("POST", links, map[string]any{"kind": "loan"}), 422); p.Field != "kind" {
		t.Fatalf("bad kind: %+v", p)
	}
	// Casey is in the group but cannot edit Jordan's account.
	wantProblem(t, e.As(s.casey).Do("POST", links, link), 404)
	wantStatus(t, e.As(s.jordan).Do("POST", links, link), 204)
	wantProblem(t, e.As(s.jordan).Do("POST", links, link), 409)

	b := read(s.casey)
	if *b.Entry.Actual != 12000 || b.Entry.PayerID != int64(s.jordan) || len(b.Transactions) != 1 || b.Transactions[0].Amount != 12000 ||
		b.Transactions[0].AccountName != "Everyday" || b.Transactions[0].Description != "UTILITY CO" || b.Transactions[0].PostedOn != "2026-11-10" ||
		b.Transactions[0].TransactionID != nil {
		t.Fatalf("entry seen by Casey = %+v", b)
	}
	if b := read(s.jordan); len(b.Transactions) != 1 || b.Transactions[0].TransactionID == nil || *b.Transactions[0].TransactionID != s.tx {
		t.Fatalf("entry seen by Jordan = %+v", b)
	}
	wantProblem(t, e.As(s.riley).Do("GET", entryPath, nil), 404)
	wantStatus(t, e.AsToken(s.casey, "read:splits").Do("GET", entryPath, nil), 200)

	var page txPageBody
	e.As(s.jordan).Do("GET", at("/accounts/%d/transactions", s.everyday), nil).Decode(&page)
	if len(page.Transactions) != 1 || len(page.Transactions[0].Links) != 1 || page.Transactions[0].Links[0].Kind != "bill" ||
		page.Transactions[0].Links[0].TargetName != "Utility Co" || page.Transactions[0].Links[0].BillID == nil || *page.Transactions[0].Links[0].BillID != s.bill.ID {
		t.Fatalf("transactions = %+v", page)
	}
	// Riley sees the account but is not in the group: no bill name or IDs.
	wantStatus(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/shares/%d", s.everyday, s.riley), map[string]any{"rights": "view"}), 204)
	page = txPageBody{}
	e.As(s.riley).Do("GET", at("/accounts/%d/transactions", s.everyday), nil).Decode(&page)
	if l := page.Transactions[0].Links[0]; l.Kind != "bill" || l.TargetName != "" || l.GroupID != nil || l.BillID != nil {
		t.Fatalf("Riley's link summary = %+v", l)
	}
	if h := string(e.As(s.riley).Do("GET", at("/accounts/%d/history", s.everyday), nil).Body); strings.Contains(h, "groupId") || strings.Contains(h, "billId") {
		t.Fatal("history shows the group or the bill to a non-member")
	}

	wantStatus(t, e.As(s.jordan).Do("DELETE", links, nil), 204)
	wantProblem(t, e.As(s.jordan).Do("DELETE", links, nil), 409)
	if b := read(s.casey); len(b.Transactions) != 0 {
		t.Fatalf("links after unlink = %+v", b.Transactions)
	}
}

// TestSplitEntryEndpoints: a member who does not see the account reads, changes
// and removes the split of a transaction, with write:splits.
func TestSplitEntryEndpoints(t *testing.T) {
	t.Parallel()
	s := newLinkSetup(t)
	e := s.e
	res := e.As(s.jordan).Do("PUT", at("/transactions/%d/split", s.tx), map[string]any{"groupId": s.group, "billTypeId": s.billType,
		"name": "Power Co", "comment": "Two months"})
	wantStatus(t, res, 200)
	var made entryBody
	res.Decode(&made)
	if made.Name != "Power Co" {
		t.Fatalf("split = %s", res.Body)
	}
	one := at("/groups/%d/entries/%d", s.group, made.EntryID)
	var b entryDetailBody
	e.As(s.casey).Do("GET", one, nil).Decode(&b)
	if b.Entry.Comment != "Two months" || b.Entry.TransactionID != nil || b.Entry.AccountID != nil || canDo(b.Can) != "change payer remove text" {
		t.Fatalf("Casey reads %+v", b)
	}
	e.As(s.jordan).Do("GET", one, nil).Decode(&b)
	if b.Entry.TransactionID == nil || *b.Entry.TransactionID != s.tx || *b.Entry.AccountID != s.everyday {
		t.Fatalf("Jordan reads %+v", b)
	}
	third := []map[string]any{{"personId": s.jordan, "bp": 3000}, {"personId": s.casey, "bp": 7000}}
	res = e.AsToken(s.casey, "write:splits").Do("PATCH", one, map[string]any{"name": "City Power", "comment": "", "payerId": s.casey, "portions": third})
	wantStatus(t, res, 200)
	res.Decode(&b)
	if b.Entry.Name != "City Power" || b.Entry.Comment != "" || b.Entry.PayerID != int64(s.casey) || b.Entry.Portions[0].BP != 3000 {
		t.Fatalf("changed = %s", res.Body)
	}
	for field, bad := range map[string]map[string]any{
		"name":       {"name": ""},
		"payerId":    {"payerId": s.riley},
		"billTypeId": {"billTypeId": 999},
		"portions":   {"portions": []map[string]any{{"personId": s.jordan, "bp": 4294977296}, {"personId": s.casey, "bp": 0}}},
	} {
		if p := wantProblem(t, e.As(s.casey).Do("PATCH", one, bad), 422); p.Field != field {
			t.Errorf("%s: %+v", field, p)
		}
	}
	if p := wantProblem(t, e.As(s.casey).Do("PATCH", one, map[string]any{"actualCents": 5}), 409); p.Detail != "The amount and the date come from the linked transaction." {
		t.Errorf("amount: %+v", p)
	}
	governed := at("/groups/%d/entries/%d", s.group, s.readBill(t, s.casey, s.bill.ID).Dues[0].Entry.EntryID)
	for _, m := range []string{"PATCH", "DELETE"} {
		if p := wantProblem(t, e.As(s.casey).Do(m, governed, map[string]any{"comment": "x"}), 409); p.Detail != "Change this due date on its bill." {
			t.Errorf("%s one of a bill: %+v", m, p)
		}
	}
	for _, m := range []string{"PATCH", "DELETE"} {
		wantProblem(t, e.AsToken(s.casey, "read:splits").Do(m, one, map[string]any{}), 403)
		wantProblem(t, e.As(s.riley).Do(m, one, map[string]any{}), 404)
		wantProblem(t, e.AsAdmin().Do(m, one, map[string]any{}), 403)
	}
	wantStatus(t, e.As(s.casey).Do("DELETE", one, nil), 204)
	wantProblem(t, e.As(s.casey).Do("GET", one, nil), 404)
	wantProblem(t, e.As(s.jordan).Do("DELETE", at("/transactions/%d/links", s.tx), nil), 409)
}

// TestEntriesToLinkEndpoint: a member clears the amount of an entry whose split ended,
// finds it, and links a transaction to it, without a way to the bill.
func TestEntriesToLinkEndpoint(t *testing.T) {
	t.Parallel()
	s := newLinkSetup(t)
	e := s.e
	entry := s.readBill(t, s.casey, s.bill.ID).Dues[0].Entry.EntryID
	wantStatus(t, e.As(s.casey).Do("DELETE", at("/bills/%d/split", s.bill.ID), nil), 200)
	one := at("/groups/%d/entries/%d", s.group, entry)
	list := func(who money.PersonID) []map[string]any {
		t.Helper()
		var got []map[string]any
		res := e.AsToken(who, "read:splits").Do("GET", at("/entries-to-link"), nil)
		wantStatus(t, res, 200)
		if res.Decode(&got); got == nil {
			t.Fatalf("no list: %s", res.Body)
		}
		return got
	}
	if got := list(s.jordan); len(got) != 0 {
		t.Fatalf("a paid one is listed: %v", got)
	}
	if p := wantProblem(t, e.As(s.jordan).Do("PATCH", one, map[string]any{"actualCents": 5, "clearActual": true}), 422); p.Field != "actualCents" {
		t.Errorf("both = %+v", p)
	}
	res := e.As(s.jordan).Do("PATCH", one, map[string]any{"clearActual": true})
	wantStatus(t, res, 200)
	if strings.Contains(string(res.Body), "actualCents") {
		t.Errorf("cleared = %s", res.Body)
	}
	got := list(s.jordan)
	if len(got) != 1 || got[0]["entryId"] != float64(entry) || got[0]["groupId"] != float64(s.group) || got[0]["groupName"] != "House" ||
		got[0]["name"] != "Utility Co" || got[0]["date"] != "2026-11-10" || got[0]["expectedCents"] != float64(10000) || len(got[0]) != 6 {
		t.Fatalf("listed = %v", got)
	}
	if got := append(list(s.casey), list(s.riley)...); len(got) != 0 {
		t.Errorf("the owner and an outsider are offered %v", got)
	}
	wantProblem(t, e.AsToken(s.jordan, "read:accounts").Do("GET", at("/entries-to-link"), nil), 403)
	wantProblem(t, e.AsAdmin().Do("GET", at("/entries-to-link"), nil), 403)

	links := at("/transactions/%d/links", s.tx)
	for field, in := range map[string]map[string]any{"groupId": {"kind": "entry", "entryId": entry}, "entryId": {"kind": "entry", "groupId": s.group}} {
		if p := wantProblem(t, e.As(s.jordan).Do("POST", links, in), 422); p.Field != field {
			t.Errorf("without %s = %+v", field, p)
		}
	}
	body := map[string]any{"kind": "entry", "groupId": s.group, "entryId": entry}
	wantProblem(t, e.As(s.riley).Do("POST", links, body), 404)
	wantStatus(t, e.As(s.jordan).Do("POST", links, body), 204)
	tx := transactionOf(t, e, s.jordan, s.everyday, s.tx)
	if len(tx.Links) != 1 || tx.Links[0].Kind != "bill" || tx.Links[0].TargetName != "Utility Co" || tx.Links[0].BillID != nil || tx.Links[0].CanSplit != nil {
		t.Errorf("links = %+v", tx.Links)
	}
}

// TestBillDueRows: an account's list marks the due dates of bills, and a link says when
// its bill can be split.
func TestBillDueRows(t *testing.T) {
	t.Parallel()
	s := newLinkSetup(t)
	private := newBill(t, s.e, s.jordan, map[string]any{"name": "Phone", "expectedCents": 12000, "firstOn": "2026-11-10", "repeat": "monthly", "paidFromAccountId": s.everyday})
	// myFi linked the charge by itself.
	tx := transactionOf(t, s.e, s.jordan, s.everyday, s.tx)
	if l := tx.Links[0]; l.Kind != "bill" || l.BillID == nil || *l.BillID != private.ID || !isTrue(l.CanSplit) || !isTrue(tx.Match.Bill) || tx.BillDue != nil {
		t.Errorf("payment = %+v, %+v", tx, tx.Match)
	}
	wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/accounts/%d/shares/%d", s.everyday, s.riley), map[string]any{"rights": "view"}), 204)
	wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/bills/%d/split", private.ID), map[string]any{"groupId": s.group, "billTypeId": s.billType, "payerId": s.jordan, "fromOn": "2026-12-10"}), 200)
	for who, bill := range map[money.PersonID]*int64{s.jordan: &private.ID, s.riley: nil} {
		var page txPageBody
		s.e.As(who).Do("GET", at("/accounts/%d/transactions", s.everyday), nil).Decode(&page)
		r := page.Transactions[0]
		if r.ID != 0 || !isTrue(r.BillDue) || r.PostedOn != "2026-12-10" || (r.BillID == nil) != (bill == nil) || (r.ScheduledOn == "") != (bill == nil) ||
			r.Description != map[bool]string{true: "Split bill", false: "Phone"}[bill == nil] {
			t.Errorf("%d reads %+v", who, r)
		}
	}
}

// TestRemoveBillDueEndpoint: a due date nobody paid goes, and its day answers 404
// after that.
func TestRemoveBillDueEndpoint(t *testing.T) {
	t.Parallel()
	s := newLinkSetup(t)
	b := s.splitBill(t, map[string]any{"firstOn": "2026-11-10"})
	one := at("/bills/%d/dues/2026-11-10", b.ID)
	wantProblem(t, s.e.As(s.riley).Do("DELETE", one, nil), 404)
	wantProblem(t, s.e.AsToken(s.casey, "read:accounts").Do("DELETE", one, nil), 403)
	wantStatus(t, s.e.AsToken(s.casey, "write:accounts").Do("DELETE", one, nil), 204)
	wantProblem(t, s.e.As(s.casey).Do("PATCH", one, map[string]any{"comment": "x"}), 404)
	if dues := s.readBill(t, s.jordan, b.ID).Dues; dues[0].ScheduledOn != "2026-12-10" {
		t.Fatalf("due dates = %+v", dues)
	}
	once := at("/bills/%d/dues/2026-11-10", s.bill.ID)
	if p := wantProblem(t, s.e.As(s.casey).Do("DELETE", once, nil), 409); p.Detail != "This is the bill's only due date. Stop or delete the bill instead." {
		t.Fatalf("the only one = %+v", p)
	}
}

// TestCentsAreWholeNumbers: a fraction or an exponent does not decode.
func TestCentsAreWholeNumbers(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	for _, amounts := range []string{`"expectedCents": 12.5`, `"expectedCents": 1e3`, `"expectedCents": 1, "actualCents": 12.5`, `"expectedCents": 1, "actualCents": 1e3`} {
		raw := json.RawMessage(`{"name": "X", "repeat": "never", "firstOn": "2026-11-01", ` + amounts + `}`)
		wantProblem(t, e.As(jordan).Do("POST", at("/bills"), raw), 400)
	}
}

func TestPaymentAndTransferLinks(t *testing.T) {
	t.Parallel()
	s := newLinkSetup(t)
	e := s.e
	pay := syncedTx(t, e, s.everyday, "2026-11-11", -5000, "VISA PAYMENT")
	in := syncedTx(t, e, s.visa, "2026-11-12", 5000, "THANK YOU")
	wantStatus(t, e.As(s.jordan).Do("POST", at("/transactions/%d/links", pay), map[string]any{"kind": "payment", "targetAccountId": s.visa}), 204)

	var payments []struct {
		Amount        int64  `json:"amountCents"`
		AccountName   string `json:"accountName"`
		TransactionID *int64 `json:"transactionId"`
		InBalance     *bool  `json:"inBalance"`
	}
	e.As(s.jordan).Do("GET", at("/accounts/%d/payments", s.visa), nil).Decode(&payments)
	// The synced Visa's bank sends its own payment row, so the link is not in its balance.
	if len(payments) != 1 || payments[0].Amount != 5000 || payments[0].AccountName != "Everyday" || payments[0].TransactionID == nil ||
		payments[0].InBalance == nil || *payments[0].InBalance {
		t.Fatalf("payments = %+v", payments)
	}
	wantStatus(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/shares/%d", s.visa, s.casey), map[string]any{"rights": "view"}), 204)
	payments = nil
	e.As(s.casey).Do("GET", at("/accounts/%d/payments", s.visa), nil).Decode(&payments)
	if len(payments) != 1 || payments[0].TransactionID != nil {
		t.Fatalf("payments seen by Casey = %+v", payments)
	}
	var page txPageBody
	e.As(s.jordan).Do("GET", at("/accounts/%d/transactions", s.visa), nil).Decode(&page)
	if len(page.Transactions) != 1 || page.Transactions[0].ID != in || len(page.Transactions[0].Links) != 1 ||
		page.Transactions[0].Links[0].Kind != "transfer" || page.Transactions[0].Links[0].TargetName != "Everyday" {
		t.Fatalf("Visa transactions = %+v", page)
	}
	wantStatus(t, e.As(s.jordan).Do("DELETE", at("/transactions/%d/links", pay), nil), 204)
	wantStatus(t, e.As(s.jordan).Do("POST", at("/transactions/%d/links", pay), map[string]any{"kind": "transfer", "inTransactionId": in}), 204)
	if p := wantProblem(t, e.As(s.jordan).Do("POST", at("/transactions/%d/links", s.tx), map[string]any{"kind": "transfer"}), 422); p.Field != "inTransactionId" {
		t.Fatalf("transfer without the money in: %+v", p)
	}
}

func TestComments(t *testing.T) {
	t.Parallel()
	s := newLinkSetup(t)
	e := s.e
	wantStatus(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/shares/%d", s.everyday, s.casey), map[string]any{"rights": "view"}), 204)
	path := at("/transactions/%d/comments", s.tx)
	var c struct {
		ID     int64      `json:"id"`
		TxID   int64      `json:"transactionId"`
		Person personBody `json:"person"`
		Body   string     `json:"body"`
		At     string     `json:"at"`
	}
	res := e.As(s.casey).Do("POST", path, map[string]any{"body": " Cold month "})
	res.Decode(&c)
	if res.Status != 201 || c.Body != "Cold month" || c.Person.ID != int64(s.casey) || c.Person.Name != "Casey" || c.TxID != s.tx || c.At == "" {
		t.Fatalf("comment: %d %s", res.Status, res.Body)
	}
	if p := wantProblem(t, e.As(s.casey).Do("POST", path, map[string]any{"body": " "}), 422); p.Field != "body" {
		t.Fatalf("empty comment: %+v", p)
	}
	var list []map[string]any
	e.As(s.jordan).Do("GET", path, nil).Decode(&list)
	if len(list) != 1 {
		t.Fatalf("comments = %+v", list)
	}
	wantProblem(t, e.AsToken(s.casey, "read:accounts").Do("POST", path, map[string]any{"body": "x"}), 403)
	wantStatus(t, e.AsToken(s.casey, "write:accounts").Do("POST", path, map[string]any{"body": "x"}), 201)
}

func TestSuggestionsAndAutoConfirm(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	checking := createManual(t, e, jordan, "Cash box", "checking", 100000, "2026-11-01")
	loan := func(name string) int64 {
		t.Helper()
		a := createManual(t, e, jordan, name, "loan", -50000, "2026-11-01")
		wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", a.ID), map[string]any{"dueDay": 20, "rateBp": 0,
			"paymentCents": 5000, "termMonths": 10}), 204)
		return a.ID
	}
	visa, amex := loan("Visa"), loan("Amex")

	type suggestion struct {
		ID         int64  `json:"id"`
		TxID       int64  `json:"transactionId"`
		Amount     int64  `json:"amountCents"`
		TargetKind string `json:"targetKind"`
		TargetID   int64  `json:"targetId"`
		TargetName string `json:"targetName"`
		TargetOn   string `json:"targetOn"`
		TargetAmt  *int64 `json:"targetAmountCents"`
		Share      *int64 `json:"shareCents"`
		Score      int    `json:"score"`
	}
	enter := func(desc string) int64 {
		t.Helper()
		var tx txBody
		res := e.As(jordan).Do("POST", at("/accounts/%d/entries", checking.ID), map[string]any{"postedOn": "2026-11-14",
			"amountCents": -5000, "description": desc})
		wantStatus(t, res, 201)
		res.Decode(&tx)
		return tx.ID
	}
	find := func(txID, target int64) suggestion {
		t.Helper()
		var list []suggestion
		e.As(jordan).Do("GET", at("/suggestions"), nil).Decode(&list)
		for _, g := range list {
			if g.TxID == txID && g.TargetKind == "payment" && g.TargetID == target {
				return g
			}
		}
		t.Fatalf("no payment suggestion for %d to %d in %+v", txID, target, list)
		return suggestion{}
	}
	first := find(enter("VISA PAYMENT"), visa)
	if first.TargetName != "Visa" || first.Amount != -5000 || first.Score < 60 || first.TargetOn != "2026-11-20" ||
		first.TargetAmt == nil || *first.TargetAmt != 5000 || first.Share != nil {
		t.Fatalf("suggestion = %+v", first)
	}
	wantProblem(t, e.AsToken(jordan, "read:accounts").Do("POST", at("/suggestions/%d/accept", first.ID), nil), 403)
	wantStatus(t, e.As(jordan).Do("POST", at("/suggestions/%d/accept", first.ID), nil), 204)
	wantProblem(t, e.As(jordan).Do("POST", at("/suggestions/%d/accept", first.ID), nil), 404)
	second := find(enter("AMEX PAYMENT"), amex)
	wantStatus(t, e.As(jordan).Do("POST", at("/suggestions/%d/reject", second.ID), nil), 204)
	wantProblem(t, e.As(jordan).Do("POST", at("/suggestions/%d/reject", second.ID), nil), 404)

	var ac struct {
		On      bool `json:"on"`
		Streak  int  `json:"streak"`
		Offered bool `json:"offered"`
	}
	res := e.As(jordan).Do("GET", at("/auto-confirm/account/%d", visa), nil)
	res.Decode(&ac)
	if res.Status != 200 || ac.On || ac.Streak != 1 || ac.Offered {
		t.Fatalf("auto-confirm: %d %s", res.Status, res.Body)
	}
	wantProblem(t, e.As(jordan).Do("PUT", at("/auto-confirm/account/%d", visa), map[string]any{"on": true}), 409)
	res = e.As(jordan).Do("PUT", at("/auto-confirm/account/%d", visa), map[string]any{"on": false})
	res.Decode(&ac)
	if res.Status != 200 || ac.On || ac.Streak != 1 {
		t.Fatalf("turn off: %d %s", res.Status, res.Body)
	}
	if p := wantProblem(t, e.As(jordan).Do("GET", at("/auto-confirm/account/%d", checking.ID), nil), 422); p.Field != "targetId" {
		t.Fatalf("checking: %+v", p)
	}
	if p := wantProblem(t, e.As(jordan).Do("GET", at("/auto-confirm/budget/%d", visa), nil), 422); p.Field != "targetKind" {
		t.Fatalf("unknown kind: %+v", p)
	}
}

func TestFinanceDays(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	var fd struct {
		Days []int `json:"days"`
	}
	res := e.As(jordan).Do("GET", at("/me/finance-days"), nil)
	res.Decode(&fd)
	if res.Status != 200 || fd.Days == nil || len(fd.Days) != 0 {
		t.Fatalf("before: %d %s", res.Status, res.Body)
	}
	res = e.As(jordan).Do("PUT", at("/me/finance-days"), map[string]any{"days": []int{15, 1}})
	res.Decode(&fd)
	if res.Status != 200 || len(fd.Days) != 2 || fd.Days[0] != 1 || fd.Days[1] != 15 {
		t.Fatalf("set: %d %s", res.Status, res.Body)
	}
	if p := wantProblem(t, e.As(jordan).Do("PUT", at("/me/finance-days"), map[string]any{"days": []int{32}}), 422); p.Field != "days" {
		t.Fatalf("day 32: %+v", p)
	}
	wantProblem(t, e.AsAdmin().Do("GET", at("/me/finance-days"), nil), 403)
}

func TestOverview(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	createManual(t, e, jordan, "Cash box", "checking", 100000, "2026-11-01")
	shared := syncedAccount(t, e, casey, "Joint", "savings", 50000)
	wantStatus(t, e.As(casey).Do("PUT", at("/accounts/%d/shares/%d", shared, jordan), map[string]any{"rights": "view"}), 204)
	loan := createManual(t, e, jordan, "Small loan", "loan", -40000, "2026-11-01")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", loan.ID), map[string]any{"dueDay": 20, "rateBp": 600,
		"paymentCents": 10000, "termMonths": 60}), 204)

	var o struct {
		Cash               int64         `json:"cashCents"`
		Due                []dueBody     `json:"due"`
		LeftAfter          int64         `json:"leftAfterCents"`
		LeftAfterPredicted *bool         `json:"leftAfterPredicted"`
		Accounts           []accountBody `json:"accounts"`
		Attention          []any         `json:"attention"`
		FinanceDaysSet     *bool         `json:"financeDaysSet"`
		CriticalDebt       debtGroupBody `json:"criticalDebt"`
		LongTermDebt       debtGroupBody `json:"longTermDebt"`
	}
	res := e.As(jordan).Do("GET", at("/overview"), nil)
	res.Decode(&o)
	if res.Status != 200 || o.Cash != 150000 || len(o.Accounts) != 3 || o.FinanceDaysSet == nil || *o.FinanceDaysSet ||
		o.Attention == nil || o.LeftAfterPredicted == nil || len(o.Due) != 1 || o.Due[0].Amount != 10000 || o.LeftAfter != 140000 {
		t.Fatalf("ours: %d %s", res.Status, res.Body)
	}
	if o.CriticalDebt.Items == nil || len(o.CriticalDebt.Items) != 0 || o.CriticalDebt.Total == nil || *o.CriticalDebt.Total != 0 {
		t.Fatalf("critical debt = %+v", o.CriticalDebt)
	}
	if l := o.LongTermDebt; l.Total == nil || *l.Total != 40000 || l.Predicted == nil || *l.Predicted || len(l.Items) != 1 {
		t.Fatalf("long term debt = %+v", l)
	}
	if d := o.LongTermDebt.Items[0]; d.AccountID != loan.ID || d.Name != "Small loan" || d.Kind != "loan" || d.Owed == nil ||
		*d.Owed != 40000 || d.Predicted == nil || *d.Predicted || d.PromotionID != nil || d.EndOn != nil ||
		d.Currency != "USD" || d.Rights != "owner" || d.OwnerName != "Jordan" {
		t.Fatalf("loan row = %+v", d)
	}
	e.As(jordan).Do("GET", at("/overview?view=mine"), nil).Decode(&o)
	if o.Cash != 100000 || len(o.Accounts) != 2 {
		t.Fatalf("mine = %+v", o)
	}
	wantProblem(t, e.As(jordan).Do("GET", at("/overview?view=all"), nil), 422)
	wantStatus(t, e.AsToken(jordan, "read:accounts").Do("GET", at("/overview"), nil), 200)
	wantProblem(t, e.AsToken(jordan, "read:splits").Do("GET", at("/overview"), nil), 403)
}

type debtGroupBody struct {
	Total     *int64         `json:"totalCents"`
	Predicted *bool          `json:"predicted"`
	Items     []debtItemBody `json:"items"`
}

type debtItemBody struct {
	AccountID   int64   `json:"accountId"`
	PromotionID *int64  `json:"promotionId"`
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`
	Owed        *int64  `json:"owedCents"`
	Predicted   *bool   `json:"predicted"`
	EndOn       *string `json:"endOn"`
	Currency    string  `json:"currency"`
	Rights      string  `json:"rights"`
	OwnerName   string  `json:"ownerName"`
}

type connectionBody struct {
	ID              int64   `json:"id"`
	Status          string  `json:"status"`
	LastSyncedAt    *string `json:"lastSyncedAt"`
	NextSyncNowAt   *string `json:"nextSyncNowAt"`
	HistoryComplete bool    `json:"historyComplete"`
	CreatedAt       string  `json:"createdAt"`
}

// connectAndSync connects who to the fake Bridge with one checking account
// and one transaction, then runs Sync now once.
func connectAndSync(t *testing.T, e *apitest.Env, who money.PersonID) (connectionBody, string) {
	t.Helper()
	e.Bank.AddConnection(simplefin.Connection{ID: "c1", Name: "Test Bank", OrgID: "org1", OrgURL: "bank.example"})
	e.Bank.AddAccount(simplefin.Account{ID: "a1", ConnID: "c1", Name: "Everyday Checking", Currency: "USD", Balance: 523400,
		BalanceDate: time.Date(2026, 11, 15, 11, 0, 0, 0, time.UTC)})
	e.Bank.AddTransaction("a1", simplefin.Transaction{ID: "t1", Posted: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC),
		Amount: -1250, Description: "Coffee"})
	token := e.Bank.SetupToken()
	var c connectionBody
	res := e.As(who).Do("POST", at("/connections"), map[string]any{"setupToken": token})
	res.Decode(&c)
	if res.Status != 201 || c.Status != "connected" || c.NextSyncNowAt == nil || c.LastSyncedAt != nil {
		t.Fatalf("connect: %d %s", res.Status, res.Body)
	}
	var r struct {
		NextAllowed string `json:"nextAllowed"`
		Added       int    `json:"added"`
		Updated     int    `json:"updated"`
	}
	res = e.As(who).Do("POST", at("/connections/%d/sync", c.ID), nil)
	res.Decode(&r)
	if res.Status != 200 || r.Added != 1 || r.NextAllowed != "2026-11-15T12:15:00Z" {
		t.Fatalf("sync: %d %s", res.Status, res.Body)
	}
	return c, token
}

func TestConnectionsSyncAndAttention(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/connections"), map[string]any{"setupToken": "not a token"}), 422); p.Field != "setupToken" {
		t.Fatalf("bad token: %+v", p)
	}
	c, _ := connectAndSync(t, e, jordan)

	var conns []connectionBody
	e.As(jordan).Do("GET", at("/connections"), nil).Decode(&conns)
	if len(conns) != 1 || conns[0].ID != c.ID || conns[0].LastSyncedAt == nil || conns[0].NextSyncNowAt == nil ||
		*conns[0].NextSyncNowAt != "2026-11-15T12:15:00Z" {
		t.Fatalf("connections = %+v", conns)
	}
	e.As(casey).Do("GET", at("/connections"), nil).Decode(&conns)
	if len(conns) != 0 {
		t.Fatalf("Casey sees %+v", conns)
	}
	wantProblem(t, e.As(casey).Do("POST", at("/connections/%d/sync", c.ID), nil), 404)
	wantProblem(t, e.As(casey).Do("DELETE", at("/connections/%d", c.ID), nil), 404)

	var list []accountBody
	e.As(jordan).Do("GET", at("/accounts"), nil).Decode(&list)
	if len(list) != 1 || list[0].Manual || list[0].KindConfirmed || list[0].Balance != 523400 || list[0].LastSyncedAt == nil {
		t.Fatalf("synced accounts = %+v", list)
	}
	type attention struct {
		Kind      string `json:"kind"`
		AccountID *int64 `json:"accountId"`
		Message   string `json:"message"`
	}
	var att []attention
	e.As(jordan).Do("GET", at("/attention"), nil).Decode(&att)
	if len(att) != 1 || att[0].Kind != "kind" || att[0].AccountID == nil || *att[0].AccountID != list[0].ID || att[0].Message == "" {
		t.Fatalf("attention = %+v", att)
	}
	var tx txPageBody
	e.As(jordan).Do("GET", at("/accounts/%d/transactions", list[0].ID), nil).Decode(&tx)
	if len(tx.Transactions) != 1 || tx.Transactions[0].Source != "synced" || tx.Transactions[0].Amount != -1250 {
		t.Fatalf("synced transactions = %+v", tx)
	}

	wantStatus(t, e.As(jordan).Do("DELETE", at("/connections/%d", c.ID), nil), 204)
	wantProblem(t, e.As(jordan).Do("DELETE", at("/connections/%d", c.ID), nil), 404)
	e.As(jordan).Do("GET", at("/connections"), nil).Decode(&conns)
	if len(conns) != 1 || conns[0].Status != "disconnected" || conns[0].NextSyncNowAt != nil {
		t.Fatalf("after disconnect = %+v", conns)
	}
	e.As(jordan).Do("GET", at("/attention"), nil).Decode(&att)
	found := false
	for _, a := range att {
		found = found || a.Kind == "disconnected"
	}
	if !found {
		t.Fatalf("attention after disconnect = %+v", att)
	}
	wantProblem(t, e.As(jordan).Do("POST", at("/connections/%d/sync", c.ID), nil), 409)
}

// TestSyncNowConflictHasNextAllowed: Sync now sooner than allowed answers
// 409 with when it can next run.
func TestSyncNowConflictHasNextAllowed(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	c, _ := connectAndSync(t, e, jordan)
	res := e.As(jordan).Do("POST", at("/connections/%d/sync", c.ID), nil)
	var p struct {
		Status      int    `json:"status"`
		Detail      string `json:"detail"`
		NextAllowed string `json:"nextAllowed"`
	}
	res.Decode(&p)
	if res.Status != 409 || res.ContentType != "application/problem+json" || p.NextAllowed != "2026-11-15T12:15:00Z" || p.Detail == "" {
		t.Fatalf("second sync: %d %s", res.Status, res.Body)
	}
}

func TestConnectWithoutKeyIs409(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	e.Server.Accounts = accounts.NewService(e.DB, nil, &simplefin.Client{}, time.UTC, time.Now)
	p := wantProblem(t, e.As(jordan).Do("POST", at("/connections"), map[string]any{"setupToken": e.Bank.SetupToken()}), 409)
	if p.Detail != "Bank sync is not set up on this server." {
		t.Fatalf("problem = %+v", p)
	}
}

// TestNoSecretInAnyResponseBody: after a connect and a sync, no answer and no
// log line holds the setup token, the access URL, or its credentials.
func TestNoSecretInAnyResponseBody(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	c, token := connectAndSync(t, e, jordan)
	var list []accountBody
	e.As(jordan).Do("GET", at("/accounts"), nil).Decode(&list)
	acct := list[0].ID
	secrets := []string{token, e.Bank.AccessURL(), "bridge-pass", "bridge-user"}
	var bodies []string
	for _, p := range []string{"/overview", "/accounts", "/accounts/%d", "/accounts/%d/transactions", "/accounts/%d/history",
		"/accounts/%d/details", "/accounts/%d/due", "/accounts/%d/payments", "/accounts/%d/predictions", "/connections",
		"/attention", "/suggestions", "/me/finance-days"} {
		path := p
		if strings.Contains(p, "%d") {
			path = fmt.Sprintf(p, acct)
		}
		res := e.As(jordan).Do("GET", at(path), nil)
		wantStatus(t, res, 200)
		bodies = append(bodies, string(res.Body))
	}
	res := e.As(jordan).Do("POST", at("/connections"), map[string]any{"setupToken": e.Bank.SetupToken()})
	bodies = append(bodies, string(res.Body))
	res = e.As(jordan).Do("POST", at("/connections/%d/sync", c.ID), nil)
	bodies = append(bodies, string(res.Body), e.Log.String())
	for _, b := range bodies {
		for _, s := range secrets {
			if s != "" && strings.Contains(b, s) {
				t.Fatalf("secret %q in %s", s, b)
			}
		}
	}
}

// TestPaymentInAnotherCurrencyNeedsWhatArrived: the account paid lists what arrived.
func TestPaymentInAnotherCurrencyNeedsWhatArrived(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	cash := createManual(t, e, jordan, "Cash box", "checking", 10000, "2026-11-01")
	card := createManual(t, e, jordan, "Lisbon card", "card", -40000, "2026-11-01")
	if _, err := e.DB.Exec(t.Context(), `update accounts set currency = 'EUR' where id = $1`, card.ID); err != nil {
		t.Fatal(err)
	}
	var tx txBody
	res := e.As(jordan).Do("POST", at("/accounts/%d/entries", cash.ID), map[string]any{"postedOn": "2026-11-03",
		"amountCents": -5400, "description": "Card payment"})
	wantStatus(t, res, 201)
	res.Decode(&tx)
	body := map[string]any{"kind": "payment", "targetAccountId": card.ID}
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/transactions/%d/links", tx.ID), body), 422); p.Field != "arrivedCents" {
		t.Fatalf("without what arrived: %+v", p)
	}
	body["arrivedCents"] = 5000
	wantStatus(t, e.As(jordan).Do("POST", at("/transactions/%d/links", tx.ID), body), 204)
	var got []struct{ AmountCents int64 }
	res = e.As(jordan).Do("GET", at("/accounts/%d/payments", card.ID), nil)
	wantStatus(t, res, 200)
	res.Decode(&got)
	if len(got) != 1 || got[0].AmountCents != 5000 {
		t.Fatalf("payments = %+v", got)
	}
}

// TestLinkedEntryIsNotChanged: no write answers with a linked transaction.
// A new entry has no links, and a linked one is refused until it is
// unlinked, so the links of a written row are always empty.
func TestLinkedEntryIsNotChanged(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	cash := createManual(t, e, jordan, "Cash box", "checking", 10000, "2026-11-01")
	card := createManual(t, e, jordan, "Visa", "card", -40000, "2026-11-01")
	var tx txBody
	res := e.As(jordan).Do("POST", at("/accounts/%d/entries", cash.ID), map[string]any{"postedOn": "2026-11-03",
		"amountCents": -2500, "description": "Visa payment"})
	wantStatus(t, res, 201)
	res.Decode(&tx)
	wantStatus(t, e.As(jordan).Do("POST", at("/transactions/%d/links", tx.ID), map[string]any{"kind": "payment", "targetAccountId": card.ID}), 204)

	edit := map[string]any{"postedOn": "2026-11-03", "amountCents": -2500, "description": "Card payment"}
	if p := wantProblem(t, e.As(jordan).Do("PATCH", at("/entries/%d", tx.ID), edit), 409); p.Detail == "" {
		t.Fatalf("linked change: %+v", p)
	}
	wantProblem(t, e.As(jordan).Do("DELETE", at("/entries/%d", tx.ID), nil), 409)

	wantStatus(t, e.As(jordan).Do("DELETE", at("/transactions/%d/links", tx.ID), nil), 204)
	var changed txBody
	res = e.As(jordan).Do("PATCH", at("/entries/%d", tx.ID), edit)
	wantStatus(t, res, 200)
	res.Decode(&changed)
	if changed.Description != "Card payment" || changed.Links == nil || len(changed.Links) != 0 {
		t.Fatalf("after unlink: %s", res.Body)
	}
}

func TestSyncedAccountEarlierBalance(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	card := syncedAccount(t, e, jordan, "Card", "card", -50000)
	syncedTx(t, e, card, "2026-11-01", -30000, "Laptop")
	var a accountBody
	e.As(jordan).Do("GET", at("/accounts/%d", card), nil).Decode(&a)
	if a.Earlier == nil || *a.Earlier != -20000 || a.EarlierOn != "2026-11-01" || a.Starting != nil {
		t.Fatalf("account = %+v", a)
	}
}

// TestLoginLink: a synced account has the bank's website; a saved login page
// is checked, kept beside it, and cleared by an empty string.
func TestLoginLink(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	connectAndSync(t, e, jordan)
	var list []accountBody
	e.As(jordan).Do("GET", at("/accounts"), nil).Decode(&list)
	if list[0].BankSite != "https://bank.example" || list[0].LoginLink != "" {
		t.Fatalf("synced = %+v", list[0])
	}
	path := at("/accounts/%d", list[0].ID)
	for _, bad := range []string{"javascript:alert(1)", "http://bank.example"} {
		if p := wantProblem(t, e.As(jordan).Do("PATCH", path, map[string]any{"loginLink": bad}), 422); p.Field != "loginLink" {
			t.Fatalf("%s: %+v", bad, p)
		}
	}
	for _, link := range []string{"https://bank.example/login", ""} {
		var a accountBody
		res := e.As(jordan).Do("PATCH", path, map[string]any{"loginLink": link})
		wantStatus(t, res, 200)
		res.Decode(&a)
		if a.LoginLink != link || a.BankSite != "https://bank.example" {
			t.Fatalf("saved %q = %+v", link, a)
		}
	}
}

// TestEntryBetweenAccounts: otherAccountId adds the other side too, and an
// account the caller cannot see answers 404.
func TestEntryBetweenAccounts(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	cash := createManual(t, e, jordan, "Cash box", "checking", 10000, "2026-11-01")
	fund := createManual(t, e, jordan, "Fund", "savings", 0, "2026-11-01")
	theirs := createManual(t, e, casey, "Theirs", "savings", 0, "2026-11-01")
	body := func(other int64) map[string]any {
		return map[string]any{"postedOn": "2026-11-03", "amountCents": -2500, "description": "Save", "otherAccountId": other}
	}
	base := at("/accounts/%d/entries", cash.ID)
	var tx txBody
	res := e.As(jordan).Do("POST", base, body(fund.ID))
	res.Decode(&tx)
	if res.Status != 201 || tx.AccountID != cash.ID || tx.Amount != -2500 || len(tx.Links) != 1 {
		t.Fatalf("add: %d %s", res.Status, res.Body)
	}
	var got struct {
		Balance int64 `json:"balanceCents"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d", fund.ID), nil).Decode(&got)
	if got.Balance != 2500 {
		t.Fatalf("fund balance = %d, want 2500", got.Balance)
	}
	wantProblem(t, e.As(jordan).Do("POST", base, body(theirs.ID)), 404)
	if p := wantProblem(t, e.As(jordan).Do("POST", base, body(cash.ID)), 422); p.Field != "otherAccountId" {
		t.Fatalf("itself: %+v", p)
	}
}
