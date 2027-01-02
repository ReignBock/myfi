package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/oidctest"
	"github.com/ReignBock/myfi/internal/simplefin"
)

const noRights = "Your rights on this account do not allow this."

// card adds p's manual card owing $250.05, due on the 10th, with a $35
// minimum payment.
func (h *harness) card(p money.PersonID) int64 {
	h.t.Helper()
	id := h.manual(p, "Travel card", accounts.KindCard, -25005)
	if err := h.Accounts.SetDetails(context.Background(), p, id, accounts.Details{DueDay: 10, RateBP: 2499,
		MinPaymentCents: ptr(money.Cents(3500))}); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) share(owner money.PersonID, account int64, to money.PersonID, r accounts.Rights) {
	h.t.Helper()
	if err := h.Accounts.Share(context.Background(), owner, account, to, r); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) entry(p money.PersonID, account int64, on string, amount money.Cents, desc string) int64 {
	h.t.Helper()
	tx, err := h.Accounts.AddEntry(context.Background(), p, account, accounts.EntryInput{PostedOn: day(on),
		Amount: amount, Description: desc})
	if err != nil {
		h.t.Fatal(err)
	}
	return tx.ID
}

type accountResult struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Balance   string `json:"balance"`
	BalanceOn string `json:"balance_on"`
	Starting  string `json:"starting_balance"`
	StartOn   string `json:"starting_on"`
	Manual    bool   `json:"manual"`
	Hidden    bool   `json:"hidden"`
	LoginLink string `json:"login_link"`
	Rights    string `json:"rights"`
}

// Every field of a 0% promotion loan, as a model reads them off its terms.
func TestCreateAccountFromLoanTerms(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	cs := h.writer(oidctest.Jordan)

	var a accountResult
	decode(t, callTool(t, cs, "create_account", map[string]any{
		"name": "Sofa financing", "kind": "promotion", "starting_balance": "-2,400.00", "starting_on": "2026-11-01",
		"details": map[string]any{"due_day": 25, "rate": "0", "payment": "$100", "promo_end_on": "2028-10-31",
			"post_promo_rate": "26.99%"},
	}), &a)
	if a.ID == 0 || a.Name != "Sofa financing" || a.Kind != "promotion" || a.Balance != "-2400.00" ||
		a.BalanceOn != "2026-11-01" || !a.Manual || a.Rights != "owner" || a.Starting != "-2400.00" ||
		a.StartOn != "2026-11-01" {
		t.Fatalf("account = %+v", a)
	}
	d, err := h.Accounts.Details(context.Background(), jordan, a.ID)
	if err != nil || d == nil {
		t.Fatalf("details = %v, %v", d, err)
	}
	if d.DueDay != 25 || d.RateBP != 0 || d.PaymentCents == nil || *d.PaymentCents != 10000 || d.PromoEndOn == nil ||
		!d.PromoEndOn.Equal(day("2028-10-31")) || d.PostPromoRateBP == nil || *d.PostPromoRateBP != 2699 {
		t.Errorf("details = %+v", d)
	}
	h.wantAI("account_history", "account.created", "details.set")
}

func TestCreateAccountTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	cs := h.writer(oidctest.Jordan)
	card := func() map[string]any {
		return map[string]any{
			"name": "Store card", "kind": "card", "starting_balance": "-1,450.10", "starting_on": "2026-11-01",
			"details": map[string]any{"due_day": 5, "rate": "29.99", "min_payment_percent": "2",
				"min_payment_floor": "35"},
			"promotions": []map[string]any{{"name": "Laptop", "purchase_on": "2026-06-01", "end_on": "2027-06-01",
				"payment": "100", "post_promo_rate": "29.99", "balance": "1,200", "purchase": "1,500"}},
		}
	}

	var a accountResult
	decode(t, callTool(t, cs, "create_account", card()), &a)
	if a.Name != "Store card" || a.Kind != "card" || !a.Manual {
		t.Fatalf("account = %+v", a)
	}
	ps, err := h.Accounts.Promotions(context.Background(), jordan, a.ID)
	if err != nil || len(ps) != 1 || ps[0].Name != "Laptop" || ps[0].Balance != -120000 || ps[0].PaymentCents != 10000 {
		t.Errorf("promotions = %+v, %v", ps, err)
	}
	h.wantAI("account_history", "account.created", "details.set", "promotion.added")

	args := card()
	args["kind"] = "brokerage"
	wantEnum(t, callTool(t, cs, "create_account", args), "kind", "brokerage")
	args = card()
	args["starting_balance"] = "12.345"
	wantError(t, callTool(t, cs, "create_account", args), "starting_balance: Write the amount in dollars, like 1234.56 or -1234.56.")
	args = card()
	args["details"].(map[string]any)["rate"] = "thirty"
	wantError(t, callTool(t, cs, "create_account", args), "details.rate: Write the rate as a percent, like 12.99, from 0 to 100.")
	args = card()
	args["details"].(map[string]any)["due_day"] = 40
	wantError(t, callTool(t, cs, "create_account", args), "details.due_day: Choose a due day from 1 to 31.")
	cs = h.connect(h.token(oidctest.Jordan, "read:splits", "write:splits", "read:accounts"))
	wantError(t, callTool(t, cs, "create_account", card()),
		"This connection does not have permission write:accounts. Sign in again and approve it.")
	if n := h.count("accounts"); n != 1 {
		t.Errorf("accounts = %d, want 1", n)
	}
}

// Review Focus 5 through MCP: one bad promotion leaves nothing behind.
func TestCreateAccountAllOrNothingThroughMCP(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, true)
	cs := h.writer(oidctest.Jordan)
	wantError(t, callTool(t, cs, "create_account", map[string]any{
		"name": "Store card", "kind": "card", "starting_balance": "-1450.10", "starting_on": "2026-11-01",
		"details": map[string]any{"due_day": 5, "rate": "29.99", "min_payment": "35"},
		"promotions": []map[string]any{
			{"name": "Laptop", "purchase_on": "2026-06-01", "end_on": "2027-06-01", "payment": "100",
				"post_promo_rate": "29.99", "balance": "1200", "purchase": "1500"},
			{"name": "Phone", "purchase_on": "2026-06-01", "end_on": "2026-05-01", "payment": "50",
				"post_promo_rate": "29.99", "balance": "600", "purchase": "700"},
		},
	}), "promotions[1].end_on: The end date comes after the purchase date.")
	for _, table := range []string{"accounts", "account_details", "promotions", "confirmed_balances", "account_history"} {
		if n := h.count(table); n != 0 {
			t.Errorf("%s has %d rows after a refused create", table, n)
		}
	}
}

func TestUpdateAccountTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	card := h.card(jordan)
	charge := h.entry(jordan, card, "2026-10-05", -45000, "BIKE SHOP")
	h.share(jordan, card, casey, accounts.RightsView)
	cs := h.writer(oidctest.Jordan)
	call := func(args map[string]any) *sdk.CallToolResult {
		args["account_id"] = card
		return callTool(t, cs, "update_account", args)
	}
	type result struct {
		Account   *accountResult `json:"account"`
		Promotion *struct {
			ID            int64  `json:"id"`
			Name          string `json:"name"`
			Payment       string `json:"payment"`
			Balance       string `json:"balance"`
			Purchase      string `json:"purchase"`
			TransactionID *int64 `json:"transaction_id"`
		} `json:"promotion"`
		DetailsSet bool `json:"details_set"`
		Removed    bool `json:"removed"`
	}

	var out result
	decode(t, call(map[string]any{"action": "update", "display_name": "Travel", "login_link": "bank.example/login"}), &out)
	if out.Account == nil || out.Account.Name != "Travel" || out.Account.LoginLink != "https://bank.example/login" {
		t.Errorf("renamed = %+v", out.Account)
	}
	// A hidden account shows only to its owner, so Casey's view rights are
	// checked before it is hidden.
	wantError(t, callTool(t, h.writer(oidctest.Casey), "update_account",
		map[string]any{"account_id": card, "action": "update", "display_name": "Mine"}), noRights)
	decode(t, call(map[string]any{"action": "update", "hidden": true}), &out)
	if !out.Account.Hidden {
		t.Errorf("hidden = %+v", out.Account)
	}
	decode(t, call(map[string]any{"action": "set_details", "details": map[string]any{"due_day": 12, "rate": "24.99",
		"min_payment": "40"}}), &out)
	if d, err := h.Accounts.Details(ctx, jordan, card); !out.DetailsSet || err != nil || d.DueDay != 12 || *d.MinPaymentCents != 4000 {
		t.Errorf("details = %+v %v %+v", out, err, d)
	}
	decode(t, call(map[string]any{"action": "add_promotion", "promotion": map[string]any{"name": "Tires",
		"purchase_on": "2026-10-01", "end_on": "2027-04-01", "payment": "83.34", "post_promo_rate": "24.99",
		"balance": "500", "purchase": "600"}}), &out)
	if out.Promotion == nil || out.Promotion.Name != "Tires" || out.Promotion.Payment != "83.34" || out.Promotion.Balance != "-500.00" {
		t.Errorf("promotion = %+v", out.Promotion)
	}
	decode(t, call(map[string]any{"action": "add_promotion", "promotion": map[string]any{"transaction_id": charge,
		"end_on": "2027-04-05", "payment": "75", "post_promo_rate": "24.99", "balance": "450"}}), &out)
	if out.Promotion == nil || out.Promotion.Name != "BIKE SHOP" || out.Promotion.Purchase != "450.00" ||
		out.Promotion.TransactionID == nil || *out.Promotion.TransactionID != charge {
		t.Errorf("promotion from a charge = %+v", out.Promotion)
	}
	h.wantAI("account_history", "account.renamed", "account.loginlink", "account.hidden", "details.set", "promotion.added", "promotion.added")

	wantError(t, call(map[string]any{"action": "set_details", "details": map[string]any{"due_day": 40, "rate": "1",
		"min_payment": "40"}}), "details.due_day: Choose a due day from 1 to 31.")
	wantError(t, call(map[string]any{"action": "add_promotion", "promotion": map[string]any{"name": "Rims",
		"purchase_on": "2026-10-01", "end_on": "2026-09-01", "payment": "10", "post_promo_rate": "1",
		"balance": "50", "purchase": "60"}}), "promotion.end_on: The end date comes after the purchase date.")
	wantError(t, call(map[string]any{"action": "set_details"}), "details: Give the details to set.")
	wantError(t, call(map[string]any{"action": "add_promotion"}), "promotion: Give the promotion to add.")
	wantEnum(t, call(map[string]any{"action": "close"}),
		"action", "close")

	decode(t, call(map[string]any{"action": "remove"}), &out)
	var removed bool
	if err := h.DB.QueryRow(ctx, `select removed_at is not null from accounts where id = $1`, card).Scan(&removed); !out.Removed || err != nil || !removed {
		t.Errorf("removed = %+v %v %v", out, err, removed)
	}
}

func TestShareAccountTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	riley := h.person(oidctest.Riley, true, true)
	checking := h.manual(jordan, "Everyday checking", accounts.KindChecking, 100000)
	cs := h.writer(oidctest.Jordan)
	type result struct {
		AccountID int64  `json:"account_id"`
		PersonID  int64  `json:"person_id"`
		Rights    string `json:"rights"`
	}
	share := func(cs *sdk.ClientSession, person money.PersonID, rights string) *sdk.CallToolResult {
		return callTool(t, cs, "share_account", map[string]any{"account_id": checking, "person_id": person, "rights": rights})
	}

	var out result
	decode(t, share(cs, casey, "edit"), &out)
	if out.AccountID != checking || out.PersonID != int64(casey) || out.Rights != "edit" {
		t.Errorf("shared = %+v", out)
	}
	decode(t, share(cs, riley, "view"), &out)
	decode(t, share(cs, riley, "none"), &out)
	if out.Rights != "none" {
		t.Errorf("unshared = %+v", out)
	}
	h.wantAI("account_history", "share.set", "share.removed")

	wantEnum(t, share(cs, casey, "admin"), "rights", "admin")
	wantError(t, share(cs, jordan, "view"), "person_id: You own this account already.")
	wantError(t, share(h.writer(oidctest.Casey), riley, "view"), noRights)
}

func TestPlanPaymentTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	card := h.card(jordan)
	h.share(jordan, card, casey, accounts.RightsView)
	cs := h.writer(oidctest.Jordan)
	type result struct {
		AccountID int64  `json:"account_id"`
		DueOn     string `json:"due_on"`
		Planned   string `json:"planned"`
		Handled   bool   `json:"handled"`
	}
	call := func(cs *sdk.ClientSession, args map[string]any) *sdk.CallToolResult {
		args["account_id"] = card
		return callTool(t, cs, "plan_payment", args)
	}

	var out result
	decode(t, call(cs, map[string]any{"action": "plan", "due_on": "2026-12-10", "amount": "150"}), &out)
	if out.AccountID != card || out.DueOn != "2026-12-10" || out.Planned != "150.00" {
		t.Errorf("planned = %+v", out)
	}
	decode(t, call(cs, map[string]any{"action": "remove_plan", "due_on": "2026-12-10"}), &out)
	if out.Planned != "" {
		t.Errorf("removed = %+v", out)
	}
	decode(t, call(cs, map[string]any{"action": "mark_handled", "due_on": "2026-11-10"}), &out)
	if !out.Handled {
		t.Errorf("handled = %+v", out)
	}
	out = result{}
	decode(t, call(cs, map[string]any{"action": "unmark_handled", "due_on": "2026-11-10"}), &out)
	if out.Handled || out.DueOn != "2026-11-10" {
		t.Errorf("unmarked = %+v", out)
	}
	h.wantAI("account_history", "planned.set", "planned.removed", "due.handled", "due.unhandled")

	wantError(t, call(cs, map[string]any{"action": "plan", "due_on": "2026-12-11", "amount": "150"}),
		"due_on: Choose one of the card's due dates.")
	wantError(t, call(cs, map[string]any{"action": "plan", "due_on": "Dec 10", "amount": "150"}),
		"due_on: Enter a date as YYYY-MM-DD.")
	wantError(t, call(cs, map[string]any{"action": "plan", "due_on": "2026-12-10", "amount": "1e3"}),
		"amount: Write the amount in dollars, like 1234.56, without a sign.")
	wantEnum(t, call(cs, map[string]any{"action": "pay", "due_on": "2026-12-10"}),
		"action", "pay")
	wantError(t, call(h.writer(oidctest.Casey), map[string]any{"action": "mark_handled", "due_on": "2026-11-10"}), noRights)
}

type transactionResult struct {
	Transaction *struct {
		ID          int64  `json:"id"`
		AccountID   int64  `json:"account_id"`
		PostedOn    string `json:"posted_on"`
		Amount      string `json:"amount"`
		Description string `json:"description"`
		Source      string `json:"source"`
		Links       []any  `json:"links"`
	} `json:"transaction"`
	Deleted bool `json:"deleted"`
}

func TestSaveEntryTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	checking := h.manual(jordan, "Everyday checking", accounts.KindChecking, 100000)
	h.share(jordan, checking, casey, accounts.RightsView)
	cs := h.writer(oidctest.Jordan)

	var out transactionResult
	decode(t, callTool(t, cs, "save_entry", map[string]any{"action": "add", "account_id": checking,
		"posted_on": "2026-11-10", "amount": "-45.99", "description": "Grocer"}), &out)
	tx := out.Transaction
	if tx == nil || tx.AccountID != checking || tx.Amount != "-45.99" || tx.Source != "manual" || tx.PostedOn != "2026-11-10" ||
		tx.Links == nil {
		t.Fatalf("added = %+v", tx)
	}
	decode(t, callTool(t, cs, "save_entry", map[string]any{"action": "add_expected", "account_id": checking,
		"posted_on": "2026-11-30", "amount": "2,000", "description": "Pay"}), &out)
	if out.Transaction.Amount != "2000.00" || out.Transaction.Source != "expected" {
		t.Errorf("expected = %+v", out.Transaction)
	}
	expected := out.Transaction.ID
	decode(t, callTool(t, cs, "save_entry", map[string]any{"action": "update", "transaction_id": tx.ID,
		"posted_on": "2026-11-11", "amount": "-$50", "description": "Grocer and deli"}), &out)
	if out.Transaction.Amount != "-50.00" || out.Transaction.Description != "Grocer and deli" {
		t.Errorf("updated = %+v", out.Transaction)
	}
	decode(t, callTool(t, cs, "save_entry", map[string]any{"action": "delete", "transaction_id": expected}), &out)
	if !out.Deleted || out.Transaction != nil {
		t.Errorf("deleted = %+v", out)
	}
	h.wantAI("account_history", "transaction.added", "transaction.changed", "transaction.removed")

	// Its amount is in the account's currency.
	euros := h.manual(jordan, "Lisbon", accounts.KindChecking, 0)
	h.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	var saved saveEntryOut
	decode(t, callTool(t, cs, "save_entry", map[string]any{"action": "add", "account_id": euros,
		"posted_on": "2026-11-10", "amount": "-5", "description": "Tram"}), &saved)
	if saved.Transaction.Amount != "-5.00" || saved.Transaction.Currency != "EUR" {
		t.Errorf("in euros = %+v", saved.Transaction)
	}
	wantError(t, callTool(t, cs, "save_entry", map[string]any{"action": "add_expected", "account_id": checking,
		"posted_on": "2026-11-20", "amount": "-80", "description": "Phone"}), "amount: Money out is a bill. Add a bill for it.")
	// The due date of a bill is in the list and has no comments.
	if _, err := h.Accounts.CreateBill(context.Background(), jordan, accounts.BillInput{Name: "Phone", Expected: 8000, FirstOn: day("2026-11-20"),
		Repeat: bills.Never, PaidFrom: &checking}); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Transactions []struct {
			ID          int64  `json:"id"`
			BillID      int64  `json:"bill_id"`
			ScheduledOn string `json:"scheduled_on"`
			Comments    []any  `json:"comments"`
		} `json:"transactions"`
	}
	decode(t, callTool(t, h.writer(oidctest.Jordan), "list_transactions", map[string]any{"account_id": checking, "include_comments": true}), &list)
	if len(list.Transactions) != 2 || list.Transactions[0].ID != 0 || list.Transactions[0].BillID == 0 ||
		list.Transactions[0].ScheduledOn != "2026-11-20" || list.Transactions[0].Comments != nil || list.Transactions[1].Comments == nil {
		t.Fatalf("list = %+v", list.Transactions)
	}

	fund := h.manual(jordan, "Fund", accounts.KindSavings, 0)
	decode(t, callTool(t, cs, "save_entry", map[string]any{"action": "add", "account_id": checking, "other_account_id": fund,
		"posted_on": "2026-11-10", "amount": "-20", "description": "Save"}), &out)
	if out.Transaction == nil || out.Transaction.Amount != "-20.00" || len(out.Transaction.Links) != 1 {
		t.Errorf("between = %+v", out.Transaction)
	}
	wantError(t, callTool(t, cs, "save_entry", map[string]any{"action": "add_expected", "account_id": checking, "other_account_id": fund,
		"posted_on": "2026-11-30", "amount": "-20", "description": "Save"}),
		"other_account_id: Action add_expected does not take this argument. It is for add.")

	wantError(t, callTool(t, cs, "save_entry", map[string]any{"action": "add", "account_id": checking,
		"posted_on": "2026-11-10", "amount": "0", "description": "Nothing"}),
		"amount: Enter an amount from 0.01 to 999,999,999.99.")
	wantError(t, callTool(t, cs, "save_entry", map[string]any{"action": "add", "account_id": checking,
		"posted_on": "2026-11-10", "amount": "--5", "description": "Typo"}),
		"amount: Write the amount in dollars, like 1234.56 or -1234.56.")
	wantError(t, callTool(t, cs, "save_entry", map[string]any{"action": "add", "account_id": checking,
		"posted_on": "2026-11-10", "amount": "-1,000,000,000.00", "description": "Too much"}),
		"amount: Enter an amount from -999,999,999.99 to 999,999,999.99.")
	wantEnum(t, callTool(t, cs, "save_entry", map[string]any{"action": "move", "transaction_id": tx.ID}),
		"action", "move")
	wantError(t, callTool(t, h.writer(oidctest.Casey), "save_entry", map[string]any{"action": "delete",
		"transaction_id": tx.ID}), noRights)
}

func TestConfirmBalanceTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	loan := h.loan(jordan)
	h.share(jordan, loan, casey, accounts.RightsView)
	cs := h.writer(oidctest.Jordan)
	type result struct {
		AccountID int64  `json:"account_id"`
		OnDay     string `json:"on_day"`
		Balance   string `json:"balance"`
	}

	var out result
	decode(t, callTool(t, cs, "confirm_balance", map[string]any{"account_id": loan, "on_day": "2026-11-14",
		"balance": "-8,000.00"}), &out)
	if out.AccountID != loan || out.OnDay != "2026-11-14" || out.Balance != "-8000.00" {
		t.Errorf("confirmed = %+v", out)
	}
	h.wantAI("account_history", "balance.confirmed")

	wantError(t, callTool(t, cs, "confirm_balance", map[string]any{"account_id": loan, "on_day": "2026-11-20",
		"balance": "-8000"}), "on_day: The date cannot be in the future.")
	wantError(t, callTool(t, h.writer(oidctest.Casey), "confirm_balance", map[string]any{"account_id": loan,
		"on_day": "2026-11-14", "balance": "-8000"}), noRights)
}

func TestAddCommentTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	h.person(oidctest.Riley, true, true)
	checking := h.manual(jordan, "Everyday checking", accounts.KindChecking, 100000)
	tx := h.entry(jordan, checking, "2026-11-10", -4599, "Grocer")
	cs := h.writer(oidctest.Jordan)
	var out struct {
		ID         int64  `json:"id"`
		PersonID   int64  `json:"person_id"`
		PersonName string `json:"person_name"`
		Body       string `json:"body"`
	}
	decode(t, callTool(t, cs, "add_comment", map[string]any{"transaction_id": tx, "body": "Weekly shop"}), &out)
	if out.ID == 0 || out.PersonID != int64(jordan) || out.PersonName != "Jordan" || out.Body != "Weekly shop" {
		t.Errorf("comment = %+v", out)
	}
	h.wantAI("account_history", "comment.added")

	wantError(t, callTool(t, cs, "add_comment", map[string]any{"transaction_id": tx, "body": ""}),
		"body: A comment is 1 to 500 characters.")
	wantError(t, callTool(t, h.writer(oidctest.Riley), "add_comment", map[string]any{"transaction_id": tx,
		"body": "Hi"}), notFound)
}

func TestLinkTransactionTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	h.person(oidctest.Riley, true, true)
	checking := h.manual(f.jordan, "Everyday checking", accounts.KindChecking, 100000)
	savings := h.manual(f.jordan, "Savings", accounts.KindSavings, 500000)
	card := h.card(f.jordan)
	power := h.entry(f.jordan, checking, "2026-11-05", -12345, "Power Co")
	cardPay := h.entry(f.jordan, checking, "2026-11-09", -5000, "Card payment")
	moveOut := h.entry(f.jordan, checking, "2026-11-12", -10000, "To savings")
	moveIn := h.entry(f.jordan, savings, "2026-11-12", 10000, "From checking")
	cs := h.writer(oidctest.Jordan)
	type result struct {
		TransactionID int64 `json:"transaction_id"`
		Linked        bool  `json:"linked"`
	}
	link := func(args map[string]any) *sdk.CallToolResult { return callTool(t, cs, "link_transaction", args) }

	var out result
	decode(t, link(map[string]any{"action": "bill", "transaction_id": power, "bill_id": f.bill,
		"scheduled_on": "2026-11-05"}), &out)
	if out.TransactionID != power || !out.Linked {
		t.Errorf("linked to bill = %+v", out)
	}
	decode(t, link(map[string]any{"action": "unlink", "transaction_id": power}), &out)
	if out.Linked {
		t.Errorf("unlinked = %+v", out)
	}
	h.wantAI("account_history", "link", "unlink")
	decode(t, link(map[string]any{"action": "payment", "transaction_id": cardPay, "target_account_id": card}), &out)
	decode(t, link(map[string]any{"action": "transfer", "transaction_id": moveOut, "in_transaction_id": moveIn}), &out)
	if !out.Linked {
		t.Errorf("transfer = %+v", out)
	}
	h.wantAI("account_history", "link")

	// A card in another currency counts what arrived there.
	abroad := h.card(f.jordan)
	if _, err := h.DB.Exec(context.Background(), `update accounts set currency = 'EUR' where id = $1`, abroad); err != nil {
		t.Fatal(err)
	}
	toEuros := map[string]any{"action": "payment", "transaction_id": h.entry(f.jordan, checking, "2026-11-13", -5400, "Card payment"), "target_account_id": abroad}
	wantError(t, link(toEuros), "arrived: Enter the amount that arrived, in EUR.")
	toEuros["arrived"] = "50.00"
	decode(t, link(toEuros), &out)
	var counted int64
	if err := h.DB.QueryRow(context.Background(), `select counted_cents from payment_links where target_account_id = $1`, abroad).Scan(&counted); err != nil {
		t.Fatal(err)
	}
	if !out.Linked || counted != 5000 {
		t.Errorf("payment in euros = %+v, counts for %d", out, counted)
	}

	wantError(t, link(map[string]any{"action": "bill", "transaction_id": power, "scheduled_on": "2026-11-05"}), "bill_id: Choose the bill.")
	wantError(t, link(map[string]any{"action": "bill", "transaction_id": power, "bill_id": f.bill}), "scheduled_on: Choose the due date.")
	wantError(t, link(map[string]any{"action": "payment", "transaction_id": moveIn, "target_account_id": card}),
		"transaction_id: Only money out of an account can be a payment.")
	wantEnum(t, link(map[string]any{"action": "pair", "transaction_id": power}),
		"action", "pair")
	wantError(t, callTool(t, h.writer(oidctest.Riley), "link_transaction", map[string]any{"action": "unlink",
		"transaction_id": cardPay}), notFound)
}

func TestLinkTransactionMatchAction(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.budgetSeed()
	paid := h.matchInsurance(s, -13000)
	matchOf := func() *matchResult {
		t.Helper()
		var out struct {
			Transactions []struct {
				ID    int64 `json:"id"`
				Links []struct {
					Kind       string `json:"kind"`
					TargetName string `json:"target_name"`
				} `json:"links"`
				Match *matchResult `json:"match"`
			} `json:"transactions"`
		}
		decode(t, callTool(t, h.connect(h.token(oidctest.Jordan, "read:accounts")), "list_transactions",
			map[string]any{"account_id": s.checking}), &out)
		for _, x := range out.Transactions {
			if x.ID == paid {
				if len(x.Links) != 1 || x.Links[0].Kind != "bill" || x.Links[0].TargetName != "Car insurance" {
					t.Errorf("links = %+v", x.Links)
				}
				return x.Match
			}
		}
		t.Fatalf("no transaction %d", paid)
		return nil
	}
	if m := matchOf(); m == nil || m.State != "different" || m.Expected != "-120.00" || m.Difference != "-10.00" ||
		m.ExpectedOn != "2026-11-20" || m.Repeat != "yearly" || m.Automatic || m.Description != "Car insurance" {
		t.Fatalf("match = %+v", m)
	}

	// The match action needs Allow changes.
	h.setAI(s.jordan, true, false)
	args := map[string]any{"action": "match", "transaction_id": paid, "acknowledge": true}
	wantError(t, callTool(t, h.connect(h.token(oidctest.Jordan, allScopes...)), "link_transaction", args), string(changesOff))
	if m := matchOf(); m.State != "different" {
		t.Fatalf("changes off acknowledged it: %+v", m)
	}
	h.setAI(s.jordan, true, true)

	cs := h.writer(oidctest.Jordan)
	link := func(args map[string]any) *sdk.CallToolResult {
		args["action"], args["transaction_id"] = "match", paid
		return callTool(t, cs, "link_transaction", args)
	}
	var out struct {
		TransactionID int64 `json:"transaction_id"`
		Linked        bool  `json:"linked"`
	}
	wantError(t, link(map[string]any{"amount": "keep"}), "Choose Got it first.")
	decode(t, link(map[string]any{"acknowledge": true}), &out)
	if out.TransactionID != paid || !out.Linked {
		t.Errorf("acknowledged = %+v", out)
	}
	if m := matchOf(); m.State != "offer" {
		t.Fatalf("acknowledged = %+v", m)
	}
	wantEnum(t, link(map[string]any{"amount": "maybe"}), "amount", "maybe")
	decode(t, link(map[string]any{"amount": "change"}), &out)
	var n int64
	if err := h.DB.QueryRow(context.Background(), `select expected_cents from bills where id = $1`, s.insurance).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 13000 {
		t.Errorf("expected amount = %d, want 13000", n)
	}
	wantError(t, link(map[string]any{"amount": "keep"}), "This payment is already answered.")
	if m := matchOf(); m.State != "done" {
		t.Fatalf("answered = %+v", m)
	}
	h.wantAI("account_history", "match.acknowledged", "match.amount")
}

func TestAnswerSuggestionTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	h.person(oidctest.Casey, true, true)
	checking := h.manual(jordan, "Everyday checking", accounts.KindChecking, 100000)
	card := h.card(jordan)
	suggest := func(tx int64) int64 {
		var id int64
		if err := h.DB.QueryRow(context.Background(), `insert into suggestions (transaction_id, person_id, target_kind, target_id, score)
			values ($1, $2, 'payment', $3, 90)
			on conflict (transaction_id, person_id, target_kind, target_id) do update set score = excluded.score returning id`, tx, int64(jordan), card).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := suggest(h.entry(jordan, checking, "2026-11-09", -5000, "Card payment"))
	second := suggest(h.entry(jordan, checking, "2026-11-12", -2500, "Card payment"))
	cs := h.writer(oidctest.Jordan)
	type result struct {
		SuggestionID int64 `json:"suggestion_id"`
		Accepted     bool  `json:"accepted"`
	}

	wantError(t, callTool(t, h.writer(oidctest.Casey), "answer_suggestion", map[string]any{"suggestion_id": first,
		"action": "accept"}), notFound)
	var out result
	decode(t, callTool(t, cs, "answer_suggestion", map[string]any{"suggestion_id": first, "action": "accept"}), &out)
	if out.SuggestionID != first || !out.Accepted {
		t.Errorf("accepted = %+v", out)
	}
	decode(t, callTool(t, cs, "answer_suggestion", map[string]any{"suggestion_id": second, "action": "reject"}), &out)
	if out.Accepted {
		t.Errorf("rejected = %+v", out)
	}
	h.wantAI("account_history", "link", "suggestion.rejected")

	wantError(t, callTool(t, cs, "answer_suggestion", map[string]any{"suggestion_id": second, "action": "accept"}), notFound)
	wantEnum(t, callTool(t, cs, "answer_suggestion", map[string]any{"suggestion_id": second, "action": "maybe"}),
		"action", "maybe")
}

func TestSetAutoConfirmTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	card := h.card(f.jordan)
	checking := h.manual(f.jordan, "Everyday checking", accounts.KindChecking, 100000)
	cs := h.writer(oidctest.Jordan)
	type result struct {
		On      bool `json:"on"`
		Streak  int  `json:"streak"`
		Offered bool `json:"offered"`
	}

	wantError(t, callTool(t, cs, "set_auto_confirm", map[string]any{"account_id": card, "on": true}),
		"Confirm three suggestions in a row first.")
	h.exec(`insert into auto_confirm (person_id, target_kind, target_id, "on", streak) values ($1, 'account', $2, false, 3),
		($1, 'bill', $3, false, 3)`, int64(f.jordan), card, f.water)
	var out result
	decode(t, callTool(t, cs, "set_auto_confirm", map[string]any{"account_id": card, "on": true}), &out)
	if !out.On || out.Streak != 3 || !out.Offered {
		t.Errorf("account switch = %+v", out)
	}
	h.wantAI("account_history", "autoconfirm.set")
	decode(t, callTool(t, cs, "set_auto_confirm", map[string]any{"bill_id": f.water, "on": true}), &out)
	if !out.On {
		t.Errorf("bill switch = %+v", out)
	}
	h.wantAI("history", "autoconfirm.set")

	wantError(t, callTool(t, cs, "set_auto_confirm", map[string]any{"account_id": checking, "on": true}),
		"account_id: Auto-confirm is for a card, loan, or promotion.")
	wantError(t, callTool(t, cs, "set_auto_confirm", map[string]any{"account_id": card, "bill_id": f.water,
		"on": false}), "Give account_id or bill_id, exactly one.")
	h.person(oidctest.Riley, true, true)
	wantError(t, callTool(t, h.writer(oidctest.Riley), "set_auto_confirm", map[string]any{"account_id": card,
		"on": false}), notFound)
}

func TestSetFinanceDaysTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	cs := h.writer(oidctest.Jordan)
	var out struct {
		FinanceDays []int `json:"finance_days"`
	}
	decode(t, callTool(t, cs, "set_finance_days", map[string]any{"days": []int{15, 1}}), &out)
	if !slices.Equal(out.FinanceDays, []int{1, 15}) {
		t.Errorf("days = %v", out.FinanceDays)
	}
	if days, err := h.Accounts.FinanceDays(context.Background(), jordan); err != nil || !slices.Equal(days, []int{1, 15}) {
		t.Errorf("stored days = %v, %v", days, err)
	}
	h.wantAI("person_history", "financedays.set")

	wantError(t, callTool(t, cs, "set_finance_days", map[string]any{"days": []int{0}}),
		"days: Choose days from 1 to 31, each once.")
	cs = h.connect(h.token(oidctest.Jordan, "read:splits", "write:splits", "read:accounts"))
	wantError(t, callTool(t, cs, "set_finance_days", map[string]any{"days": []int{2}}),
		"This connection does not have permission write:accounts. Sign in again and approve it.")
}

func TestSyncNowTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	h.person(oidctest.Casey, true, true)
	h.Bank.AddConnection(simplefin.Connection{ID: "c1", Name: "Test Bank", OrgID: "org1"})
	h.Bank.AddAccount(simplefin.Account{ID: "a1", ConnID: "c1", Name: "Everyday Checking", Currency: "USD", Balance: 523400,
		BalanceDate: time.Date(2026, 11, 15, 11, 0, 0, 0, time.UTC)})
	h.Bank.AddTransaction("a1", simplefin.Transaction{ID: "t1", Posted: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC),
		Amount: -1250, Description: "Coffee"})
	conn, err := h.Accounts.Connect(context.Background(), jordan, h.Bank.SetupToken())
	if err != nil {
		t.Fatal(err)
	}
	cs := h.writer(oidctest.Jordan)

	wantError(t, callTool(t, h.writer(oidctest.Casey), "sync_now", map[string]any{"connection_id": conn.ID}), notFound)
	var out struct {
		NextAllowed time.Time `json:"next_allowed"`
		Added       int       `json:"added"`
		Updated     int       `json:"updated"`
	}
	decode(t, callTool(t, cs, "sync_now", map[string]any{"connection_id": conn.ID}), &out)
	if out.Added != 1 || !out.NextAllowed.Equal(time.Date(2026, 11, 15, 12, 15, 0, 0, time.UTC)) {
		t.Errorf("sync = %+v", out)
	}
	wantError(t, callTool(t, cs, "sync_now", map[string]any{"connection_id": conn.ID}), "Sync now is not available yet.")
}

// M8: write tools are never read-only. Those that only add something are
// not destructive; every other write tool keeps the default, destructive.
func TestWriteToolHints(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, true)
	res, err := h.writer(oidctest.Jordan).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	addOnly := []string{"create_group", "create_account", "add_comment", "sync_now"}
	writes := []string{"create_group", "update_group", "save_bill_type",
		"set_month_settled", "save_bill", "save_split", "save_split_entry", "create_account", "update_account", "share_account", "plan_payment", "save_entry",
		"confirm_balance", "add_comment", "link_transaction", "answer_suggestion", "set_auto_confirm",
		"set_finance_days", "sync_now", "save_budget", "save_savings", "set_savings_deposit", "set_payoff_account"}
	if len(registry) != 36 {
		t.Errorf("%d tools in the registry, want 36", len(registry))
	}
	if len(res.Tools) != len(readTools)+len(writes) {
		t.Errorf("%d tools listed, want %d", len(res.Tools), len(readTools)+len(writes))
	}
	for _, name := range writes {
		i := slices.IndexFunc(res.Tools, func(t *sdk.Tool) bool { return t.Name == name })
		if i < 0 {
			t.Errorf("%s is not listed", name)
			continue
		}
		a := res.Tools[i].Annotations
		destructive := a == nil || a.DestructiveHint == nil || *a.DestructiveHint
		if a != nil && a.ReadOnlyHint {
			t.Errorf("%s is marked read-only", name)
		}
		if want := !slices.Contains(addOnly, name); destructive != want {
			t.Errorf("%s destructive = %v, want %v", name, destructive, want)
		}
		if res.Tools[i].Description == "" {
			t.Errorf("%s has no description", name)
		}
	}

	// Every choice argument lists its values in the input schema.
	enums := map[string]map[string][]any{
		"update_group":      {"action": {"rename", "add_member", "remove_member"}},
		"save_bill_type":    {"action": {"create", "update", "archive"}},
		"set_month_settled": {"action": {"settle", "reopen"}},
		"save_bill": {"action": {"add", "change", "change_due", "remove_due", "stop", "delete", "move_to_account"},
			"repeat": {"never", "monthly", "yearly"}},
		"save_split": {"action": {"split_bill", "end_bill_split", "set_paid_from", "split_transaction",
			"unsplit_transaction"}},
		"save_split_entry": {"action": {"change", "remove"}},
		"create_account":   {"kind": {"checking", "savings", "card", "loan", "promotion"}},
		"update_account": {"action": {"update", "set_details", "add_promotion", "update_promotion", "set_escrow", "remove_escrow", "remove"},
			"kind": {"checking", "savings", "card", "loan", "promotion", nil}},
		"share_account": {"rights": {"view", "edit", "none"}},
		"plan_payment":  {"action": {"plan", "remove_plan", "mark_handled", "preview_unmark", "unmark_handled", "dismiss_warning"}},
		"save_entry": {"action": {"add", "add_expected", "update", "delete", "handled"},
			"repeat": {"none", "monthly", "yearly"}},
		"save_budget": {"action": {"set", "add_pay", "update_pay", "remove_pay", "answer_pay"},
			"schedule": {"weekly", "biweekly", "semimonthly", "monthly"}, "closed_day": {"before", "after", "keep"}},
		"link_transaction":  {"action": {"bill", "entry", "payment", "transfer", "unlink", "match"}, "amount": {"change", "keep"}},
		"answer_suggestion": {"action": {"accept", "reject"}},
		"save_savings": {"action": {"set_rate", "remove_rate", "set_interest_pick", "clear_interest_pick", "mark_interest",
			"clear_interest_mark", "dismiss_rate_warning", "dismiss_shortfall_warning"}},
		"set_savings_deposit": {"action": {"set", "remove", "done", "dismiss"}, "kind": {"raise", "correct"}},
	}
	for name, props := range enums {
		i := slices.IndexFunc(res.Tools, func(t *sdk.Tool) bool { return t.Name == name })
		if i < 0 {
			continue
		}
		var schema struct {
			Properties map[string]struct {
				Enum []any `json:"enum"`
			} `json:"properties"`
		}
		b, err := json.Marshal(res.Tools[i].InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &schema); err != nil {
			t.Fatal(err)
		}
		for prop, want := range props {
			if got := schema.Properties[prop].Enum; !reflect.DeepEqual(got, want) {
				t.Errorf("%s %s enum = %v, want %v", name, prop, got, want)
			}
		}
	}
}

// descriptions gathers every description in a JSON schema, by path.
func descriptions(path string, schema any, out map[string]string) {
	switch s := schema.(type) {
	case map[string]any:
		if d, ok := s["description"].(string); ok {
			out[path] = d
		}
		for k, v := range s {
			descriptions(path+"."+k, v, out)
		}
	case []any:
		for i, v := range s {
			descriptions(fmt.Sprintf("%s[%d]", path, i), v, out)
		}
	}
}

// toolTexts has the description of every tool, by its name, and of every field that it
// takes and returns, by path.
func toolTexts(t *testing.T, cs *sdk.ClientSession) map[string]string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{}
	for _, tool := range res.Tools {
		texts[tool.Name] = tool.Description
		for name, schema := range map[string]any{"input": tool.InputSchema, "output": tool.OutputSchema} {
			b, err := json.Marshal(schema)
			if err != nil {
				t.Fatal(err)
			}
			var s any
			if err := json.Unmarshal(b, &s); err != nil {
				t.Fatal(err)
			}
			descriptions(tool.Name+"."+name, s, texts)
		}
	}
	return texts
}

// TestHistorySaysNotKnown: every tool that returns history says what to do with an older
// amount whose currency is not known.
func TestHistorySaysNotKnown(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, true)
	texts := toolTexts(t, h.writer(oidctest.Jordan))
	seen := map[string]bool{}
	for path := range texts {
		tool, field, _ := strings.Cut(path, ".output.")
		if !strings.HasSuffix(field, ".via_ai") {
			continue
		}
		seen[tool] = true
		for _, name := range []string{"before", "after"} {
			if d := texts[strings.TrimSuffix(path, "via_ai")+name]; !strings.Contains(d, `"not known"`) || !strings.Contains(d, "never guess it") {
				t.Errorf("%s: %s = %q", tool, name, d)
			}
		}
	}
	for _, tool := range []string{"get_history", "get_bill"} {
		if !seen[tool] {
			t.Errorf("%s has no history", tool)
		}
	}
}

// A finance day is when a person does their finances, not a payday. The tool
// text says so, in the help page's words, and never ties finance days to being
// paid.
func TestFinanceDaysAreNotPaydays(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, true)
	texts := toolTexts(t, h.writer(oidctest.Jordan))
	const meaning = "sit down and do your finances"
	for _, path := range []string{"set_finance_days", "set_finance_days.input.properties.days"} {
		if !strings.Contains(texts[path], meaning) {
			t.Errorf("%s = %q, want it to say %q", path, texts[path], meaning)
		}
	}
	if d := texts["overview.output.properties.finance_days"]; !strings.Contains(d, "sits down and does their finances") {
		t.Errorf("overview finance_days = %q", d)
	}
	for path, d := range texts {
		lower := strings.ToLower(d)
		if (strings.Contains(lower, "finance day") || strings.Contains(path, "finance_day")) && (strings.Contains(lower, " paid") || strings.Contains(lower, "payday")) &&
			!strings.Contains(lower, "not paydays") {
			t.Errorf("%s ties finance days to being paid: %q", path, d)
		}
	}
}
