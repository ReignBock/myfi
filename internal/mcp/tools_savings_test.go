package mcp

import (
	"context"
	"fmt"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/oidctest"
)

// savingsSeed is p's synced "High-Yield Savings": $20,000.00 every day from
// 2026-09-30 to 2026-10-29, 4.10% from 2026-09-01, and interest of $61.00
// on 2026-09-30 and $62.10 on 2026-10-30, which suggests 3.85%. A $500.00
// transfer in is not interest. With pick, the October payment is picked.
type savingsSeed struct {
	acct, sep, oct, transfer int64
}

func (h *harness) savings(p money.PersonID, pick bool) savingsSeed {
	h.t.Helper()
	ctx := context.Background()
	var conn int64
	if err := h.DB.QueryRow(ctx, `insert into simplefin_connections (person_id, access_url_enc, sync_minute)
		values ($1, '\x00', 5) returning id`, int64(p)).Scan(&conn); err != nil {
		h.t.Fatal(err)
	}
	var s savingsSeed
	if err := h.DB.QueryRow(ctx, `insert into accounts (owner_id, connection_id, simplefin_id, bank_name, name, kind,
		kind_confirmed, created_at) values ($1, $2, 'hys', 'Test Bank', 'High-Yield Savings', 'savings', true,
		'2026-09-01T00:00:00Z') returning id`, int64(p), conn).Scan(&s.acct); err != nil {
		h.t.Fatal(err)
	}
	h.exec(`insert into account_balances (account_id, day, balance_cents)
		select $1, d, 2000000 from generate_series('2026-09-30'::date, '2026-11-14'::date, interval '1 day') d`, s.acct)
	tx := func(on string, cents money.Cents, desc string) int64 {
		var id int64
		if err := h.DB.QueryRow(ctx, `insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source)
			values ($1, 'sf' || nextval('transactions_id_seq'), $2::date, $3, $4, 'synced') returning id`,
			s.acct, on, int64(cents), desc).Scan(&id); err != nil {
			h.t.Fatal(err)
		}
		return id
	}
	s.sep = tx("2026-09-30", 6100, "INTEREST PAID 09/30")
	s.oct = tx("2026-10-30", 6210, "INTEREST PAID 10/30")
	s.transfer = tx("2026-10-05", 50000, "Transfer from checking")
	if err := h.Accounts.SetSavingsRate(ctx, p, s.acct, day("2026-09-01"), 410); err != nil {
		h.t.Fatal(err)
	}
	if pick {
		if err := h.Accounts.SetInterestPick(ctx, p, s.acct, s.oct); err != nil {
			h.t.Fatal(err)
		}
	}
	return s
}

type savingsToolOut struct {
	AccountID int64 `json:"account_id"`
	Manual    bool  `json:"manual"`
	Rates     []struct {
		FromOn string `json:"from_on"`
		Rate   string `json:"rate"`
	} `json:"rates"`
	Rate     string `json:"rate"`
	RateFrom string `json:"rate_from"`
	Pick     *struct {
		Description   string `json:"description"`
		TransactionID *int64 `json:"transaction_id"`
		Latest        *struct {
			TransactionID int64  `json:"transaction_id"`
			On            string `json:"on"`
			Amount        string `json:"amount"`
		} `json:"latest"`
	} `json:"pick"`
	Year   int `json:"year"`
	Months []struct {
		Month   string `json:"month"`
		Amount  string `json:"amount"`
		Pending bool   `json:"pending"`
		Future  bool   `json:"future"`
	} `json:"months"`
	YearTotal string `json:"year_total"`
	Years     []int  `json:"years"`
	Check     struct {
		Ran             bool   `json:"ran"`
		Estimated       bool   `json:"estimated"`
		Reason          string `json:"reason"`
		TransactionID   int64  `json:"transaction_id"`
		InterestOn      string `json:"interest_on"`
		PeriodFrom      string `json:"period_from"`
		RateFrom        string `json:"rate_from"`
		Days            int    `json:"days"`
		MissingDays     int    `json:"missing_days"`
		Interest        string `json:"interest"`
		BalanceDays     string `json:"balance_days"`
		ImpliedRate     string `json:"implied_rate"`
		TypedRate       string `json:"typed_rate"`
		Differs         bool   `json:"differs"`
		ChangedInPeriod bool   `json:"changed_in_period"`
	} `json:"check"`
}

func TestGetSavingsTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	jordan := h.person(oidctest.Jordan, true, false)
	h.person(oidctest.Riley, true, false)
	s := h.savings(jordan, true)
	if err := h.Accounts.SetSavingsRate(ctx, jordan, s.acct, day("2026-12-01"), 400); err != nil {
		t.Fatal(err)
	}
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	var out savingsToolOut
	decode(t, callTool(t, cs, "get_savings", map[string]any{"account_id": s.acct}), &out)
	if out.AccountID != s.acct || out.Manual || out.Year != 2026 || out.YearTotal != "123.10" || len(out.Years) != 1 ||
		out.Years[0] != 2026 || out.Rate != "4.10" || out.RateFrom != "2026-09-01" {
		t.Fatalf("savings = %+v", out)
	}
	// Rates are newest first, as percent strings; a future row is listed.
	if len(out.Rates) != 2 || out.Rates[0].FromOn != "2026-12-01" || out.Rates[0].Rate != "4.00" ||
		out.Rates[1].FromOn != "2026-09-01" || out.Rates[1].Rate != "4.10" {
		t.Fatalf("rates = %+v", out.Rates)
	}
	if p := out.Pick; p == nil || p.Description != "INTEREST PAID 10/30" || p.TransactionID == nil || *p.TransactionID != s.oct ||
		p.Latest == nil || p.Latest.TransactionID != s.oct || p.Latest.On != "2026-10-30" || p.Latest.Amount != "62.10" {
		t.Fatalf("pick = %+v", out.Pick)
	}
	if len(out.Months) != 12 || out.Months[0].Month != "2026-01" || out.Months[0].Amount != "0.00" ||
		out.Months[8].Amount != "61.00" || out.Months[9].Month != "2026-10" || out.Months[9].Amount != "62.10" ||
		!out.Months[10].Pending || out.Months[10].Future || !out.Months[11].Future || out.Months[9].Pending {
		t.Fatalf("months = %+v", out.Months)
	}
	c := out.Check
	if !c.Ran || !c.Estimated || c.Reason != "" || c.TransactionID != s.oct || c.InterestOn != "2026-10-30" ||
		c.PeriodFrom != "2026-09-30" || c.RateFrom != "2026-10-01" || c.Days != 30 || c.MissingDays != 0 ||
		c.Interest != "62.10" || c.BalanceDays != "600000.00" || c.ImpliedRate != "3.85" || c.TypedRate != "4.10" ||
		!c.Differs || c.ChangedInPeriod {
		t.Fatalf("check = %+v", c)
	}

	// list_transactions tags the interest payments.
	var txs struct {
		Transactions []struct {
			ID       int64 `json:"id"`
			Interest bool  `json:"interest"`
		} `json:"transactions"`
	}
	decode(t, callTool(t, cs, "list_transactions", map[string]any{"account_id": s.acct}), &txs)
	for _, x := range txs.Transactions {
		if want := x.ID == s.sep || x.ID == s.oct; x.Interest != want {
			t.Errorf("transaction %d: interest %v, want %v", x.ID, x.Interest, want)
		}
	}
	if len(txs.Transactions) != 3 {
		t.Fatalf("transactions = %+v", txs.Transactions)
	}

	// The check says why it did not run.
	if err := h.Accounts.RemoveSavingsRate(ctx, jordan, s.acct, day("2026-09-01")); err != nil {
		t.Fatal(err)
	}
	decode(t, callTool(t, cs, "get_savings", map[string]any{"account_id": s.acct, "year": 2025}), &out)
	if out.Check.Ran || out.Check.Estimated || out.Check.Reason != "no-rate" || out.Year != 2025 || out.YearTotal != "0.00" ||
		out.Months[10].Pending || out.Months[11].Future || out.Rate != "" {
		t.Fatalf("2025 without a rate = %+v", out)
	}

	wantError(t, callTool(t, cs, "get_savings", map[string]any{"account_id": s.acct, "year": 1999}),
		"year: Pick a year from 2000 to 2026.")
	wantError(t, callTool(t, cs, "get_savings", map[string]any{"account_id": h.card(jordan)}),
		"Only a savings account has savings details.")
	wantError(t, callTool(t, h.connect(h.token(oidctest.Riley, "read:splits", "read:accounts")), "get_savings",
		map[string]any{"account_id": s.acct}), notFound)
}

func TestSaveSavingsSetsRate(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	s := h.savings(jordan, false)
	h.share(jordan, s.acct, casey, accounts.RightsView)
	cs := h.writer(oidctest.Jordan)

	var out saveSavingsOut
	decode(t, callTool(t, cs, "save_savings", map[string]any{"action": "set_rate", "account_id": s.acct,
		"from_on": "2026-11-01", "rate": "3.85"}), &out)
	rates, err := h.Accounts.SavingsRates(ctx, jordan, s.acct)
	if err != nil || out.Action != "set_rate" || !out.Done || len(rates) != 2 || !rates[0].FromOn.Equal(day("2026-11-01")) || rates[0].RateBP != 385 {
		t.Fatalf("set = %+v %+v %v", out, rates, err)
	}
	decode(t, callTool(t, cs, "save_savings", map[string]any{"action": "remove_rate", "account_id": s.acct,
		"from_on": "2026-09-01"}), &out)
	rates, err = h.Accounts.SavingsRates(ctx, jordan, s.acct)
	if err != nil || !out.Done || len(rates) != 1 || rates[0].RateBP != 385 {
		t.Fatalf("removed = %+v %+v %v", out, rates, err)
	}
	// A rate set through MCP is recorded with the AI mark.
	h.wantAI("account_history", accounts.ActionRateSet, accounts.ActionRateRemoved)

	wantError(t, callTool(t, cs, "save_savings", map[string]any{"action": "set_rate", "account_id": s.acct,
		"from_on": "2026-11-01", "rate": "100.01"}), "rate: Write the rate as a percent, like 12.99, from 0 to 100.")
	wantErrorPrefix(t, callTool(t, cs, "save_savings", map[string]any{"action": "set_rate", "account_id": s.acct,
		"from_on": "2026-11-01", "rate": "lots"}), "rate: ")
	wantError(t, callTool(t, cs, "save_savings", map[string]any{"action": "set_rate", "account_id": s.acct,
		"rate": "4"}), "from_on: Enter the date the rate took effect.")
	wantError(t, callTool(t, cs, "save_savings", map[string]any{"action": "set_rate", "account_id": h.card(jordan),
		"from_on": "2026-11-01", "rate": "4"}), "from_on: Only a savings account has a rate.")
	wantError(t, callTool(t, cs, "save_savings", map[string]any{"action": "remove_rate", "account_id": s.acct,
		"from_on": "2025-01-01"}), notFound)
	wantError(t, callTool(t, h.writer(oidctest.Casey), "save_savings", map[string]any{"action": "set_rate",
		"account_id": s.acct, "from_on": "2026-11-01", "rate": "4"}), noRights)

	// Without Allow changes the tool is refused and nothing changes.
	h.setAI(jordan, true, false)
	res := callTool(t, h.writer(oidctest.Jordan), "save_savings", map[string]any{"action": "set_rate", "account_id": s.acct,
		"from_on": "2026-12-01", "rate": "4"})
	if !res.IsError {
		t.Fatalf("without Allow changes: %+v", res.Content)
	}
	if rates, err := h.Accounts.SavingsRates(ctx, jordan, s.acct); err != nil || len(rates) != 1 {
		t.Fatalf("rates after a refusal = %+v %v", rates, err)
	}
}

func TestSaveSavingsMarksInterest(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	s := h.savings(jordan, false)
	h.share(jordan, s.acct, casey, accounts.RightsView)
	cs := h.writer(oidctest.Jordan)
	total := func() money.Cents {
		t.Helper()
		v, err := h.Accounts.SavingsFor(ctx, jordan, s.acct, 0)
		if err != nil {
			t.Fatal(err)
		}
		return v.YearTotal
	}

	var out saveSavingsOut
	decode(t, callTool(t, cs, "save_savings", map[string]any{"action": "set_interest_pick", "account_id": s.acct,
		"transaction_id": s.oct}), &out)
	if !out.Done || total() != 12310 {
		t.Fatalf("picked: %+v, total %d", out, total())
	}
	decode(t, callTool(t, cs, "save_savings", map[string]any{"action": "mark_interest", "transaction_id": s.transfer,
		"interest": true}), &out)
	if !out.Done || total() != 62310 {
		t.Fatalf("marked: %+v, total %d", out, total())
	}
	decode(t, callTool(t, cs, "save_savings", map[string]any{"action": "mark_interest", "transaction_id": s.sep,
		"interest": false}), &out)
	if total() != 56210 {
		t.Fatalf("not interest: total %d", total())
	}
	decode(t, callTool(t, cs, "save_savings", map[string]any{"action": "clear_interest_mark", "transaction_id": s.sep}), &out)
	decode(t, callTool(t, cs, "save_savings", map[string]any{"action": "clear_interest_mark", "transaction_id": s.transfer}), &out)
	if total() != 12310 {
		t.Fatalf("cleared marks: total %d", total())
	}
	decode(t, callTool(t, cs, "save_savings", map[string]any{"action": "dismiss_rate_warning", "account_id": s.acct,
		"transaction_id": s.oct}), &out)
	if a, err := h.Accounts.NeedsAttention(ctx, jordan); err != nil || len(a.Items) != 0 {
		t.Fatalf("after dismissing = %+v %v", a, err)
	}
	decode(t, callTool(t, cs, "save_savings", map[string]any{"action": "clear_interest_pick", "account_id": s.acct}), &out)
	if !out.Done || total() != 0 {
		t.Fatalf("pick cleared: %+v, total %d", out, total())
	}
	h.wantAI("account_history", accounts.ActionInterestPicked, accounts.ActionInterestMarked,
		accounts.ActionInterestUnmarked, accounts.ActionInterestCleared)

	wantError(t, callTool(t, cs, "save_savings", map[string]any{"action": "mark_interest", "transaction_id": s.transfer}),
		"interest: Choose true or false.")
	wantError(t, callTool(t, cs, "save_savings", map[string]any{"action": "clear_interest_pick", "account_id": s.acct}), notFound)
	wantError(t, callTool(t, cs, "save_savings", map[string]any{"action": "set_interest_pick", "account_id": s.acct,
		"transaction_id": h.entry(jordan, h.manual(jordan, "Cash", accounts.KindChecking, 0), "2026-11-01", 100, "Gift")}),
		"transaction_id: Pick a transaction on this account.")
	wantError(t, callTool(t, h.writer(oidctest.Casey), "save_savings", map[string]any{"action": "mark_interest",
		"transaction_id": s.transfer, "interest": true}), noRights)
	wantEnum(t, callTool(t, cs, "save_savings", map[string]any{"action": "move_money", "account_id": s.acct}), "action", "move_money")
}

func TestListAttentionRate(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, false)
	s := h.savings(jordan, true)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	var o overviewOut
	decode(t, callTool(t, cs, "overview", nil), &o)
	if len(o.NeedsAttention) != 1 {
		t.Fatalf("needs attention = %+v", o.NeedsAttention)
	}
	a := o.NeedsAttention[0]
	if a.Kind != "rate" || a.AccountID == nil || *a.AccountID != s.acct || a.AccountName != "High-Yield Savings" ||
		a.TransactionID == nil || *a.TransactionID != s.oct || a.InterestOn != "2026-10-30" || a.RateFrom != "2026-10-01" ||
		a.ImpliedRate != "3.85" || a.TypedRate != "4.10" || !a.CanEdit || !a.Estimated {
		t.Fatalf("rate item = %+v", a)
	}
}

func TestGetLoanSavingsChoices(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, false)
	s := h.savings(jordan, false)
	loan := h.carLoan(jordan)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	var out struct {
		Loan *struct {
			SavingsChoices []struct {
				AccountID int64  `json:"account_id"`
				Name      string `json:"name"`
				Balance   string `json:"balance"`
				Rate      string `json:"rate"`
			} `json:"savings_choices"`
		} `json:"loan"`
	}
	decode(t, callTool(t, cs, "get_loan", map[string]any{"account_id": loan}), &out)
	if out.Loan == nil || len(out.Loan.SavingsChoices) != 1 {
		t.Fatalf("loan = %+v", out.Loan)
	}
	if c := out.Loan.SavingsChoices[0]; c.AccountID != s.acct || c.Name != "High-Yield Savings" || c.Balance != "20000.00" || c.Rate != "4.10" {
		t.Fatalf("choice = %+v", c)
	}
}

// rug adds p's promotion account: $300.00 left, ended on 2026-11-01, so
// its payoff is $300.00 on that date.
func (h *harness) rug(p money.PersonID) int64 {
	h.t.Helper()
	id := h.manual(p, "Rug", accounts.KindPromotion, -30000)
	if err := h.Accounts.SetDetails(context.Background(), p, id, accounts.Details{DueDay: 1, PaymentCents: ptr(money.Cents(5000)),
		PromoEndOn: ptr(day("2026-11-01")), PostPromoRateBP: ptr(money.RateBP(2499)), PurchaseOn: ptr(day("2025-11-01")),
		PurchaseCents: ptr(money.Cents(60000))}); err != nil {
		h.t.Fatal(err)
	}
	return id
}

type coverageToolOut struct {
	Coverage *coverageOut `json:"coverage"`
}

func TestGetSavingsCoverage(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, false)
	riley := h.person(oidctest.Riley, true, false)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	var out coverageToolOut
	decode(t, callTool(t, cs, "get_savings", map[string]any{"coverage": true}), &out)
	if out.Coverage == nil || out.Coverage.Accounts == nil || len(out.Coverage.Accounts) != 0 || out.Coverage.Pick == nil {
		t.Fatalf("without savings = %+v", out.Coverage)
	}

	rug := h.rug(jordan)
	rainy := h.manual(jordan, "Rainy day", accounts.KindSavings, 20000)
	out = coverageToolOut{}
	decode(t, callTool(t, cs, "get_savings", map[string]any{"coverage": true}), &out)
	// Only coverage comes back: no account fields that read as data.
	var only map[string]any
	decode(t, callTool(t, cs, "get_savings", map[string]any{"coverage": true}), &only)
	for _, k := range []string{"account_id", "manual", "rate", "rate_from", "rates", "pick", "year", "months", "year_total", "years", "check"} {
		if v, ok := only[k]; ok {
			t.Errorf("coverage only: %s = %v, want it left out", k, v)
		}
	}
	c := out.Coverage
	if c == nil || len(c.Accounts) != 1 || len(c.Accounts[0].Payoffs) != 1 || len(c.Pick) != 0 {
		t.Fatalf("coverage = %+v", c)
	}
	a := c.Accounts[0]
	if a.AccountID != rainy || a.Name != "Rainy day" || a.Balance != "200.00" || a.Predicted || a.Deposit != "" || a.Short != "100.00" ||
		a.ShortCount != 1 || a.ShortPredicted {
		t.Fatalf("account = %+v", a)
	}
	want := coveragePayoffOut{Key: fmt.Sprintf("a%d", rug), AccountID: rug, AccountName: "Rug", Name: "Rug", On: "2026-11-01", Amount: "300.00",
		Left: "0.00", Short: "100.00"}
	p := a.Payoffs[0]
	if p.PayoffAccountID == nil || *p.PayoffAccountID != rainy {
		t.Fatalf("payoff = %+v, want %d as its payoff account", p, rainy)
	}
	if p.PayoffAccountID = nil; p != want {
		t.Fatalf("payoff = %+v, want %+v", p, want)
	}

	// Riley sees nothing, and with the savings account shared a payoff without a name.
	rs := h.connect(h.token(oidctest.Riley, "read:splits", "read:accounts"))
	out = coverageToolOut{}
	decode(t, callTool(t, rs, "get_savings", map[string]any{"coverage": true}), &out)
	if out.Coverage == nil || len(out.Coverage.Accounts) != 0 {
		t.Fatalf("riley = %+v", out.Coverage)
	}
	if err := h.Accounts.Share(t.Context(), jordan, rainy, riley, accounts.RightsView); err != nil {
		t.Fatal(err)
	}
	out = coverageToolOut{}
	decode(t, callTool(t, rs, "get_savings", map[string]any{"coverage": true}), &out)
	p = out.Coverage.Accounts[0].Payoffs[0]
	p.PayoffAccountID = nil
	if want := (coveragePayoffOut{Anonymous: true, On: "2026-11-01", Amount: "300.00", Left: "0.00", Short: "100.00"}); p != want {
		t.Fatalf("riley's payoff = %+v, want %+v", p, want)
	}

	// Without coverage, an account is needed and no coverage comes back.
	s := h.savings(jordan, true)
	var raw map[string]any
	decode(t, callTool(t, cs, "get_savings", map[string]any{"account_id": s.acct}), &raw)
	if _, ok := raw["coverage"]; ok {
		t.Fatalf("coverage came back unasked: %v", raw["coverage"])
	}
}

func TestSaveSavingsDismissesShortfall(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	h.rug(jordan)
	// The warning of the lamp does not show yet. That of the rug does, so the shortfall leaves
	// the rug out.
	lamp := h.manual(jordan, "Lamp", accounts.KindPromotion, -7000)
	if err := h.Accounts.SetDetails(t.Context(), jordan, lamp, accounts.Details{DueDay: 1, PaymentCents: ptr(money.Cents(0)),
		PromoEndOn: ptr(day("2026-12-31")), PostPromoRateBP: ptr(money.RateBP(2499))}); err != nil {
		t.Fatal(err)
	}
	cs := h.writer(oidctest.Jordan)

	wantError(t, callTool(t, cs, "save_savings", map[string]any{"action": "dismiss_shortfall_warning"}), "No shortfall warning shows.")

	rainy := h.manual(jordan, "Rainy day", accounts.KindSavings, 20000)
	var o overviewOut
	decode(t, callTool(t, cs, "overview", nil), &o)
	var short, promo *attentionOut
	for i, a := range o.NeedsAttention {
		switch a.Kind {
		case "shortfall":
			short = &o.NeedsAttention[i]
		case "promotion":
			promo = &o.NeedsAttention[i]
		}
	}
	if short == nil || short.PromotionName != "Lamp" || short.Amount != "70.00" || short.PayoffOn != "2026-12-31" || short.Predicted ||
		short.TotalShort != "70.00" || short.ShortCount != 1 || short.AccountName != "Lamp" || short.TotalShortPredicted ||
		short.SavingsAccountID == nil || *short.SavingsAccountID != rainy || short.SavingsAccountName != "Rainy day" {
		t.Fatalf("shortfall = %+v", short)
	}
	if promo == nil || !promo.SavingsChecked || promo.SavingsShort != "100.00" || promo.SavingsAccountName != "Rainy day" {
		t.Fatalf("promotion = %+v", promo)
	}

	var out saveSavingsOutBody
	decode(t, callTool(t, cs, "save_savings", map[string]any{"action": "dismiss_shortfall_warning"}), &out)
	if out.Action != "dismiss_shortfall_warning" || !out.Done {
		t.Fatalf("dismissed = %+v", out)
	}
	decode(t, callTool(t, cs, "overview", nil), &o)
	for _, a := range o.NeedsAttention {
		if a.Kind == "shortfall" {
			t.Fatalf("still warns: %+v", a)
		}
	}
}

type saveSavingsOutBody struct {
	Action string `json:"action"`
	Done   bool   `json:"done"`
}

func TestGetAccountEarlierBalance(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, false)
	s := h.savings(jordan, false)
	var out struct {
		Account struct {
			Earlier   string `json:"earlier_balance"`
			EarlierOn string `json:"earlier_on"`
		} `json:"account"`
	}
	decode(t, callTool(t, h.connect(h.token(oidctest.Jordan, "read:accounts")), "get_account", map[string]any{"account_id": s.acct}), &out)
	if out.Account.Earlier != "19376.90" || out.Account.EarlierOn != "2026-09-30" {
		t.Fatalf("account = %+v", out.Account)
	}
}
