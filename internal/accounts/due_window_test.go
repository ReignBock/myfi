package accounts_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// overdue returns the overdue dates that a person sees on an account.
func (f *linkFixture) overdue(who money.PersonID, account int64) []string {
	f.t.Helper()
	out := []string{}
	for _, d := range f.dueFor(who, account) {
		if d.Overdue {
			out = append(out, d.DueOn.Format(time.DateOnly))
		}
	}
	return out
}

// TestOldOpenMonthsTakeNoLaterPayment: months older than the list that were never linked
// leave every later payment to the month it was made for.
func TestOldOpenMonthsTakeNoLaterPayment(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{accounts.KindLoan, accounts.KindCard, accounts.KindPromotion} {
		for _, days := range [][]int{{1}, {1, 15}, nil} {
			for _, split := range []bool{false, true} {
				if split && kind == accounts.KindCard {
					continue
				}
				t.Run(fmt.Sprint(kind, days, split), func(t *testing.T) {
					t.Parallel()
					f := newLinkFixture(t)
					f.moveTo("2026-12-20")
					f.days(f.jordan, days...)
					account := f.syncedAccount(f.jordan, kind, "Home payment")
					f.addedOn(account, "2025-10-01")
					for m := range 15 {
						owed := money.Cents(-25000000)
						if kind == accounts.KindCard {
							owed = -mortgagePayment
						}
						f.balance(account, day("2025-10-01").AddDate(0, m, 0).Format(time.DateOnly), owed)
					}
					terms := mortgageTerms
					switch kind {
					case accounts.KindCard:
						terms = accounts.Details{DueDay: 15, RateBP: 2499, MinPaymentCents: cents(3500), CardPayment: accounts.CardPaymentDueDate}
					case accounts.KindPromotion:
						terms = accounts.Details{DueDay: 15, PaymentCents: cents(mortgagePayment), PromoEndOn: ptr(day("2029-01-12")), PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}
					}
					f.enter(account, terms)
					for m := 1; m <= 12; m++ {
						f.pay(account, fmt.Sprintf("2026-%02d-12", m), mortgagePayment)
						if split && m == 3 {
							f.split(f.jordan, f.billOf(account), f.halves("2026-10-15"))
						}
					}
					if got := f.overdue(f.jordan, account); len(got) != 0 {
						t.Errorf("overdue = %v, want none", got)
					}
					// A mark frees no payment either: the old months cannot take one.
					for _, d := range f.dueFor(f.jordan, account) {
						if d.Movable {
							t.Errorf("a mark on %s is offered", d.DueOn.Format(time.DateOnly))
						}
					}
				})
			}
		}
	}
}

// TestOldMonthTakesItsLatePayment: a payment for a month older than the list, made before
// payments count for the next one, counts for no other month.
func TestOldMonthTakesItsLatePayment(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-20")
	f.days(f.jordan, 1)
	loan := f.syncedAccount(f.jordan, accounts.KindLoan, "Home payment")
	f.addedOn(loan, "2025-11-20")
	f.enter(loan, mortgageTerms)
	f.pay(loan, "2025-12-28", mortgagePayment) // for December 15, 2025
	if got := f.overdue(f.jordan, loan); len(got) != 12 || got[0] != "2026-01-15" {
		t.Fatalf("overdue = %v, want all of 2026", got)
	}
	f.pay(loan, "2026-01-01", mortgagePayment) // January's finance day
	if got := f.overdue(f.jordan, loan); len(got) != 11 || slices.Contains(got, "2026-01-15") {
		t.Fatalf("overdue = %v, want 2026 from February", got)
	}
}

// TestPaymentsMoveUpWhenAMonthLeavesTheList: an open month over 12 months old frees the
// payment that counted for it. The shared due dates follow in the hourly run.
func TestPaymentsMoveUpWhenAMonthLeavesTheList(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-28")
	loan := f.loan(f.jordan, "Loan", 31, 185000)
	f.addedOn(loan, "2025-12-10")
	for on := day("2026-01-22"); on.Before(day("2026-12-01")); on = on.AddDate(0, 1, 0) {
		f.pay(loan, on.Format(time.DateOnly), 185000)
	}
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-10-31"))
	f.wantEntries(bill, "2026-10-31 185000/185000 Jordan", "2026-11-30 185000/- Jordan", "2026-12-31 185000/- Jordan")
	f.moveTo("2027-01-10")
	f.generate()
	f.wantEntries(bill, "2026-10-31 185000/185000 Jordan", "2026-11-30 185000/185000 Jordan", "2026-12-31 185000/- Jordan", "2027-01-31 185000/- Jordan")
}
