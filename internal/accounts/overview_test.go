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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan, riley := f.person("Jordan"), f.person("Riley")
	f.days(riley, 1)
	checking := f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	f.balance(checking, "2026-12-07", 100000)
	card := f.card(jordan, "Card", 10)
	f.balance(card, "2026-12-01", -30000)
	o := f.overview(riley, accounts.ViewOurs)
	if o.Cash != 0 || len(o.Due) != 0 || len(o.Accounts) != 0 || o.Due == nil || o.Accounts == nil || o.Attention.Items == nil {
		t.Fatalf("riley sees %+v", o)
	}
	if _, err := f.svc.Overview(f.ctx, 0, accounts.ViewOurs); !isNotFound(err) {
		t.Fatalf("administrator: %v", err)
	}
	if _, err := f.svc.Overview(f.ctx, jordan, "all"); err == nil {
		t.Fatal("bad view accepted")
	}
	f.exec(`update accounts set kind_confirmed = false where id = $1`, checking)
	if o := f.overview(jordan, accounts.ViewOurs); len(o.Attention.Items) != 1 || o.Attention.Items[0].Kind != "kind" {
		t.Fatalf("attention = %+v", o.Attention)
	}
}

// debtRow is a debt item as the tests compare it.
type debtRow struct {
	name      string
	kind      string
	owed      money.Cents
	known     bool
	predicted bool
}

func debtRows(g accounts.DebtGroup) []debtRow {
	out := []debtRow{}
	for _, d := range g.Items {
		out = append(out, debtRow{d.Name, d.Kind, d.Owed, d.Known, d.Predicted})
	}
	return out
}

// promoAccount makes a synced promotion account owing owed, ending on end
// ("" for no details at all).
func (f *dueFixture) promoAccount(who money.PersonID, name, end string, owed money.Cents) int64 {
	f.t.Helper()
	acct := f.syncedAccount(who, accounts.KindPromotion, name)
	f.balance(acct, "2026-12-07", -owed)
	if end != "" {
		f.check(f.svc.SetDetails(f.ctx, who, acct, with(sofaDetails(), func(d *accounts.Details) {
			d.PromoEndOn, d.PayoffDays = ptr(day(end)), nil
		})))
	}
	return acct
}

// TestOverviewDebtGroups: cards and 0% promotions ending within 3 months are
// critical; loans and promotions ending later are long term. A card's
// promotions are split out of it by their own end dates. Only US dollars
// count, and a card in credit adds nothing.
func TestOverviewDebtGroups(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	checking := f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	f.balance(checking, "2026-12-07", 100000)
	plain := f.syncedAccount(jordan, accounts.KindCard, "Plain card")
	f.balance(plain, "2026-12-07", -50000)
	loan := f.syncedAccount(jordan, accounts.KindLoan, "Loan")
	f.balance(loan, "2026-12-07", -200000)
	f.promoAccount(jordan, "Far 0%", "2027-03-09", 30000)      // one day past the boundary
	f.promoAccount(jordan, "Boundary 0%", "2027-03-08", 20000) // exactly 3 months away
	f.promoAccount(jordan, "Soon 0%", "2027-01-15", 10000)
	f.promoAccount(jordan, "Ended 0%", "2026-11-30", 5000)
	f.promoAccount(jordan, "Undated 0%", "", 7000)
	rewards := f.card(jordan, "Rewards", 10)
	f.balance(rewards, "2026-12-07", -100000)
	f.addPromotion(jordan, rewards, "Sofa", "2027-06-15", 40000)
	f.addPromotion(jordan, rewards, "Laptop", "2027-02-01", 15000)
	credit := f.syncedAccount(jordan, accounts.KindCard, "Card in credit")
	f.balance(credit, "2026-12-07", 5000)
	euro := f.syncedAccount(jordan, accounts.KindCard, "Euro card")
	f.balance(euro, "2026-12-07", -99900)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euro)

	o := f.overview(jordan, accounts.ViewMine)
	wantCritical := []debtRow{
		{"Card in credit", "card", 0, true, false},
		{"Euro card", "card", 99900, true, false},
		{"Plain card", "card", 50000, true, false},
		{"Rewards", "card", 45000, true, false},
		{"Laptop on Rewards", "cardPromotion", 15000, true, false},
		{"Boundary 0%", "promotion", 20000, true, false},
		{"Ended 0%", "promotion", 5000, true, false},
		{"Soon 0%", "promotion", 10000, true, false},
	}
	if got := debtRows(o.CriticalDebt); !slices.Equal(got, wantCritical) {
		t.Errorf("critical = %+v\nwant %+v", got, wantCritical)
	}
	if o.CriticalDebt.Total != 50000+45000+15000+20000+5000+10000 || o.CriticalDebt.Predicted {
		t.Errorf("critical total = %d predicted %v", o.CriticalDebt.Total, o.CriticalDebt.Predicted)
	}
	wantLong := []debtRow{
		{"Sofa on Rewards", "cardPromotion", 40000, true, false},
		{"Loan", "loan", 200000, true, false},
		{"Far 0%", "promotion", 30000, true, false},
		{"Undated 0%", "promotion", 7000, true, false},
	}
	if got := debtRows(o.LongTermDebt); !slices.Equal(got, wantLong) {
		t.Errorf("long term = %+v\nwant %+v", got, wantLong)
	}
	if o.LongTermDebt.Total != 40000+200000+30000+7000 || o.LongTermDebt.Predicted {
		t.Errorf("long term total = %d predicted %v", o.LongTermDebt.Total, o.LongTermDebt.Predicted)
	}
	for _, d := range append(o.CriticalDebt.Items, o.LongTermDebt.Items...) {
		switch {
		case d.Kind == accounts.DebtCardPromotion:
			if d.AccountID != rewards || d.PromotionID == nil || d.EndOn == nil {
				t.Errorf("card promotion %+v: want the card's ID, a promotion ID and an end date", d)
			}
		case d.Name == "Undated 0%":
			if d.EndOn != nil {
				t.Errorf("undated promotion has end date %v", d.EndOn)
			}
		case d.Kind == accounts.DebtPromotion:
			if d.EndOn == nil || d.PromotionID != nil {
				t.Errorf("promotion account %+v: want an end date, no promotion ID", d)
			}
		default:
			if d.EndOn != nil || d.PromotionID != nil {
				t.Errorf("%+v: want no end date or promotion ID", d)
			}
		}
		if d.Rights != accounts.RightsOwner || d.OwnerName != "Jordan" {
			t.Errorf("%s: rights %s owner %q", d.Name, d.Rights, d.OwnerName)
		}
		if want := map[bool]string{true: "EUR", false: "USD"}[d.AccountID == euro]; d.Currency != want {
			t.Errorf("%s: currency %s", d.Name, d.Currency)
		}
	}
	if o.Cash != 100000 {
		t.Fatalf("cash = %d", o.Cash)
	}
}

// TestOverviewDebtPredicted: a predicted promotion amount marks its row, the
// card row it comes off and the group totals; a promotion whose amount is
// not known adds nothing and marks its group predicted.
func TestOverviewDebtPredicted(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	rewards := f.card(jordan, "Rewards", 10)
	f.balance(rewards, "2026-12-07", -100000)
	f.addPromotion(jordan, rewards, "Sofa", "2027-06-15", 40000)
	f.addPromotion(jordan, rewards, "Laptop", "2027-02-01", 15000)
	f.exec(`update promotions set purchase_cents = null where account_id = $1 and name = 'Sofa'`, rewards)
	f.exec(`delete from confirmed_balances where promotion_id = (select id from promotions where account_id = $1 and name = 'Sofa')`, rewards)
	// The Dec 10 payment of $100.00 comes off the laptop, predicted.
	f.today("2026-12-12")

	o := f.overview(jordan, accounts.ViewMine)
	wantCritical := []debtRow{
		{"Rewards", "card", 95000, true, true},
		{"Laptop on Rewards", "cardPromotion", 5000, true, true},
	}
	if got := debtRows(o.CriticalDebt); !slices.Equal(got, wantCritical) {
		t.Errorf("critical = %+v\nwant %+v", got, wantCritical)
	}
	if o.CriticalDebt.Total != 100000 || !o.CriticalDebt.Predicted {
		t.Errorf("critical total = %d predicted %v", o.CriticalDebt.Total, o.CriticalDebt.Predicted)
	}
	wantLong := []debtRow{{"Sofa on Rewards", "cardPromotion", 0, false, true}}
	if got := debtRows(o.LongTermDebt); !slices.Equal(got, wantLong) {
		t.Errorf("long term = %+v\nwant %+v", got, wantLong)
	}
	if o.LongTermDebt.Total != 0 || !o.LongTermDebt.Predicted {
		t.Errorf("long term total = %d predicted %v", o.LongTermDebt.Total, o.LongTermDebt.Predicted)
	}
}

// TestOverviewSharedPaymentTypedAhead: a payment of a shared due date that a person typed for
// a later day still comes off the balance after allocation.
func TestOverviewSharedPaymentTypedAhead(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, _ := f.splitHomeLoan()
	wallet := f.checking(f.jordan, "Wallet")
	before := f.overview(f.jordan, accounts.ViewOurs)
	if before.LeftAfter != before.Cash-mortgagePayment {
		t.Fatalf("balance after allocation = %d, want %d less than %d", before.LeftAfter, mortgagePayment, before.Cash)
	}
	f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, wallet, loan, accounts.EntryInput{PostedOn: day("2026-12-14"), Amount: -92500, Description: "To the lender"}))
	o := f.overview(f.jordan, accounts.ViewOurs)
	if d := f.dueOn(o.Due, "2026-12-15"); d.Paid != 92500 {
		t.Fatalf("due = %+v, want 92500 paid", d)
	}
	if o.LeftAfter != before.LeftAfter {
		t.Fatalf("balance after allocation = %d, want %d as before", o.LeftAfter, before.LeftAfter)
	}
}
