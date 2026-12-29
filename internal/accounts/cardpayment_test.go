package accounts_test

import (
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// cardPaid is a card due on the 10th that owed $500 on Dec 15 and $560 on
// Dec 22, after a $60 charge, paid the way mode says, beside $3,000 in
// checking. Jordan's finance days are the 1st and 15th, and today is Dec 22.
func cardPaid(t *testing.T, mode string, amount *money.Cents) (*linkFixture, int64) {
	t.Helper()
	f := newLinkFixture(t)
	f.today("2026-12-22")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-22", 300000)
	visa := f.card(f.jordan, "Visa", 10)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, visa, accounts.Details{DueDay: 10, RateBP: 2000,
		MinPaymentCents: ptr[money.Cents](2500), CardPayment: mode, PaymentCents: amount}))
	f.balance(visa, "2026-12-15", -50000)
	f.balance(visa, "2026-12-22", -56000)
	f.tx(visa, "2026-12-20", -6000, "Shoes")
	return f, visa
}

func (f *linkFixture) mine() accounts.PanelDay {
	f.t.Helper()
	fd := f.financeDay(f.jordan, "")
	agree(f.t, fd)
	return f.panelDay(fd, f.jordan)
}

// dueSums are the open amounts due by date.
func dueSums(ds []accounts.Due) map[string]money.Cents {
	out := map[string]money.Cents{}
	for _, d := range ds {
		if !d.Overdue && !d.Covered {
			out[d.DueOn.Format("2006-01-02")] = d.Amount - d.Paid
		}
	}
	return out
}

func TestCardPaidEveryFinanceDay(t *testing.T) {
	t.Parallel()
	f, visa := cardPaid(t, accounts.CardPaymentFinanceDay, nil)
	// Dec 15 has no due date of the card: it lists the $500 owed that day.
	// The $60 since is the Jan 10 amount's.
	p := f.mine()
	if got := payRows(p.ToPay); !slices.Equal(got, []payRow{{Kind: accounts.PayDue, On: "2026-12-15", Name: "Visa", Amount: 50000}}) {
		t.Fatalf("to pay = %+v", got)
	}
	if d := p.ToPay[0].Due; !d.OnFinanceDay || d.Overdue || !d.FinanceDay.Equal(day("2026-12-15")) {
		t.Fatalf("extra payment = %+v", d)
	}
	dues, err := f.svc.DueFor(f.ctx, f.jordan, visa)
	f.check(err)
	if got := dueSums(dues); got["2026-12-15"] != 50000 || got["2027-01-10"] != 6000 {
		t.Fatalf("amounts due = %v", got)
	}
	// The $60 comes off on Jan 1, the finance day it is paid on.
	if first, jan1 := p.LookAhead.Points[0], p.LookAhead.Points[1]; first.Balance != 250000 || jan1.Balance != 244000 {
		t.Fatalf("points = %+v, %+v", first, jan1)
	}
	if p.After.Balance != 244000 {
		t.Fatalf("after = %+v", p.After)
	}
	o, err := f.svc.Overview(f.ctx, f.jordan, accounts.ViewMine)
	f.check(err)
	if len(o.Due) != 1 || o.LeftAfter != 250000 {
		t.Fatalf("overview due %+v, left %d", o.Due, o.LeftAfter)
	}

	// Paid on Dec 22: both balances drop and nothing is asked for twice.
	paid := f.tx(f.everyday, "2026-12-22", -50000, "VISA PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, paid, visa, nil))
	f.exec(`update account_balances set balance_cents = balance_cents - 50000 where account_id = $1 and day = '2026-12-22'`, f.everyday)
	f.exec(`update account_balances set balance_cents = balance_cents + 50000 where account_id = $1 and day = '2026-12-22'`, visa)
	p = f.mine()
	if len(p.ToPay) != 1 || !p.ToPay[0].Covered || p.LookAhead.Points[0].Balance != 250000 || p.LookAhead.Points[1].Balance != 244000 || p.After.Balance != 244000 {
		t.Fatalf("after paying: to pay %+v, points %+v, after %+v", payRows(p.ToPay), p.LookAhead.Points[:2], p.After)
	}

	// On Jan 1 the card's own due date lists it, once.
	f.today("2027-01-01")
	if got := payRows(f.mine().ToPay); !slices.Equal(got, []payRow{{Kind: accounts.PayDue, On: "2027-01-10", Name: "Visa", Amount: 6000}}) {
		t.Fatalf("Jan 1 to pay = %+v", got)
	}
}

func TestCardPaidEveryFinanceDayLeavesPromotionsOut(t *testing.T) {
	t.Parallel()
	f, visa := cardPaid(t, accounts.CardPaymentFinanceDay, nil)
	_, err := f.svc.AddPromotion(f.ctx, f.jordan, visa, accounts.PromotionInput{Name: "Sofa", PurchaseOn: day("2026-12-01"),
		EndOn: day("2027-12-01"), PaymentCents: 2000, PostPromoRateBP: 2000, Balance: 40000, PurchaseCents: 45000})
	f.check(err)
	dues, err := f.svc.DueFor(f.ctx, f.jordan, visa)
	f.check(err)
	// $100 outside the sofa on Dec 15; then the $60 since and its $20 payment.
	if got := dueSums(dues); got["2026-12-15"] != 10000 || got["2027-01-10"] != 8000 {
		t.Fatalf("amounts due = %v", got)
	}
}

func TestCardPaidASetAmount(t *testing.T) {
	t.Parallel()
	f, _ := cardPaid(t, accounts.CardPaymentAmount, ptr[money.Cents](20000))
	p := f.mine()
	if len(p.ToPay) != 0 || p.After.Balance != 300000 {
		t.Fatalf("to pay %+v, after %+v: the charge stays card debt", payRows(p.ToPay), p.After)
	}
	// $200 on Jan 10 and Feb 10, the last $160 on Mar 10, then nothing.
	for on, want := range map[string]money.Cents{"2027-01-01": 300000, "2027-01-15": 280000, "2027-02-15": 260000,
		"2027-03-15": 244000, "2027-06-15": 244000} {
		if got := pointAt(t, p.LookAhead.Points, on); got.Balance != want {
			t.Errorf("%s = %+v, want %d", on, got, want)
		}
	}
	up := f.panelDay(f.financeDay(f.jordan, "2027-01-01"), f.jordan)
	if len(up.ToPay) != 1 || up.ToPay[0].AmountUnknown || up.ToPay[0].Amount != 20000 {
		t.Fatalf("upcoming to pay = %+v", up.ToPay)
	}
}

func TestCardPaymentSetting(t *testing.T) {
	t.Parallel()
	f, visa := cardPaid(t, "", nil)
	read := func() accounts.Details {
		d, err := f.svc.Details(f.ctx, f.jordan, visa)
		f.check(err)
		return *d
	}
	set := func(d accounts.Details) error { return f.svc.SetDetails(f.ctx, f.jordan, visa, d) }
	base := read()
	// The default lists nothing on Dec 15.
	if p := f.mine(); len(p.ToPay) != 0 {
		t.Fatalf("to pay = %+v", payRows(p.ToPay))
	}
	d := base
	d.CardPayment = accounts.CardPaymentAmount
	if err := set(d); err == nil {
		t.Fatal("a set amount without the amount was taken")
	}
	d.PaymentCents = ptr[money.Cents](5000)
	f.check(set(d))
	// Leaving the setting out keeps it, with its amount.
	if f.check(set(base)); read().CardPayment != accounts.CardPaymentAmount || *read().PaymentCents != 5000 {
		t.Fatalf("details = %+v", read())
	}
	d = base
	d.CardPayment = accounts.CardPaymentDueDate
	if f.check(set(d)); read().PaymentCents != nil {
		t.Fatalf("details = %+v", read())
	}
	d.CardPayment = "sometimes"
	if err := set(d); err == nil {
		t.Fatal("an unknown setting was taken")
	}
	loan := f.loan(f.jordan, "Car loan", 10, 33430)
	if err := f.svc.SetDetails(f.ctx, f.jordan, loan, accounts.Details{DueDay: 10, PaymentCents: ptr[money.Cents](33430), TermMonths: ptr(36),
		CardPayment: accounts.CardPaymentFinanceDay}); err == nil {
		t.Fatal("a loan took a card's setting")
	}
}
