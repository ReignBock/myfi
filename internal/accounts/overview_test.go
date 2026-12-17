package accounts_test

import (
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

func (f *dueFixture) overview(who money.PersonID, v accounts.View) accounts.Overview {
	f.t.Helper()
	o, err := f.svc.Overview(f.ctx, who, v)
	if err != nil {
		f.t.Fatal(err)
	}
	return o
}

func accountIDs(as []accounts.Account) map[int64]bool {
	out := map[int64]bool{}
	for _, a := range as {
		out[a.ID] = true
	}
	return out
}

func TestOverviewCurrentFinanceDay(t *testing.T) {
	f := newDueFixture(t, "2026-12-12")
	jordan := f.person("Jordan")
	f.days(jordan, 1, 15)
	covered := f.card(jordan, "Covered card", 10) // finance day Dec 1, past due, covered
	f.balance(covered, "2026-12-01", -50000)
	f.payment(covered, jordan, "2026-12-05", -50000)
	open := f.loan(jordan, "Open loan", 14, 20000) // finance day Dec 1, not yet due
	later := f.card(jordan, "Later card", 20)      // finance day Dec 15: not listed
	f.balance(later, "2026-12-01", -9000)
	old := f.loan(jordan, "Old loan", 5, 7000) // Nov 5 and Dec 5 overdue
	f.exec(`update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1`, old)

	o := f.overview(jordan, accounts.ViewOurs)
	if !o.FinanceDaysSet {
		t.Fatal("FinanceDaysSet = false")
	}
	type row struct {
		acct     int64
		due, fd  string
		covered  bool
		overdue  bool
		amount   money.Cents
		paidSoFr money.Cents
	}
	want := []row{
		{old, "2026-11-05", "2026-11-01", false, true, 7000, 0},
		{old, "2026-12-05", "2026-12-01", false, true, 7000, 0},
		{covered, "2026-12-10", "2026-12-01", true, false, 50000, 50000},
		{open, "2026-12-14", "2026-12-01", false, false, 20000, 0},
	}
	if len(o.Due) != len(want) {
		t.Fatalf("due = %v, want %d items", dueDates(o.Due), len(want))
	}
	for i, w := range want {
		d := o.Due[i]
		if d.AccountID != w.acct || d.DueOn.Format("2006-01-02") != w.due || d.FinanceDay.Format("2006-01-02") != w.fd ||
			d.Covered != w.covered || d.Overdue != w.overdue || d.Amount != w.amount || d.Paid != w.paidSoFr || !d.HasFinanceDay {
			t.Errorf("item %d = %+v, want %+v", i, d, w)
		}
	}
}

func TestLeftAfterSubtractsUncovered(t *testing.T) {
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	checking := f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	f.balance(checking, "2026-12-07", 200000)
	savings := f.syncedAccount(jordan, accounts.KindSavings, "Savings")
	f.balance(savings, "2026-12-07", 100000)
	partly := f.card(jordan, "Partly paid", 10)
	f.balance(partly, "2026-12-01", -50000)
	f.payment(partly, jordan, "2026-12-03", -20000)
	whole := f.card(jordan, "Paid", 12)
	f.balance(whole, "2026-12-01", -40000)
	f.payment(whole, jordan, "2026-12-04", -40000)
	f.loan(jordan, "Loan", 20, 20000)

	o := f.overview(jordan, accounts.ViewMine)
	if o.Cash != 300000 {
		t.Fatalf("cash = %d", o.Cash)
	}
	if len(o.Due) != 3 {
		t.Fatalf("due = %+v", o.Due)
	}
	// 300000 - (50000 - 20000) - 20000; the paid card takes nothing.
	if o.LeftAfter != 250000 || o.LeftAfterPredicted {
		t.Fatalf("left after = %d predicted %v, want 250000 not predicted", o.LeftAfter, o.LeftAfterPredicted)
	}
}

func TestHandledNotInLeftAfter(t *testing.T) {
	f := newDueFixture(t, "2026-12-12")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	checking := f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	f.balance(checking, "2026-12-07", 100000)
	loan := f.loan(jordan, "Loan", 5, 20000)
	f.exec(`update accounts set created_at = '2026-12-01T00:00:00Z' where id = $1`, loan)
	if o := f.overview(jordan, accounts.ViewMine); o.LeftAfter != 80000 {
		t.Fatalf("before handled: %d", o.LeftAfter)
	}
	f.check(f.svc.MarkHandled(f.ctx, jordan, loan, day("2026-12-05"), accounts.DueItem{}))
	// R33: a handled item leaves the overview; the account screen keeps it.
	o := f.overview(jordan, accounts.ViewMine)
	if len(o.Due) != 0 || o.LeftAfter != 100000 {
		t.Fatalf("after handled: %+v, left after %d", o.Due, o.LeftAfter)
	}
	if d := f.dueOn(f.dueFor(jordan, loan), "2026-12-05"); !d.Handled || d.Overdue {
		t.Fatalf("account screen: %+v", d)
	}
}

func TestViewerFinanceDaysOnSharedCard(t *testing.T) {
	f := newDueFixture(t, "2026-12-08")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	f.days(jordan, 1)
	f.days(casey, 5)
	card := f.card(jordan, "Shared card", 10)
	f.balance(card, "2026-12-01", -10000)
	f.balance(card, "2026-12-05", -25000)
	f.check(f.svc.Share(f.ctx, jordan, card, casey, accounts.RightsView))

	j := f.dueOn(f.dueFor(jordan, card), "2026-12-10")
	c := f.dueOn(f.dueFor(casey, card), "2026-12-10")
	if !j.FinanceDay.Equal(day("2026-12-01")) || j.Amount != 10000 {
		t.Fatalf("jordan = %+v", j)
	}
	if !c.FinanceDay.Equal(day("2026-12-05")) || c.Amount != 25000 {
		t.Fatalf("casey = %+v", c)
	}
	if o := f.overview(casey, accounts.ViewOurs); len(o.Due) != 1 || o.Due[0].Amount != 25000 || !accountIDs(o.Accounts)[card] {
		t.Fatalf("casey ours = %+v", o)
	}
	if o := f.overview(casey, accounts.ViewMine); len(o.Due) != 0 || len(o.Accounts) != 0 {
		t.Fatalf("casey mine = %+v", o)
	}
}

func TestNoFinanceDaysListsByDueDate(t *testing.T) {
	f := newDueFixture(t, "2026-12-12")
	jordan := f.person("Jordan")
	card := f.card(jordan, "Card", 20)
	f.balance(card, "2026-11-18", -30000)
	f.balance(card, "2026-12-11", -45000) // after the previous due date: not used
	f.loan(jordan, "Loan", 14, 20000)
	old := f.loan(jordan, "Old loan", 5, 7000)
	f.exec(`update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1`, old)
	noBalance := f.card(jordan, "New card", 25)
	f.balance(noBalance, "2026-12-11", -5000) // nothing on November 25: not listed

	o := f.overview(jordan, accounts.ViewOurs)
	if o.FinanceDaysSet {
		t.Fatal("FinanceDaysSet = true")
	}
	if got := dueDates(o.Due); !slices.Equal(got, []string{"2026-11-05", "2026-12-05", "2026-12-14", "2026-12-20", "2027-01-05"}) {
		t.Fatalf("due = %v", got)
	}
	for _, d := range o.Due {
		if d.HasFinanceDay || !d.FinanceDay.IsZero() {
			t.Fatalf("finance day without finance days: %+v", d)
		}
	}
	// R35: the card's owed balance on its previous due date, November 20.
	if o.Due[3].AccountID != card || o.Due[3].Amount != 30000 {
		t.Fatalf("card: %+v", o.Due[3])
	}
	if !o.Due[0].Overdue || !o.Due[1].Overdue || o.Due[2].Overdue {
		t.Fatalf("overdue flags: %+v", o.Due)
	}
}

func TestNoFinanceDaysPaidSincePreviousDueDate(t *testing.T) {
	f := newDueFixture(t, "2026-12-12")
	jordan := f.person("Jordan")
	card := f.card(jordan, "Card", 20)
	f.balance(card, "2026-11-20", -30000)
	f.payment(card, jordan, "2026-11-19", -30000) // before the previous due date: not counted
	if d := f.dueOn(f.dueFor(jordan, card), "2026-12-20"); d.Paid != 0 {
		t.Fatalf("before the window: %+v", d)
	}
	f.payment(card, jordan, "2026-11-20", -30000) // on the previous due date: counted
	if d := f.dueOn(f.dueFor(jordan, card), "2026-12-20"); d.Paid != 30000 || !d.Covered {
		t.Fatalf("on the previous due date: %+v", d)
	}

	loan := f.loan(jordan, "Loan", 5, 7000)
	f.exec(`update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1`, loan)
	f.payment(loan, jordan, "2026-11-05", -7000) // fits November and December: November takes it
	items := f.dueFor(jordan, loan)
	if d := f.dueOn(items, "2026-11-05"); d.Paid != 7000 || !d.Covered {
		t.Fatalf("november: %+v", d)
	}
	if d := f.dueOn(items, "2026-12-05"); d.Paid != 0 || !d.Overdue {
		t.Fatalf("december before: %+v", d)
	}
	f.payment(loan, jordan, "2026-11-05", -7000)
	items = f.dueFor(jordan, loan)
	if d := f.dueOn(items, "2026-12-05"); d.Paid != 7000 || !d.Covered {
		t.Fatalf("december: %+v", d)
	}
	if d := f.dueOn(items, "2027-01-05"); d.Paid != 0 {
		t.Fatalf("january: %+v", d)
	}
}

func TestOtherCurrencyNotInTotals(t *testing.T) {
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	usd := f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	f.balance(usd, "2026-12-07", 100000)
	eur := f.syncedAccount(jordan, accounts.KindChecking, "Euro checking")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, eur)
	f.balance(eur, "2026-12-07", 50000)
	eurCard := f.card(jordan, "Euro card", 10)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, eurCard)
	f.balance(eurCard, "2026-12-01", -30000)

	o := f.overview(jordan, accounts.ViewOurs)
	if o.Cash != 100000 || o.LeftAfter != 100000 || len(o.Due) != 0 {
		t.Fatalf("totals = cash %d, left %d, due %+v", o.Cash, o.LeftAfter, o.Due)
	}
	ids := accountIDs(o.Accounts)
	if !ids[eur] || !ids[eurCard] || !ids[usd] {
		t.Fatalf("accounts = %+v", o.Accounts)
	}
	for _, a := range o.Accounts {
		if a.ID == eur && a.Currency != "EUR" {
			t.Fatalf("currency = %q", a.Currency)
		}
	}
}

func TestHiddenAccountNotInTotals(t *testing.T) {
	f := newDueFixture(t, "2026-12-08")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	f.days(jordan, 1)
	f.days(casey, 1)
	shown := f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	f.balance(shown, "2026-12-07", 100000)
	hidden := f.syncedAccount(jordan, accounts.KindSavings, "Old savings")
	f.balance(hidden, "2026-12-07", 70000)
	card := f.card(jordan, "Old card", 10)
	f.balance(card, "2026-12-01", -30000)
	for _, a := range []int64{shown, hidden, card} {
		f.check(f.svc.Share(f.ctx, jordan, a, casey, accounts.RightsView))
	}
	for _, a := range []int64{hidden, card} {
		f.must(f.svc.UpdateAccount(f.ctx, jordan, a, accounts.AccountUpdate{Hidden: ptr(true)}))
	}
	for _, who := range []money.PersonID{jordan, casey} {
		o := f.overview(who, accounts.ViewOurs)
		ids := accountIDs(o.Accounts)
		if o.Cash != 100000 || o.LeftAfter != 100000 || len(o.Due) != 0 || ids[hidden] || ids[card] || !ids[shown] {
			t.Fatalf("person %d: %+v", who, o)
		}
	}
}

func TestCashCountsCheckingAndSavingsOnly(t *testing.T) {
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	checking := f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	f.balance(checking, "2026-12-01", 999)
	f.balance(checking, "2026-12-07", 1000)
	savings := f.syncedAccount(jordan, accounts.KindSavings, "Savings")
	f.balance(savings, "2026-12-07", 2000)
	card := f.syncedAccount(jordan, accounts.KindCard, "Card")
	f.balance(card, "2026-12-07", -5000)
	loan := f.syncedAccount(jordan, accounts.KindLoan, "Loan")
	f.balance(loan, "2026-12-07", -100000)
	f.must(f.svc.CreateManual(f.ctx, jordan, accounts.ManualInput{Name: "Cash jar", Kind: accounts.KindSavings,
		StartingBalance: 400, StartingOn: day("2026-12-01")}))
	o := f.overview(jordan, accounts.ViewOurs)
	if o.Cash != 3400 {
		t.Fatalf("cash = %d, want 3400", o.Cash)
	}
	if len(o.Accounts) != 5 {
		t.Fatalf("accounts = %+v", o.Accounts)
	}
}

func TestOverviewPrivacy(t *testing.T) {
	f := newDueFixture(t, "2026-12-08")
	jordan, riley := f.person("Jordan"), f.person("Riley")
	f.days(riley, 1)
	checking := f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	f.balance(checking, "2026-12-07", 100000)
	card := f.card(jordan, "Card", 10)
	f.balance(card, "2026-12-01", -30000)
	o := f.overview(riley, accounts.ViewOurs)
	if o.Cash != 0 || len(o.Due) != 0 || len(o.Accounts) != 0 || o.Due == nil || o.Accounts == nil || o.Attention == nil {
		t.Fatalf("riley sees %+v", o)
	}
	if _, err := f.svc.Overview(f.ctx, 0, accounts.ViewOurs); !isNotFound(err) {
		t.Fatalf("administrator: %v", err)
	}
	if _, err := f.svc.Overview(f.ctx, jordan, "all"); err == nil {
		t.Fatal("bad view accepted")
	}
	f.exec(`update accounts set kind_confirmed = false where id = $1`, checking)
	if o := f.overview(jordan, accounts.ViewOurs); len(o.Attention) != 1 || o.Attention[0].Kind != "kind" {
		t.Fatalf("attention = %+v", o.Attention)
	}
}

// TestOverviewDebt: the debt is what US dollar cards, loans and promotions
// owe, positive; one in credit, cash and another currency add nothing.
func TestOverviewDebt(t *testing.T) {
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	checking := f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	f.balance(checking, "2026-12-07", 100000)
	card := f.syncedAccount(jordan, accounts.KindCard, "Card")
	f.balance(card, "2026-12-07", -50000)
	loan := f.syncedAccount(jordan, accounts.KindLoan, "Loan")
	f.balance(loan, "2026-12-07", -200000)
	promo := f.syncedAccount(jordan, accounts.KindPromotion, "Store 0%")
	f.balance(promo, "2026-12-07", -30000)
	credit := f.syncedAccount(jordan, accounts.KindCard, "Card in credit")
	f.balance(credit, "2026-12-07", 5000)
	euro := f.syncedAccount(jordan, accounts.KindCard, "Euro card")
	f.balance(euro, "2026-12-07", -99900)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euro)

	o := f.overview(jordan, accounts.ViewMine)
	if o.Debt != 280000 || o.DebtPredicted {
		t.Fatalf("debt = %d predicted %v, want 280000 not predicted", o.Debt, o.DebtPredicted)
	}
	if o.Cash != 100000 {
		t.Fatalf("cash = %d", o.Cash)
	}
}
