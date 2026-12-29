package accounts_test

import (
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
)

// A bank that corrects a payment of a card or loan, or the currency of an account.

// bankPayment has the bank send a payment from Everyday Checking that a person links
// to an account. It returns the payment and what corrects its amount.
func (f *correctionFixture) bankPayment(on string, amount money.Cents, target int64) (int64, func(money.Cents)) {
	f.t.Helper()
	send := func(amount money.Cents) {
		f.t.Helper()
		f.bank.RemoveTransaction("a1", "m1")
		f.bank.AddTransaction("a1", simplefin.Transaction{ID: "m1", Posted: day(on).Add(12 * time.Hour), Amount: amount, Description: "LENDER"})
		f.syncAgain()
	}
	send(amount)
	tx := f.scalar(`select id from transactions where simplefin_id = 'm1'`)
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, target, nil))
	return tx, send
}

// TestCorrectedLoanPayment: the entry a group shares follows the bank until its month is
// settled. A payment that is no longer money out pays nothing.
func TestCorrectedLoanPayment(t *testing.T) {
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
	f := newCorrectionFixture(t)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
	tx, _ := f.bankPayment("2026-11-15", -5000, card)
	in := func(currency string) {
		t.Helper()
		f.bank.SetAccounts([]simplefin.Account{{ID: "a1", ConnID: "c1", Name: "Everyday Checking", Currency: currency, Balance: 100000, BalanceDate: f.clk.now()}})
		f.syncAgain()
	}
	in("EUR")
	f.wantPayments("in euros", card)
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, card, ptr[money.Cents](5400)))
	f.syncAgain()
	f.wantPayments("typed", card, 5400)
	in("USD")
	f.wantPayments("in dollars again", card, 5000)

	must := f.must
	must(f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-11-15"), Amount: 5000, Description: "Payment"}))
	in("EUR")
	f.wantPayments("with its transfer", card, 5000)
}

// TestCorrectedPaymentPaidAnotherWay: the person said the due date is paid, so a
// correction changes nothing of an entry that a split left.
func TestCorrectedPaymentPaidAnotherWay(t *testing.T) {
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
