package accounts_test

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// financeDay reads who's finance day on a date, or the current one when on
// is empty.
func (f *linkFixture) financeDay(who money.PersonID, on string) accounts.FinanceDay {
	f.t.Helper()
	var at *time.Time
	if on != "" {
		d := day(on)
		at = &d
	}
	fd, err := f.svc.FinanceDay(f.ctx, who, at)
	f.check(err)
	return fd
}

// panelDay returns the panel of a finance day with exactly the given
// members, failing when there is none.
func (f *linkFixture) panelDay(fd accounts.FinanceDay, members ...money.PersonID) accounts.PanelDay {
	f.t.Helper()
	slices.Sort(members)
	for _, p := range fd.Panels {
		if slices.Equal(p.Members, members) {
			return p
		}
	}
	f.t.Fatalf("no panel %v in %+v", members, fd.Panels)
	return accounts.PanelDay{}
}

// billType makes a bill type in House with the given portions.
func (f *linkFixture) billType(name string, p ...money.Portion) int64 {
	f.t.Helper()
	bt, err := f.sp.CreateBillType(f.ctx, f.jordan, f.group, name, p)
	f.check(err)
	return bt.ID
}

// expected adds what a person expects on an account: money in as an expected
// transaction, and money out as a private bill of Jordan's, whose due date the
// answer then names.
func (f *linkFixture) expected(acct int64, on string, amount money.Cents, desc, repeat string) accounts.Transaction {
	f.t.Helper()
	if amount < 0 {
		every := map[string]bills.Repeat{accounts.RepeatNone: bills.Never, accounts.RepeatMonthly: bills.Monthly, accounts.RepeatYearly: bills.Yearly}[repeat]
		b := f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: desc, Expected: -amount, FirstOn: day(on), Repeat: every}, acct))
		return accounts.Transaction{BillID: &b.ID, ScheduledOn: ptr(day(on)), PostedOn: day(on), Amount: amount, Description: desc}
	}
	e, err := f.svc.AddExpected(f.ctx, f.jordan, acct, accounts.EntryInput{PostedOn: day(on), Amount: amount, Description: desc, Repeat: repeat})
	f.check(err)
	return e
}

func (f *linkFixture) entry(acct int64, on string, amount money.Cents, desc string) {
	f.t.Helper()
	_, err := f.svc.AddEntry(f.ctx, f.jordan, acct, accounts.EntryInput{PostedOn: day(on), Amount: amount, Description: desc})
	f.check(err)
}

// pointAt returns the look-ahead point on a date, failing when there is
// none.
func pointAt(t *testing.T, pts []budget.Point, on string) budget.Point {
	t.Helper()
	for _, p := range pts {
		if p.On.Equal(day(on)) {
			return p
		}
	}
	t.Fatalf("no point on %s in %+v", on, pts)
	return budget.Point{}
}

func pointDays(pts []budget.Point) []string {
	var out []string
	for _, p := range pts {
		out = append(out, p.On.Format("2006-01-02"))
	}
	return out
}

// payRow is a PayItem without its pointers, for comparing.
type payRow struct {
	Kind                                  string
	On                                    string
	Name                                  string
	Amount, Share                         money.Cents
	Covered, Overdue, Predicted, Expected bool
}

func payRows(items []accounts.PayItem) []payRow {
	var out []payRow
	for _, it := range items {
		out = append(out, payRow{it.Kind, it.On.Format("2006-01-02"), it.Name, it.Amount, it.Share,
			it.Covered, it.Overdue, it.Predicted, it.Expected})
	}
	return out
}

func TestFinanceDayStepsFromSeed(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	checking := f.everyday
	f.balance(checking, "2026-12-16", 250000)

	// A manual card at 0%, due on the 20th, owing $300 on Nov 15. Its Nov 20
	// prediction waits to be confirmed.
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -30000, "2026-11-15")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 20, MinPaymentCents: ptr[money.Cents](2500)}))
	f.entry(card, "2026-11-18", -4000, "Garden center")
	f.entry(card, "2026-12-03", -2500, "Hardware store")

	f.tx(checking, "2026-11-30", -999, "Before the period")
	f.tx(checking, "2026-12-01", 285000, "Payroll")
	f.tx(checking, "2026-12-02", -4500, "Grocer")
	rentTx := f.tx(checking, "2026-12-03", -200000, "Rent")
	payTx := f.tx(checking, "2026-12-05", -30000, "Store card payment")
	f.tx(checking, "2026-12-08", -1250, "Coffee")
	f.tx(checking, "2026-12-15", -777, "After the period")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, payTx, card, nil))

	rentType := f.billType("Rent", money.Portion{Person: f.jordan, BP: 5000}, money.Portion{Person: f.casey, BP: 5000})
	rent := f.oneTime(f.jordan, accounts.BillInput{Name: "Landlord", Expected: 200000, FirstOn: day("2026-12-03"), Actual: cents(200000)},
		splits.SplitInput{GroupID: f.group, BillTypeID: rentType, Payer: f.jordan})
	f.check(f.linkEntry(f.jordan, rentTx, rent.ID))
	// Casey has paid the electric bill; Jordan's 60% is $72.
	electric := f.bill(f.casey, "2026-12-22", 12000)
	insurance := f.expected(checking, "2026-12-28", -120000, "Car insurance", accounts.RepeatYearly)

	fd := f.financeDay(f.jordan, "")
	if !fd.FinanceDaysSet || !fd.On.Equal(day("2026-12-15")) || !fd.Next.Equal(day("2027-01-01")) ||
		fd.Period != (budget.Period{Start: day("2026-12-01"), End: day("2026-12-14")}) {
		t.Fatalf("finance day = on %v period %+v next %v set %v", fd.On, fd.Period, fd.Next, fd.FinanceDaysSet)
	}
	if len(fd.Panels) != 1 {
		t.Fatalf("%d panels, want Mine only", len(fd.Panels))
	}
	p := fd.Panels[0]
	if !slices.Equal(panelAccountIDs(p.Panel), []int64{checking, card}) {
		t.Fatalf("Mine accounts = %v", panelAccountIDs(p.Panel))
	}

	// Step 1: the card's prediction on Nov 20: $300 + $40 charged, at 0%.
	wantConfirm := []accounts.Prediction{{AccountID: card, OnDay: day("2026-11-20"), Balance: -34000,
		LastConfirmed: -30000, LastConfirmedOn: day("2026-11-15")}}
	if !reflect.DeepEqual(p.Confirm, wantConfirm) {
		t.Fatalf("confirm = %+v, want %+v", p.Confirm, wantConfirm)
	}

	// Step 2, Dec 1 to 14: the payroll in; out is the grocer, rent, card
	// payment, coffee and the card's hardware store charge. Spending leaves
	// out the bill-linked rent and the card payment. Bills is Jordan's half
	// of the rent, paid from checking in this panel.
	want := budget.Summary{In: 285000, Out: 4500 + 200000 + 30000 + 1250 + 2500, Spending: 4500 + 1250 + 2500, Bills: 100000}
	if p.Summary != want {
		t.Fatalf("summary = %+v, want %+v", p.Summary, want)
	}
	// Each total opens to what it counts.
	si := p.SummaryItems
	descs := func(ts []accounts.Transaction) []string {
		var out []string
		for _, t := range ts {
			out = append(out, t.Description)
		}
		slices.Sort(out)
		return out
	}
	sum := func(ts []accounts.Transaction) money.Cents {
		var s money.Cents
		for _, t := range ts {
			s += t.Amount
		}
		return s
	}
	if got := descs(si.In); !slices.Equal(got, []string{"Payroll"}) || sum(si.In) != want.In {
		t.Fatalf("in items = %v", got)
	}
	if got := descs(si.Out); !slices.Equal(got, []string{"Coffee", "Grocer", "Hardware store", "Rent", "Store card payment"}) || -sum(si.Out) != want.Out {
		t.Fatalf("out items = %v", got)
	}
	if got := descs(si.Spending); !slices.Equal(got, []string{"Coffee", "Grocer", "Hardware store"}) || -sum(si.Spending) != want.Spending {
		t.Fatalf("spending items = %v", got)
	}
	if len(si.Bills) != 1 || si.Bills[0].Bill.ID != rent.ID || si.Bills[0].Share != 100000 || len(si.BillTransactions) != 0 {
		t.Fatalf("bill items = %+v, transactions %+v", si.Bills, si.BillTransactions)
	}
	if len(p.PossibleTransfers) != 0 || len(p.PossibleBillPayments) != 0 {
		t.Fatalf("possible transfers %+v, bill payments %+v, want none", p.PossibleTransfers, p.PossibleBillPayments)
	}

	// Step 3, Dec 15 to 31: the card's amount due on Dec 20 belongs to the
	// Dec 15 finance day. Its balance then is predicted: $340 owed on Nov 20,
	// $25 charged, $300 paid. Then Jordan's share of the electric bill, and
	// the car insurance.
	wantPay := []payRow{
		{Kind: accounts.PayDue, On: "2026-12-20", Name: "Store card", Amount: 6500, Predicted: true},
		{Kind: accounts.PayBill, On: "2026-12-22", Name: "Utility Co", Amount: 7200, Share: 7200, Covered: true},
		{Kind: accounts.PayBill, On: "2026-12-28", Name: "Car insurance", Amount: 120000, Expected: true},
	}
	if got := payRows(p.ToPay); !slices.Equal(got, wantPay) {
		t.Fatalf("to pay = %+v, want %+v", got, wantPay)
	}
	if d := p.ToPay[0].Due; d == nil || d.AccountID != card {
		t.Fatalf("due item = %+v", p.ToPay[0])
	}
	if b := p.ToPay[1].Bill; b == nil || b.ID != electric.ID {
		t.Fatalf("bill item = %+v", p.ToPay[1])
	}
	if it := p.ToPay[2]; it.BillID == nil || *it.BillID != *insurance.BillID || it.Bill != nil || it.AccountID != checking {
		t.Fatalf("private bill item = %+v", it)
	}

	// Step 4 starts from checking's balance, on the finance days only.
	if got := p.LookAhead.Points[0]; got.On != day("2026-12-16") || got.Balance != 250000 {
		t.Fatalf("first point = %+v, want 250000 today, Dec 16", got)
	}
	if got := pointDays(p.LookAhead.Points[:3]); !slices.Equal(got, []string{"2026-12-16", "2027-01-01", "2027-01-15"}) {
		t.Fatalf("point days = %v", got)
	}
	agree(t, fd)
}

func TestSharedPanelUsesViewerFinanceDays(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	f.share(savings, f.casey, accounts.RightsEdit)
	f.days(f.jordan, 5)
	f.days(f.casey, 1, 15)
	// Jordan sets $600 a period on Nov 20, from Jordan's Nov 5 finance day.
	f.today("2026-11-20")
	jc := []money.PersonID{f.jordan, f.casey}
	f.check(f.svc.SetBudget(f.ctx, f.jordan, jc, cents(60000), nil))
	f.today("2026-12-16")
	f.balance(savings, "2026-12-16", 1000000)
	f.tx(savings, "2026-12-10", -1000, "Bakery")

	jordan := f.financeDay(f.jordan, "")
	casey := f.financeDay(f.casey, "")
	if !jordan.On.Equal(day("2026-12-05")) || jordan.Period != (budget.Period{Start: day("2026-11-05"), End: day("2026-12-04")}) ||
		!jordan.Next.Equal(day("2027-01-05")) {
		t.Fatalf("Jordan's day = on %v period %+v next %v", jordan.On, jordan.Period, jordan.Next)
	}
	if !casey.On.Equal(day("2026-12-15")) || casey.Period != (budget.Period{Start: day("2026-12-01"), End: day("2026-12-14")}) ||
		!casey.Next.Equal(day("2027-01-01")) {
		t.Fatalf("Casey's day = on %v period %+v next %v", casey.On, casey.Period, casey.Next)
	}
	jp, cp := f.panelDay(jordan, jc...), f.panelDay(casey, jc...)

	// The same panel and spending amount, cut into each viewer's periods.
	for _, p := range []accounts.PanelDay{jp, cp} {
		if !slices.Equal(panelAccountIDs(p.Panel), []int64{savings}) || p.Panel.SpendingAmount == nil || *p.Panel.SpendingAmount != 60000 ||
			p.SpendingAmount == nil || *p.SpendingAmount != 60000 {
			t.Fatalf("panel = %+v", p)
		}
	}
	if jp.Summary.Spending != 0 || cp.Summary.Spending != 1000 {
		t.Fatalf("spending: Jordan %d, Casey %d, want 0 and 1000 (the bakery is in Casey's period only)", jp.Summary.Spending, cp.Summary.Spending)
	}
	if got := pointDays(jp.LookAhead.Points[:3]); !slices.Equal(got, []string{"2026-12-16", "2027-01-05", "2027-02-05"}) {
		t.Fatalf("Jordan's point days = %v", got)
	}
	if got := pointDays(cp.LookAhead.Points[:3]); !slices.Equal(got, []string{"2026-12-16", "2027-01-01", "2027-01-15"}) {
		t.Fatalf("Casey's point days = %v", got)
	}
	// The spending amount comes off today for the current period, then at the
	// start of each of the viewer's periods to a year from today: 13 times
	// for Jordan, 25 for Casey. The bakery's $10 in Jordan's current period is
	// already spent, so it does not come off again.
	if got := jp.LookAhead.Lowest; got != (budget.Point{On: day("2027-12-05"), Balance: 1000000 - 13*60000 + 1000, Cause: accounts.LabelSpending, Expected: true}) {
		t.Fatalf("Jordan's lowest = %+v", got)
	}
	if got := cp.LookAhead.Lowest; got != (budget.Point{On: day("2027-12-15"), Balance: 1000000 - 25*60000, Cause: accounts.LabelSpending, Expected: true}) {
		t.Fatalf("Casey's lowest = %+v", got)
	}
}

func TestPanelsArePrivate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	_, err := f.sp.AddMember(f.ctx, f.jordan, f.group, f.riley)
	f.check(err)
	f.days(f.jordan, 1, 15)
	f.days(f.riley, 1, 15)
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsEdit)
	rileys := f.syncedAccount(f.riley, accounts.KindChecking, "Riley checking")

	internet := f.billType("Internet", money.Portion{Person: f.jordan, BP: 4000}, money.Portion{Person: f.casey, BP: 3000},
		money.Portion{Person: f.riley, BP: 3000})
	bill := f.oneTime(f.casey, accounts.BillInput{Name: "Internet Co", Expected: 9000, FirstOn: day("2026-12-06"), Actual: cents(9000)},
		splits.SplitInput{GroupID: f.group, BillTypeID: internet, Payer: f.casey})
	jointTx := f.tx(joint, "2026-12-08", -9000, "INTERNET CO")
	rileyTx := f.tx(rileys, "2026-12-09", -9000, "INTERNET CO SHARE")

	jp := f.panelDay(f.financeDay(f.jordan, ""), f.jordan, f.casey)
	if len(jp.PossibleBillPayments) != 1 || jp.PossibleBillPayments[0].Transaction.ID != jointTx || jp.PossibleBillPayments[0].Bill.ID != bill.ID {
		t.Fatalf("Jordan's joint panel bill payments = %+v", jp.PossibleBillPayments)
	}

	riley := f.financeDay(f.riley, "")
	if len(riley.Panels) != 1 || !slices.Equal(riley.Panels[0].Members, []money.PersonID{f.riley}) ||
		!slices.Equal(panelAccountIDs(riley.Panels[0].Panel), []int64{rileys}) {
		t.Fatalf("Riley's panels = %+v, want Mine with Riley's checking only", riley.Panels)
	}
	// Riley's own $90 is listed; the joint one is not.
	if got := riley.Panels[0].PossibleBillPayments; len(got) != 1 || got[0].Transaction.ID != rileyTx || got[0].Bill.ID != bill.ID {
		t.Fatalf("Riley's bill payments = %+v, want only %d", got, rileyTx)
	}
	// Riley's share counts in Riley's own panel: Casey's paying account is
	// not one Riley sees.
	if got := riley.Panels[0].Summary.Bills; got != 2700 {
		t.Fatalf("Riley's bills = %d, want 2700", got)
	}
}

// A view-only member cannot link a transaction, so a possible bill payment on
// an account they only view is not listed for them. The owner, who can edit it,
// still gets it.
func TestPossibleBillPaymentOnlyOnEditableAccounts(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.days(f.casey, 1, 15)
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsView)
	internet := f.billType("Internet", money.Portion{Person: f.jordan, BP: 5000}, money.Portion{Person: f.casey, BP: 5000})
	bill := f.oneTime(f.casey, accounts.BillInput{Name: "Internet Co", Expected: 9000, FirstOn: day("2026-12-06"), Actual: cents(9000)},
		splits.SplitInput{GroupID: f.group, BillTypeID: internet, Payer: f.casey})
	jointTx := f.tx(joint, "2026-12-08", -9000, "INTERNET CO")

	jp := f.panelDay(f.financeDay(f.jordan, ""), f.jordan, f.casey)
	if len(jp.PossibleBillPayments) != 1 || jp.PossibleBillPayments[0].Transaction.ID != jointTx || jp.PossibleBillPayments[0].Bill.ID != bill.ID {
		t.Fatalf("Jordan's bill payments = %+v, want %d", jp.PossibleBillPayments, jointTx)
	}
	if cp := f.panelDay(f.financeDay(f.casey, ""), f.jordan, f.casey); len(cp.PossibleBillPayments) != 0 {
		t.Fatalf("Casey's bill payments on a view-only account = %+v, want none", cp.PossibleBillPayments)
	}
}

func TestPossibleTransferListedAndStillCounted(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	out := f.tx(f.everyday, "2026-12-04", -50000, "To savings")
	in := f.tx(savings, "2026-12-06", 50000, "From checking")
	// The same amount arrives on Casey's account, which Jordan only views:
	// it is no transfer of Jordan's.
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	f.share(caseys, f.jordan, accounts.RightsView)
	f.tx(caseys, "2026-12-05", 50000, "Deposit")

	mine := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if len(mine.PossibleTransfers) != 1 || mine.PossibleTransfers[0].Out.ID != out || mine.PossibleTransfers[0].In.ID != in {
		t.Fatalf("possible transfers = %+v, want %d to %d", mine.PossibleTransfers, out, in)
	}
	if want := (budget.Summary{In: 50000, Out: 50000, Spending: 50000}); mine.Summary != want {
		t.Fatalf("summary before linking = %+v, want %+v", mine.Summary, want)
	}
	if jc := f.panelDay(f.financeDay(f.jordan, ""), f.jordan, f.casey); len(jc.PossibleTransfers) != 0 {
		t.Fatalf("view-only panel transfers = %+v", jc.PossibleTransfers)
	}

	f.check(f.svc.LinkTransfer(f.ctx, f.jordan, out, in))
	mine = f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if len(mine.PossibleTransfers) != 0 || mine.Summary != (budget.Summary{}) {
		t.Fatalf("after linking: transfers %+v, summary %+v", mine.PossibleTransfers, mine.Summary)
	}
}

func TestPossibleBillPaymentListed(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	bill := f.bill(f.jordan, "2026-12-06", 9000)
	near := f.tx(f.everyday, "2026-12-09", -9000, "UTILITY CO")
	f.tx(f.everyday, "2026-12-14", -9000, "UTILITY CO AGAIN") // 8 days after the bill
	f.tx(f.everyday, "2026-12-10", -8999, "UTILITY")          // another amount

	mine := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if len(mine.PossibleBillPayments) != 1 || mine.PossibleBillPayments[0].Transaction.ID != near ||
		mine.PossibleBillPayments[0].Bill.ID != bill.ID {
		t.Fatalf("possible bill payments = %+v, want %d for bill %d", mine.PossibleBillPayments, near, bill.ID)
	}
	if mine.Summary.Spending != 9000+9000+8999 {
		t.Fatalf("spending = %d, want every one still counted", mine.Summary.Spending)
	}

	f.check(f.linkEntry(f.jordan, near, bill.ID))
	mine = f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if len(mine.PossibleBillPayments) != 0 || mine.Summary.Spending != 9000+8999 {
		t.Fatalf("after linking: bill payments %+v, spending %d", mine.PossibleBillPayments, mine.Summary.Spending)
	}
}

func TestOverdueExpectedStaysInToPay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-16", 100000)
	vet := f.expected(f.everyday, "2026-12-10", -8000, "Vet", accounts.RepeatNone)

	wantPay := []payRow{{Kind: accounts.PayBill, On: "2026-12-10", Name: "Vet", Amount: 8000, Overdue: true, Expected: true}}
	mine := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if got := payRows(mine.ToPay); !slices.Equal(got, wantPay) {
		t.Fatalf("to pay = %+v, want %+v", got, wantPay)
	}
	// The look-ahead takes it off on its first day.
	if got := mine.LookAhead.Points[0]; got != (budget.Point{On: day("2026-12-16"), Balance: 92000, Cause: "Vet", Expected: true}) {
		t.Fatalf("first point = %+v", got)
	}
	agree(t, f.financeDay(f.jordan, ""))

	// Still listed on the next finance day.
	f.today("2027-01-02")
	mine = f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if got := payRows(mine.ToPay); !slices.Equal(got, wantPay) {
		t.Fatalf("to pay on Jan 1 = %+v, want %+v", got, wantPay)
	}

	_, err := f.changeDue(f.jordan, *vet.BillID, "2026-12-10", accounts.DueInput{Closed: ptr(true)})
	f.check(err)
	mine = f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if len(mine.ToPay) != 0 || mine.LookAhead.Points[0].Balance != 100000 {
		t.Fatalf("after handled: to pay %+v, first point %+v", mine.ToPay, mine.LookAhead.Points[0])
	}
}

func TestPastFinanceDayUsesAmountThen(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-01", 100000)
	mineSet := []money.PersonID{f.jordan}
	f.today("2026-12-02")
	f.check(f.svc.SetBudget(f.ctx, f.jordan, mineSet, cents(50000), nil))
	f.today("2026-12-16")
	f.check(f.svc.SetBudget(f.ctx, f.jordan, mineSet, cents(80000), nil))

	// Dec 15 reviews Dec 1 to 14, when $500 was in effect. Today's amount is
	// $800, and the look-ahead takes it off today.
	fd := f.financeDay(f.jordan, "")
	dec15 := f.panelDay(fd, f.jordan)
	if dec15.SpendingAmount == nil || *dec15.SpendingAmount != 50000 || *dec15.Panel.SpendingAmount != 80000 {
		t.Fatalf("Dec 15 amounts = %v, today %v", dec15.SpendingAmount, dec15.Panel.SpendingAmount)
	}
	if !fd.LookAheadShown {
		t.Fatal("the current finance day has no look-ahead")
	}
	if got := dec15.LookAhead.Points[0]; got.On != day("2026-12-16") || got.Balance != 20000 {
		t.Fatalf("Dec 15 first point = %+v", got)
	}
	// A date that is not a finance day opens the finance day before it.
	if fd := f.financeDay(f.jordan, "2026-12-20"); !fd.On.Equal(day("2026-12-15")) {
		t.Fatalf("Dec 20 opens %v", fd.On)
	}

	// Dec 1 reviews Nov 15 to 30, before any amount. A past finance day shows
	// steps 1 to 3 and no look-ahead: today's cash already holds what happened
	// since.
	past := f.financeDay(f.jordan, "2026-12-01")
	dec1 := f.panelDay(past, f.jordan)
	if dec1.SpendingAmount != nil {
		t.Fatalf("Dec 1 amount = %d, want none", *dec1.SpendingAmount)
	}
	if past.LookAheadShown || len(dec1.LookAhead.Points) != 0 || len(dec1.LookAhead.ByAccount) != 0 || len(dec1.LookAheadItems) != 0 {
		t.Fatalf("Dec 1 look-ahead = shown %v, %+v, items %+v", past.LookAheadShown, dec1.LookAhead, dec1.LookAheadItems)
	}
}

// TestLookAheadRunsAYearFromToday: the look-ahead starts today and ends 365
// days after today, whatever day the finance day was.
func TestLookAheadRunsAYearFromToday(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-16", 100000)
	f.expected(f.everyday, "2027-12-16", -50000, "Last day", accounts.RepeatNone)
	// The clock moves on a day for this one: a bill starts within a year.
	f.today("2026-12-17")
	f.expected(f.everyday, "2027-12-17", -30000, "After the end", accounts.RepeatNone)
	f.today("2026-12-16")

	mine := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if got := mine.LookAhead.Lowest; got != (budget.Point{On: day("2027-12-16"), Balance: 50000, Cause: "Last day", Expected: true}) {
		t.Fatalf("lowest = %+v, want the item a year from today and nothing after", got)
	}
	pts := mine.LookAhead.Points
	if got := pointDays(pts[:2]); !slices.Equal(got, []string{"2026-12-16", "2027-01-01"}) || pts[len(pts)-1].On != day("2027-12-15") {
		t.Fatalf("points = %v ... %v", got, pts[len(pts)-1].On)
	}
}

func TestLookAheadPaysSplitBillPerB10(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.days(f.casey, 1, 15)
	f.balance(f.everyday, "2026-12-16", 500000)
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	f.balance(caseys, "2026-12-16", 300000)
	rentType := f.billType("Rent", money.Portion{Person: f.jordan, BP: 5000}, money.Portion{Person: f.casey, BP: 5000})
	rent := f.monthly(f.jordan, "Rent", 200000, "2027-01-01",
		splits.SplitInput{GroupID: f.group, BillTypeID: rentType, Payer: f.jordan})
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, rent, &f.everyday))

	// Jordan pays the $2,000 rent from checking; Casey's panel takes off
	// Casey's $1,000 share.
	jordan := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	casey := f.panelDay(f.financeDay(f.casey, ""), f.casey)
	for _, c := range []struct {
		name string
		pts  []budget.Point
		want map[string]money.Cents
	}{
		{"Jordan", jordan.LookAhead.Points, map[string]money.Cents{"2026-12-16": 500000, "2027-01-01": 300000, "2027-01-15": 300000, "2027-02-01": 100000}},
		{"Jordan's checking", jordan.LookAhead.ByAccount[f.everyday], map[string]money.Cents{"2027-01-01": 300000}},
		{"Casey", casey.LookAhead.Points, map[string]money.Cents{"2026-12-16": 300000, "2027-01-01": 200000, "2027-02-01": 100000}},
	} {
		for on, want := range c.want {
			if got := pointAt(t, c.pts, on); got.Balance != want {
				t.Fatalf("%s on %s = %+v, want %d", c.name, on, got, want)
			}
		}
	}
	if got := jordan.LookAhead.Lowest; got != (budget.Point{On: day("2027-12-01"), Balance: 500000 - 12*200000, Cause: "Rent", Expected: true}) {
		t.Fatalf("Jordan's lowest = %+v", got)
	}
	if got := casey.LookAhead.Lowest; got != (budget.Point{On: day("2027-12-01"), Balance: 300000 - 12*100000, Cause: "Rent", Expected: true}) {
		t.Fatalf("Casey's lowest = %+v", got)
	}
	agree(t, f.financeDay(f.jordan, ""))
	agree(t, f.financeDay(f.casey, ""))
}

func TestNoFinanceDays(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.balance(f.everyday, "2026-11-15", 100000)
	if got := f.financeDay(f.jordan, ""); !reflect.DeepEqual(got, accounts.FinanceDay{}) {
		t.Fatalf("without finance days = %+v, want only FinanceDaysSet false", got)
	}
	if _, err := f.svc.FinanceDay(f.ctx, 0, nil); !errors.Is(err, accounts.ErrNotFound) {
		t.Fatalf("an administrator = %v, want not found", err)
	}
}

func TestLookAheadPayDuesAndLoanPayments(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	f.balance(f.everyday, "2026-12-16", 100000)
	f.balance(savings, "2026-12-16", 200000)
	_, err := f.svc.AddPaySource(f.ctx, f.jordan, f.everyday, pay("Salary"))
	f.check(err)
	// A card owing $50 on the Dec 1 finance day, due Dec 20. It owes $90
	// today: the $40 charged since is the spending amount's, not taken off
	// again.
	visa := f.card(f.jordan, "Visa", 20)
	f.balance(visa, "2026-12-01", -5000)
	f.balance(visa, "2026-12-16", -9000)
	// A loan owing $1,000, paid from savings, $334.30 on the 10th.
	loan := f.loan(f.jordan, "Car loan", 10, 33430)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, accounts.Details{DueDay: 10, RateBP: 600, PaymentCents: ptr[money.Cents](33430),
		TermMonths: ptr(360), PaidFromAccountID: &savings}))
	f.balance(loan, "2026-12-01", -100000)

	mine := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	wantPay := []payRow{
		{Kind: accounts.PayDue, On: "2026-12-10", Name: "Car loan", Amount: 33430, Overdue: true},
		{Kind: accounts.PayDue, On: "2026-12-20", Name: "Visa", Amount: 5000},
	}
	if got := payRows(mine.ToPay); !slices.Equal(got, wantPay) {
		t.Fatalf("to pay = %+v, want %+v", got, wantPay)
	}

	la := mine.LookAhead
	// The items behind each point add up to its change.
	if len(mine.LookAheadItems) != len(la.Points) {
		t.Fatalf("%d item groups for %d points", len(mine.LookAheadItems), len(la.Points))
	}
	prev := money.Cents(300000)
	for k, p := range la.Points {
		var moved money.Cents
		for _, it := range mine.LookAheadItems[k] {
			moved += it.Amount
		}
		if moved != p.Balance-prev {
			t.Fatalf("point %s moved %d, items %+v add to %d", p.On.Format("2006-01-02"), p.Balance-prev, mine.LookAheadItems[k], moved)
		}
		prev = p.Balance
	}
	// The overdue loan payment comes off today, from savings.
	if got := mine.LookAheadItems[0]; len(got) != 1 || got[0].Label != "Car loan" || got[0].AccountID != savings ||
		got[0].Kind != budget.ItemDue || got[0].RefID != loan {
		t.Fatalf("items today = %+v", got)
	}
	if got := mine.LookAheadItems[1]; len(got) != 2 || got[0].Label != "Visa" || got[1].Label != "Salary" || !got[1].Expected ||
		got[1].Kind != budget.ItemPay {
		t.Fatalf("items behind Jan 1 = %+v", got)
	}
	// Dec 1 pay was before today. The first point is today's cash less the
	// overdue loan payment. The loan's Dec 10 and Jan 10 payments are known;
	// then Feb 10 pays the $331.40 left and nothing more.
	for on, want := range map[string]money.Cents{
		"2026-12-16": 300000 - 33430,
		"2027-01-01": 300000 - 33430 - 5000 + 250000,
		"2027-02-01": 300000 - 2*33430 - 5000 + 2*250000,
		"2027-03-01": 300000 - 100000 - 5000 + 3*250000,
		"2027-04-01": 300000 - 100000 - 5000 + 4*250000,
	} {
		if got := pointAt(t, la.Points, on); got.Balance != want {
			t.Fatalf("on %s = %+v, want %d", on, got, want)
		}
	}
	if got := pointAt(t, la.ByAccount[savings], "2027-03-01"); got.Balance != 100000 {
		t.Fatalf("savings on Mar 1 = %+v, want the loan paid from it", got)
	}
	if la.Lowest != (budget.Point{On: day("2026-12-20"), Balance: 300000 - 33430 - 5000, Cause: "Visa"}) {
		t.Fatalf("lowest = %+v", la.Lowest)
	}
	agree(t, f.financeDay(f.jordan, ""))
}

func TestFinanceDayRefusesALaterDayAndCountsPayAfterToday(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-16", 100000)
	in := pay("Bonus")
	in.Day1, in.Amount = 20, 50000
	_, err := f.svc.AddPaySource(f.ctx, f.jordan, f.everyday, in)
	f.check(err)

	if _, err := f.svc.FinanceDay(f.ctx, f.jordan, ptr(day("2027-01-15"))); validationField(err) != "on" {
		t.Fatalf("a day past the upcoming finance day = %v, want a validation error on on", err)
	}
	// A date before the next finance day opens the current one.
	if fd := f.financeDay(f.jordan, "2026-12-31"); !fd.On.Equal(day("2026-12-15")) {
		t.Fatalf("Dec 31 opens %v", fd.On)
	}
	// Dec 20's pay, after today, is in the Jan 1 point.
	mine := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if got := pointAt(t, mine.LookAhead.Points, "2027-01-01"); got.Balance != 150000 {
		t.Fatalf("Jan 1 = %+v, want Dec 20's pay counted", got)
	}
}

// TestMissedDuesEachCount: each unpaid due date of a monthly bill is overdue on
// its own, and the look-ahead takes off all of them today.
func TestMissedDuesEachCount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-16", 100000)
	f.expected(f.everyday, "2026-09-16", -1000, "Gym", accounts.RepeatMonthly)

	mine := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	var wantPay []payRow
	for _, on := range []string{"2026-09-16", "2026-10-16", "2026-11-16", "2026-12-16"} {
		wantPay = append(wantPay, payRow{Kind: accounts.PayBill, On: on, Name: "Gym", Amount: 1000, Overdue: on != "2026-12-16", Expected: true})
	}
	if got := payRows(mine.ToPay); !slices.Equal(got, wantPay) {
		t.Fatalf("to pay = %+v, want %+v", got, wantPay)
	}
	for on, want := range map[string]money.Cents{"2026-12-16": 96000, "2027-01-15": 96000, "2027-02-01": 95000} {
		if got := pointAt(t, mine.LookAhead.Points, on); got.Balance != want {
			t.Fatalf("on %s = %+v, want %d", on, got, want)
		}
	}
	agree(t, f.financeDay(f.jordan, ""))
}

// TestMissedRepeatsCountOnce: a monthly bill made from an expected transaction
// that waited since three months ago has no due dates for the months between. It
// counts once, as overdue, then each month after today. Step 3 lists what the
// look-ahead takes off.
func TestMissedRepeatsCountOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-16", 100000)
	gym := f.expected(f.everyday, "2026-09-16", -1000, "Gym", accounts.RepeatMonthly)
	f.exec(`delete from bill_dues where scheduled_on > '2026-09-16'`)
	f.exec(`update bills set made_through = null`)

	mine := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	wantPay := []payRow{{Kind: accounts.PayBill, On: "2026-09-16", Name: "Gym", Amount: 1000, Overdue: true, Expected: true}}
	if got := payRows(mine.ToPay); !slices.Equal(got, wantPay) {
		t.Fatalf("to pay = %+v, want %+v", got, wantPay)
	}
	if *mine.ToPay[0].BillID != *gym.BillID {
		t.Fatalf("to pay names %+v", mine.ToPay[0])
	}
	// Today's Dec 16 repeat is the one the row waits for, not another.
	for on, want := range map[string]money.Cents{"2026-12-16": 99000, "2027-01-01": 99000, "2027-01-15": 99000, "2027-02-01": 98000} {
		if got := pointAt(t, mine.LookAhead.Points, on); got.Balance != want {
			t.Fatalf("on %s = %+v, want %d", on, got, want)
		}
	}
	if got := mine.LookAheadItems[0]; len(got) != 1 || !got[0].On.Equal(day("2026-09-16")) || got[0].Amount != -1000 {
		t.Fatalf("items on the first day = %+v", got)
	}
	agree(t, f.financeDay(f.jordan, ""))
}

// TestBillShareWithoutMinePanel: Casey's only account is shared, so Casey's
// shares of Jordan's bills land in a Mine panel with no accounts.
func TestBillShareWithoutMinePanel(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.casey, 1, 15)
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsEdit)
	dec3 := f.bill(f.jordan, "2026-12-03", 12000)
	f.oneTime(f.jordan, accounts.BillInput{Name: "Utility Co", Expected: 10000, FirstOn: day("2026-12-22")},
		splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan})

	fd := f.financeDay(f.casey, "")
	if len(fd.Panels) != 2 || !slices.Equal(fd.Panels[0].Members, []money.PersonID{f.casey}) || len(fd.Panels[0].Accounts) != 0 ||
		!slices.Equal(fd.Panels[0].MemberNames, []string{"Casey"}) {
		t.Fatalf("Casey's panels = %+v, want an empty Mine first, then the joint panel", fd.Panels)
	}
	mine := fd.Panels[0]
	if mine.Summary.Bills != 4800 || len(mine.SummaryItems.Bills) != 1 || mine.SummaryItems.Bills[0].Bill.ID != dec3.ID {
		t.Fatalf("Mine bills = %d, %+v", mine.Summary.Bills, mine.SummaryItems.Bills)
	}
	wantPay := []payRow{{Kind: accounts.PayBill, On: "2026-12-22", Name: "Utility Co", Amount: 4000, Share: 4000, Expected: true}}
	if got := payRows(mine.ToPay); !slices.Equal(got, wantPay) {
		t.Fatalf("to pay = %+v, want %+v", got, wantPay)
	}
	if got := pointAt(t, mine.LookAhead.Points, "2027-01-01"); got.Balance != -4000 {
		t.Fatalf("Mine on Jan 1 = %+v, want Casey's share taken off", got)
	}
	if jc := f.panelDay(fd, f.jordan, f.casey); jc.Summary.Bills != 0 {
		t.Fatalf("joint panel bills = %d", jc.Summary.Bills)
	}
	agree(t, fd)
}

// itemKey names a step 3 or look-ahead item by what it stands for.
type itemKey struct {
	kind      string
	ref, bill int64
	on        string
}

// agree checks that step 3 and the look-ahead of every panel of a current
// finance day agree: every step 3 item not yet covered is among the look-ahead
// items, and every look-ahead item of a kind step 3 lists, money out dated
// before the next finance day, is in step 3.
func agree(t *testing.T, fd accounts.FinanceDay) {
	t.Helper()
	if !fd.LookAheadShown {
		t.Fatal("no look-ahead to agree with")
	}
	listed := map[string]bool{budget.ItemDue: true, budget.ItemBill: true, budget.ItemShare: true, budget.ItemExpected: true}
	for _, p := range fd.Panels {
		ahead, step3 := map[itemKey]bool{}, map[itemKey]bool{}
		for _, g := range p.LookAheadItems {
			for _, it := range g {
				k := itemKey{it.Kind, it.RefID, it.BillID, it.On.Format("2006-01-02")}
				ahead[k] = true
				if listed[it.Kind] && it.Amount < 0 && it.On.Before(fd.Next) {
					step3[k] = false
				}
			}
		}
		for _, it := range p.ToPay {
			k := itemKey{kind: it.RefKind, ref: it.RefID, on: it.On.Format("2006-01-02")}
			if it.BillID != nil {
				k.bill = *it.BillID
			}
			if _, ok := step3[k]; ok {
				step3[k] = true
			}
			if !it.Covered && !ahead[k] {
				t.Errorf("panel %v: step 3 item %+v is not in the look-ahead", p.Members, k)
			}
		}
		for k, found := range step3 {
			if !found {
				t.Errorf("panel %v: look-ahead item %+v is not in step 3", p.Members, k)
			}
		}
	}
}

// TestExpectedBillStaysUntilPaid: a split bill still waiting for its amount
// stays in step 3 and comes off the look-ahead on the first day, however old. A
// bill with an amount is paid: one dated from the finance day on is listed as
// covered, an older one is not listed, and neither comes off.
func TestExpectedBillStaysUntilPaid(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-16", 100000)
	waiting := f.bill(f.jordan, "2026-11-12", 12000)
	f.exec(`update split_entries set expected_cents = actual_cents, actual_cents = null where id = $1`, waiting.ID)
	onDay := f.bill(f.jordan, "2026-12-15", 9000)
	f.bill(f.jordan, "2026-12-10", 5000)

	fd := f.financeDay(f.jordan, "")
	mine := f.panelDay(fd, f.jordan)
	wantPay := []payRow{
		{Kind: accounts.PayBill, On: "2026-11-12", Name: "Utility Co", Amount: 12000, Share: 7200, Overdue: true, Expected: true},
		{Kind: accounts.PayBill, On: "2026-12-15", Name: "Utility Co", Amount: 9000, Share: 5400, Covered: true},
	}
	if got := payRows(mine.ToPay); !slices.Equal(got, wantPay) {
		t.Fatalf("to pay = %+v, want %+v", got, wantPay)
	}
	if mine.ToPay[0].RefID != waiting.ID || mine.ToPay[1].RefID != onDay.ID || mine.ToPay[0].RefKind != budget.ItemBill {
		t.Fatalf("to pay refs = %+v", mine.ToPay)
	}
	if got := mine.LookAhead.Points[0]; got.Balance != 100000-12000 {
		t.Fatalf("first point = %+v", got)
	}
	agree(t, fd)
}

// TestPredictedDueIsLabeled: an amount due worked out from a predicted
// balance carries Predicted in the look-ahead, and step 3 and the look-ahead
// name it the same way.
func TestPredictedDueIsLabeled(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-16", 250000)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -30000, "2026-11-15")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 20, MinPaymentCents: ptr[money.Cents](2500)}))
	f.entry(card, "2026-11-18", -4000, "Garden center")

	fd := f.financeDay(f.jordan, "")
	mine := f.panelDay(fd, f.jordan)
	i := slices.IndexFunc(mine.ToPay, func(p accounts.PayItem) bool { return p.Predicted })
	if i < 0 || mine.ToPay[i].RefKind != budget.ItemDue || mine.ToPay[i].RefID != card {
		t.Fatalf("to pay = %+v", mine.ToPay)
	}
	predicted := mine.ToPay[i]
	var due *budget.Item
	for _, g := range mine.LookAheadItems {
		for i := range g {
			if g[i].Kind == budget.ItemDue && g[i].RefID == card && g[i].On.Equal(predicted.On) {
				due = &g[i]
			}
		}
	}
	if due == nil || !due.Predicted || due.Expected || due.Amount != -predicted.Amount {
		t.Fatalf("look-ahead due = %+v", due)
	}
	agree(t, fd)
}

// TestOtherGroupsBillOnASharedAccount: Casey and Riley's bill, paid by Casey
// from the account Jordan and Casey share, comes off Jordan's view of that
// panel too, without names.
func TestOtherGroupsBillOnASharedAccount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.days(f.casey, 1, 15)
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsEdit)
	f.balance(joint, "2026-12-16", 100000)
	flat, err := f.sp.CreateGroup(f.ctx, f.casey, "Flat")
	f.check(err)
	_, err = f.sp.AddMember(f.ctx, f.casey, flat.ID, f.riley)
	f.check(err)
	water, err := f.sp.CreateBillType(f.ctx, f.casey, flat.ID, "Water",
		[]money.Portion{{Person: f.casey, BP: 5000}, {Person: f.riley, BP: 5000}})
	f.check(err)
	rec := f.monthly(f.casey, "Water Co", 6000, "2027-01-20",
		splits.SplitInput{GroupID: flat.ID, BillTypeID: water.ID, Payer: f.casey})
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.casey, rec, &joint))

	jc := []money.PersonID{f.jordan, f.casey}
	jordanFD, caseyFD := f.financeDay(f.jordan, ""), f.financeDay(f.casey, "")
	jordan, casey := f.panelDay(jordanFD, jc...), f.panelDay(caseyFD, jc...)
	for name, p := range map[string]accounts.PanelDay{"Jordan": jordan, "Casey": casey} {
		if got := pointAt(t, p.LookAhead.Points, "2027-02-01"); got.Balance != 100000-6000 {
			t.Fatalf("%s's joint panel on Feb 1 = %+v", name, got)
		}
	}
	var found bool
	for _, g := range jordan.LookAheadItems {
		for _, it := range g {
			if it.Label == "Water Co" || it.RefID != 0 && it.Kind == budget.ItemBill {
				t.Fatalf("Jordan sees a named item: %+v", it)
			}
			if it.On.Equal(day("2027-01-20")) {
				found = true
				if it != (budget.Item{AccountID: joint, On: day("2027-01-20"), Amount: -6000, Label: accounts.LabelSplitBill, Expected: true,
					Kind: budget.ItemBill}) {
					t.Fatalf("Jordan's item = %+v", it)
				}
			}
		}
	}
	if !found {
		t.Fatalf("Jordan's items = %+v, want the split bill on Jan 20", jordan.LookAheadItems)
	}
	if jordan.Summary.Bills != 0 || len(jordan.PossibleBillPayments) != 0 {
		t.Fatalf("Jordan's summary = %+v, bill payments %+v", jordan.Summary, jordan.PossibleBillPayments)
	}
	agree(t, jordanFD)
	agree(t, caseyFD)
}

// TestStalePicksAreAbsent: a pick that can no longer pay is read as no pick. A
// default paying account that became a card no longer takes items, and a
// split's pick on an account its payer can no longer edit no longer places
// the bill there.
func TestStalePicksAreAbsent(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	mine := []money.PersonID{f.jordan}
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	f.check(f.svc.SetBudget(f.ctx, f.jordan, mine, nil, &savings))
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, savings, accounts.AccountUpdate{Kind: ptr(accounts.KindCard)}))
	own := f.oneTime(f.jordan, accounts.BillInput{Name: "Utility Co", Expected: 12000, FirstOn: day("2026-12-22")},
		splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan})

	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsEdit)
	rec := f.monthly(f.casey, "Power Co", 10000, "2027-01-20",
		splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.casey})
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.casey, rec, &joint))
	f.share(joint, f.casey, accounts.RightsView)

	fd := f.financeDay(f.jordan, "")
	items := func(p accounts.PanelDay) map[string]budget.Item {
		out := map[string]budget.Item{}
		for _, g := range p.LookAheadItems {
			for _, it := range g {
				out[it.Kind+" "+it.On.Format("2006-01-02")] = it
			}
		}
		return out
	}
	m := items(f.panelDay(fd, f.jordan))
	if it, ok := m[budget.ItemBill+" 2026-12-22"]; !ok || it.RefID != own.ID || it.AccountID != f.everyday {
		t.Fatalf("Jordan's own bill = %+v, want it on checking, not the card", it)
	}
	if it, ok := m[budget.ItemShare+" 2027-01-20"]; !ok || it.Amount != -6000 {
		t.Fatalf("Jordan's share of Casey's bill = %+v, want it in Mine", it)
	}
	for k := range items(f.panelDay(fd, f.jordan, f.casey)) {
		if strings.HasPrefix(k, budget.ItemBill) {
			t.Fatalf("the joint panel still pays Casey's bill: %s", k)
		}
	}
	agree(t, fd)
}

// TestDueDatesNotStoredNameTheirBill: a due date that is not stored has
// no ID, so its items name the bill. Two on one date
// stay apart, and an anonymous bill is the only one with no reference.
func TestDueDatesNotStoredNameTheirBill(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-16", 100000)
	power := f.monthly(f.jordan, "Power Co", 10000, "2027-01-20",
		splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan})
	water := f.monthly(f.jordan, "Water Co", 6000, "2027-01-20",
		splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan})

	fd := f.financeDay(f.jordan, "")
	got := map[string]budget.Item{}
	for _, g := range f.panelDay(fd, f.jordan).LookAheadItems {
		for _, it := range g {
			if it.On.Equal(day("2027-01-20")) && it.Kind == budget.ItemBill {
				got[it.Label] = it
			}
		}
	}
	if it := got["Power Co"]; it.RefID != 0 || it.BillID != power || it.Amount != -10000 {
		t.Fatalf("Power Co item = %+v, want bill %d", it, power)
	}
	if it := got["Water Co"]; it.RefID != 0 || it.BillID != water || it.Amount != -6000 {
		t.Fatalf("Water Co item = %+v, want bill %d", it, water)
	}
	agree(t, fd)
}

// TestAnonymousSplitBillInStepThree: Casey and Riley's bill, paid by Casey from
// the account Jordan and Casey share and due before Jordan's next finance day,
// is in Jordan's step 3 as "Split bill" with no bill, no share and no
// reference.
func TestAnonymousSplitBillInStepThree(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsEdit)
	f.balance(joint, "2026-12-16", 100000)
	flat, err := f.sp.CreateGroup(f.ctx, f.casey, "Flat")
	f.check(err)
	_, err = f.sp.AddMember(f.ctx, f.casey, flat.ID, f.riley)
	f.check(err)
	water, err := f.sp.CreateBillType(f.ctx, f.casey, flat.ID, "Water",
		[]money.Portion{{Person: f.casey, BP: 5000}, {Person: f.riley, BP: 5000}})
	f.check(err)
	rec := f.monthly(f.casey, "Water Co", 6000, "2026-12-20",
		splits.SplitInput{GroupID: flat.ID, BillTypeID: water.ID, Payer: f.casey})
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.casey, rec, &joint))

	fd := f.financeDay(f.jordan, "")
	jc := f.panelDay(fd, f.jordan, f.casey)
	i := slices.IndexFunc(jc.ToPay, func(p accounts.PayItem) bool { return p.On.Equal(day("2026-12-20")) })
	if i < 0 {
		t.Fatalf("Jordan's joint step 3 = %+v, want the split bill on Dec 20", jc.ToPay)
	}
	it := jc.ToPay[i]
	if it.Kind != accounts.PayBill || it.Name != accounts.LabelSplitBill || it.Bill != nil || it.Share != 0 ||
		it.Amount != 6000 || it.RefKind != budget.ItemBill || it.RefID != 0 || it.BillID != nil {
		t.Fatalf("Jordan's split bill = %+v", it)
	}
	agree(t, fd)
}

// matchedItems returns the step 3 items with a match.
func matchedItems(items []accounts.PayItem) []accounts.PayItem {
	var out []accounts.PayItem
	for _, it := range items {
		if it.Match != nil {
			out = append(out, it)
		}
	}
	return out
}

func TestStep3ListsMatches(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2027-08-01", 500000)
	_, car := f.carInsurance()
	f.expected(f.everyday, "2027-08-04", -4500, "Water", accounts.RepeatMonthly)
	water := f.tx(f.everyday, "2027-08-04", -4500, "CITY WATER")
	f.suggestRun(f.jordan)
	if m := f.matchOf(f.jordan, f.everyday, water); m == nil || m.State != accounts.MatchPaid {
		t.Fatalf("water match = %+v", m)
	}

	// The finance day of Aug 1 lists both: step 3 runs Aug 1 to 14.
	fd := f.financeDay(f.jordan, "")
	got := matchedItems(f.panelDay(fd, f.jordan).ToPay)
	if len(got) != 2 {
		t.Fatalf("matched items on Aug 1 = %+v", got)
	}
	ins, wat := got[0], got[1]
	if ins.Name != "Car insurance" || !ins.On.Equal(day("2027-08-02")) || ins.Amount != 128400 || !ins.Covered ||
		ins.Overdue || ins.Expected || ins.Transaction == nil || ins.Transaction.ID != car ||
		ins.Match == nil || ins.Match.State != accounts.MatchDifferent || ins.Match.Expected != -120000 {
		t.Fatalf("car insurance item = %+v, match %+v", ins, ins.Match)
	}
	if wat.Name != "Water" || wat.Amount != 4500 || !wat.Covered || wat.Match == nil || wat.Match.State != accounts.MatchPaid {
		t.Fatalf("water item = %+v", wat)
	}
	agree(t, fd)

	// The next two finance days list the different one only, also opened as
	// a past finance day.
	carOnly := func(fd accounts.FinanceDay, state string) {
		t.Helper()
		got := matchedItems(f.panelDay(fd, f.jordan).ToPay)
		if len(got) != 1 || got[0].Transaction.ID != car || got[0].Match.State != state {
			t.Fatalf("matched items on %s = %+v", fd.On.Format("2006-01-02"), got)
		}
	}
	f.today("2027-08-16")
	carOnly(f.financeDay(f.jordan, ""), accounts.MatchDifferent)
	f.today("2027-09-02")
	fd = f.financeDay(f.jordan, "")
	carOnly(fd, accounts.MatchDifferent)
	carOnly(f.financeDay(f.jordan, "2027-08-15"), accounts.MatchDifferent)
	agree(t, fd)
	// It sorts with the overdue items, ahead of the coming water bill.
	if first := f.panelDay(fd, f.jordan).ToPay[0]; first.Match == nil {
		t.Fatalf("first item on Sep 1 = %+v", first)
	}

	// Got it leaves the offer in place; the answer clears it.
	f.check(f.svc.UpdateMatch(f.ctx, f.jordan, car, accounts.MatchUpdate{Acknowledge: true}))
	carOnly(f.financeDay(f.jordan, ""), accounts.MatchOffer)
	f.check(f.svc.UpdateMatch(f.ctx, f.jordan, car, accounts.MatchUpdate{Amount: ptr("keep")}))
	if got := matchedItems(f.panelDay(f.financeDay(f.jordan, ""), f.jordan).ToPay); len(got) != 0 {
		t.Fatalf("matched items after the answer = %+v", got)
	}
	// Its own finance day still lists it, now done.
	got = matchedItems(f.panelDay(f.financeDay(f.jordan, "2027-08-01"), f.jordan).ToPay)
	if len(got) != 2 || got[0].Match.State != accounts.MatchDone {
		t.Fatalf("matched items on Aug 1 after the answer = %+v", got)
	}
}

// TestUpcomingFinanceDay: the finance day after the current one shows the
// look-ahead's balance that day, what falls due from it on, and the current
// period through today. What is overdue or due before it stays off its list
// and out of its balance.
func TestUpcomingFinanceDay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-16", 300000)
	f.tx(f.everyday, "2026-12-14", -900, "Before the period")
	f.tx(f.everyday, "2026-12-15", -4500, "Grocer")

	// Two cards due on the 10th: one owes what it owes that day, one has a
	// planned payment.
	card := f.manualOf(f.jordan, accounts.KindCard, "Visa", -20000, "2026-12-10")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 10, MinPaymentCents: ptr[money.Cents](2500)}))
	planned := f.manualOf(f.jordan, accounts.KindCard, "Store card", -30000, "2026-12-10")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, planned, accounts.Details{DueDay: 10, MinPaymentCents: ptr[money.Cents](2500)}))
	f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, planned, day("2027-01-10"), ptr[money.Cents](12000)))
	// A loan due on the 5th.
	loan := f.manualOf(f.jordan, accounts.KindLoan, "Car loan", -500000, "2026-12-10")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, accounts.Details{DueDay: 5, PaymentCents: ptr[money.Cents](25000), TermMonths: ptr(36)}))

	// Pay counts toward the first finance day on or after it: the 15th's is
	// the current day's, the 21st's and the 1st's this one's, the 7th's the
	// next one's. The 15th's, a day late, and the 16th's, today, are still
	// expected.
	for _, d := range []int{15, 16, 21, 1, 7} {
		in := pay("Pay " + strconv.Itoa(d))
		in.Day1, in.Amount = d, money.Cents(100*d)
		_, err := f.svc.AddPaySource(f.ctx, f.jordan, f.everyday, in)
		f.check(err)
	}

	f.expected(f.everyday, "2026-11-20", -1000, "Overdue gym", accounts.RepeatNone)
	f.expected(f.everyday, "2026-12-28", -2000, "This period", accounts.RepeatNone)
	f.expected(f.everyday, "2027-01-04", -6000, "Phone", accounts.RepeatNone)
	f.expected(f.everyday, "2027-01-15", -7000, "Next period", accounts.RepeatNone)
	// Casey's bill later this period is not paid yet: Jordan's share comes off. One
	// that Casey has paid takes nothing off.
	f.oneTime(f.casey, accounts.BillInput{Name: "Utility Co", Expected: 12000, FirstOn: day("2026-12-22")},
		splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.casey})
	f.bill(f.casey, "2026-12-23", 9000)

	now := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	fd := f.financeDay(f.jordan, "2027-01-01")
	if !fd.Upcoming || fd.LookAheadShown || !fd.On.Equal(day("2027-01-01")) || !fd.Next.Equal(day("2027-01-15")) ||
		fd.Period != (budget.Period{Start: day("2026-12-15"), End: day("2026-12-31")}) {
		t.Fatalf("finance day = %+v", fd)
	}
	p := f.panelDay(fd, f.jordan)
	want := []payRow{
		{Kind: accounts.PayBill, On: "2027-01-04", Name: "Phone", Amount: 6000, Expected: true},
		{Kind: accounts.PayDue, On: "2027-01-05", Name: "Car loan", Amount: 25000},
		{Kind: accounts.PayDue, On: "2027-01-10", Name: "Store card", Amount: 12000},
		{Kind: accounts.PayDue, On: "2027-01-10", Name: "Visa"},
	}
	if got := payRows(p.ToPay); !slices.Equal(got, want) {
		t.Fatalf("to pay = %+v, want %+v", got, want)
	}
	if !p.ToPay[3].AmountUnknown || p.ToPay[2].AmountUnknown {
		t.Fatalf("unknown amounts = %+v", p.ToPay)
	}
	u := p.Upcoming
	if u == nil || u.ToPay != 43000 || u.Unknown != 1 || !u.Expected || u.Predicted {
		t.Fatalf("upcoming = %+v", u)
	}
	// 3000 less the overdue 10, this period's 20 and 72 of the 120 bill, and
	// the 53 of pay late or still to come.
	if u.Balance != pointAt(t, now.LookAhead.Points, "2027-01-01") || u.Balance.Balance != 300000-1000-2000-7200+5300 {
		t.Fatalf("balance = %+v", u.Balance)
	}
	var names []string
	for _, it := range u.Pay {
		names = append(names, it.Label)
	}
	if !slices.Equal(names, []string{"Pay 16", "Pay 21", "Pay 1"}) || u.PayTotal != 3800 || p.Summary.In != 0 {
		t.Fatalf("pay = %v, %d, in %d", names, u.PayTotal, p.Summary.In)
	}
	if p.Summary.Spending != 4500 || p.Summary.Bills != 0 {
		t.Fatalf("the period so far = %+v", p.Summary)
	}
	if now.Upcoming != nil || len(p.LookAhead.Points) != 0 {
		t.Fatal("the upcoming values and the look-ahead are on the wrong day")
	}
	// A day inside the upcoming period opens it too.
	if fd := f.financeDay(f.jordan, "2027-01-14"); !fd.Upcoming {
		t.Fatalf("Jan 14 opens %v", fd.On)
	}
	if past := f.financeDay(f.jordan, "2026-12-01"); past.Upcoming || past.LookAheadShown {
		t.Fatalf("past = %+v", past)
	}
}

// TestAfterThisFinanceDay: money spent from checking comes off the spending
// amount, since it has left the balance; card charges since the finance day
// are still to pay; and everything step 3 lists comes off, up to an amount
// due on the next finance day itself.
func TestAfterThisFinanceDay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-22")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-22", 300000)
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, cents(40000), nil))
	f.tx(f.everyday, "2026-12-14", -7700, "Last period")
	f.tx(f.everyday, "2026-12-15", -20000, "Grocer")
	f.tx(f.everyday, "2026-12-21", -10000, "Fuel")
	at := func() accounts.PanelDay { return f.panelDay(f.financeDay(f.jordan, ""), f.jordan) }

	// $300 of $400 spent from checking: $100 is left to take off.
	p := at()
	if p.LookAhead.Points[0].Balance != 290000 || p.After.Balance != 290000 || !p.After.Expected {
		t.Fatalf("part spent: first point %+v, after %+v", p.LookAhead.Points[0], p.After)
	}

	// A card owing $50 on the finance day, due on the next one. The $60
	// charged since is spent from the amount but still to pay.
	visa := f.card(f.jordan, "Visa", 1)
	f.balance(visa, "2026-12-15", -5000)
	f.balance(visa, "2026-12-22", -11000)
	f.tx(visa, "2026-12-15", -1000, "In the finance day's balance")
	f.tx(visa, "2026-12-20", -6000, "Shoes")
	f.expected(f.everyday, "2026-12-27", -6500, "Phone", accounts.RepeatNone)
	f.expected(f.everyday, "2027-01-01", -9900, "Next period", accounts.RepeatNone)
	in := pay("Salary")
	in.Day1, in.Amount = 28, 200000
	_, err := f.svc.AddPaySource(f.ctx, f.jordan, f.everyday, in)
	f.check(err)
	p = at()
	want := []payRow{
		{Kind: accounts.PayBill, On: "2026-12-27", Name: "Phone", Amount: 6500, Expected: true},
		{Kind: accounts.PayDue, On: "2027-01-01", Name: "Visa", Amount: 5000},
	}
	if got := payRows(p.ToPay); !slices.Equal(got, want) {
		t.Fatalf("to pay = %+v, want %+v", got, want)
	}
	// Left of the amount: 40000 - 30000 - 7000 = 3000. Card charges: 6000.
	if got := p.LookAhead.Points[0].Balance; got != 300000-3000-6000 {
		t.Fatalf("first point = %d, items %+v", got, p.LookAheadItems[0])
	}
	if p.After.Balance != 300000-3000-6000-6500-5000 {
		t.Fatalf("after = %+v", p.After)
	}
	if up := f.panelDay(f.financeDay(f.jordan, "2027-01-01"), f.jordan); up.Upcoming.Balance != p.LookAhead.Points[1] {
		t.Fatalf("upcoming %+v, look-ahead %+v", up.Upcoming.Balance, p.LookAhead.Points[1])
	}

	// Over the amount: nothing is left of it, and the card charges stay.
	f.tx(f.everyday, "2026-12-22", -50000, "Sofa")
	if got := at().LookAheadItems[0]; len(got) != 1 || got[0].Label != accounts.LabelCardCharges || got[0].Amount != -6000 {
		t.Fatalf("overspent items = %+v", got)
	}
	agree(t, f.financeDay(f.jordan, ""))
}

// TestCardChargesCountOnce: a card's next amount due that belongs to a later
// finance day is today's balance, so it holds the charges made since. They
// come off on its due date only, but After this finance day still counts them.
func TestCardChargesCountOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-22")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-22", 300000)
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, cents(40000), nil))
	visa := f.card(f.jordan, "Visa", 10)
	f.balance(visa, "2026-12-15", -50000)
	f.balance(visa, "2026-12-22", -56000)
	f.tx(visa, "2026-12-20", -6000, "Shoes")

	p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if len(p.ToPay) != 0 {
		t.Fatalf("to pay = %+v", payRows(p.ToPay))
	}
	// $340 of the budget is left today, and the card's $560 on Jan 10.
	if got := p.LookAhead.Points[0].Balance; got != 300000-34000 {
		t.Errorf("first point = %d, items %+v", got, p.LookAheadItems[0])
	}
	if got := pointAt(t, p.LookAhead.Points, "2027-01-15"); got.Balance != 300000-34000-56000-2*40000 {
		t.Errorf("Jan 15 = %+v", got)
	}
	if p.After.Balance != 300000-34000-6000 {
		t.Errorf("after = %+v", p.After)
	}
}
