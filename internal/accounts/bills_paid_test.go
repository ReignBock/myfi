package accounts_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// paidIn returns what was paid in a month as who sees it.
func (f *linkFixture) paidIn(who money.PersonID, month string) accounts.PaidMonth {
	f.t.Helper()
	m, err := months.Parse(month)
	f.check(err)
	v, err := f.svc.PaidBills(f.ctx, who, &m)
	f.check(err)
	return v
}

// wantPaidIn checks the paid due dates of a month as who sees them, each as "date name
// amount status split". It also checks them against the page of every bill, and the totals
// against the rows.
func (f *linkFixture) wantPaidIn(who money.PersonID, month string, want ...string) {
	f.t.Helper()
	v := f.paidIn(who, month)
	got, rows := []string{}, []string{}
	billsPaid, cards := accounts.PaidTotal{}, accounts.PaidTotal{}
	hasCard := false
	for _, p := range v.Bills {
		amount, _ := p.Amount()
		text := "-"
		if amount != nil {
			text = fmt.Sprint(*amount)
			total := billsPaid
			if p.Bill.Kind == accounts.KindCard {
				total = cards
			}
			total[p.Due.Currency] += *amount
		}
		hasCard = hasCard || p.Bill.Kind == accounts.KindCard
		got = append(got, strings.TrimSpace(fmt.Sprintf("%s %s %s %s %s", p.Due.On.Format("01-02"), p.Bill.Name, text, p.Due.Status, p.GroupName)))
		rows = append(rows, dueText(p.Bill.ID, p.Due))
	}
	if !slices.Equal(got, want) {
		f.t.Fatalf("%s for %d =\n%s\nwant\n%s", month, who, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if fmt.Sprint(v.BillsPaid) != fmt.Sprint(billsPaid) || hasCard != (v.CardPayments != nil) || hasCard && fmt.Sprint(v.CardPayments) != fmt.Sprint(cards) {
		f.t.Errorf("%s totals %v and %v, want those of the rows, %v and %v", month, v.BillsPaid, v.CardPayments, billsPaid, cards)
	}
	ids, err := f.db.Query(f.ctx, `select id from bills order by id`)
	f.check(err)
	var all []int64
	for ids.Next() {
		var id int64
		f.check(ids.Scan(&id))
		all = append(all, id)
	}
	f.check(ids.Err())
	var pages []string
	for _, id := range all {
		_, dues, err := f.svc.GetBill(f.ctx, who, id)
		if err != nil {
			continue
		}
		for _, d := range dues {
			if (d.Status == accounts.BillPaid || d.Status == accounts.BillClosed) && months.Of(d.On).String() == month {
				pages = append(pages, dueText(id, d))
			}
		}
	}
	for _, r := range rows {
		if !slices.Contains(pages, r) {
			f.t.Errorf("%s has %q, which no page shows: %q", month, r, pages)
		}
	}
	for _, r := range pages {
		if !slices.Contains(rows, r) && !strings.HasSuffix(r, " closed") {
			f.t.Errorf("%s misses %q of a page", month, r)
		}
	}
}

func dueText(bill int64, d accounts.BillDue) string {
	amount := "-"
	if c := d.PaidAmount(); c != nil {
		amount = fmt.Sprint(*c)
	}
	return fmt.Sprintf("%d %s %d %s %s %s", bill, d.ScheduledOn.Format(time.DateOnly), d.PaymentNumber, d.Currency, amount, d.Status)
}

// TestPaidBills: every kind of bill is in the month it was due, at what was paid.
func TestPaidBills(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	paid := func(bill int64, on string, amount money.Cents) {
		t.Helper()
		f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Actual: &amount}))
	}
	monthly := f.addBill(f.jordan, phone("2026-10-20")).ID
	paid(monthly, "2026-10-20", 6100)
	f.linkDue(f.jordan, f.tx(f.everyday, "2026-12-02", -6500, "PHONE CO"), monthly, "2026-11-20") // late
	yearly := phone("2026-11-05")
	yearly.Name, yearly.Repeat = "Car insurance", bills.Yearly
	paid(f.addBill(f.jordan, yearly).ID, "2026-11-05", 90000)
	once := f.addBill(f.jordan, plumber("2026-11-10")).ID
	f.must(f.changeDue(f.jordan, once, "2026-11-10", accounts.DueInput{Closed: ptr(true)}))
	gone := f.addBill(f.jordan, utilities("2026-11-13")).ID
	f.check(f.svc.RemoveDue(f.ctx, f.jordan, gone, day("2026-11-13")))
	euros := currencyBill(bills.Monthly, 9000)
	euros.PaidFrom, euros.Name, euros.FirstOn = ptr(f.inEuros()), "Villa", day("2026-11-25")
	paid(f.addBill(f.jordan, euros).ID, "2026-11-25", 9100)

	f.wantPaidIn(f.jordan, "2026-10", "10-20 Phone 6100 paid")
	f.wantPaidIn(f.jordan, "2026-11", "11-05 Car insurance 90000 paid", "11-10 Plumber 20000 closed", "11-20 Phone 6500 paid", "11-25 Villa 9100 paid")
	f.wantPaidIn(f.jordan, "2026-12")
	f.wantPaidIn(f.jordan, "2030-01")
	f.wantPaidIn(f.casey, "2026-11")
	v := f.paidIn(f.jordan, "2026-11")
	if v.BillsPaid["USD"] != 116500 || v.BillsPaid["EUR"] != 9100 {
		t.Errorf("total = %v", v.BillsPaid)
	}
	if v.First.String() != "2026-10" || v.Last.String() != "2026-12" {
		t.Errorf("months %s to %s", v.First, v.Last)
	}
	if v := f.paidIn(f.casey, "2026-11"); v.First.String() != "2026-12" || v.Last.String() != "2026-12" {
		t.Errorf("nothing paid: months %s to %s", v.First, v.Last)
	}
	paid(monthly, "2026-12-20", 6500)
	ahead := f.addBill(f.casey, phone("2027-01-05")).ID
	f.must(f.changeDue(f.casey, ahead, "2027-01-05", accounts.DueInput{Actual: cents(6500)}))
	if v := f.paidIn(f.casey, "2027-01"); v.First.String() != "2026-12" || v.Last.String() != "2027-01" {
		t.Errorf("paid ahead: months %s to %s", v.First, v.Last)
	}
	f.moveTo("2027-02-10")
	if v := f.paidIn(f.jordan, "2027-02"); v.Last.String() != "2027-02" {
		t.Errorf("last month = %s, want this one", v.Last)
	}
}

// TestPaidBillsMonths: the months go back as far as the due dates of cards, loans and
// promotions are complete.
func TestPaidBillsMonths(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, phone("2026-11-20")).ID
	for _, on := range []string{"2026-11-20", "2026-12-20"} {
		f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Actual: cents(6500)}))
	}
	for _, c := range []struct{ today, first, before string }{
		{"2027-11-01", "2026-11", "2026-10"},
		{"2027-11-02", "2026-12", "2026-11"},
	} {
		f.moveTo(c.today)
		if v := f.paidIn(f.jordan, "2027-01"); v.First.String() != c.first {
			t.Errorf("on %s the first month = %s, want %s", c.today, v.First, c.first)
		}
		m, err := months.Parse(c.before)
		f.check(err)
		if _, err := f.svc.PaidBills(f.ctx, f.jordan, &m); validationField(err) != "month" {
			t.Errorf("on %s, %s: %v", c.today, c.before, err)
		}
	}
	if _, err := f.svc.PaidBills(f.ctx, f.jordan, &months.Month{}); validationField(err) != "month" {
		t.Errorf("no month: %v", err)
	}
}

// TestPaidCardAndItsBills: a bill charged to a card and the payment of that card are in
// two totals.
func TestPaidCardAndItsBills(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.visa()
	bill := f.addBill(f.jordan, f.paidFrom(phone("2026-11-10"), card)).ID
	f.linkDue(f.jordan, f.tx(card, "2026-11-10", -6500, "PHONE CO"), bill, "2026-11-10")
	f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day("2026-11-20"), cents(6500)))
	f.pay(card, "2026-11-18", 6500)
	f.wantPaidIn(f.jordan, "2026-11", "11-10 Phone 6500 paid", "11-20 Visa 6500 paid")
	v := f.paidIn(f.jordan, "2026-11")
	if v.BillsPaid["USD"] != 6500 || v.CardPayments["USD"] != 6500 {
		t.Errorf("totals = %v and %v", v.BillsPaid, v.CardPayments)
	}
}

// TestPaidLoanCountsOnce: a loan's month is one row whoever paid it, and a month that
// stays on a bill that moved to the loan is there once.
func TestPaidLoanCountsOnce(t *testing.T) {
	t.Parallel()
	t.Run("two payers", func(t *testing.T) {
		f := newLinkFixture(t)
		loan := f.oldLoan(nil)
		f.split(f.jordan, f.billOf(loan), f.halves("2026-11-15"))
		f.pay(loan, "2026-11-10", 100000)
		f.wantPaidIn(f.jordan, "2026-11") // paid in part
		f.pay(loan, "2026-11-12", 85000)
		for _, who := range []money.PersonID{f.jordan, f.casey} {
			f.wantPaidIn(who, "2026-11", "11-15 Mortgage 185000 paid House")
		}
	})
	t.Run("moved bill", func(t *testing.T) {
		f := newLinkFixture(t)
		bill, loan := f.movable()
		f.must(f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan))
		f.wantPaidIn(f.jordan, "2026-10", "10-15 Mortgage 185000 paid")
		f.wantPaidIn(f.jordan, "2026-11", "11-18 Home payment 180000 paid House")
		// Riley sees the loan and not the bill.
		f.share(loan, f.riley, accounts.RightsView)
		f.wantPaidIn(f.riley, "2026-11", "11-15 Mortgage 185000 closed")
	})
	t.Run("paid another way", func(t *testing.T) {
		f := newLinkFixture(t)
		loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000})
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-10-15"), accounts.DueItem{}))
		f.wantPaidIn(f.jordan, "2026-10", "10-15 Mortgage 185000 closed")
	})
}

// TestPaidBillsSight: each person sees what the bill's page shows them.
func TestPaidBillsSight(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	bill := f.addBill(f.jordan, f.paidFrom(phone("2026-10-05"), f.everyday)).ID
	f.split(f.jordan, bill, f.halves("2026-11-05"))
	for _, on := range []string{"2026-10-05", "2026-11-05", "2026-12-05"} {
		f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Actual: cents(6500)}))
	}
	check := func(who money.PersonID, october, november []string) {
		t.Helper()
		f.wantPaidIn(who, "2026-10", october...)
		f.wantPaidIn(who, "2026-11", november...)
	}
	alone, shared := []string{"10-05 Phone 6500 paid"}, []string{"11-05 Phone 6500 paid House"}
	check(f.jordan, alone, shared)
	check(f.casey, nil, shared)
	check(f.riley, nil, nil)
	if v := f.paidIn(f.casey, "2026-11"); v.First.String() != "2026-11" || len(v.Bills[0].Portions) != 2 {
		t.Errorf("Casey's first month = %s, portions %v", v.First, v.Bills[0].Portions)
	}

	f.share(f.everyday, f.riley, accounts.RightsView)
	check(f.riley, nil, []string{"11-05 Split bill 6500 paid"})
	f.exec(`update accounts set hidden = true where id = $1`, f.everyday)
	check(f.riley, nil, nil)
	check(f.casey, nil, shared)
	f.exec(`update accounts set hidden = false where id = $1`, f.everyday)

	f.endSplit(bill)
	check(f.jordan, alone, shared)
	check(f.casey, nil, nil)
	check(f.riley, alone, []string{"11-05 Phone 6500 paid"})
	f.splitBill(bill, "2026-12-05")
	f.leave(f.casey)
	f.wantPaidIn(f.casey, "2026-12")
}

// TestPaidCardPayments: Card payments has all the money linked to a card, each cent once:
// at its due date, or on the day it was paid when it counts toward none.
func TestPaidCardPayments(t *testing.T) {
	t.Parallel()
	plan := func(f *linkFixture, card int64, on string, amount money.Cents) {
		f.t.Helper()
		f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day(on), &amount))
	}
	total := func(f *linkFixture, want money.Cents, in ...string) {
		f.t.Helper()
		var sum money.Cents
		for _, m := range in {
			sum += f.paidIn(f.jordan, m).CardPayments["USD"]
		}
		if sum != want {
			f.t.Errorf("card payments = %d, want %d", sum, want)
		}
	}
	t.Run("only on finance days", func(t *testing.T) {
		f, visa := cardPaid(t, accounts.CardPaymentFinanceDay, nil)
		f.pay(visa, "2026-12-22", 50000)
		f.wantPaidIn(f.jordan, "2026-12", "12-22 Visa 50000 paid")
		// The finance day is past, and the payment stays where it was.
		f.today("2027-01-02")
		f.wantPaidIn(f.jordan, "2026-12", "12-22 Visa 50000 paid")
		f.balance(visa, "2027-01-01", -6000)
		f.pay(visa, "2027-01-02", 6000)
		total(f, 56000, "2026-12", "2027-01")
	})
	t.Run("a finance day paid in part", func(t *testing.T) {
		f, visa := cardPaid(t, accounts.CardPaymentFinanceDay, nil)
		f.pay(visa, "2026-12-22", 20000)
		f.wantPaidIn(f.jordan, "2026-12")
		f.today("2027-01-02")
		f.wantPaidIn(f.jordan, "2026-12", "12-22 Visa 20000 paid")
	})
	t.Run("only by due date", func(t *testing.T) {
		f := newLinkFixture(t)
		card := f.visa()
		plan(f, card, "2026-11-20", 6500)
		f.pay(card, "2026-11-18", 6500)
		f.wantPaidIn(f.jordan, "2026-11", "11-20 Visa 6500 paid")
	})
	t.Run("both in one month, and more than the amount due", func(t *testing.T) {
		f := newLinkFixture(t)
		f.today("2026-11-25")
		card := f.visa()
		plan(f, card, "2026-11-20", 6500)
		f.pay(card, "2026-11-18", 8000)
		f.pay(card, "2026-11-18", 1000)
		f.pay(card, "2026-11-22", 3000)
		f.wantPaidIn(f.jordan, "2026-11", "11-18 Visa 1500 paid", "11-18 Visa 1000 paid", "11-20 Visa 6500 paid", "11-22 Visa 3000 paid")
		total(f, 12000, "2026-11")
		_, dues := f.readBill(f.jordan, f.billOf(card))
		for _, d := range dues {
			if d.PaymentNumber > 0 && (d.Can != accounts.DueActions{} || len(d.Links) != 1) {
				t.Errorf("payment %+v", d)
			}
		}
	})
	t.Run("a payment for a due date of the next month", func(t *testing.T) {
		f := newLinkFixture(t)
		f.today("2026-12-22")
		card := f.visa()
		plan(f, card, "2026-12-20", 6500)
		f.pay(card, "2026-11-28", 7000)
		f.wantPaidIn(f.jordan, "2026-11", "11-28 Visa 500 paid")
		f.wantPaidIn(f.jordan, "2026-12", "12-20 Visa 6500 paid")
	})
	t.Run("paid another way", func(t *testing.T) {
		f := newLinkFixture(t)
		f.today("2026-11-25")
		card := f.visa()
		plan(f, card, "2026-11-20", 6500)
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, card, day("2026-11-20"), accounts.DueItem{}))
		f.pay(card, "2026-11-23", 2000)
		f.wantPaidIn(f.jordan, "2026-11", "11-20 Visa 6500 closed", "11-23 Visa 2000 paid")
	})
	t.Run("a typed payment and its bank record", func(t *testing.T) {
		f := newLinkFixture(t)
		card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
		f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 10, MinPaymentCents: ptr[money.Cents](2500)}))
		plan(f, card, "2026-11-10", 20000)
		f.must(f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-11-05"), Amount: 30000, Description: "Payment"}))
		f.pay(card, "2026-11-04", 30000)
		f.wantPaidIn(f.jordan, "2026-11", "11-04 Store card 10000 paid", "11-10 Store card 20000 paid")
	})
	t.Run("not on a loan", func(t *testing.T) {
		f := newLinkFixture(t)
		f.oldLoan(map[string]money.Cents{"2026-09-10": 185000, "2026-10-10": 200000})
		f.wantPaidIn(f.jordan, "2026-10", "10-15 Mortgage 185000 paid")
	})
}

// TestBillPlaces: every bill is on Upcoming or in Paid, or is with the stopped or with the
// older bills.
func TestBillPlaces(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-11-01")
	add := func(name string, repeat bills.Repeat, on string, shared bool) int64 {
		t.Helper()
		in := f.paidFrom(phone(on), f.everyday)
		if in.Name, in.Repeat = name, repeat; shared {
			in = f.shared(in)
		}
		return f.addBill(f.jordan, in).ID
	}
	settle := func(bill int64, on string, stop bool) {
		t.Helper()
		f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Actual: cents(6500)}))
		if stop {
			f.check(f.svc.StopBill(f.ctx, f.jordan, bill))
		}
	}
	add("Monthly", bills.Monthly, "2026-11-01", false)
	settle(add("Monthly, paid", bills.Monthly, "2026-10-20", false), "2026-10-20", false)
	settle(add("Yearly, stopped", bills.Yearly, "2026-10-20", false), "2026-10-20", true)
	f.check(f.svc.StopBill(f.ctx, f.jordan, add("Stopped, overdue", bills.Monthly, "2026-10-20", false)))
	add("Once, overdue", bills.Never, "2026-10-20", false)
	settle(add("Once, paid", bills.Never, "2026-10-20", false), "2026-10-20", false)
	f.must(f.changeDue(f.jordan, add("Once, another way", bills.Never, "2026-10-21", false), "2026-10-21", accounts.DueInput{Closed: ptr(true)}))
	settle(add("Once, split", bills.Never, "2026-10-20", true), "2026-10-20", false)
	settle(add("Split, stopped", bills.Monthly, "2026-10-20", true), "2026-10-20", true)
	f.visa()
	f.loan(f.jordan, "Car loan", 10, 33430)
	f.share(f.everyday, f.riley, accounts.RightsView)

	check := func(who money.PersonID, want map[accounts.BillPlace][]string) {
		t.Helper()
		list, err := f.svc.ListBills(f.ctx, who)
		f.check(err)
		got := map[accounts.BillPlace][]string{}
		inPaid := map[int64]bool{}
		first := f.paidFirst(who)
		for m := first.First; !first.Last.Before(m); m = m.Next() {
			for _, p := range f.paidIn(who, m.String()).Bills {
				inPaid[p.Bill.ID] = true
			}
		}
		for _, v := range list {
			got[v.Place] = append(got[v.Place], v.Name)
			if v.Place == accounts.PlacePaid && !inPaid[v.ID] || v.Place == accounts.PlaceOlder && inPaid[v.ID] {
				t.Errorf("%s is %s, in Paid %v", v.Name, v.Place, inPaid[v.ID])
			}
		}
		for _, names := range got {
			slices.Sort(names)
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("places for %d =\n%v\nwant\n%v", who, got, want)
		}
	}
	const split = "Split bill"
	upcoming := []string{"Car loan", "Monthly", "Monthly, paid", "Once, overdue", "Stopped, overdue", "Visa"}
	once := []string{"Once, another way", "Once, paid", "Once, split"}
	stopped := []string{"Split, stopped", "Yearly, stopped"}
	check(f.jordan, map[accounts.BillPlace][]string{"upcoming": upcoming, "paid": once, "stopped": stopped})
	riley := []string{"Monthly", "Monthly, paid", "Once, overdue", "Stopped, overdue"}
	check(f.riley, map[accounts.BillPlace][]string{"upcoming": riley, "paid": {"Once, another way", "Once, paid", split, split}, "stopped": {"Yearly, stopped"}})
	f.moveTo("2027-11-02")
	check(f.jordan, map[accounts.BillPlace][]string{"upcoming": upcoming, "older": once, "stopped": stopped})
	check(f.riley, map[accounts.BillPlace][]string{"upcoming": riley, "older": {"Once, another way", "Once, paid", split, split}, "stopped": {"Yearly, stopped"}})
}

// paidFirst returns what was paid this month as who sees it, with the first and last month.
func (f *linkFixture) paidFirst(who money.PersonID) accounts.PaidMonth {
	f.t.Helper()
	v, err := f.svc.PaidBills(f.ctx, who, nil)
	f.check(err)
	return v
}
