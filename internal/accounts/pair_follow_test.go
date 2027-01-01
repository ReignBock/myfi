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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	typed(190000)
	f.wantPayments("reopened", loan, 190000)
}

// sendOn has the bank report the transaction m1 of 2026-11-15 with an amount.
func (f *correctionFixture) sendOn(amount money.Cents) {
	f.t.Helper()
	f.bank.RemoveTransaction("a1", "m1")
	tx := f.charged("m1", amount)
	tx.Posted = day("2026-11-15").Add(12 * time.Hour)
	f.bank.AddTransaction("a1", tx)
	f.syncAgain()
}

// TestCorrectedTransferBetweenCurrencies: a side that someone typed is what the bank's
// amount was worth, so a correction takes the two apart, and the person can correct it.
func TestCorrectedTransferBetweenCurrencies(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		bank, typed, corrected money.Cents
		want                   string
	}{
		"money out of the bank": {-5000, 5400, -6000, "-5000 EUR, 5400 USD arrived > -6000 EUR, 5400 USD arrived"},
		"money into the bank":   {5000, -5400, 6000, "-5400 USD, 5000 EUR arrived > -5400 USD, 6000 EUR arrived"},
		"money that came back":  {-5000, 5400, 5000, "-5000 EUR, 5400 USD arrived > 5000 EUR, 5400 USD arrived"},
		"money that never came": {5000, -5400, 0, "-5400 USD, 5000 EUR arrived > -5400 USD"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCorrectionFixture(t)
			f.inCurrency("EUR")
			jar := f.manualOf(f.jordan, accounts.KindSavings, "Jar", 100000, "2026-10-25")
			typed := f.typedOn(jar, c.typed)
			f.sendOn(c.bank)
			out, in := f.scalar(`select id from transactions where simplefin_id = 'm1'`), typed
			if c.bank > 0 {
				out, in = in, out
			}
			f.check(f.svc.LinkTransfer(f.ctx, f.jordan, out, in))
			f.syncAgain()
			f.wantPair("nothing new", 1, typed, int64(c.typed), jar, int64(100000+c.typed))
			f.sendOn(c.corrected)
			f.wantPair("corrected", 0, typed, int64(c.typed), jar, int64(100000+c.typed))
			for _, account := range []int64{f.acct, jar} {
				if got := f.lastChange(account); got != c.want {
					t.Errorf("account %d: %q, want %q", account, got, c.want)
				}
				if h := f.change(f.history(account), accounts.ActionUnlink); h.ActorID != nil {
					t.Errorf("person %d unlinked it", *h.ActorID)
				}
			}
			f.must(f.svc.UpdateEntry(f.ctx, f.jordan, typed, accounts.EntryInput{PostedOn: day("2026-11-15"), Amount: c.typed * 2, Description: "Typed"}))
		})
	}
}

// TestTransferPutBetweenCurrencies: the bank's new currency for an account does the same.
func TestTransferPutBetweenCurrencies(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	jar := f.manualOf(f.jordan, accounts.KindSavings, "Jar", 100000, "2026-10-25")
	typed := f.typedOn(jar, 5000)
	f.sendOn(-5000)
	f.check(f.svc.LinkTransfer(f.ctx, f.jordan, f.scalar(`select id from transactions where simplefin_id = 'm1'`), typed))
	f.inCurrency("EUR")
	f.wantPair("in euros", 0, typed, 5000, jar, 105000)
	if got, want := f.lastChange(jar), "-5000 USD, 5000 USD arrived > -5000 EUR, 5000 USD arrived"; got != want {
		t.Errorf("history = %q, want %q", got, want)
	}
}

// TestTransferOfTwoBanks: each bank says its own amount, so a correction of one changes
// nothing, unless the money no longer went that way.
func TestTransferOfTwoBanks(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	f.inCurrency("EUR")
	f.conns[f.jordan] = f.conn
	jar := f.syncedAccount(f.jordan, accounts.KindSavings, "Bank jar")
	in := f.tx(jar, "2026-11-15", 5400, "FROM CHECKING")
	f.sendOn(-5000)
	f.check(f.svc.LinkTransfer(f.ctx, f.jordan, f.scalar(`select id from transactions where simplefin_id = 'm1'`), in))
	f.sendOn(-6000)
	if n := f.count(`transfer_pairs`); n != 1 {
		t.Fatalf("a new amount: %d transfer pairs, want 1", n)
	}
	f.sendOn(6000)
	if n := f.count(`transfer_pairs`); n != 0 {
		t.Fatalf("money in: %d transfer pairs, want 0", n)
	}
}

// TestTransferHistoryStartsFromTheLastCorrection: a correction that leaves a transfer in
// place is the start of the line that says why it came apart later.
func TestTransferHistoryStartsFromTheLastCorrection(t *testing.T) {
	t.Parallel()
	t.Run("a typed side that followed", func(t *testing.T) {
		f := newCorrectionFixture(t)
		jar := f.manualOf(f.jordan, accounts.KindSavings, "Jar", 100000, "2026-10-25")
		typed := f.typedOn(jar, 5000)
		f.sendOn(-5000)
		f.check(f.svc.LinkTransfer(f.ctx, f.jordan, f.scalar(`select id from transactions where simplefin_id = 'm1'`), typed))
		f.sendOn(-5500)
		f.wantPair("corrected", 1, typed, 5500, jar, 105500)
		f.inCurrency("EUR")
		f.wantPair("in euros", 0, typed, 5500, jar, 105500)
		if got, want := f.lastChange(jar), "-5500 USD, 5500 USD arrived > -5500 EUR, 5500 USD arrived"; got != want {
			t.Errorf("history = %q, want %q", got, want)
		}
	})
	t.Run("two banks", func(t *testing.T) {
		f := newCorrectionFixture(t)
		f.conns[f.jordan] = f.conn
		jar := f.syncedAccount(f.jordan, accounts.KindSavings, "Bank jar")
		in := f.tx(jar, "2026-11-15", 5000, "FROM CHECKING")
		f.sendOn(-5000)
		f.check(f.svc.LinkTransfer(f.ctx, f.jordan, f.scalar(`select id from transactions where simplefin_id = 'm1'`), in))
		f.exec(`update transactions set amount_cents = 5500 where id = $1`, in)
		f.sendOn(-5500)
		if n := f.count(`transfer_pairs`); n != 1 {
			t.Fatalf("a new amount: %d transfer pairs, want 1", n)
		}
		f.sendOn(5500)
		if got, want := f.lastChange(jar), "-5500 USD, 5500 USD arrived > 5500 USD, 5500 USD arrived"; got != want {
			t.Errorf("history = %q, want %q", got, want)
		}
	})
}

// TestReversedPaymentWithATypedSide: history says what the bank changed, also of a payment
// or a transfer with a side that someone typed.
func TestReversedPaymentWithATypedSide(t *testing.T) {
	t.Parallel()
	t.Run("a payment", func(t *testing.T) {
		f := newCorrectionFixture(t)
		card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
		typed := f.typedOn(card, 5000)
		_, correct := f.bankPayment("2026-11-15", -5000, card)
		correct(5000)
		f.wantPair("money in", 0, typed, 5000, card, -95000)
		f.wantPayments("money in", card)
		for _, account := range []int64{f.acct, card} {
			if got, want := f.lastChange(account), "-5000 USD, 5000 USD arrived > 5000 USD"; got != want {
				t.Errorf("account %d: %q, want %q", account, got, want)
			}
		}
	})
	t.Run("a payment that the card's bank takes back", func(t *testing.T) {
		f := newCorrectionFixture(t)
		cash := f.manualOf(f.jordan, accounts.KindChecking, "Cash", 100000, "2026-10-25")
		f.exec(`update accounts set kind = 'card' where id = $1`, f.acct)
		typed := f.typedOn(cash, -5000)
		f.sendOn(5000)
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, typed, f.acct, nil))
		if n := f.count(`transfer_pairs`); n != 1 {
			t.Fatalf("%d transfer pairs, want 1", n)
		}
		f.sendOn(-5000)
		f.wantPayments("taken back", f.acct)
		if got, want := f.lastChange(cash), "-5000 USD, 5000 USD arrived > -5000 USD"; got != want {
			t.Errorf("history = %q, want %q", got, want)
		}
	})
	t.Run("a transfer", func(t *testing.T) {
		f := newCorrectionFixture(t)
		jar := f.manualOf(f.jordan, accounts.KindSavings, "Jar", 100000, "2026-10-25")
		typed := f.typedOn(jar, 5000)
		f.sendOn(-5000)
		f.check(f.svc.LinkTransfer(f.ctx, f.jordan, f.scalar(`select id from transactions where simplefin_id = 'm1'`), typed))
		f.sendOn(5000)
		f.wantPair("money in", 0, typed, 5000, jar, 105000)
		if got, want := f.lastChange(jar), "-5000 USD, 5000 USD arrived > 5000 USD"; got != want {
			t.Errorf("history = %q, want %q", got, want)
		}
	})
}

// TestTransferHistoryHidesTheOtherSide: someone who sees one account reads its amount only.
func TestTransferHistoryHidesTheOtherSide(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	f.inCurrency("EUR")
	jar := f.manualOf(f.jordan, accounts.KindSavings, "Jar", 100000, "2026-10-25")
	typed := f.typedOn(jar, 5400)
	f.sendOn(-5000)
	f.check(f.svc.LinkTransfer(f.ctx, f.jordan, f.scalar(`select id from transactions where simplefin_id = 'm1'`), typed))
	f.sendOn(-6000)
	for account, want := range map[int64]string{jar: "hidden, 5400 USD arrived > hidden, 5400 USD arrived", f.acct: "-5000 EUR > -6000 EUR"} {
		f.exec(`delete from account_shares`)
		f.check(f.svc.Share(f.ctx, f.jordan, account, f.casey, accounts.RightsView))
		h, err := f.svc.History(f.ctx, f.casey, account)
		f.check(err)
		c := f.change(h, accounts.ActionPaymentChanged)
		if got := amountsOf(t, c.Before) + " > " + amountsOf(t, c.After); got != want {
			t.Errorf("account %d: %q, want %q", account, got, want)
		}
	}
}
