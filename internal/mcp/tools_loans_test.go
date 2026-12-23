package mcp

import (
	"context"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/oidctest"
)

// carLoan adds p's manual car loan owing $1,000.00 at 12%, $150.00 due on
// the 10th, of which $50.00 is escrow from 2026-01-01.
func (h *harness) carLoan(p money.PersonID) int64 {
	h.t.Helper()
	ctx := context.Background()
	id := h.manual(p, "Car loan", accounts.KindLoan, -100000)
	if err := h.Accounts.SetDetails(ctx, p, id, accounts.Details{DueDay: 10, RateBP: 1200, PaymentCents: ptr(money.Cents(15000)),
		TermMonths: ptr(360)}); err != nil {
		h.t.Fatal(err)
	}
	if err := h.Accounts.SetEscrow(ctx, p, id, day("2026-01-01"), 5000); err != nil {
		h.t.Fatal(err)
	}
	return id
}

type loanToolOut struct {
	Loan *struct {
		Balance          string `json:"balance"`
		BalancePredicted bool   `json:"balance_predicted"`
		Rate             string `json:"rate"`
		Payment          string `json:"payment"`
		Escrow           string `json:"escrow"`
		Payments         []struct {
			On        string `json:"on"`
			Paid      string `json:"paid"`
			Principal string `json:"principal"`
			Interest  string `json:"interest"`
			Escrow    string `json:"escrow"`
			Extra     string `json:"extra"`
			Estimated bool   `json:"estimated"`
			Future    bool   `json:"future"`
		} `json:"payments"`
		InterestPaid   string `json:"interest_paid"`
		InterestToCome string `json:"interest_to_come"`
		PaidCount      int    `json:"paid_count"`
		EstimatedCount int    `json:"estimated_count"`
		EndOn          string `json:"end_on"`
		EndOnEstimated bool   `json:"end_on_estimated"`
		EscrowEntries  []struct {
			FromOn string `json:"from_on"`
			Amount string `json:"amount"`
		} `json:"escrow_entries"`
		StatedEndOn string `json:"stated_end_on"`
		StartKnown  bool   `json:"start_known"`
		NeverPaid   bool   `json:"never_paid"`
		Comparison  *struct {
			BaseMonths    int    `json:"base_months"`
			FastMonths    int    `json:"fast_months"`
			InterestSaved string `json:"interest_saved"`
			Earned        string `json:"interest_earned"`
			FastSavings   string `json:"fast_savings"`
			SaveSavings   string `json:"save_savings"`
			SaveOwed      string `json:"save_owed"`
		} `json:"comparison"`
	} `json:"loan"`
	LoanUnavailable string `json:"loan_unavailable"`
	PromotionPlans  []struct {
		Name string `json:"name"`
	} `json:"promotion_plans"`
}

func TestGetLoanTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	jordan := h.person(oidctest.Jordan, true, false)
	loan := h.carLoan(jordan)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	want, err := h.Accounts.LoanFor(ctx, jordan, loan, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out loanToolOut
	decode(t, callTool(t, cs, "get_loan", map[string]any{"account_id": loan}), &out)
	l := out.Loan
	if l == nil || out.PromotionPlans == nil || len(out.PromotionPlans) != 0 {
		t.Fatalf("out = %+v", out)
	}
	if l.Balance != money.FormatDollars(want.Balance) || l.BalancePredicted != want.BalancePredicted || l.Rate != "12.00" ||
		l.Payment != "150.00" || l.Escrow != "50.00" || l.StartKnown || l.NeverPaid || l.Comparison != nil ||
		l.InterestToCome != money.FormatDollars(want.InterestToCome) || l.EndOn != want.EndOn.Format(dateOnly) ||
		l.PaidCount != want.PaidCount || l.EstimatedCount != want.EstimatedCount || l.StatedEndOn != "" || !l.EndOnEstimated ||
		len(l.EscrowEntries) != 1 || l.EscrowEntries[0].FromOn != "2026-01-01" || l.EscrowEntries[0].Amount != "50.00" || out.LoanUnavailable != "" {
		t.Fatalf("loan = %+v, want %+v", l, want)
	}
	if len(l.Payments) != len(want.Payments) {
		t.Fatalf("payments = %d, want %d", len(l.Payments), len(want.Payments))
	}
	for i, w := range want.Payments {
		p := l.Payments[i]
		if p.On != w.On.Format(dateOnly) || p.Paid != money.FormatDollars(w.Paid) || p.Principal != money.FormatDollars(w.Split.Principal) ||
			p.Interest != money.FormatDollars(w.Split.Interest) || p.Escrow != money.FormatDollars(w.Split.Escrow) ||
			p.Extra != money.FormatDollars(w.Extra) || p.Estimated != w.Estimated || p.Future != w.Future {
			t.Fatalf("payment %d = %+v, want %+v", i, p, w)
		}
	}
	if last := l.Payments[len(l.Payments)-1]; !last.Future || !last.Estimated || last.Escrow != "50.00" {
		t.Fatalf("last payment = %+v, want a future estimate with $50.00 escrow", last)
	}

	extra, rate := money.Cents(5000), money.RateBP(410)
	wantFast, err := h.Accounts.LoanFor(ctx, jordan, loan, &extra, &rate)
	if err != nil {
		t.Fatal(err)
	}
	decode(t, callTool(t, cs, "get_loan", map[string]any{"account_id": loan, "extra": "50", "savings_rate": "4.10"}), &out)
	c, wc := out.Loan.Comparison, wantFast.Comparison
	if c == nil || c.BaseMonths != wc.BaseMonths || c.FastMonths != wc.FastMonths || c.InterestSaved != money.FormatDollars(wc.InterestSaved) ||
		c.Earned != money.FormatDollars(wc.InterestEarned) || c.FastSavings != money.FormatDollars(wc.FastSavings) ||
		c.SaveSavings != money.FormatDollars(wc.SaveSavings) || c.SaveOwed != money.FormatDollars(wc.SaveOwed) ||
		len(out.Loan.Payments) != len(wantFast.Payments) {
		t.Fatalf("comparison = %+v, want %+v", c, wc)
	}
	decode(t, callTool(t, cs, "get_loan", map[string]any{"account_id": loan, "extra": "50"}), &out)
	if out.Loan.Comparison != nil || len(out.Loan.Payments) != len(wantFast.Payments) {
		t.Fatalf("extra alone: comparison %+v, %d payments", out.Loan.Comparison, len(out.Loan.Payments))
	}

	// A 0% loan of $12,000.00 at $10.00 a month runs 1200 months.
	long := h.manual(jordan, "Long loan", accounts.KindLoan, -1200000)
	if err := h.Accounts.SetDetails(ctx, jordan, long, accounts.Details{DueDay: 10, PaymentCents: ptr(money.Cents(1000)),
		TermMonths: ptr(1200)}); err != nil {
		t.Fatal(err)
	}
	wantError(t, callTool(t, cs, "get_loan", map[string]any{"account_id": long, "extra": "0.01", "savings_rate": "100"}),
		"savings_rate: The savings grow too large to count at this rate. Enter a lower rate.")
	wantError(t, callTool(t, cs, "get_loan", map[string]any{"account_id": loan, "extra": "0"}),
		"extra: Enter an amount from $0.01 to $999,999,999.99.")
	wantErrorPrefix(t, callTool(t, cs, "get_loan", map[string]any{"account_id": loan, "extra": "fifty"}), "extra: ")
	wantErrorPrefix(t, callTool(t, cs, "get_loan", map[string]any{"account_id": loan, "savings_rate": "lots"}), "savings_rate: ")

	// Not a loan, or a loan without details: the promotion plans alone.
	sofa := h.sofa(jordan)
	decode(t, callTool(t, cs, "get_loan", map[string]any{"account_id": sofa}), &out)
	if out.Loan != nil || len(out.PromotionPlans) != 1 || out.LoanUnavailable != "Only a loan has a loan summary." {
		t.Fatalf("a promotion account = %+v", out)
	}
	bare := h.manual(jordan, "Bare loan", accounts.KindLoan, -100)
	out = loanToolOut{}
	decode(t, callTool(t, cs, "get_loan", map[string]any{"account_id": bare}), &out)
	if out.Loan != nil || out.PromotionPlans == nil || out.LoanUnavailable != "Enter the loan's details first." {
		t.Fatalf("a loan without details = %+v", out)
	}
}

func TestUpdateAccountSetsEscrow(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	loan := h.carLoan(jordan)
	h.share(jordan, loan, casey, accounts.RightsView)
	card := h.card(jordan)
	cs := h.writer(oidctest.Jordan)
	var out struct {
		EscrowSet     bool `json:"escrow_set"`
		EscrowRemoved bool `json:"escrow_removed"`
		DetailsSet    bool `json:"details_set"`
	}

	decode(t, callTool(t, cs, "update_account", map[string]any{"account_id": loan, "action": "set_escrow",
		"escrow": map[string]any{"from_on": "2027-01-01", "amount": "600.71"}}), &out)
	es, err := h.Accounts.EscrowFor(ctx, jordan, loan)
	if err != nil || !out.EscrowSet || len(es) != 2 || !es[1].FromOn.Equal(day("2027-01-01")) || es[1].Amount != 60071 {
		t.Fatalf("set = %+v %+v %v", out, es, err)
	}
	decode(t, callTool(t, cs, "update_account", map[string]any{"account_id": loan, "action": "remove_escrow",
		"escrow": map[string]any{"from_on": "2026-01-01"}}), &out)
	es, err = h.Accounts.EscrowFor(ctx, jordan, loan)
	if err != nil || !out.EscrowRemoved || len(es) != 1 || !es[0].FromOn.Equal(day("2027-01-01")) {
		t.Fatalf("removed = %+v %+v %v", out, es, err)
	}

	decode(t, callTool(t, cs, "update_account", map[string]any{"account_id": loan, "action": "set_details", "details": map[string]any{
		"due_day": 10, "rate": "12", "payment": "150", "term_months": 360, "original": "1200", "first_payment_on": "2026-09-10"}}), &out)
	d, err := h.Accounts.Details(ctx, jordan, loan)
	if err != nil || !out.DetailsSet || d.OriginalCents == nil || *d.OriginalCents != 120000 || d.FirstPaymentOn == nil ||
		!d.FirstPaymentOn.Equal(day("2026-09-10")) {
		t.Fatalf("details = %+v %v", d, err)
	}
	h.wantAI("account_history", "escrow.set", "escrow.removed", "details.set")

	// A loan's type saves with its details and reads back on the account.
	decode(t, callTool(t, cs, "update_account", map[string]any{"account_id": loan, "action": "set_details", "details": map[string]any{
		"due_day": 10, "rate": "12", "payment": "150", "term_months": 360, "loan_type": "auto"}}), &out)
	var acct struct {
		Account struct {
			LoanType string `json:"loan_type"`
		} `json:"account"`
		Details struct {
			LoanType string `json:"loan_type"`
		} `json:"details"`
	}
	decode(t, callTool(t, cs, "get_account", map[string]any{"account_id": loan}), &acct)
	if acct.Account.LoanType != "auto" || acct.Details.LoanType != "auto" {
		t.Fatalf("get_account loan type = %q, details %q, want auto", acct.Account.LoanType, acct.Details.LoanType)
	}
	// Details saved without loan_type keep the loan's type: an AI changing
	// only the rate does not drop it.
	decode(t, callTool(t, cs, "update_account", map[string]any{"account_id": loan, "action": "set_details", "details": map[string]any{
		"due_day": 10, "rate": "11", "payment": "150", "term_months": 360}}), &out)
	decode(t, callTool(t, cs, "get_account", map[string]any{"account_id": loan}), &acct)
	if acct.Account.LoanType != "auto" {
		t.Fatalf("after details without loan_type, loan type = %q, want auto", acct.Account.LoanType)
	}
	wantError(t, callTool(t, cs, "update_account", map[string]any{"account_id": card, "action": "set_details", "details": map[string]any{
		"due_day": 10, "rate": "12", "min_payment": "35", "loan_type": "auto"}}), "details.loan_type: Only a loan has a type.")

	wantError(t, callTool(t, cs, "update_account", map[string]any{"account_id": card, "action": "set_escrow",
		"escrow": map[string]any{"from_on": "2027-01-01", "amount": "10"}}), "escrow.from_on: Only a loan has escrow.")
	wantError(t, callTool(t, cs, "update_account", map[string]any{"account_id": loan, "action": "set_escrow",
		"escrow": map[string]any{"from_on": "2027-01-01"}}), "escrow.amount: Enter an amount from $0.01 to $999,999,999.99.")
	wantError(t, callTool(t, cs, "update_account", map[string]any{"account_id": loan, "action": "set_escrow"}),
		"escrow: Give the escrow entry.")
	wantError(t, callTool(t, cs, "update_account", map[string]any{"account_id": loan, "action": "remove_escrow",
		"escrow": map[string]any{"from_on": ""}}), "escrow.from_on: Enter the date the amount starts.")
	wantError(t, callTool(t, cs, "update_account", map[string]any{"account_id": loan, "action": "remove_escrow",
		"escrow": map[string]any{"from_on": "2025-01-01"}}), "Not found, or not shared with you.")
	wantError(t, callTool(t, h.writer(oidctest.Casey), "update_account", map[string]any{"account_id": loan, "action": "set_escrow",
		"escrow": map[string]any{"from_on": "2027-01-01", "amount": "10"}}), noRights)
}
