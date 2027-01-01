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
	f.enter(loan, mortgageTerms)
	return loan, f.pay(loan, "2026-10-14", mortgagePayment), f.pay(loan, "2026-11-18", mortgagePayment)
}

// TestPaidStaysPaid: a change of a loan's details leaves the past due dates as they were,
// and frees none of their payments for the next one.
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
			[]string{"10-15 185000 paid", "11-15 185000 paid", "12-28 185000 unpaid"}},
		"an earlier due day": {func(d *accounts.Details) { d.DueDay = 2 },
			[]string{"10-15 185000 paid", "11-15 185000 paid", "12-15 185000 unpaid"}},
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

// TestPaidStaysPaidTwice: a past due date keeps its amount also after more changes, and
// when its payment is unlinked.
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
	f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 overdue", "12-15 200000 unpaid")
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
			f.enter(card, terms)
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
// payoff, also when the change gives the payoff another date.
func TestPaidPromotionStaysPaid(t *testing.T) {
	t.Parallel()
	base := accounts.Details{DueDay: 5, PaymentCents: cents(10000), PromoEndOn: ptr(day("2026-11-20")), PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}
	for name, c := range map[string]struct {
		change func(*accounts.Details)
		want   []string
	}{
		"a higher payment":  {func(d *accounts.Details) { d.PaymentCents = cents(15000) }, []string{"11-05 10000 paid", "11-17 20000 paid"}},
		"an earlier payoff": {func(d *accounts.Details) { d.PayoffDays = ptr(17) }, []string{"11-05 10000 paid", "11-17 20000 paid"}},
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
			f.enter(sofa, base)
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

// TestChangeBackUnderASplit: a change of the details and the change back on one day leave the
// due dates a group shares, their payments and the start of the split as they were.
func TestChangeBackUnderASplit(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		from   string // the start of the split
		change func(*accounts.Details)
	}{
		"a payoff to a passed date":     {"2026-12-05", func(d *accounts.Details) { d.PromoEndOn = ptr(day("2026-11-20")) }},
		"the due day":                   {"2026-12-05", func(d *accounts.Details) { d.DueDay = 29 }},
		"the payment before the payoff": {"2026-12-05", func(d *accounts.Details) { d.PaymentCents = cents(100000) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newLinkFixture(t)
			f.moveTo("2026-12-10")
			f.days(f.jordan, 1, 15)
			account := f.manualOf(f.jordan, accounts.KindPromotion, "Home payment", -90000000, "2026-11-20")
			f.addedOn(account, "2026-11-25")
			terms := accounts.Details{DueDay: 5, PaymentCents: cents(185000), PromoEndOn: ptr(day("2027-01-12")), PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}
			f.enter(account, terms)
			bill := f.billOf(account)
			f.split(f.jordan, bill, f.halves(c.from))
			f.pay(account, "2026-12-04", 185000)
			f.moveTo("2026-12-30")
			f.pay(account, "2026-12-18", 5000)
			f.pay(account, "2026-12-19", 100000)
			rows := func() string {
				var out string
				f.check(f.db.QueryRow(f.ctx, `select concat_ws('; ', (select string_agg(concat_ws(' ', d.scheduled_on, d.expected_cents, d.actual_cents, d.deleted_at is null), ', ' order by d.scheduled_on) from bill_dues d where d.bill_id = $1),
					(select string_agg(concat_ws(' ', l.counted_cents, d.scheduled_on), ', ' order by l.id) from payment_links l left join bill_dues d on d.id = l.bill_due_id where l.target_account_id = $2),
					(select from_on from bill_splits where bill_id = $1))`, bill, account).Scan(&out))
				return out
			}
			before := rows()
			other := terms
			c.change(&other)
			f.check(f.svc.SetDetails(f.ctx, f.jordan, account, other))
			if rows() == before {
				t.Fatal("the change changes nothing")
			}
			f.check(f.svc.SetDetails(f.ctx, f.jordan, account, terms))
			if after := rows(); after != before {
				t.Errorf("before %s\nafter  %s", before, after)
			}
		})
	}
}

// addedOn sets the day an account was added.
func (f *linkFixture) addedOn(account int64, on string) {
	f.t.Helper()
	f.exec(`update accounts set created_at = $2 where id = $1`, account, day(on))
}

// TestChangeAddsNoDueDate: another due day lists no other past due date, and a payment from
// $0 up makes no past month due.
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
			f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", fmt.Sprintf("12-28 %d unpaid", p))
		}
	})
	t.Run("an earlier due day", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, october, _ := f.paidLoan()
		f.addedOn(loan, "2026-10-10")
		terms := mortgageTerms
		terms.DueDay = 5
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		// December 5 has passed, so the new day starts in January.
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", "12-15 185000 unpaid")
		f.moveTo("2027-01-02")
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", "12-15 185000 overdue", "01-05 185000 unpaid")
		f.check(f.svc.Unlink(f.ctx, f.jordan, october))
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 overdue", "12-15 185000 overdue", "01-15 185000 unpaid")
	})
	t.Run("a first payment", func(t *testing.T) {
		f := newLinkFixture(t)
		f.moveTo("2026-12-10")
		sofa := f.syncedAccount(f.jordan, accounts.KindPromotion, "Sofa")
		f.addedOn(sofa, "2026-10-01")
		f.balance(sofa, "2026-10-01", -300000)
		terms := accounts.Details{DueDay: 5, PaymentCents: cents(0), PromoEndOn: ptr(day("2027-11-20")), PostPromoRateBP: ptr(money.RateBP(2499))}
		f.enter(sofa, terms)
		f.pay(sofa, "2026-11-04", 10000)
		terms.PaymentCents = cents(10000)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, terms))
		f.wantPaid(sofa, "01-05 10000 unpaid")
	})
}

// TestPaymentsAfterAChange: payments go to the oldest due date first, also after a change of
// details.
func TestPaymentsAfterAChange(t *testing.T) {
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
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 overdue", "12-15 190000 unpaid")
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-10-15"), accounts.DueItem{}))
		f.wantPaid(loan, "10-15 185000 closed", "11-15 185000 paid", "12-15 190000 unpaid")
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
		// It is still to come, so the rest of the new amount is due.
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", "12-15 190000 paid 185000")
		f.moveTo("2026-12-20")
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", "12-15 190000 overdue", "01-05 190000 unpaid")
	})
	t.Run("the paying account is removed", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, _, _ := f.paidLoan()
		raise(f, loan, 190000)
		f.check(f.svc.RemoveAccount(f.ctx, f.jordan, f.everyday))
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 paid", "12-15 190000 unpaid")
	})
}

// TestKindChangeStartsAnew: an account that changes its kind has no past due date under the
// new one, and no mark of the old one.
func TestKindChangeStartsAnew(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, october, _ := f.paidLoan()
	f.check(f.svc.Unlink(f.ctx, f.jordan, october))
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-10-15"), accounts.DueItem{}))
	f.balance(loan, "2026-12-09", -50000)
	for _, kind := range []string{accounts.KindCard, accounts.KindLoan} {
		f.must(f.svc.UpdateAccount(f.ctx, f.jordan, loan, accounts.AccountUpdate{Kind: &kind}))
		if due := f.dueFor(f.jordan, loan); len(due) != 0 {
			t.Fatalf("a %s without details has %+v", kind, due)
		}
		terms := mortgageTerms
		if kind == accounts.KindCard {
			terms = accounts.Details{DueDay: 5, RateBP: 2499, MinPaymentCents: cents(3500)}
		}
		terms.DueDay = 5
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		if due := f.dueFor(f.jordan, loan); len(due) != 1 || !due[0].DueOn.Equal(day("2027-01-05")) {
			t.Fatalf("the %s has %+v, want January 5 alone", kind, due)
		}
	}
	if n := f.count(`due_handled where account_id = $1`, loan); n != 0 {
		t.Fatalf("%d marks are left", n)
	}
}

// TestPlannedPaymentOnAPastDate: it is refused, and so is taking one away. One on a date to
// come can change, also when that is paid ahead.
func TestPlannedPaymentOnAPastDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-11-25")
	card := f.visa()
	f.planOn(card, "2026-11-20", 6500)
	f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day("2026-12-20"), cents(5000)))
	f.pay(card, "2026-11-24", 11500)
	if d := f.dueOn(f.dueFor(f.jordan, card), "2026-12-20"); !d.Covered {
		t.Fatalf("December = %+v, want it paid ahead", d)
	}
	for _, amount := range []*money.Cents{cents(9000), nil} {
		f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day("2026-12-20"), amount))
	}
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
	f.planOn(card, "2026-11-20", 6500)
	first := f.pay(card, "2026-11-18", 8000)
	f.pay(card, "2026-11-18", 7000)
	want := []string{"11-18 Visa 1500 paid", "11-18 Visa 7000 paid", "11-20 Visa 6500 paid"}
	f.wantPaidIn(f.jordan, "2026-11", want...)
	f.check(f.svc.Unlink(f.ctx, f.jordan, first))
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, first, card, nil))
	f.wantPaidIn(f.jordan, "2026-11", want...)
}

// TestMarkStaysPlanFollows: another due day leaves a mark on its date. A planned payment on
// a date to come follows its month, and one on a past date stays.
func TestMarkStaysPlanFollows(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-11-10")
	card := f.visa()
	terms := accounts.Details{DueDay: 20, RateBP: 2499, MinPaymentCents: cents(3500)}
	f.enter(card, terms)
	f.balance(card, "2026-09-10", -90000)
	f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day("2026-11-20"), cents(6500)))
	f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day("2026-12-20"), cents(7000)))
	f.today("2026-12-02")
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, card, day("2026-10-20"), accounts.DueItem{}))
	terms.DueDay = 28
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, terms))
	f.wantDue(f.jordan, card, "2026-10-20 0/90000 handled", "2026-11-20 0/6500 overdue", "2026-12-28 0/7000")
}

// TestFirstEntryCorrected: the first details can be corrected on their day, for the past
// months too. Once a due date is marked, or on a later day, a change leaves the past.
func TestFirstEntryCorrected(t *testing.T) {
	t.Parallel()
	first := []string{"10-05 190000 overdue", "11-05 190000 overdue", "12-05 190000 overdue", "01-05 190000 unpaid"}
	terms := mortgageTerms
	terms.DueDay, terms.PaymentCents = 5, cents(190000)
	loan := func(t *testing.T) (*linkFixture, int64) {
		f := newLinkFixture(t)
		f.moveTo("2026-12-10")
		loan := f.syncedAccount(f.jordan, accounts.KindLoan, "Mortgage")
		f.addedOn(loan, "2026-10-01")
		f.balance(loan, "2026-10-01", -25000000)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
		f.pay(loan, "2026-10-04", mortgagePayment)
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 overdue", "12-15 185000 unpaid")
		return f, loan
	}
	t.Run("the same day", func(t *testing.T) {
		f, loan := loan(t)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		f.wantPaid(loan, first...)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 overdue", "12-15 185000 unpaid")
	})
	t.Run("the next day", func(t *testing.T) {
		f, loan := loan(t)
		f.moveTo("2026-12-11")
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 overdue", "12-15 190000 unpaid")
	})
	t.Run("once one is marked", func(t *testing.T) {
		f, loan := loan(t)
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-11-15"), accounts.DueItem{}))
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 closed", "12-15 190000 unpaid")
	})
	t.Run("once a group shares one", func(t *testing.T) {
		f, loan := loan(t)
		f.split(f.jordan, f.billOf(loan), f.halves("2026-12-15"))
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 overdue", "12-15 190000 unpaid")
	})
	t.Run("once a split starts later", func(t *testing.T) {
		f, loan := loan(t)
		f.split(f.jordan, f.billOf(loan), f.halves("2027-01-15"))
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		f.wantPaid(loan, "10-15 185000 paid", "11-15 185000 overdue", "12-15 190000 unpaid")
	})
}

// TestPayoffMovedToAPassedDate: the payoff shows the date the person gave, and is overdue.
// It takes no payment from a due date that was past before.
func TestPayoffMovedToAPassedDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	sofa := f.syncedAccount(f.jordan, accounts.KindPromotion, "Sofa")
	f.addedOn(sofa, "2026-10-20")
	f.balance(sofa, "2026-10-20", -300000)
	terms := accounts.Details{DueDay: 5, PaymentCents: cents(10000), PromoEndOn: ptr(day("2027-06-20")), PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}
	f.enter(sofa, terms)
	f.pay(sofa, "2026-11-04", 10000)
	f.pay(sofa, "2026-12-04", 10000)
	f.wantPaid(sofa, "11-05 10000 paid", "12-05 10000 paid", "01-05 10000 unpaid")
	terms.PromoEndOn = ptr(day("2026-12-04"))
	f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, terms))
	due := f.dueFor(f.jordan, sofa)
	i := slices.IndexFunc(due, func(d accounts.Due) bool { return d.Payoff })
	if i < 0 || !due[i].DueOn.Equal(day("2026-12-01")) || due[i].Paid != 0 || !due[i].Overdue {
		t.Fatalf("due = %+v, want an overdue payoff on December 1", due)
	}
	for _, d := range due {
		if !d.Payoff && d.DueOn.Before(day("2026-12-10")) && !d.Covered {
			t.Errorf("%s is not paid any more", d.DueOn.Format("01-02"))
		}
	}
	terms.PromoEndOn = ptr(day("2027-06-20"))
	f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, terms))
	f.wantPaid(sofa, "11-05 10000 paid", "12-05 10000 paid", "01-05 10000 unpaid")
}

// TestUndoAMarkAfterANewSplit: the undo of a mark made under an earlier split takes no payment
// from a due date that the group of that split has paid.
func TestUndoAMarkAfterANewSplit(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.oldLoan(map[string]money.Cents{"2026-10-14": mortgagePayment, "2026-12-09": mortgagePayment})
	bill := f.billOf(loan)
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-11-15"), accounts.DueItem{}))
	f.split(f.jordan, bill, f.halves("2026-09-15"))
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-09-15"), accounts.DueItem{}))
	f.wantPays(loan, "2026-10-14 for 2026-10-15", "2026-12-09 for 2026-12-15")
	f.split(f.jordan, bill, f.cabin("2026-11-15", f.jordan, f.casey))
	f.check(f.svc.UnmarkHandled(f.ctx, f.jordan, loan, day("2026-09-15"), accounts.DueItem{}))
	f.wantPays(loan, "2026-10-14 for 2026-10-15", "2026-12-09 for 2026-12-15")
	f.wantDue(f.jordan, loan, "2026-09-15 0/185000 overdue", "2026-10-15 185000/185000 covered", "2026-11-15 0/185000 handled", "2026-12-15 185000/185000 covered")
	f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/185000 Jordan")
}

// TestPayoffOnAPastDueDate: a payoff cannot move to the day of a past payment, which stays.
func TestPayoffOnAPastDueDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	f.days(f.jordan, 1, 15)
	account := f.manualOf(f.jordan, accounts.KindPromotion, "Laptop", -9000000, "2026-10-20")
	terms := accounts.Details{DueDay: 5, PaymentCents: cents(10000), PromoEndOn: ptr(day("2027-08-20")), PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}
	f.enter(account, terms)
	f.addedOn(account, "2026-10-20")
	before := f.dueFor(f.jordan, account)
	terms.PromoEndOn = ptr(day("2026-12-08"))
	var invalid *accounts.ValidationError
	if err := f.svc.SetDetails(f.ctx, f.jordan, account, terms); !errors.As(err, &invalid) || invalid.Field != "promoEndOn" {
		t.Fatalf("err = %v", err)
	}
	if after := f.dueFor(f.jordan, account); len(after) != len(before) {
		t.Errorf("after = %+v", after)
	}
	terms.PromoEndOn = ptr(day("2026-12-09"))
	f.check(f.svc.SetDetails(f.ctx, f.jordan, account, terms))
}

// TestPaymentOlderThanTheList: a payment for a due date from before the 12 months counts for
// no other one.
func TestPaymentOlderThanTheList(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, _, _ := f.paidLoan()
	f.addedOn(loan, "2025-11-01")
	for m := 1; m < 10; m++ {
		f.pay(loan, fmt.Sprintf("2026-%02d-14", m), mortgagePayment)
	}
	f.pay(loan, "2025-11-14", mortgagePayment)
	want := func(first string) {
		t.Helper()
		if d := f.dueFor(f.jordan, loan); d[0].DueOn.Format("2006-01-02") != first || d[len(d)-1].Paid != 0 {
			t.Fatalf("due = %+v, want them from %s with December open", d, first)
		}
	}
	// November and December 2025 take the two oldest, so one of the twelve since is open.
	open := func() (out []string) {
		for _, d := range f.dueFor(f.jordan, loan) {
			if d.Overdue {
				out = append(out, d.DueOn.Format("2006-01"))
			}
		}
		return out
	}
	want("2025-12-15")
	was := open()
	f.moveTo("2026-12-16")
	want("2026-01-15")
	if now := open(); !slices.Equal(now, append(was, "2026-12")) {
		t.Fatalf("overdue = %v, want %v and December", now, was)
	}
}
