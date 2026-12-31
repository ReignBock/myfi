package accounts_test

import (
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
