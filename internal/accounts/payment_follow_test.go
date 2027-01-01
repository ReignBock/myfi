package accounts_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/simplefin"
)

// A bank that corrects a payment of a card or loan, or the currency of an account.

// bankPayment has the bank send a payment from Everyday Checking that a person links
// to an account. It returns the payment and what corrects its amount.
func (f *correctionFixture) bankPayment(on string, amount money.Cents, target int64) (int64, func(money.Cents)) {
	f.t.Helper()
	return f.bankPaymentOf(on, amount, target, nil)
}

// bankPaymentOf is bankPayment with what arrived.
func (f *correctionFixture) bankPaymentOf(on string, amount money.Cents, target int64, arrived *money.Cents) (int64, func(money.Cents)) {
	f.t.Helper()
	send := func(amount money.Cents) {
		f.t.Helper()
		f.bank.RemoveTransaction("a1", "m1")
		f.bank.AddTransaction("a1", simplefin.Transaction{ID: "m1", Posted: day(on).Add(12 * time.Hour), Amount: amount, Description: "LENDER"})
		f.syncAgain()
	}
	send(amount)
	tx := f.scalar(`select id from transactions where simplefin_id = 'm1'`)
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, target, arrived))
	return tx, send
}

// TestCorrectedLoanPayment: the entry a group shares follows the bank until its month is
// settled. A payment that is no longer money out pays nothing.
func TestCorrectedLoanPayment(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	loan, bill := f.splitHomeLoan()
	tx, correct := f.bankPayment("2026-12-10", -mortgagePayment, loan)
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	correct(-180000)
	f.wantPayments("less", loan, 180000)
	f.wantEntries(bill, "2026-12-15 185000/- Jordan")
	if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-12-15"); d.Covered || d.Paid != 180000 {
		t.Fatalf("less: due = %+v", d)
	}
	correct(-190000)
	f.wantPayments("more", loan, 190000)
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	correct(0)
	f.wantPayments("nothing", loan)
	f.wantEntries(bill, "2026-12-15 185000/- Jordan")
	h := f.history(loan)
	if last := h[len(h)-1]; last.Action != accounts.ActionUnlink || last.ActorID != nil {
		t.Fatalf("history = %+v", last)
	}

	correct(-mortgagePayment)
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil))
	f.settleMonth(2026, time.December)
	correct(-170000)
	f.wantPayments("settled", loan, mortgagePayment)
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
}

// TestCorrectedPaymentAfterTheSplit: the entry a group keeps from a split that ended has
// no more than was paid, and goes when nothing was.
func TestCorrectedPaymentAfterTheSplit(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	loan, bill := f.splitHomeLoan()
	_, correct := f.bankPayment("2026-12-10", -mortgagePayment, loan)
	f.endSplit(bill)
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	correct(-180000)
	f.wantEntries(bill, "2026-12-15 180000/180000 Jordan")
	correct(-190000)
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	correct(100)
	f.wantEntries(bill)
}

// TestCorrectedCardPayment: what a card nobody shares is paid follows the bank too.
func TestCorrectedCardPayment(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
	_, correct := f.bankPayment("2026-11-15", -5000, card)
	correct(-5500)
	f.wantPayments("more", card, 5500)
	if a := f.account(f.jordan, card); a.Balance != -94500 {
		t.Errorf("balance = %d, want -94500", a.Balance)
	}
}

// TestBankChangesACurrency: a payment that was in one currency counts for nothing the
// moment it is in two, so it is unlinked, and a person can say what arrived. One whose
// transfer says what arrived counts for that, and one back in one currency for itself.
func TestBankChangesACurrency(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
	tx, _ := f.bankPayment("2026-11-15", -5000, card)
	f.inCurrency("EUR")
	f.wantPayments("in euros", card)
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, card, ptr[money.Cents](5400)))
	f.syncAgain()
	f.wantPayments("typed", card, 5400)
	f.inCurrency("USD")
	f.wantPayments("in dollars again", card, 5000)

	must := f.must
	must(f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-11-15"), Amount: 5000, Description: "Payment"}))
	f.inCurrency("EUR")
	f.wantPayments("with its transfer", card, 5000)
}

// TestCorrectedDate: a linked payment takes the date that the bank corrects, and what is
// due follows. In a settled month it waits until that is open again.
func TestCorrectedDate(t *testing.T) {
	t.Parallel()
	redate := func(f *linkFixture, tx int64, on string) {
		f.t.Helper()
		f.exec(`update transactions set posted_on = $2 where id = $1`, tx, on)
		f.svc.FollowCorrections(f.ctx)
	}
	t.Run("a card, before and after the finance day", func(t *testing.T) {
		f := newLinkFixture(t)
		f.days(f.jordan, 1)
		card := f.visa()
		tx := f.pay(card, "2026-11-02", 5000)
		redate(f, tx, "2026-10-30")
		if n := f.count(`payment_links where transaction_id = $1 and snap_posted_on = '2026-10-30'`, tx); n != 1 {
			t.Fatal("the payment has its old date")
		}
		if h := f.history(card); h[len(h)-1].Action != accounts.ActionLink {
			t.Errorf("history = %+v, and no amount changed", h[len(h)-1])
		}
	})
	t.Run("a loan nobody shares", func(t *testing.T) {
		f := newLinkFixture(t)
		loan := f.homeLoan()
		tx := f.pay(loan, "2026-12-16", mortgagePayment)
		f.wantDue(f.jordan, loan, "2026-12-15 185000/185000 covered")
		redate(f, tx, "2026-11-29")
		f.wantDue(f.jordan, loan, "2026-12-15 0/185000")
	})
	t.Run("a split loan", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.autumnLoan()
		tx := f.pay(loan, "2026-11-14", mortgagePayment)
		f.pay(loan, "2026-12-14", mortgagePayment)
		f.wantPays(loan, "2026-11-14 for 2026-10-15", "2026-12-14 for 2026-11-15")
		f.settleMonth(2026, time.October)
		redate(f, tx, "2026-10-14")
		f.wantPays(loan, "2026-11-14 for 2026-10-15", "2026-12-14 for 2026-11-15")
		_, err := f.sp.ReopenMonth(f.ctx, f.jordan, f.group, months.Month{Year: 2026, Month: time.October})
		f.check(err)
		f.wantPays(loan, "2026-10-14 for 2026-10-15", "2026-12-14 for 2026-11-15")
		f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/- Jordan")
	})
	t.Run("a bill", func(t *testing.T) {
		f := newLinkFixture(t)
		bill := f.addBill(f.jordan, f.paidFrom(utilities("2026-11-10"), f.everyday)).ID
		tx := f.tx(f.everyday, "2026-11-10", -14000, "CITY UTILITIES")
		f.linkDue(f.jordan, tx, bill, "2026-11-10")
		f.check(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Acknowledge: true}))
		redate(f, tx, "2026-11-12")
		if _, dues := f.readBill(f.jordan, bill); len(dues) == 0 || len(dues[0].Links) != 1 || !dues[0].Links[0].PostedOn.Equal(day("2026-11-12")) {
			t.Fatalf("dues = %+v", dues)
		}
		if n := f.count(`bill_links where transaction_id = $1 and acknowledged_at is not null`, tx); n != 1 {
			t.Error("the answer to the difference is gone")
		}
	})
	t.Run("a transaction split alone", func(t *testing.T) {
		f := newLinkFixture(t)
		tx := f.dinner()
		f.splitTx(f.jordan, tx, f.halves("2026-11-10"))
		redate(f, tx, "2026-11-12")
		if n := f.count(`bill_links where transaction_id = $1 and snap_posted_on = '2026-11-12'`, tx); n != 1 {
			t.Fatal("the link has the old date")
		}
	})
}

// TestSplitLoanChangesCurrency: groups count US dollars, so the split of a loan ends once
// its account is in another currency. The months that are done stay.
func TestSplitLoanChangesCurrency(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(f *correctionFixture, loan int64){
		"a sync": func(f *correctionFixture, _ int64) {
			f.bank.SetAccounts([]simplefin.Account{
				{ID: "a1", ConnID: "c1", Name: "Everyday Checking", Currency: "USD", Balance: 100000, BalanceDate: f.clk.now()},
				{ID: "l1", ConnID: "c1", Name: "Sofa", Currency: "EUR", Balance: -100000, BalanceDate: f.clk.now()},
			})
			f.syncAgain()
		},
		"the hourly run": func(f *correctionFixture, loan int64) {
			f.exec(`update accounts set currency = 'EUR' where id = $1`, loan)
			f.generate()
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCorrectionFixture(t)
			loan, bill := f.splitSynced(accounts.KindLoan, accounts.Details{DueDay: 16, RateBP: 600, PaymentCents: cents(10000), TermMonths: ptr(360)}, "2026-11-16")
			f.play(loan, "day 17, handled 16")
			f.settleMonth(2026, time.November)
			f.play(loan, "dec 17, handled 46")
			f.sync.clk.set(time.Date(2027, 1, 4, 12, 0, 0, 0, time.UTC))
			f.syncAgain()
			f.generate()
			paid := []string{"2026-11-16 10000/10000 Jordan", "2026-12-16 10000/10000 Jordan"}
			f.wantEntries(bill, append(paid, "2027-01-16 10000/- Jordan")...)
			change(f, loan)
			f.wantEntries(bill, paid...)
			f.sync.clk.set(time.Date(2027, 2, 4, 12, 0, 0, 0, time.UTC))
			f.generate()
			f.wantEntries(bill, paid...)
			if n := f.count(`bill_splits where bill_id = $1 and ended_on is null`, bill); n != 0 {
				t.Fatal("the split still runs")
			}
			for _, of := range []string{`bill_history where action = 'bill.changed' and bill_id = $1 and before ? 'split' and not after ? 'split' and actor_id is null`,
				`history where kind = 'bill.removed' and (before->>'id')::bigint = $1 and actor_id is null`} {
				if n := f.count(of, bill); n != 1 {
					t.Errorf("%d lines in %s", n, of)
				}
			}
		})
	}
}

// TestCorrectedPaymentPaidAnotherWay: the person said the due date is paid, so a
// correction changes nothing of an entry that a split left.
func TestCorrectedPaymentPaidAnotherWay(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	loan, bill := f.splitHomeLoan()
	_, correct := f.bankPayment("2026-12-10", -100000, loan)
	f.moveTo("2026-12-16")
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-12-15"), accounts.DueItem{}))
	f.endSplit(bill)
	correct(-90000)
	f.wantPayments("less", loan, 90000)
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
}

// TestCorrectedPaymentLockOrder: a correction takes the bill, then both accounts, in the
// order a link does.
func TestCorrectedPaymentLockOrder(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	loan, bill := f.splitHomeLoan()
	paid, _ := f.bankPayment("2026-12-10", -mortgagePayment, loan)
	f.exec(`update transactions set amount_cents = -180000 where id = $1`, paid)
	tx, err := f.db.Begin(f.ctx)
	f.check(err)
	defer func() { _ = tx.Rollback(f.ctx) }()
	_, err = tx.Exec(f.ctx, `select 1 from bills where id = $1 for update`, bill)
	f.check(err)
	done := make(chan error, 1)
	go func() { done <- f.svc.FollowPayments(f.ctx, f.conn) }()
	f.waitForLock()
	if _, err := tx.Exec(f.ctx, `select 1 from accounts where id = any($1) for update nowait`, []int64{f.acct, loan}); err != nil {
		t.Errorf("an account is taken: %v", err)
	}
	f.check(tx.Rollback(f.ctx))
	f.check(<-done)
	f.wantEntries(bill, "2026-12-15 185000/- Jordan")
}

// inCurrency makes the bank say that the synced account is in a currency.
func (f *correctionFixture) inCurrency(currency string) {
	f.t.Helper()
	f.bank.SetAccounts([]simplefin.Account{{ID: "a1", ConnID: "c1", Name: "Everyday Checking", Currency: currency, Balance: 100000, BalanceDate: f.clk.now()}})
	f.syncAgain()
}

// lastChange is the newest record of a payment that myFi changed on an account.
func (f *correctionFixture) lastChange(account int64) string {
	f.t.Helper()
	for _, h := range slices.Backward(f.history(account)) {
		if h.Action == accounts.ActionPaymentChanged {
			if h.ActorID != nil {
				f.t.Errorf("person %d made the change", *h.ActorID)
			}
			return amountsOf(f.t, h.Before) + " > " + amountsOf(f.t, h.After)
		}
	}
	return ""
}

// TestCorrectedPaymentIsInHistory: both accounts say what the bank changed.
func TestCorrectedPaymentIsInHistory(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
	_, correct := f.bankPayment("2026-11-15", -5000, card)
	for _, c := range []struct {
		amount money.Cents
		want   string
	}{
		{-5500, "-5000 USD, 5000 USD arrived > -5500 USD, 5500 USD arrived"},
		{5500, "-5500 USD, 5500 USD arrived > 5500 USD"},
	} {
		correct(c.amount)
		for _, account := range []int64{f.acct, card} {
			if got := f.lastChange(account); got != c.want {
				t.Errorf("account %d: %q, want %q", account, got, c.want)
			}
		}
	}
	n := f.count(`account_history`)
	f.syncAgain()
	if got := f.count(`account_history`); got != n {
		t.Errorf("a sync with nothing new wrote %d records", got-n)
	}
}

// TestCorrectedPaymentAcrossCurrencies: what a person said arrived was of the amount
// before. A bank's own money in stays known.
func TestCorrectedPaymentAcrossCurrencies(t *testing.T) {
	t.Parallel()
	t.Run("typed when it was linked", func(t *testing.T) {
		f := newCorrectionFixture(t)
		f.inCurrency("EUR")
		card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
		tx, correct := f.euroPayment(card, 5400)
		correct(-6000)
		f.wantPayments("corrected", card)
		want := "-5000 EUR, 5400 USD arrived > -6000 EUR"
		if a, b := f.lastChange(f.acct), f.lastChange(card); a != want || b != want {
			t.Errorf("history = %q and %q, want %q", a, b, want)
		}
		if h := f.change(f.history(card), accounts.ActionUnlink); h.ActorID != nil {
			t.Errorf("person %d unlinked it", *h.ActorID)
		}
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, card, ptr[money.Cents](6500)))
		f.syncAgain()
		f.wantPayments("linked again", card, 6500)
	})
	t.Run("typed on the card", func(t *testing.T) {
		f := newCorrectionFixture(t)
		f.inCurrency("EUR")
		card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
		f.typedOn(card, 5400)
		_, correct := f.euroPayment(card, 5400)
		correct(-6000)
		f.wantPayments("corrected", card)
		if n := f.count(`transfer_pairs`); n != 0 {
			t.Errorf("%d transfer pairs, want 0", n)
		}
	})
	t.Run("reported by the card's bank", func(t *testing.T) {
		f := newCorrectionFixture(t)
		f.inCurrency("EUR")
		f.conns[f.jordan] = f.conn
		card := f.syncedAccount(f.jordan, accounts.KindCard, "Visa")
		f.tx(card, "2026-11-15", 5400, "THANK YOU")
		_, correct := f.euroPayment(card, 5400)
		correct(-6000)
		f.wantPayments("corrected", card, 5400)
	})
	t.Run("taken back by the card's bank", func(t *testing.T) {
		for _, now := range []int64{0, -5400} {
			f := newCorrectionFixture(t)
			f.inCurrency("EUR")
			f.conns[f.jordan] = f.conn
			card := f.syncedAccount(f.jordan, accounts.KindCard, "Visa")
			in := f.tx(card, "2026-11-15", 5400, "THANK YOU")
			f.euroPayment(card, 5400)
			f.exec(`update transactions set amount_cents = 5500 where id = $1`, in)
			f.syncAgain()
			f.wantPayments("corrected", card, 5500)
			f.exec(`update transactions set amount_cents = $2 where id = $1`, in, now)
			f.syncAgain()
			f.wantPayments("taken back", card)
			if got, want := f.lastChange(card), "-5000 EUR, 5500 USD arrived > -5000 EUR"; got != want {
				t.Errorf("history = %q, want %q", got, want)
			}
		}
	})
}

// TestPaymentTakenBackInOneCurrency: the bank of the account paid reported the money in,
// and now says that nothing arrived. The payment counts for nothing, and myFi unlinks it
// and its transfer.
func TestPaymentTakenBackInOneCurrency(t *testing.T) {
	t.Parallel()
	for _, now := range []int64{0, -5000} {
		f := newCorrectionFixture(t)
		f.conns[f.jordan] = f.conn
		card := f.syncedAccount(f.jordan, accounts.KindCard, "Visa")
		in := f.tx(card, "2026-11-15", 5000, "THANK YOU")
		f.bankPayment("2026-11-15", -5000, card)
		if n := f.count(`transfer_pairs where in_transaction_id = $1`, in); n != 1 {
			t.Fatalf("%d transfer pairs, want 1", n)
		}
		f.exec(`update transactions set amount_cents = $2 where id = $1`, in, now)
		f.syncAgain()
		f.wantPayments("taken back", card)
		if n := f.count(`transfer_pairs`); n != 0 {
			t.Errorf("%d transfer pairs, want 0", n)
		}
		if got, want := f.lastChange(card), "-5000 USD, 5000 USD arrived > -5000 USD"; got != want {
			t.Errorf("history = %q, want %q", got, want)
		}
	}
}

// euroPayment is bankPayment of 50.00 euros on 2026-11-15, of which arrived reached target.
func (f *correctionFixture) euroPayment(target int64, arrived money.Cents) (int64, func(money.Cents)) {
	f.t.Helper()
	return f.bankPaymentOf("2026-11-15", -5000, target, &arrived)
}

// TestReopenedPaymentInAnotherCurrency: a settled month keeps a payment whose account the
// bank moved to another currency. Once it is reopened, nobody knows what arrived.
func TestReopenedPaymentInAnotherCurrency(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	loan, bill := f.splitHomeLoan()
	f.bankPayment("2026-12-10", -mortgagePayment, loan)
	f.settleMonth(2026, time.December)
	f.inCurrency("EUR")
	f.wantPayments("settled", loan, mortgagePayment)
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	_, err := f.sp.ReopenMonth(f.ctx, f.jordan, f.group, months.Month{Year: 2026, Month: time.December})
	f.check(err)
	f.wantPayments("reopened", loan)
	f.wantEntries(bill, "2026-12-15 185000/- Jordan")
}
