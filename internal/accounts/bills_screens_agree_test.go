package accounts_test

import (
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// waterAndLoan makes a bill of $138.40 monthly from October 25, paid from Everyday, and a
// loan of $1,850 on the 15th, due since November. It is December 10.
func (f *linkFixture) waterAndLoan() (water, loan, loanBill int64) {
	f.t.Helper()
	f.moveTo("2026-12-10")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-01", 900000)
	water = f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Harbor Water", Expected: 13840, FirstOn: day("2026-10-25"), Repeat: bills.Monthly}, f.everyday)).ID
	loan = f.syncedAccount(f.jordan, accounts.KindLoan, "Juniper Loan")
	f.exec(`update accounts set created_at = '2026-10-20' where id = $1`, loan)
	f.balance(loan, "2026-12-01", -25000000)
	f.enter(loan, mortgageTerms)
	return water, loan, f.billOf(loan)
}

// takenOff returns what Jordan's look-ahead takes off for a bill through January 31, by day.
func (f *linkFixture) takenOff(name string) map[string]money.Cents {
	f.t.Helper()
	out := map[string]money.Cents{}
	for _, p := range f.financeDay(f.jordan, "").Panels {
		for _, g := range p.LookAheadItems {
			for _, it := range g {
				if it.Kind != budget.ItemSpending && it.Label == name && it.On.Before(day("2027-02-01")) {
					out[it.On.Format(time.DateOnly)] -= it.Amount
				}
			}
		}
	}
	return out
}

// TestClosedBeforeSplitStaysCovered: a due date Paid another way ahead of time comes off no
// more, also when a group shares it since and its month has not come.
func TestClosedBeforeSplitStaysCovered(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	water, _, _ := f.waterAndLoan()
	for _, on := range []string{"2026-12-25", "2027-01-25"} {
		_, err := f.svc.UpdateDue(f.ctx, f.jordan, water, day(on), accounts.DueInput{Closed: ptr(true)})
		f.check(err)
	}
	f.split(f.jordan, water, f.halves("2027-01-25"))
	if got := f.takenOff("Harbor Water"); len(got) != 2 || got["2026-10-25"] != 13840 || got["2026-11-25"] != 13840 {
		t.Errorf("the look-ahead takes off %v, want October and November", got)
	}
}

// TestMonthPaidAheadIsClosedOnSplitLoan: a month paid ahead on the bill that moved to a loan
// is Paid another way on the loan from that day on, split or not.
func TestMonthPaidAheadIsClosedOnSplitLoan(t *testing.T) {
	t.Parallel()
	for _, split := range []bool{false, true} {
		f := newLinkFixture(t)
		water, loan, loanBill := f.waterAndLoan()
		if split {
			f.split(f.jordan, loanBill, f.halves("2026-12-15"))
		}
		_, err := f.svc.UpdateDue(f.ctx, f.jordan, water, day("2027-01-25"), accounts.DueInput{Actual: cents(13840)})
		f.check(err)
		f.must(f.svc.MoveBillToAccount(f.ctx, f.jordan, water, loan))
		for _, on := range []string{"2026-12-10", "2026-12-16", "2027-01-16"} {
			f.moveTo(on)
			f.generate()
			if d, ok := f.dueSeen(f.jordan, loanBill, "2027-01-15"); ok && d.Status != accounts.BillClosed || !ok && on > "2026-12-15" {
				t.Errorf("split %t, on %s: January 15 is %q (listed %t), want Paid another way", split, on, d.Status, ok)
			}
		}
	}
}

// TestMemberChangesEntryOfEarlierSplit: someone who sees a split loan can change who paid an
// entry that their group kept from an earlier split, as its page offers.
func TestMemberChangesEntryOfEarlierSplit(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	_, loan, loanBill := f.waterAndLoan()
	f.share(loan, f.casey, accounts.RightsView)
	f.split(f.jordan, loanBill, f.halves("2026-12-15"))
	f.generate()
	f.moveTo("2026-12-22")
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-12-15"), accounts.DueItem{}))
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, loanBill))
	f.split(f.jordan, loanBill, f.halves("2027-01-15"))
	if d, _ := f.dueSeen(f.casey, loanBill, "2026-12-15"); !d.Can.Payer {
		t.Fatalf("Casey is not offered who paid December 15: %+v", d.Can)
	}
	d, err := f.svc.UpdateDue(f.ctx, f.casey, loanBill, day("2026-12-15"), accounts.DueInput{Split: splits.EntryChange{Payer: ptr(f.casey)}})
	f.check(err)
	if d.Entry == nil || d.Entry.Payer != f.casey {
		t.Errorf("entry = %+v, want Casey as its payer", d.Entry)
	}
	f.check(f.svc.Share(f.ctx, f.jordan, loan, f.casey, ""))
	if _, err := f.svc.UpdateDue(f.ctx, f.casey, loanBill, day("2026-12-15"), accounts.DueInput{Split: splits.EntryChange{Payer: ptr(f.jordan)}}); !isNotFound(err) {
		t.Errorf("without the account: %v, want not found", err)
	}
}

// TestSplitBillFromEurosKeepsItsOverdueDates: a split bill is in US dollars also when its
// account is in euros since, so what is the owner's alone still comes off.
func TestSplitBillFromEurosKeepsItsOverdueDates(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	water, _, _ := f.waterAndLoan()
	f.syncedAccount(f.jordan, accounts.KindChecking, "Spare Checking")
	want := map[string]money.Cents{"2026-10-25": 13840, "2026-11-25": 13840, "2026-12-25": 13840, "2027-01-25": 13840}
	check := func(when string, want map[string]money.Cents) {
		t.Helper()
		got := f.takenOff("Harbor Water")
		same := len(got) == len(want)
		for on, c := range want {
			same = same && got[on] == c
		}
		if !same {
			t.Errorf("%s: the look-ahead takes off %v, want %v", when, got, want)
		}
	}
	f.split(f.jordan, water, f.halves("2026-12-25"))
	f.generate()
	check("in dollars", want)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, f.everyday)
	check("in euros", want)
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, water))
	check("in euros and not split", want) // the bill stays in dollars, and lets go of the account
}

// TestDueDayOfLoanNobodyShares: the page of a loan's bill has the due day of its details.
func TestDueDayOfLoanNobodyShares(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	_, loan, loanBill := f.waterAndLoan()
	for _, dueDay := range []int{11, 31} {
		terms := mortgageTerms
		terms.DueDay = dueDay
		f.enter(loan, terms)
		if v, _ := f.readBill(f.jordan, loanBill); v.Schedule.DueDay() != dueDay {
			t.Errorf("due day %d, want %d", v.Schedule.DueDay(), dueDay)
		}
	}
}
