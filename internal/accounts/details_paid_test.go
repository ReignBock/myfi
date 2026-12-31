package accounts_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// wantPaid checks the amounts due of an account as Jordan reads them, each as "date
// amount status", in the account's list and on its bill's page.
func (f *linkFixture) wantPaid(account int64, want ...string) {
	f.t.Helper()
	var due, page []string
	for _, d := range f.dueFor(f.jordan, account) {
		status := "unpaid"
		switch {
		case d.Handled:
			status = "closed"
		case d.Covered:
			status = "paid"
		case d.Overdue:
			status = "overdue"
		case d.Paid > 0:
			status = fmt.Sprintf("paid %d", d.Paid)
		}
		due = append(due, fmt.Sprintf("%s %d %s", d.DueOn.Format("01-02"), d.Amount, status))
	}
	if !slices.Equal(due, want) {
		f.t.Errorf("amounts due = %q, want %q", due, want)
	}
	_, dues := f.readBill(f.jordan, f.billOf(account))
	for i, d := range dues {
		text := fmt.Sprintf("%s %s", d.On.Format("01-02"), d.Status)
		if c := d.PaidAmount(); d.Status == accounts.BillPaid {
			text = fmt.Sprintf("%s %d paid", d.On.Format("01-02"), *c)
			if i < len(want) && want[i] != text {
				f.t.Errorf("the bill has %q, want %q", text, want[i])
			}
		}
		page = append(page, text)
	}
	paid := func(l []string) (n int) {
		for _, s := range l {
			if strings.HasSuffix(s, " paid") {
				n++
			}
		}
		return n
	}
	if paid(page) != paid(want) {
		f.t.Errorf("the bill has %q, want the paid ones of %q", page, want)
	}
}

// paidLoan is a loan of $1,850 on the 15th whose October was paid on time and whose
// November was paid on the 18th. It is December 10.
func (f *linkFixture) paidLoan() (loan, october, november int64) {
	f.t.Helper()
	f.moveTo("2026-12-10")
	loan = f.syncedAccount(f.jordan, accounts.KindLoan, "Mortgage")
	f.exec(`update accounts set created_at = '2026-10-01T00:00:00Z' where id = $1`, loan)
	f.balance(loan, "2026-10-01", -25000000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
	return loan, f.pay(loan, "2026-10-14", mortgagePayment), f.pay(loan, "2026-11-18", mortgagePayment)
}

// TestPaidStaysPaid: a change of a loan's details leaves what was paid as it was, and
// frees none of its payments for the next due date.
func TestPaidStaysPaid(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*accounts.Details)
		want   []string
	}{
		"a higher payment": {func(d *accounts.Details) { d.PaymentCents = cents(190000) },
			[]string{"10-15 185000 paid", "11-15 185000 paid", "12-15 190000 unpaid"}},
		"a lower payment": {func(d *accounts.Details) { d.PaymentCents = cents(100000) },
			[]string{"10-15 185000 paid", "11-15 185000 paid", "12-15 100000 unpaid"}},
		"a later due day": {func(d *accounts.Details) { d.DueDay = 28 },
			[]string{"10-28 185000 paid", "11-28 185000 paid", "12-28 185000 unpaid"}},
		"an earlier due day": {func(d *accounts.Details) { d.DueDay = 2 },
			[]string{"10-02 185000 paid", "11-02 185000 paid", "12-02 185000 overdue", "01-02 185000 unpaid"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			loan, _, _ := f.paidLoan()
			f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", "12-15 185000 unpaid")
			terms := mortgageTerms
			c.change(&terms)
			f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
			f.wantPaid(loan, c.want...)
		})
	}
}

// TestPaidStaysPaidTwice: the amount is the one that was paid, also after more changes,
// and only while its payment is linked.
func TestPaidStaysPaidTwice(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, _, november := f.paidLoan()
	terms := mortgageTerms
	for _, p := range []money.Cents{190000, 100000, 200000} {
		terms.PaymentCents = cents(p)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", fmt.Sprintf("12-15 %d unpaid", p))
	}
	f.check(f.svc.Unlink(f.ctx, f.jordan, november))
	f.wantPaid(loan, "10-15 185000 paid", "11-15 200000 overdue", "12-15 200000 unpaid")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, november, loan, nil))
	f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", "12-15 200000 unpaid")
}

// TestPaidCardStaysPaid: the same for a card, whose amount is its balance.
func TestPaidCardStaysPaid(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*accounts.Details){
		"another due day": func(d *accounts.Details) { d.DueDay = 8 },
		"a set amount": func(d *accounts.Details) {
			d.CardPayment, d.PaymentCents = accounts.CardPaymentAmount, cents(10000)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			f.days(f.jordan, 1, 15)
			card := f.syncedAccount(f.jordan, accounts.KindCard, "Visa")
			f.exec(`update accounts set created_at = '2026-10-01T00:00:00Z' where id = $1`, card)
			terms := accounts.Details{DueDay: 20, RateBP: 2499, MinPaymentCents: cents(3500)}
			f.check(f.svc.SetDetails(f.ctx, f.jordan, card, terms))
			f.balance(card, "2026-09-20", -40000)
			f.balance(card, "2026-10-15", -50000)
			f.balance(card, "2026-11-01", -90000)
			f.pay(card, "2026-10-19", 50000)
			paid := func() (out []string) {
				for _, d := range f.dueFor(f.jordan, card) {
					if d.DueOn.Before(day("2026-11-01")) {
						out = append(out, fmt.Sprintf("%d %v %v", d.Amount, d.Covered, d.Handled))
					}
				}
				return out
			}
			want := []string{"50000 true false"}
			if got := paid(); !slices.Equal(got, want) {
				t.Fatalf("October = %q, want %q", got, want)
			}
			change(&terms)
			f.check(f.svc.SetDetails(f.ctx, f.jordan, card, terms))
			if got := paid(); !slices.Equal(got, want) {
				t.Errorf("after the change October = %q, want %q", got, want)
			}
		})
	}
}

// TestPaidPromotionStaysPaid: the same for a 0% promotion, for its payments and its
// payoff, also when the change takes their dates away.
func TestPaidPromotionStaysPaid(t *testing.T) {
	t.Parallel()
	base := accounts.Details{DueDay: 5, PaymentCents: cents(10000), PromoEndOn: ptr(day("2026-11-20")), PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}
	for name, c := range map[string]struct {
		change func(*accounts.Details)
		want   []string
	}{
		"a higher payment":  {func(d *accounts.Details) { d.PaymentCents = cents(15000) }, []string{"11-05 10000 paid", "11-17 20000 paid"}},
		"an earlier payoff": {func(d *accounts.Details) { d.PayoffDays = ptr(17) }, []string{"11-03 20000 paid", "11-05 10000 paid"}},
		"a later end":       {func(d *accounts.Details) { d.PromoEndOn = ptr(day("2027-06-20")) }, []string{"11-05 10000 paid", "11-17 20000 paid"}},
		"no payoff":         {func(d *accounts.Details) { d.PayoffDays = nil }, []string{"11-05 10000 paid", "11-17 20000 paid"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			f.moveTo("2026-11-18")
			sofa := f.syncedAccount(f.jordan, accounts.KindPromotion, "Sofa")
			f.exec(`update accounts set created_at = '2026-10-20T00:00:00Z' where id = $1`, sofa)
			f.balance(sofa, "2026-10-20", -30000)
			f.balance(sofa, "2026-11-05", -20000)
			f.balance(sofa, "2026-11-18", 0)
			f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, base))
			f.pay(sofa, "2026-11-04", 10000)
			f.pay(sofa, "2026-11-17", 20000)
			f.wantPaid(sofa, "11-05 10000 paid", "11-17 20000 paid")
			terms := base
			c.change(&terms)
			f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, terms))
			f.wantPaid(sofa, c.want...)
		})
	}
}

// TestPaidStaysPaidInASplit: a split that starts on a month paid before the change shares
// what was paid.
func TestPaidStaysPaidInASplit(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, _, _ := f.paidLoan()
	terms := mortgageTerms
	terms.PaymentCents = cents(190000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-11-15"))
	f.wantEntries(bill, "2026-11-15 185000/185000 Jordan", "2026-12-15 190000/- Jordan")
}

// addedOn sets the day an account was added.
func (f *linkFixture) addedOn(account int64, on string) {
	f.t.Helper()
	f.exec(`update accounts set created_at = $2 where id = $1`, account, day(on))
}

// TestChangeAddsNoDueDate: another due day lists no month from before the first one the
// account had, and a payment from $0 up makes no past month due.
func TestChangeAddsNoDueDate(t *testing.T) {
	t.Parallel()
	t.Run("a later due day", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, _, _ := f.paidLoan()
		f.addedOn(loan, "2026-09-20")
		for _, p := range []money.Cents{mortgagePayment, 190000} {
			terms := mortgageTerms
			terms.DueDay, terms.PaymentCents = 28, cents(p)
			f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
			f.wantPaid(loan, "10-28 185000 paid", "11-28 185000 paid", fmt.Sprintf("12-28 %d unpaid", p))
		}
	})
	t.Run("an earlier due day", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, october, _ := f.paidLoan()
		f.addedOn(loan, "2026-10-10")
		terms := mortgageTerms
		terms.DueDay = 5
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		f.wantPaid(loan, "10-05 185000 paid", "11-05 185000 paid", "12-05 185000 overdue", "01-05 185000 unpaid")
		// Back on the 15th an unpaid October is owed again.
		f.check(f.svc.Unlink(f.ctx, f.jordan, october))
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
		f.wantPaid(loan, "10-15 185000 overdue", "11-15 185000 paid", "12-15 185000 unpaid")
	})
	t.Run("a first payment", func(t *testing.T) {
		f := newLinkFixture(t)
		f.moveTo("2026-12-10")
		sofa := f.syncedAccount(f.jordan, accounts.KindPromotion, "Sofa")
		f.addedOn(sofa, "2026-10-01")
		f.balance(sofa, "2026-10-01", -300000)
		terms := accounts.Details{DueDay: 5, PaymentCents: cents(0), PromoEndOn: ptr(day("2027-11-20")), PostPromoRateBP: ptr(money.RateBP(2499))}
		f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, terms))
		f.pay(sofa, "2026-11-04", 10000)
		terms.PaymentCents = cents(10000)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, terms))
		f.wantPaid(sofa, "01-05 10000 unpaid")
	})
}

// TestKeptPaymentsStay: a kept due date holds its own payments, and gives them to another
// one only when it is marked.
func TestKeptPaymentsStay(t *testing.T) {
	t.Parallel()
	raise := func(f *linkFixture, loan int64, to money.Cents) {
		f.t.Helper()
		terms := mortgageTerms
		terms.PaymentCents = cents(to)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	}
	t.Run("another one is unlinked and marked", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, october, _ := f.paidLoan()
		raise(f, loan, 190000)
		f.check(f.svc.Unlink(f.ctx, f.jordan, october))
		f.wantPaid(loan, "10-15 190000 overdue", "11-15 185000 paid", "12-15 190000 unpaid")
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-10-15"), accounts.DueItem{}))
		f.wantPaid(loan, "10-15 190000 closed", "11-15 185000 paid", "12-15 190000 unpaid")
	})
	t.Run("the bank corrects one", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, _, november := f.paidLoan()
		raise(f, loan, 250000)
		f.exec(`update transactions set amount_cents = -184900 where id = $1`, november)
		f.check(f.svc.FollowPayments(f.ctx, f.scalar(`select connection_id from accounts where id = $1`, f.everyday)))
		d := f.dueOn(f.dueFor(f.jordan, loan), "2026-11-15")
		if d.Amount != 185000 || d.Paid != 184900 || !d.Overdue {
			t.Fatalf("November = %+v, want $1 of $1,850 overdue", d)
		}
		// Another payment covers what is missing.
		f.pay(loan, "2026-12-09", 100)
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", "12-15 250000 unpaid")
	})
	t.Run("one paid ahead", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, _, _ := f.paidLoan()
		f.pay(loan, "2026-12-08", mortgagePayment)
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", "12-15 185000 paid")
		terms := mortgageTerms
		terms.DueDay, terms.PaymentCents = 5, cents(190000)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		f.wantPaid(loan, "10-05 185000 paid", "11-05 185000 paid", "12-05 185000 paid", "01-05 190000 unpaid")
	})
	t.Run("the paying account is removed", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, _, _ := f.paidLoan()
		raise(f, loan, 190000)
		f.check(f.svc.RemoveAccount(f.ctx, f.jordan, f.everyday))
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", "12-15 190000 unpaid")
	})
}

// TestKindChangeDropsWhatWasKept: the past of a loan says nothing of a card.
func TestKindChangeDropsWhatWasKept(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, _, _ := f.paidLoan()
	terms := mortgageTerms
	terms.PaymentCents = cents(190000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	if n := f.count(`past_dues where account_id = $1`, loan); n == 0 {
		t.Fatal("nothing is kept of the loan")
	}
	kind := accounts.KindCard
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, loan, accounts.AccountUpdate{Kind: &kind}))
	if n := f.count(`past_dues where account_id = $1`, loan); n != 0 {
		t.Fatalf("%d past due dates are left", n)
	}
}

// TestPlannedPaymentOnAPaidDate: it is refused, and so is taking one away.
func TestPlannedPaymentOnAPaidDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-11-25")
	card := f.visa()
	f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day("2026-11-20"), cents(6500)))
	f.pay(card, "2026-11-18", 6500)
	var conflict *accounts.ConflictError
	for _, amount := range []*money.Cents{cents(9000), nil} {
		if err := f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day("2026-11-20"), amount); !errors.As(err, &conflict) {
			t.Errorf("a plan of %v: %v, want a conflict", amount, err)
		}
	}
}

// TestPaymentsOfOneDayKeepTheirOrder: to link one of two payments of a day again leaves what
// each paid as it was.
func TestPaymentsOfOneDayKeepTheirOrder(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-11-25")
	card := f.visa()
	f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day("2026-11-20"), cents(6500)))
	first := f.pay(card, "2026-11-18", 8000)
	f.pay(card, "2026-11-18", 7000)
	want := []string{"11-18 Visa 1500 paid", "11-18 Visa 7000 paid", "11-20 Visa 6500 paid"}
	f.wantPaidIn(f.jordan, "2026-11", want...)
	f.check(f.svc.Unlink(f.ctx, f.jordan, first))
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, first, card, nil))
	f.wantPaidIn(f.jordan, "2026-11", want...)
}

// TestMarkMovesOverAStray: a mark that belongs to no due date is in the way of none that
// moves to its day.
func TestMarkMovesOverAStray(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, october, _ := f.paidLoan()
	f.check(f.svc.Unlink(f.ctx, f.jordan, october))
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-10-15"), accounts.DueItem{}))
	f.exec(`insert into due_handled (account_id, due_on, by_person, payoff) values ($1, '2026-10-28', $2, false)`, loan, int64(f.jordan))
	terms := mortgageTerms
	terms.DueDay = 28
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	f.wantPaid(loan, "10-28 185000 closed", "11-28 185000 paid", "12-28 185000 unpaid")
}
