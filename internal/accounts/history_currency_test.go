package accounts_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
)

// amountIn reads the amount key of a history record and its currency, as
// "6500 USD", or "6500 ?" for a record that does not say.
func amountIn(t *testing.T, raw json.RawMessage, key string) string {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("record %s: %v", raw, err)
	}
	currency, ok := m["currency"]
	if !ok {
		currency = "?"
	}
	return fmt.Sprint(m[key], " ", currency)
}

func (f *linkFixture) change(list []accounts.HistoryEntry, action string) accounts.HistoryEntry {
	f.t.Helper()
	i := slices.IndexFunc(list, func(e accounts.HistoryEntry) bool { return e.Action == action })
	if i < 0 {
		f.t.Fatalf("no %s in %+v", action, list)
	}
	return list[i]
}

// TestSplitAndEndNameTheCurrency: a split counts in dollars, and the bill's own currency
// is back once it ends.
func TestSplitAndEndNameTheCurrency(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, phone("2026-11-20"))
	f.split(f.jordan, b.ID, f.halves("2026-11-20"))
	f.exec(`update bills set paid_from_account_id = $2 where id = $1`, b.ID, f.inEuros())
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, b.ID))
	e := f.billHistory(f.jordan, b.ID)[0]
	v, _ := f.readBill(f.jordan, b.ID)
	if before, after := amountIn(t, e.Before, "expectedCents"), amountIn(t, e.After, "expectedCents"); before != "6500 USD" || after != "6500 "+v.Currency {
		t.Errorf("ended from %s to %s, the bill is in %s", before, after, v.Currency)
	}
}

func plainFeed(p accounts.FeedPage, src accounts.FeedSource) []accounts.HistoryEntry {
	var out []accounts.HistoryEntry
	for _, e := range p.Entries {
		if e.Source == src {
			out = append(out, e.HistoryEntry)
		}
	}
	return out
}

// TestBillHistoryKeepsEachCurrency: a bill that moves from dollars to euros keeps each
// amount in history in the currency it was in, in its own history and in everyone's.
func TestBillHistoryKeepsEachCurrency(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday))
	in := f.paidFrom(phone("2026-11-20"), f.inEuros())
	in.Expected = 6000
	f.must(f.update(f.jordan, b.ID, in))
	for place, list := range map[string][]accounts.HistoryEntry{"bill": f.billHistory(f.jordan, b.ID), "feed": plainFeed(f.feed(f.jordan), accounts.FeedBill)} {
		if got := amountIn(t, f.change(list, "bill.added").After, "expectedCents"); got != "6500 USD" {
			t.Errorf("%s: added = %s", place, got)
		}
		e := f.change(list, "bill.changed")
		if before, after := amountIn(t, e.Before, "expectedCents"), amountIn(t, e.After, "expectedCents"); before != "6500 USD" || after != "6000 EUR" {
			t.Errorf("%s: changed from %s to %s", place, before, after)
		}
	}

	// Without an account the bill stays in euros.
	in.PaidFrom, in.Expected = nil, 6100
	f.must(f.update(f.jordan, b.ID, in))
	if got := amountIn(t, f.billHistory(f.jordan, b.ID)[0].After, "expectedCents"); got != "6100 EUR" {
		t.Errorf("without an account = %s", got)
	}

	// The same number in another currency is a change too.
	in.PaidFrom = &f.everyday
	f.must(f.update(f.jordan, b.ID, in))
	e := f.billHistory(f.jordan, b.ID)[0]
	if before, after := amountIn(t, e.Before, "expectedCents"), amountIn(t, e.After, "expectedCents"); before != "6100 EUR" || after != "6100 USD" {
		t.Errorf("back in dollars: from %s to %s", before, after)
	}
}

// TestLinkHistoryNamesTheTransactionsCurrency: a payment in euros to a loan in dollars
// is in euros in the history of both accounts, also once it is unlinked.
func TestLinkHistoryNamesTheTransactionsCurrency(t *testing.T) {
	f := newLinkFixture(t)
	euros := f.inEuros()
	loan := f.loan(f.jordan, "Car loan", 20, 5000)
	tx := f.tx(euros, "2026-11-12", -5000, "LENDER")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan))
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
	for place, list := range map[string][]accounts.HistoryEntry{"loan": f.history(loan), "euros": f.history(euros), "feed": plainFeed(f.feed(f.jordan), accounts.FeedAccount)} {
		if got := amountIn(t, f.change(list, accounts.ActionLink).After, "amountCents"); got != "-5000 EUR" {
			t.Errorf("%s: linked = %s", place, got)
		}
		if got := amountIn(t, f.change(list, accounts.ActionUnlink).Before, "amountCents"); got != "-5000 EUR" {
			t.Errorf("%s: unlinked = %s", place, got)
		}
	}
}

// TestEveryAmountInHistoryHasACurrency makes a change of each kind that records an amount
// and reads what is stored, on accounts in euros.
func TestEveryAmountInHistoryHasACurrency(t *testing.T) {
	f := newLinkFixture(t)
	euros := func(kind, name string) int64 {
		id := f.manualOf(f.jordan, kind, name, -100000, "2026-11-01")
		f.exec(`update accounts set currency = 'EUR' where id = $1`, id)
		return id
	}
	loan, card, cash := euros(accounts.KindLoan, "Loan"), euros(accounts.KindCard, "Card"), euros(accounts.KindChecking, "Cash")
	mortgage := "mortgage"
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, accounts.Details{DueDay: 20, RateBP: 600, PaymentCents: ptr(money.Cents(5000)), TermMonths: ptr(60), LoanType: &mortgage}))
	f.check(f.svc.SetEscrow(f.ctx, f.jordan, loan, day("2026-11-01"), 1000))
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 20, RateBP: 600, MinPaymentCents: ptr(money.Cents(2500))}))
	f.must(f.svc.AddPromotion(f.ctx, f.jordan, card, accounts.PromotionInput{Name: "Laptop", PurchaseOn: day("2026-11-02"), EndOn: day("2027-11-02"),
		PaymentCents: 5000, PostPromoRateBP: 2000, Balance: 40000, PurchaseCents: 50000}))
	f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day("2026-11-20"), cents(3000)))
	f.check(f.svc.Confirm(f.ctx, f.jordan, cash, nil, day("2026-11-10"), 7000))
	f.must(f.svc.AddEntry(f.ctx, f.jordan, cash, accounts.EntryInput{PostedOn: day("2026-11-11"), Amount: -900, Description: "Tram"}))
	loanKind := accounts.KindLoan
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, card, accounts.AccountUpdate{Kind: &loanKind}))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, cents(50000), nil))
	f.must(f.svc.AddPaySource(f.ctx, f.jordan, f.everyday, accounts.PaySourceInput{Name: "Salary", Amount: 200000, Schedule: "monthly", Day1: 1, StartOn: day("2026-12-01")}))
	f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), cash))
	f.bill(f.jordan, "2026-11-10", 10000)
	f.settleMonth(2026, 11)

	for table, want := range map[string]string{
		"account_history": "EUR", "budget_history": "USD", "history": "USD",
	} {
		rows, err := f.db.Query(f.ctx, `select id, r::text from `+table+` h, lateral (values (h.before), (h.after)) v (r)
			where r::text ~ '[cC]ents": *-?[0-9]' and r->>'currency' is distinct from $1
			  and not r ? 'startingBalanceCents'`, want)
		f.check(err)
		for rows.Next() {
			var id int64
			var r string
			f.check(rows.Scan(&id, &r))
			t.Errorf("%s %d: %s, want %s", table, id, r, want)
		}
		f.check(rows.Err())
		if n := f.scalar(`select count(*) from ` + table + ` where coalesce(after, before)->>'currency' = '` + want + `'`); n == 0 {
			t.Errorf("%s: no record in %s", table, want)
		}
	}
	if n := f.scalar(`select count(*) from bill_history where after->>'name' = 'Phone' and after->>'currency' = 'EUR'`); n != 1 {
		t.Errorf("bill_history: %d records in euros", n)
	}
	if n := f.scalar(`select count(*) from account_history where after ? 'startingBalanceCents' and after->>'currency' is distinct from 'USD'`); n != 0 {
		t.Errorf("%d starting balances with no currency", n)
	}
	if n := f.scalar(`select count(*) from account_history where after ? 'displayName' and after ? 'currency'`); n != 0 {
		t.Errorf("%d records without an amount have a currency", n)
	}
}

// TestOldHistoryDoesNotGuessACurrency: a record that names no currency for its amounts
// gets none, but groups and panels count in US dollars only.
func TestOldHistoryDoesNotGuessACurrency(t *testing.T) {
	f := newLinkFixture(t)
	euros := f.inEuros()
	b := f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Phone", Expected: 6500, FirstOn: day("2026-11-20"), Repeat: bills.Monthly}, euros))
	f.must(f.svc.AddExpected(f.ctx, f.jordan, euros, accounts.EntryInput{PostedOn: day("2026-11-21"), Amount: 900, Description: "Refund"}))
	f.bill(f.jordan, "2026-11-10", 10000)
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, cents(50000), nil))
	for _, table := range []string{"account_history", "bill_history", "history", "budget_history"} {
		f.exec(`update ` + table + ` set before = before - 'currency', after = after - 'currency'`)
	}
	p := f.feed(f.jordan)
	want := func(what string, raw json.RawMessage, key, want string) {
		t.Helper()
		if got := amountIn(t, raw, key); got != want {
			t.Errorf("%s = %s, want %s", what, got, want)
		}
	}
	want("bill", f.change(f.billHistory(f.jordan, b.ID), "bill.added").After, "expectedCents", "6500 ?")
	want("bill in the feed", f.change(plainFeed(p, accounts.FeedBill), "bill.added").After, "expectedCents", "6500 ?")
	want("account", f.change(f.history(euros), accounts.ActionEntryAdded).After, "amountCents", "900 ?")
	want("account in the feed", f.change(plainFeed(p, accounts.FeedAccount), accounts.ActionEntryAdded).After, "amountCents", "900 ?")
	want("panel", f.change(f.budgetHistory(f.jordan, f.jordan), accounts.ActionBudgetAmount).After, "amountCents", "50000 USD")
	want("panel in the feed", f.change(plainFeed(p, accounts.FeedBudget), accounts.ActionBudgetAmount).After, "amountCents", "50000 USD")
	want("group in the feed", f.change(plainFeed(p, accounts.FeedGroup), "bill.paid").After, "actualCents", "10000 USD")
	g, err := f.svc.GroupHistory(f.ctx, f.jordan, f.group, 0, 50)
	f.check(err)
	for _, e := range g.Entries {
		if e.Kind == "bill.paid" {
			want("group", e.After, "actualCents", "10000 USD")
		}
	}
}
