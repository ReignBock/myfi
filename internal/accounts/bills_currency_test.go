package accounts_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
)

// amounts are what a bill, its October due date and that one's entry expect, each with
// its currency. Every number in these tests is a different one, so a number that was
// copied from one currency to another shows.
func (f *linkFixture) amounts(bill int64) string {
	f.t.Helper()
	v, _ := f.readBill(f.jordan, bill)
	d, ok := f.dueSeen(f.jordan, bill, "2026-10-10")
	if !ok || v.Expected == nil || d.Expected == nil {
		f.t.Fatalf("bill %+v, due date %+v", v, d)
	}
	out := fmt.Sprintf("bill %d %s, due %d %s", *v.Expected, v.Currency, *d.Expected, d.Currency)
	if d.Actual != nil {
		out += fmt.Sprintf(" paid %d", *d.Actual)
	}
	if e := f.entryAt(bill, "2026-10-10"); e != nil {
		out += fmt.Sprintf(", entry %d", *e.Expected)
	}
	return out
}

func (f *linkFixture) wantAmounts(when string, bill int64, want string) {
	f.t.Helper()
	if got := f.amounts(bill); got != want {
		f.t.Errorf("%s: %s, want %s", when, got, want)
	}
}

// currencyBill is a bill of 65.00 in a currency, due on October 10, monthly from
// September or once.
func currencyBill(repeat bills.Repeat, expected money.Cents) accounts.BillInput {
	in := accounts.BillInput{Name: "Phone", Expected: expected, FirstOn: day("2026-09-10"), Repeat: repeat}
	if repeat == bills.Never {
		in.FirstOn = day("2026-10-10")
	}
	return in
}

// TestAmountStaysWithItsCurrency: when the account of a bill gives it another currency,
// the amount saved with it is the bill's, and that of every unpaid due date. What is
// paid keeps its amounts until it is not paid any more.
func TestAmountStaysWithItsCurrency(t *testing.T) {
	t.Parallel()
	const on = "2026-10-10"
	for _, to := range []string{"USD", "EUR"} {
		from := map[string]string{"USD": "EUR", "EUR": "USD"}[to]
		for _, repeat := range []bills.Repeat{bills.Monthly, bills.Never} {
			for _, split := range []bool{false, true} {
				if split && (to == "EUR" || repeat == bills.Never) {
					continue // TestNoSplitOfAnotherCurrency
				}
				for _, pay := range []string{"unpaid", "typed", "Paid another way", "linked"} {
					t.Run(fmt.Sprintf("%s to %s %s split %v %s", from, to, repeat, split, pay), func(t *testing.T) {
						f := newLinkFixture(t)
						account := map[string]int64{"USD": f.everyday, "EUR": f.inEuros()}
						bill := f.addBill(f.jordan, f.paidFrom(currencyBill(repeat, 6500), account[from])).ID
						own, was := 7000, 6500
						if repeat == bills.Never {
							was = 7000
						}
						f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Expected: cents(7000)}))
						var tx int64
						paid := ""
						switch pay {
						case "typed":
							f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Actual: cents(7300)}))
							paid = " paid 7300"
						case "Paid another way":
							f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Closed: ptr(true)}))
						case "linked":
							tx = f.tx(account[from], on, -7300, "PHONE CO")
							f.linkDue(f.jordan, tx, bill, on)
							paid = " paid 7300"
						}
						f.wantAmounts("before", bill, fmt.Sprintf("bill %d %s, due %d %s%s", was, from, own, from, paid))

						f.must(f.update(f.jordan, bill, f.paidFrom(currencyBill(repeat, 6000), account[to])))
						converted := fmt.Sprintf("bill 6000 %s, due 6000 %s", to, to)
						want := converted
						if pay != "unpaid" {
							want = fmt.Sprintf("bill 6000 %s, due %d %s%s", to, own, from, paid)
						}
						f.wantAmounts("another account", bill, want)

						if split {
							f.split(f.jordan, bill, f.halves("2026-09-10"))
							if pay == "unpaid" {
								want += ", entry 6000"
							}
							f.wantAmounts("split", bill, want)
							converted += ", entry 6000"
						}
						switch pay {
						case "typed":
							f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{ClearActual: ptr(true)}))
						case "Paid another way":
							f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Closed: ptr(false)}))
						case "linked":
							f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
						}
						f.wantAmounts("not paid any more", bill, converted)
					})
				}
			}
		}
	}
}

// TestRemovedEntryTakesTheBillsAmount: so does a due date that a group shared in
// dollars, once its entry is removed.
func TestRemovedEntryTakesTheBillsAmount(t *testing.T) {
	t.Parallel()
	const on = "2026-10-10"
	for _, repeat := range []bills.Repeat{bills.Monthly, bills.Never} {
		for _, euros := range []bool{true, false} {
			for _, paid := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s euros %v paid %v", repeat, euros, paid), func(t *testing.T) {
					f := newLinkFixture(t)
					in := f.shared(currencyBill(repeat, 6500))
					bill := f.addBill(f.jordan, in).ID
					f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Expected: cents(7000), Actual: cents(7300)}))
					f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
					now, account, currency := currencyBill(repeat, 6000), f.everyday, "USD"
					if euros {
						account, currency = f.inEuros(), "EUR"
					}
					f.must(f.update(f.jordan, bill, f.paidFrom(now, account)))
					if !paid {
						f.must(f.changeEntry(f.casey, f.entryAt(bill, on).ID, accounts.EntryUpdate{ClearActual: true}))
					}
					due := "due 7000 USD"
					if paid {
						due += " paid 7300"
					}
					// The one due date of a bill in dollars has the bill's amount.
					ofBill := "bill 6000 " + currency
					if repeat == bills.Never && !euros && !paid {
						ofBill = "bill 7000 USD"
					}
					f.wantAmounts("with its entry", bill, ofBill+", "+due+", entry 7000")
					f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, f.entryAt(bill, on).ID))
					switch {
					case paid:
						f.wantAmounts("paid, without its entry", bill, ofBill+", "+due)
						f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{ClearActual: ptr(true)}))
						if euros {
							due = "due 6000 EUR"
						} else {
							due = "due 7000 USD"
							if repeat == bills.Never {
								ofBill = "bill 7000 USD"
							}
						}
					case euros:
						due = "due 6000 EUR"
					}
					f.wantAmounts("without its entry", bill, ofBill+", "+due)
				})
			}
		}
	}
}

// TestNoSplitOfAnotherCurrency: a new split takes no amount in another currency.
func TestNoSplitOfAnotherCurrency(t *testing.T) {
	t.Parallel()
	const on = "2026-10-10"
	for _, repeat := range []bills.Repeat{bills.Monthly, bills.Never} {
		f := newLinkFixture(t)
		euros := f.inEuros()
		bill := f.addBill(f.jordan, f.paidFrom(currencyBill(repeat, 6500), euros)).ID
		f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Actual: cents(7300)}))
		if _, err := f.svc.SplitBill(f.ctx, f.jordan, bill, f.halves(on)); conflictReason(err) != "Only a bill in US dollars can be split." {
			t.Errorf("%s: split of euros = %v", repeat, err)
		}
		f.must(f.update(f.jordan, bill, f.paidFrom(currencyBill(repeat, 6000), f.everyday)))
		_, err := f.svc.SplitBill(f.ctx, f.jordan, bill, f.halves(on))
		if field := validationField(err); repeat == bills.Never && field != "fromOn" || repeat == bills.Monthly && err != nil {
			t.Errorf("%s: split after a payment in euros = %v", repeat, err)
		}
		f.wantAmounts("split", bill, "bill 6000 USD, due 6500 EUR paid 7300")
	}
}

// TestLostAccountLeavesTheCurrency: nobody enters an amount when a bill loses its
// account, so it stays in the currency it was in until it gets another account.
func TestLostAccountLeavesTheCurrency(t *testing.T) {
	t.Parallel()
	const on = "2026-10-10"
	for name, lose := range map[string]func(f *linkFixture, account int64){
		"removed":    func(f *linkFixture, account int64) { f.check(f.svc.RemoveAccount(f.ctx, f.jordan, account)) },
		"not shared": func(f *linkFixture, account int64) { f.check(f.svc.Share(f.ctx, f.jordan, account, f.casey, "")) },
	} {
		for _, repeat := range []bills.Repeat{bills.Monthly, bills.Never} {
			t.Run(name+" "+string(repeat), func(t *testing.T) {
				f := newLinkFixture(t)
				euros := f.inEuros()
				f.share(euros, f.casey, accounts.RightsEdit)
				bill := f.addBill(f.casey, f.paidFrom(currencyBill(repeat, 6500), euros)).ID
				f.must(f.changeDue(f.casey, bill, on, accounts.DueInput{Expected: cents(7000)}))
				of := money.Cents(6500)
				if repeat == bills.Never {
					of = 7000
				}
				want := func(when, want string) {
					t.Helper()
					v, _ := f.readBill(f.casey, bill)
					d, _ := f.dueSeen(f.casey, bill, on)
					if got := fmt.Sprintf("bill %d %s, due %d %s", *v.Expected, v.Currency, *d.Expected, d.Currency); got != want {
						t.Errorf("%s: %s, want %s", when, got, want)
					}
				}
				lose(f, euros)
				want("without its account", fmt.Sprintf("bill %d EUR, due 7000 EUR", of))
				if v, _ := f.readBill(f.casey, bill); v.PaidFrom != nil || v.Can.Split {
					t.Errorf("paid from %v, can split %v", v.PaidFrom, v.Can.Split)
				}
				if _, err := f.svc.SplitBill(f.ctx, f.casey, bill, f.halves(on)); conflictReason(err) != "Only a bill in US dollars can be split." {
					t.Errorf("split = %v", err)
				}
				dollars := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
				if err := f.svc.LinkToDue(f.ctx, f.casey, f.tx(dollars, on, -6500, "PHONE CO"), bill, day(on)); conflictReason(err) != oneCurrency {
					t.Errorf("dollars pay it: %v", err)
				}
				// The finance day counts dollars only.
				if text := fmt.Sprintf("%+v", f.financeDay(f.casey, "")); strings.Contains(text, "Name:Phone") {
					t.Errorf("the finance day has it: %s", text)
				}
				next := currencyBill(repeat, of)
				next.Name = "Flat phone"
				f.must(f.update(f.casey, bill, next))
				want("with a new name", fmt.Sprintf("bill %d EUR, due 7000 EUR", of))
				next.Expected = 6000
				f.must(f.update(f.casey, bill, next))
				own := 7000 // of an overdue due date
				if repeat == bills.Never {
					own = 6000 // the bill's one due date
				}
				want("with a new amount", fmt.Sprintf("bill 6000 EUR, due %d EUR", own))
				next.Expected = 8000
				f.must(f.update(f.casey, bill, f.paidFrom(next, dollars)))
				want("with another account", "bill 8000 USD, due 8000 USD")
			})
		}
	}
}

// TestAccountTakenOffLeavesTheCurrency: so does a bill whose account a person takes off.
func TestAccountTakenOffLeavesTheCurrency(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.paidFrom(currencyBill(bills.Monthly, 6500), f.inEuros())).ID
	f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{Expected: cents(7000)}))
	f.must(f.update(f.jordan, bill, currencyBill(bills.Monthly, 6500)))
	f.wantAmounts("no account", bill, "bill 6500 EUR, due 7000 EUR")
	f.must(f.update(f.jordan, bill, f.paidFrom(currencyBill(bills.Monthly, 6000), f.everyday)))
	f.wantAmounts("a dollar account", bill, "bill 6000 USD, due 6000 USD")
	f.must(f.update(f.jordan, bill, currencyBill(bills.Monthly, 6000)))
	f.wantAmounts("no account again", bill, "bill 6000 USD, due 6000 USD")
}

// TestNoAmountForAnotherCurrency: an expected amount saved with a change that puts the
// due date in another currency is refused, and nothing changes.
func TestNoAmountForAnotherCurrency(t *testing.T) {
	t.Parallel()
	const on = "2026-10-10"
	for name, c := range map[string]struct{ pay, open accounts.DueInput }{
		"actual amount":    {accounts.DueInput{Actual: cents(7300)}, accounts.DueInput{ClearActual: ptr(true)}},
		"Paid another way": {accounts.DueInput{Closed: ptr(true)}, accounts.DueInput{Closed: ptr(false)}},
	} {
		for _, repeat := range []bills.Repeat{bills.Monthly, bills.Never} {
			t.Run(name+" "+string(repeat), func(t *testing.T) {
				f := newLinkFixture(t)
				bill := f.addBill(f.jordan, f.paidFrom(currencyBill(repeat, 6500), f.inEuros())).ID
				f.must(f.changeDue(f.jordan, bill, on, c.pay))
				f.must(f.update(f.jordan, bill, f.paidFrom(currencyBill(repeat, 6000), f.everyday)))
				before := f.amounts(bill)

				both := c.open
				both.Expected = cents(8100)
				_, err := f.changeDue(f.jordan, bill, on, both)
				var invalid *accounts.ValidationError
				if !errors.As(err, &invalid) || invalid.Field != "expectedCents" ||
					invalid.Message != "Once it is not paid, this due date is in US dollars, as its bill is. Save that first, then enter the expected amount." {
					t.Errorf("both at once = %v", err)
				}
				f.wantAmounts("refused", bill, before)

				f.must(f.changeDue(f.jordan, bill, on, c.open))
				f.wantAmounts("not paid any more", bill, "bill 6000 USD, due 6000 USD")
				// In one currency both go together.
				f.must(f.changeDue(f.jordan, bill, on, c.pay))
				f.must(f.changeDue(f.jordan, bill, on, both))
				if d, _ := f.dueSeen(f.jordan, bill, on); *d.Expected != 8100 || d.Currency != "USD" {
					t.Errorf("in one currency: %d %s", *d.Expected, d.Currency)
				}
			})
		}
	}
}

// TestEndedSplitStaysInDollars: a bill that a group split is in dollars. It lets go of
// an account that its bank has in euros since.
func TestEndedSplitStaysInDollars(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	account := f.syncedAccount(f.jordan, accounts.KindChecking, "Lisbon")
	bill := f.addBill(f.jordan, f.paidFrom(currencyBill(bills.Monthly, 6500), account)).ID
	f.split(f.jordan, bill, f.halves("2026-09-10"))
	f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{Expected: cents(7000)}))
	f.exec(`update accounts set currency = 'EUR' where id = $1`, account)
	v, err := f.svc.EndBillSplit(f.ctx, f.jordan, bill)
	f.check(err)
	if v.PaidFrom != nil {
		t.Errorf("paid from %d", *v.PaidFrom)
	}
	f.wantAmounts("after the split", bill, "bill 6500 USD, due 7000 USD")
}

// TestMonthIsOwedOnce: a month that stays on the old bill is not owed on the account
// that the bill becomes the payment of.
func TestMonthIsOwedOnce(t *testing.T) {
	t.Parallel()
	const on = "2026-11-10"
	for _, again := range []bool{true, false} { // another group splits the bill when it moves
		t.Run(fmt.Sprintf("split %v", again), func(t *testing.T) {
			f := newLinkFixture(t)
			in := currencyBill(bills.Monthly, 180000)
			in.Name, in.FirstOn = "Home payment", day("2026-10-10")
			bill := f.addBill(f.jordan, in).ID
			f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{Actual: cents(180000)}))
			f.split(f.jordan, bill, f.halves(on))
			f.must(f.changeDue(f.casey, bill, on, accounts.DueInput{Actual: cents(180000)}))
			entry := f.entryAt(bill, on).ID
			f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
			if again {
				f.split(f.jordan, bill, f.cabin("2026-10-10", f.jordan, f.riley))
			}
			f.must(f.changeEntry(f.casey, entry, accounts.EntryUpdate{ClearActual: true}))
			loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000})
			f.must(f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan))
			f.wantDue(f.jordan, loan, "2026-09-15 185000/185000 covered", "2026-10-15 0/185000 handled", "2026-11-15 0/185000 handled", "2026-12-15 0/185000")
			if e := f.entryAt(bill, on); e == nil || e.Actual != nil {
				t.Errorf("November's entry = %+v", e)
			}
		})
	}
}
