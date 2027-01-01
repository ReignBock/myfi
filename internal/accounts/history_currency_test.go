package accounts_test

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	f := newLinkFixture(t)
	euros := f.inEuros()
	loan := f.loan(f.jordan, "Car loan", 20, 5000)
	tx := f.tx(euros, "2026-11-12", -5000, "LENDER")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, ptr[money.Cents](5400)))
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

// historyKinds has each kind of change that a history table stores, with the source of
// the currency of its amounts, "" for a kind without one:
//
//	account  the account whose history it is, which holds the amount: a balance, a
//	         payment, or a transaction of its own
//	bill     the bill or due date, which has its own
//	dollars  pay sources, panels and groups, which never have another
//
// Of the links, only a payment's stores its amounts. Reading another adds that of its
// transaction, with the currency of the transaction's account.
var historyKinds = map[string]map[string]string{
	"account_history": {
		accounts.ActionCreated: "account", accounts.ActionKind: "account", accounts.ActionDetails: "account",
		accounts.ActionPromotionAdded: "account", accounts.ActionPromotionChanged: "account",
		accounts.ActionPlannedSet: "account", accounts.ActionPlannedRemoved: "account",
		accounts.ActionEscrowSet: "account", accounts.ActionEscrowRemoved: "account",
		accounts.ActionEntryAdded: "account", accounts.ActionEntryChanged: "account", accounts.ActionEntryRemoved: "account",
		accounts.ActionExpectedHandled: "account", accounts.ActionExpectedMatched: "account", accounts.ActionConfirmed: "account",
		accounts.ActionInterestPicked: "account", accounts.ActionInterestCleared: "account",
		accounts.ActionInterestMarked: "account", accounts.ActionInterestUnmarked: "account",
		accounts.ActionMatchAmount: "bill", accounts.ActionPayMatched: "dollars",
		accounts.ActionLink: "account", accounts.ActionUnlink: "account", accounts.ActionPaymentChanged: "account",
		accounts.ActionDepositSet: "dollars", accounts.ActionDepositRemoved: "dollars", accounts.ActionPayoffAccount: "",
		accounts.ActionMatchAcknowledged: "",
		accounts.ActionRenamed:           "", accounts.ActionHidden: "", accounts.ActionLoginLink: "", accounts.ActionShareSet: "",
		accounts.ActionShareRemoved: "", accounts.ActionAutoConfirmSet: "", accounts.ActionCommentAdded: "",
		accounts.ActionSuggestionRejected: "", accounts.ActionHandled: "", accounts.ActionUnhandled: "", accounts.ActionRateSet: "", accounts.ActionRateRemoved: "",
	},
	"budget_history": {
		accounts.ActionBudgetAmount: "dollars", accounts.ActionPayAdded: "dollars", accounts.ActionPayUpdated: "dollars",
		accounts.ActionPayRemoved: "dollars", accounts.ActionPayMissed: "dollars",
		accounts.ActionBudgetDefault: "", accounts.ActionBillPaidFrom: "",
	},
	"bill_history": {
		splits.KindSharedAdded: "bill", splits.KindSharedChanged: "bill", splits.KindSharedStopped: "bill",
		splits.KindSharedDue: "bill", splits.KindSharedDueRemoved: "bill",
	},
	"history": {
		splits.KindBillCreated: "dollars", splits.KindBillPaid: "dollars", splits.KindBillUpdated: "dollars", splits.KindBillDeleted: "dollars",
		splits.KindMonthSettled: "dollars", splits.KindMonthReopened: "dollars",
		splits.KindSharedAdded: "dollars", splits.KindSharedChanged: "dollars", splits.KindSharedStopped: "dollars",
		splits.KindSharedRemoved: "dollars", splits.KindSharedDue: "dollars", splits.KindSharedDueRemoved: "dollars",
		splits.KindGroupCreated: "", splits.KindGroupRenamed: "", splits.KindMemberAdded: "", splits.KindMemberRemoved: "",
		splits.KindBillTypeCreated: "", splits.KindBillTypeUpdated: "", splits.KindBillTypeArchived: "", splits.KindAutoConfirmSet: "",
	},
	"person_history": {accounts.ActionFinanceDaysSet: "", accounts.ActionAIAccessSet: ""},
}

// kindsInCode reads the kinds of history from the constants of a package.
func kindsInCode(t *testing.T, dir, prefix string) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			v, ok := n.(*ast.ValueSpec)
			if !ok || len(v.Values) != len(v.Names) {
				return true
			}
			for i, id := range v.Names {
				lit, ok := v.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING || !strings.HasPrefix(id.Name, prefix) {
					continue
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				out[value] = id.Name
			}
			return true
		})
	}
	return out
}

// TestEveryAmountInHistoryHasACurrency makes a change of each kind that records an amount
// and reads what is stored. The accounts are in euros, so an amount in dollars that took
// the currency of the account shows.
func TestEveryAmountInHistoryHasACurrency(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	inEuros := func(id int64) { f.exec(`update accounts set currency = 'EUR' where id = $1`, id) }
	euros := func(kind, name string) int64 {
		id := f.manualOf(f.jordan, kind, name, -100000, "2026-11-01")
		inEuros(id)
		return id
	}
	called := func(name, on string) accounts.BillInput {
		in := phone(on)
		in.Name = name
		return in
	}

	// What an account holds.
	loan, card, cash, savings := euros(accounts.KindLoan, "Loan"), euros(accounts.KindCard, "Card"), euros(accounts.KindChecking, "Cash"), f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	inEuros(savings)
	mortgage := "mortgage"
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, accounts.Details{DueDay: 20, RateBP: 600, PaymentCents: ptr(money.Cents(5000)), TermMonths: ptr(60), LoanType: &mortgage}))
	f.check(f.svc.SetEscrow(f.ctx, f.jordan, loan, day("2026-11-01"), 1000))
	f.check(f.svc.RemoveEscrow(f.ctx, f.jordan, loan, day("2026-11-01")))
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 20, RateBP: 600, MinPaymentCents: ptr(money.Cents(2500))}))
	laptop, err := f.svc.AddPromotion(f.ctx, f.jordan, card, accounts.PromotionInput{Name: "Laptop", PurchaseOn: day("2026-11-02"), EndOn: day("2027-11-02"),
		PaymentCents: 5000, PostPromoRateBP: 2000, Balance: 40000, PurchaseCents: 50000})
	f.check(err)
	f.check(f.svc.UpdatePromotion(f.ctx, f.jordan, card, laptop.ID, accounts.PromotionUpdate{PurchaseCents: cents(51000)}))
	f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day("2026-11-20"), cents(3000)))
	f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day("2026-11-20"), nil))
	f.check(f.svc.Confirm(f.ctx, f.jordan, cash, nil, day("2026-11-10"), 7000))
	tram := accounts.EntryInput{PostedOn: day("2026-11-11"), Amount: -900, Description: "Tram"}
	added, err := f.svc.AddEntry(f.ctx, f.jordan, cash, tram)
	f.check(err)
	tram.Amount = -950
	f.must(f.svc.UpdateEntry(f.ctx, f.jordan, added.ID, tram))
	f.check(f.svc.DeleteEntry(f.ctx, f.jordan, added.ID))
	loanKind := accounts.KindLoan
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, card, accounts.AccountUpdate{Kind: &loanKind}))
	interest := f.tx(savings, "2026-11-05", 120, "INTEREST")
	f.check(f.svc.SetInterestPick(f.ctx, f.jordan, savings, interest))
	f.check(f.svc.ClearInterestPick(f.ctx, f.jordan, savings))
	f.check(f.svc.MarkInterest(f.ctx, f.jordan, interest, true))
	f.check(f.svc.ClearInterestMark(f.ctx, f.jordan, interest))
	f.check(f.svc.MarkExpectedHandled(f.ctx, f.jordan, f.expected(savings, "2026-11-12", 900, "Refund", accounts.RepeatNone).ID))
	refund := f.expected(savings, "2026-11-13", 1900, "Deposit back", accounts.RepeatNone)
	back := f.tx(savings, "2026-11-13", 2000, "DEPOSIT BACK")
	f.check(f.svc.Accept(f.ctx, f.jordan, f.scalar(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score)
		values ($1, $2, 'expected', $3, 90) returning id`, back, int64(f.jordan), refund.ID)))

	repaid := f.tx(savings, "2026-11-14", -5000, "LENDER")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, repaid, loan, nil))
	f.exec(`update transactions set amount_cents = -5500 where id = $1`, repaid)
	f.check(f.svc.FollowPayments(f.ctx, f.conns[f.jordan]))
	f.check(f.svc.Unlink(f.ctx, f.jordan, repaid))

	// Pay, in dollars also when its account is not any more.
	job := f.syncedAccount(f.jordan, accounts.KindChecking, "Job")
	salary := accounts.PaySourceInput{Name: "Salary", Amount: 200000, Schedule: "monthly", Day1: 13, StartOn: day("2026-10-13")}
	pay, err := f.svc.AddPaySource(f.ctx, f.jordan, job, salary)
	f.check(err)
	other := salary
	other.Name = "Second job"
	second, err := f.svc.AddPaySource(f.ctx, f.jordan, job, other)
	f.check(err)
	other.Amount = 210000
	f.must(f.svc.UpdatePaySource(f.ctx, f.jordan, second.ID, other))
	f.check(f.svc.RemovePaySource(f.ctx, f.jordan, second.ID))
	inEuros(job)
	f.check(f.svc.AnswerPay(f.ctx, f.jordan, pay.ID, accounts.PayAnswer{On: day("2026-11-13"), TransactionID: ptr(f.tx(job, "2026-11-13", 190000, "ACME"))}))
	f.check(f.svc.AnswerPay(f.ctx, f.jordan, pay.ID, accounts.PayAnswer{On: day("2026-10-13")}))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, cents(50000), nil))

	// A savings deposit, in dollars also when its accounts are not any more.
	rainy, from := f.savings(f.jordan, "Rainy day"), f.checking(f.jordan, "From")
	f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, rainy, 20000, from))
	inEuros(rainy)
	inEuros(from)
	f.check(f.svc.RemoveSavingsDeposit(f.ctx, f.jordan, rainy))

	// Bills, in euros and with a group, in dollars.
	own := f.paidFrom(phone("2026-11-10"), cash)
	flat := f.addBill(f.jordan, own).ID
	paid := f.tx(cash, "2026-11-10", -8000, "FLAT")
	f.linkDue(f.jordan, paid, flat, "2026-11-10")
	f.check(f.svc.AnswerDifference(f.ctx, f.jordan, paid, accounts.MatchUpdate{Acknowledge: true, Amount: ptr(accounts.AmountChange)}))
	f.must(f.changeDue(f.jordan, flat, "2026-12-10", accounts.DueInput{Expected: cents(8100)}))
	f.check(f.svc.RemoveDue(f.ctx, f.jordan, flat, day("2026-12-10")))
	f.check(f.svc.StopBill(f.ctx, f.jordan, flat))
	in := called("Water", "2026-12-20")
	water := f.addBill(f.jordan, f.shared(in)).ID
	in.Expected = 7000
	f.must(f.update(f.jordan, water, in))
	f.must(f.changeDue(f.jordan, water, "2026-12-20", accounts.DueInput{Expected: cents(7100)}))
	f.check(f.svc.RemoveDue(f.ctx, f.jordan, water, day("2026-12-20")))
	f.check(f.svc.StopBill(f.ctx, f.jordan, water))
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, f.addBill(f.jordan, f.shared(called("Power", "2026-11-20"))).ID))
	dinner := f.tx(f.everyday, "2026-11-08", -5000, "DINNER")
	f.splitTx(f.jordan, dinner, splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan})
	f.splitTx(f.jordan, dinner, splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.casey})
	f.check(f.svc.UnsplitTransaction(f.ctx, f.jordan, dinner))
	f.bill(f.jordan, "2026-11-10", 10000)
	f.settleMonth(2026, 11)
	_, err = f.sp.ReopenMonth(f.ctx, f.jordan, f.group, months.Month{Year: 2026, Month: 11})
	f.check(err)

	known := map[string]bool{}
	for table, kinds := range historyKinds {
		column := "action"
		if table == "history" {
			column = "kind"
		}
		seen := map[string]bool{}
		rows, err := f.db.Query(f.ctx, `select `+column+`, r from `+table+` h, lateral (values (h.before), (h.after)) v (r) where r is not null order by h.id`)
		f.check(err)
		for rows.Next() {
			var kind string
			var r json.RawMessage
			f.check(rows.Scan(&kind, &r))
			var named struct{ Name, Currency string }
			_ = json.Unmarshal(r, &named) // a list has none
			source, ok := kinds[kind]
			want := map[string]string{"account": "EUR", "bill": "EUR", "dollars": "USD"}[source]
			switch amount := splits.HasAmount(r); {
			case !ok:
				t.Errorf("%s: historyKinds has no %s", table, kind)
			case amount && source == "":
				t.Errorf("%s: %s has an amount, and historyKinds does not say what it is in: %s", table, kind, r)
			case !amount && named.Currency != "" && kind != splits.KindSharedDue:
				t.Errorf("%s: %s has a currency and no amount: %s", table, kind, r)
			case !amount:
			case table == "bill_history" && named.Name != "Phone", kind == accounts.ActionCreated:
				want = "USD" // the group's bills, and an account from before it was in euros
				fallthrough
			default:
				seen[kind] = true
				if named.Currency != want {
					t.Errorf("%s: %s is in %q, want %s: %s", table, kind, named.Currency, want, r)
				}
			}
		}
		f.check(rows.Err())
		for kind, source := range kinds {
			known[kind] = true
			if source != "" && !seen[kind] {
				t.Errorf("%s: nothing here records an amount as %s", table, kind)
			}
		}
	}
	for _, code := range []map[string]string{kindsInCode(t, ".", "Action"), kindsInCode(t, "../splits", "Kind")} {
		if len(code) < 10 {
			t.Errorf("found only %v", code)
		}
		for kind, name := range code {
			if !known[kind] {
				t.Errorf("historyKinds has no %s (%s)", name, kind)
			}
		}
	}
}

// TestAnswerNamesTheBillsCurrency: an answer about a changed amount records the amounts of
// the bill. A bill moves to the currency of its own account, which its bank corrected.
func TestAnswerNamesTheBillsCurrency(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.paidFrom(phone("2026-11-10"), f.everyday)).ID
	tx := f.tx(f.everyday, "2026-11-10", -8000, "PHONE CO")
	f.linkDue(f.jordan, tx, bill, "2026-11-10")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, f.everyday)
	f.check(f.svc.AnswerDifference(f.ctx, f.jordan, tx, accounts.MatchUpdate{Acknowledge: true, Amount: ptr(accounts.AmountChange)}))
	e := f.change(f.history(f.everyday), accounts.ActionMatchAmount)
	if before, after := amountIn(t, e.Before, "amountCents"), amountIn(t, e.After, "amountCents"); before != "-6500 EUR" || after != "-8000 EUR" {
		t.Errorf("answered from %s to %s", before, after)
	}
	if v, _ := f.readBill(f.jordan, bill); v.Currency != "EUR" || *v.Expected != 8000 {
		t.Errorf("the bill expects %d %s", *v.Expected, v.Currency)
	}
}

// TestOldHistoryDoesNotGuessACurrency: a record that names no currency for its amounts
// gets none, but groups and panels count in US dollars only.
func TestOldHistoryDoesNotGuessACurrency(t *testing.T) {
	t.Parallel()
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
