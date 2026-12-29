package accounts_test

import (
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// TestReopenFollowsTheBank: what a bank corrected while a month was settled counts as
// soon as someone reopens the month, also when the bank is disconnected by then. The
// month that the person gets back has it.
func TestReopenFollowsTheBank(t *testing.T) {
	type settled struct {
		f     *correctionFixture
		month months.Month
		net   money.Cents // what Casey owes Jordan of the month once it is open
		want  func()
	}
	december := months.Month{Year: 2026, Month: time.December}
	november := months.Month{Year: 2026, Month: time.November}
	loan := func(t *testing.T, to money.Cents, typed bool) (f *correctionFixture, loan, bill, half int64) {
		f = newCorrectionFixture(t)
		loan, bill = f.splitHomeLoan()
		if typed {
			e, err := f.svc.AddEntry(f.ctx, f.jordan, loan, accounts.EntryInput{PostedOn: day("2026-12-10"), Amount: mortgagePayment, Description: "Typed"})
			f.check(err)
			half = e.ID
		}
		_, correct := f.bankPayment("2026-12-10", -mortgagePayment, loan)
		f.settleMonth(2026, time.December)
		correct(to)
		f.wantPayments("settled", loan, mortgagePayment)
		return f, loan, bill, half
	}
	for name, setup := range map[string]func(t *testing.T) settled{
		"a loan's payment": func(t *testing.T) settled {
			f, loan, bill, _ := loan(t, -100000, false)
			return settled{f, december, 0, func() {
				f.wantPayments("reopened", loan, 100000)
				f.wantEntries(bill, "2026-12-15 185000/- Jordan")
			}}
		},
		"a loan's payment that came back": func(t *testing.T) settled {
			f, loan, bill, _ := loan(t, 100, false)
			return settled{f, december, 0, func() {
				f.wantPayments("reopened", loan)
				f.wantEntries(bill, "2026-12-15 185000/- Jordan")
			}}
		},
		"a loan's payment that the lender took back": func(t *testing.T) settled {
			f := newCorrectionFixture(t)
			loan, bill := f.splitHomeLoan()
			// The lender reports the money in, as a synced loan's bank does.
			in := f.tx(loan, "2026-12-10", mortgagePayment, "PAYMENT RECEIVED")
			out, _ := f.bankPayment("2026-12-10", -mortgagePayment, loan)
			f.exec(`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by, automatic, out_cents, out_currency, in_cents, in_currency)
				values ($1, $2, $3, false, $4, 'USD', $5, 'USD')`, out, in, int64(f.jordan), -int64(mortgagePayment), int64(mortgagePayment))
			f.settleMonth(2026, time.December)
			f.exec(`update transactions set amount_cents = 0 where id = $1`, in)
			f.syncAgain()
			f.wantPayments("settled", loan, mortgagePayment)
			return settled{f, december, 0, func() {
				f.wantPayments("reopened", loan)
				f.wantEntries(bill, "2026-12-15 185000/- Jordan")
				if n := f.count(`transfer_pairs`); n != 0 {
					t.Errorf("%d transfer pairs, want 0", n)
				}
			}}
		},
		"with a typed side": func(t *testing.T) settled {
			f, loan, _, half := loan(t, -100000, true)
			return settled{f, december, 0, func() {
				f.wantPayments("reopened", loan, 100000)
				f.wantPair("reopened", 1, half, 100000, loan, -24900000)
			}}
		},
		"in another currency": func(t *testing.T) settled {
			f, loan, bill, _ := loan(t, -mortgagePayment, false)
			f.inCurrency("EUR")
			f.wantPayments("settled", loan, mortgagePayment)
			return settled{f, december, 0, func() {
				f.wantPayments("reopened", loan)
				f.wantEntries(bill, "2026-12-15 185000/- Jordan")
			}}
		},
		"an entered bill's payment": func(t *testing.T) settled {
			c := splitCorrection(t)
			c.moveTo("2026-12-02")
			c.settleMonth(2026, time.November)
			c.correct(-4800)
			return settled{c, november, 2400, func() {
				if got := c.entryAmounts(c.bill)[0]; got != "2026-11-14 4000/4800 Jordan" {
					c.t.Fatalf("the entry is %q", got)
				}
			}}
		},
		"a transaction split alone": func(t *testing.T) settled {
			f, _, correct := aloneCorrection(t)
			f.moveTo("2026-12-02")
			f.settleMonth(2026, time.November)
			correct(-6500)
			return settled{f, november, 4875, func() {}}
		},
	} {
		for _, connected := range []bool{true, false} {
			t.Run(map[bool]string{true: name, false: name + ", disconnected"}[connected], func(t *testing.T) {
				s := setup(t)
				f := s.f
				if !connected {
					f.check(f.svc.Disconnect(f.ctx, f.jordan, f.conn))
				}
				v, err := f.sp.ReopenMonth(f.ctx, f.casey, f.group, s.month)
				f.check(err)
				s.want()
				f.wantNet(s.month.Year, s.month.Month, s.net, -s.net)
				if now := f.month(s.month.Year, s.month.Month); v.Version != now.Version || v.Settled != nil {
					t.Fatalf("the month that came back is not the one there is now: %+v", v)
				}
			})
		}
	}
}
