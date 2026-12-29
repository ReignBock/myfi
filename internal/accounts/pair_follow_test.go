package accounts_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// A bank corrects one side of a transfer whose other side someone typed. In one currency
// the money moved once, so both sides have the bank's amount.

// typedOn adds a manual entry on 2026-11-15.
func (f *correctionFixture) typedOn(account int64, amount money.Cents) int64 {
	f.t.Helper()
	e, err := f.svc.AddEntry(f.ctx, f.jordan, account, accounts.EntryInput{PostedOn: day("2026-11-15"), Amount: amount, Description: "Typed"})
	f.check(err)
	return e.ID
}

func (f *correctionFixture) wantPair(when string, pairs, typed, amount, account, balance int64) {
	f.t.Helper()
	if n := f.count(`transfer_pairs`); n != pairs {
		f.t.Fatalf("%s: %d transfer pairs, want %d", when, n, pairs)
	}
	if got := f.scalar(`select amount_cents from transactions where id = $1`, typed); got != amount {
		f.t.Fatalf("%s: the typed side is %d, want %d", when, got, amount)
	}
	if a := f.account(f.jordan, account); int64(a.Balance) != balance {
		f.t.Fatalf("%s: balance = %d, want %d", when, a.Balance, balance)
	}
}

func TestCorrectedPaymentWithATypedSide(t *testing.T) {
	f := newCorrectionFixture(t)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
	typed := f.typedOn(card, 5000)
	_, correct := f.bankPayment("2026-11-15", -5000, card)
	f.wantPair("linked", 1, typed, 5000, card, -95000)

	correct(-5500)
	f.wantPayments("more", card, 5500)
	f.wantPair("more", 1, typed, 5500, card, -94500)
	lines := 0
	for _, h := range f.history(card) {
		if h.Action == accounts.ActionEntryChanged {
			lines++
			if h.ActorID != nil || !strings.Contains(string(h.Before), "5000") || !strings.Contains(string(h.After), "5500") {
				t.Errorf("history = %+v, before %s, after %s", h, h.Before, h.After)
			}
		}
	}
	if lines != 1 {
		t.Errorf("%d history lines for the typed side, want 1", lines)
	}

	// Money that came back is no payment. The typed one stays, linked to nothing.
	correct(5500)
	f.wantPayments("money in", card)
	f.wantPair("money in", 0, typed, 5500, card, -94500)
}

func TestCorrectedTransferWithATypedSide(t *testing.T) {
	for name, c := range map[string]struct{ bank, corrected, balance money.Cents }{
		"money into savings": {-5000, -5500, 105500},
		"money out of a jar": {5000, 4000, 96000},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCorrectionFixture(t)
			other := f.manualOf(f.jordan, accounts.KindSavings, "Jar", 100000, "2026-10-25")
			typed := f.typedOn(other, -c.bank)
			send := func(amount money.Cents) {
				f.bank.RemoveTransaction("a1", "m1")
				tx := f.charged("m1", amount)
				tx.Posted = day("2026-11-15").Add(12 * time.Hour)
				f.bank.AddTransaction("a1", tx)
				f.syncAgain()
			}
			send(c.bank)
			out, in := f.scalar(`select id from transactions where simplefin_id = 'm1'`), typed
			if c.bank > 0 {
				out, in = in, out
			}
			f.check(f.svc.LinkTransfer(f.ctx, f.jordan, out, in))
			send(c.corrected)
			f.wantPair("corrected", 1, typed, int64(-c.corrected), other, int64(c.balance))
			send(0)
			f.wantPair("nothing moved", 0, typed, int64(-c.corrected), other, int64(c.balance))
		})
	}
}

// TestCorrectedPairInASettledMonth: a settled month keeps its amounts, on both sides,
// until someone reopens it.
func TestCorrectedPairInASettledMonth(t *testing.T) {
	f := newCorrectionFixture(t)
	loan, bill := f.splitHomeLoan()
	tx, correct := f.bankPayment("2026-12-10", -mortgagePayment, loan)
	e, err := f.svc.AddEntry(f.ctx, f.jordan, f.manualOf(f.jordan, accounts.KindSavings, "Jar", 0, "2026-10-25"), accounts.EntryInput{PostedOn: day("2026-12-10"), Amount: mortgagePayment, Description: "Typed"})
	f.check(err)
	f.exec(`update transactions set account_id = $2 where id = $1`, e.ID, loan)
	f.exec(`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by, automatic) values ($1, $2, $3, false) on conflict do nothing`, tx, e.ID, int64(f.jordan))
	typed := func(want money.Cents) {
		t.Helper()
		if got := f.scalar(`select amount_cents from transactions where id = $1`, e.ID); got != int64(want) {
			t.Fatalf("the typed side is %d, want %d", got, want)
		}
	}
	f.settleMonth(2026, time.December)
	correct(-190000)
	typed(mortgagePayment)
	f.wantPayments("settled", loan, mortgagePayment)
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	_, err = f.sp.ReopenMonth(f.ctx, f.jordan, f.group, months.Month{Year: 2026, Month: time.December})
	f.check(err)
	f.syncAgain()
	typed(190000)
	f.wantPayments("reopened", loan, 190000)
}
