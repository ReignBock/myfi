package accounts_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
)

// The last payment of a loan and the payoff of a promotion are what the account
// owes. The money that pays them lowers the balance too, on another day than it is
// linked, and may never lower the amount the group shares.

// wantNet compares what each member of House gets back for a month, negative
// when they owe.
func (f *linkFixture) wantNet(y int, m time.Month, jordan, casey money.Cents) {
	f.t.Helper()
	got := map[money.PersonID]money.Cents{}
	for _, b := range f.month(y, m).Balances {
		got[b.Person] = b.Net
	}
	if got[f.jordan] != jordan || got[f.casey] != casey {
		f.t.Fatalf("settle: Jordan %d, Casey %d, want %d and %d", got[f.jordan], got[f.casey], jordan, casey)
	}
}

// payoffPromo is payoffOf with $900.
func (f *linkFixture) payoffPromo() (promo, bill int64) {
	f.t.Helper()
	return f.payoffOf(90000)
}

// payoffOf makes a manual promotion of Jordan's that owes an amount, with its
// payoff on December 20 and nothing due before it. Jordan's finance day is
// December 15, and it is that day. It is split with Casey.
func (f *linkFixture) payoffOf(owed money.Cents) (promo, bill int64) {
	f.t.Helper()
	f.moveTo("2026-12-10")
	f.days(f.jordan, 15)
	promo = f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -owed, "2026-12-01")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, promo, accounts.Details{DueDay: 25, PaymentCents: cents(10000), PromoEndOn: ptr(day("2026-12-23")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}))
	bill = f.billOf(promo)
	f.split(f.jordan, bill, f.halves("2026-12-20"))
	f.moveTo("2026-12-15")
	f.wantEntries(bill, fmt.Sprintf("2026-12-20 %d/- Jordan", owed))
	return promo, bill
}

// TestSharedPayoff: the payments of a manual promotion's payoff.
func TestSharedPayoff(t *testing.T) {
	t.Parallel()
	const paid = "2026-12-20 90000/90000 Jordan"
	const waits = "2026-12-20 90000/- Jordan"
	t.Run("in part", func(t *testing.T) {
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.pay(promo, "2026-12-15", 50000)
		f.generate()
		f.wantEntries(bill, waits)
		f.wantNet(2026, 12, 0, 0)
		f.wantDue(f.jordan, promo, "2026-12-20 50000/90000")
		f.pay(promo, "2026-12-15", 40000)
		f.generate()
		f.wantEntries(bill, paid)
		f.wantNet(2026, 12, 45000, -45000)
		f.wantDue(f.jordan, promo, "2026-12-20 90000/90000 covered")
	})
	t.Run("in full", func(t *testing.T) {
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.pay(promo, "2026-12-15", 90000)
		f.generate()
		f.wantEntries(bill, paid)
		f.wantNet(2026, 12, 45000, -45000)
	})
	t.Run("unlink a part", func(t *testing.T) {
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.pay(promo, "2026-12-15", 50000)
		rest := f.pay(promo, "2026-12-15", 40000)
		f.wantEntries(bill, paid)
		f.check(f.svc.Unlink(f.ctx, f.jordan, rest))
		f.generate()
		f.wantEntries(bill, waits)
		f.wantDue(f.jordan, promo, "2026-12-20 50000/90000")
		f.pay(promo, "2026-12-15", 40000)
		f.wantEntries(bill, paid)
		f.wantNet(2026, 12, 45000, -45000)
	})
	t.Run("the day before", func(t *testing.T) {
		// It counts toward no due date, so it lowers what is owed, after 7 days.
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.pay(promo, "2026-12-14", 50000)
		f.pay(promo, "2026-12-15", 40000)
		f.wantEntries(bill, waits)
		f.moveTo("2026-12-22")
		f.wantEntries(bill, "2026-12-20 40000/40000 Jordan")
		f.wantNet(2026, 12, 20000, -20000)
	})
	t.Run("the day after", func(t *testing.T) {
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.moveTo("2026-12-16")
		f.pay(promo, "2026-12-16", 50000)
		f.generate()
		f.wantEntries(bill, waits)
		f.pay(promo, "2026-12-16", 40000)
		f.wantEntries(bill, paid)
		f.wantNet(2026, 12, 45000, -45000)
	})
	t.Run("typed on the promotion", func(t *testing.T) {
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, promo, f.everyday, accounts.EntryInput{PostedOn: day("2026-12-15"), Amount: 90000, Description: "Payoff"}))
		f.generate()
		f.wantEntries(bill, waits)
	})
	t.Run("typed, then linked", func(t *testing.T) {
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.must(f.svc.AddEntry(f.ctx, f.jordan, promo, accounts.EntryInput{PostedOn: day("2026-12-15"), Amount: 90000, Description: "Payoff"}))
		f.wantEntries(bill, waits)
		f.pay(promo, "2026-12-15", 90000)
		f.wantEntries(bill, paid)
		f.wantNet(2026, 12, 45000, -45000)
	})
	t.Run("a charge", func(t *testing.T) {
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.pay(promo, "2026-12-15", 50000)
		f.must(f.svc.AddEntry(f.ctx, f.jordan, promo, accounts.EntryInput{PostedOn: day("2026-12-15"), Amount: -5000, Description: "Fee"}))
		f.wantEntries(bill, "2026-12-20 95000/- Jordan")
	})
	t.Run("a typed balance", func(t *testing.T) {
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.pay(promo, "2026-12-15", 50000)
		// It already has the payment in it.
		f.check(f.svc.Confirm(f.ctx, f.jordan, promo, nil, day("2026-12-15"), -40000))
		f.wantEntries(bill, waits)
	})
	t.Run("a typed correction", func(t *testing.T) {
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.check(f.svc.Confirm(f.ctx, f.jordan, promo, nil, day("2026-12-15"), -80000))
		f.wantEntries(bill, waits)
		f.moveTo("2026-12-22")
		f.wantEntries(bill, "2026-12-20 80000/- Jordan")
	})
	t.Run("split after a payment", func(t *testing.T) {
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
		f.pay(promo, "2026-12-15", 50000)
		f.wantDue(f.jordan, promo, "2026-12-20 40000/40000 covered")
		f.split(f.jordan, bill, f.halves("2026-12-20"))
		f.wantEntries(bill, waits)
		f.wantDue(f.jordan, promo, "2026-12-20 50000/90000")
	})
}

// TestSharedPayoffNextMonth: the finance day is in the month before the payoff.
func TestSharedPayoffNextMonth(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-15")
	f.days(f.jordan, 15)
	promo := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -90000, "2026-12-01")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, promo, accounts.Details{DueDay: 9, PaymentCents: cents(10000), PromoEndOn: ptr(day("2027-01-08")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}))
	f.exec(`update accounts set created_at = '2026-12-12T00:00:00Z' where id = $1`, promo)
	bill := f.billOf(promo)
	f.split(f.jordan, bill, f.halves("2027-01-05"))
	f.pay(promo, "2026-12-15", 50000)
	f.moveTo("2027-01-02")
	f.wantEntries(bill, "2027-01-05 90000/- Jordan")
	f.moveTo("2027-01-03")
	f.pay(promo, "2027-01-03", 40000)
	f.wantEntries(bill, "2027-01-05 90000/90000 Jordan")
	f.wantNet(2027, 1, 45000, -45000)
}

// lastPayment makes a synced loan of Jordan's that owes $1,000, split with Casey.
// It is due on November 25, and it is Jordan's finance day, November 15.
func (f *correctionFixture) lastPayment() (loan, bill int64) {
	f.t.Helper()
	f.sync.bankAccount("l1", "Car loan", -100000)
	f.syncAgain()
	loan = f.scalar(`select id from accounts where simplefin_id = 'l1'`)
	f.exec(`update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1`, loan)
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, loan, accounts.AccountUpdate{Kind: ptr(accounts.KindLoan)}))
	f.days(f.jordan, 15)
	terms := mortgageTerms
	terms.DueDay = 25
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	bill = f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-11-25"))
	f.wantEntries(bill, "2026-11-25 100000/- Jordan")
	return loan, bill
}

// shareWait is how long a lower amount waits.
const shareWait = 7 * 24 * time.Hour

// owes sets what the bank says the loan owes, then syncs.
func (f *correctionFixture) owes(amount money.Cents) {
	f.t.Helper()
	f.bank.SetBalance("l1", -amount)
	f.syncAgain()
}

// TestSharedLastPayment: the payments of a synced loan's last due date.
func TestSharedLastPayment(t *testing.T) {
	t.Parallel()
	const paid = "2026-11-25 100000/100000 Jordan"
	const waits = "2026-11-25 100000/- Jordan"
	t.Run("in part", func(t *testing.T) {
		f := newCorrectionFixture(t)
		loan, bill := f.lastPayment()
		f.pay(loan, "2026-11-15", 60000)
		f.wantEntries(bill, waits)
		f.owes(40000)
		f.wantEntries(bill, waits)
		f.wantNet(2026, 11, 0, 0)
		rest := f.pay(loan, "2026-11-15", 40000)
		f.owes(0)
		f.generate()
		f.wantEntries(bill, paid)
		f.wantNet(2026, 11, 50000, -50000)
		f.check(f.svc.Unlink(f.ctx, f.jordan, rest))
		f.generate()
		f.wantEntries(bill, waits)
	})
	t.Run("the balance first", func(t *testing.T) {
		f := newCorrectionFixture(t)
		loan, bill := f.lastPayment()
		f.owes(0)
		f.wantEntries(bill, waits)
		// Days later it still waits, whatever the bank says since.
		f.sync.clk.add(72 * time.Hour)
		f.syncAgain()
		f.generate()
		f.wantEntries(bill, waits)
		f.wantDue(f.jordan, loan, "2026-11-25 0/100000")
		f.pay(loan, "2026-11-15", 100000)
		f.wantEntries(bill, paid)
		f.wantNet(2026, 11, 50000, -50000)
	})
	t.Run("an automatic link", func(t *testing.T) {
		f := newCorrectionFixture(t)
		loan, bill := f.lastPayment()
		f.exec(`insert into auto_confirm (person_id, target_kind, target_id, "on", streak) values ($1, 'account', $2, true, 3)`, int64(f.jordan), loan)
		f.bank.AddTransaction("a1", simplefin.Transaction{ID: "h1", Posted: start.Add(10 * time.Hour), Amount: -100000, Description: "CAR LOAN PAYMENT"})
		f.owes(0)
		if n := f.count(`payment_links where target_account_id = $1 and automatic and bill_due_id is not null`, loan); n != 1 {
			t.Fatalf("%d automatic links, want 1", n)
		}
		f.wantEntries(bill, paid)
		f.wantNet(2026, 11, 50000, -50000)
	})
	t.Run("the day before", func(t *testing.T) {
		f := newCorrectionFixture(t)
		loan, bill := f.lastPayment()
		f.days(f.jordan, 17) // the due date's finance day is now the 17th
		f.sync.clk.add(24 * time.Hour)
		f.pay(loan, "2026-11-16", 60000)
		f.owes(40000)
		f.wantEntries(bill, waits)
		f.sync.clk.add(shareWait)
		f.syncAgain()
		f.wantEntries(bill, "2026-11-25 40000/- Jordan")
	})
	t.Run("the day after", func(t *testing.T) {
		f := newCorrectionFixture(t)
		loan, bill := f.lastPayment()
		f.sync.clk.add(24 * time.Hour)
		f.pay(loan, "2026-11-16", 60000)
		f.owes(40000)
		f.wantEntries(bill, waits)
		f.pay(loan, "2026-11-16", 40000)
		f.owes(0)
		f.wantEntries(bill, paid)
		f.wantNet(2026, 11, 50000, -50000)
	})
	t.Run("a charge and escrow", func(t *testing.T) {
		f := newCorrectionFixture(t)
		loan, bill := f.lastPayment()
		f.owes(105000)
		f.wantEntries(bill, "2026-11-25 105000/- Jordan")
		f.check(f.svc.SetEscrow(f.ctx, f.jordan, loan, day("2026-11-01"), 10000))
		f.wantEntries(bill, "2026-11-25 115000/- Jordan")
		f.pay(loan, "2026-11-15", 60000)
		f.owes(55000) // $100 of the payment is escrow
		f.sync.clk.add(shareWait)
		f.syncAgain()
		f.wantEntries(bill, "2026-11-25 115000/- Jordan")
		terms := mortgageTerms
		terms.DueDay, terms.PaymentCents = 25, cents(90000)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		f.wantEntries(bill, "2026-11-25 90000/- Jordan")
	})
	t.Run("another finance day", func(t *testing.T) {
		// The payment is in the balance of the new finance day.
		f := newCorrectionFixture(t)
		loan, bill := f.lastPayment()
		f.pay(loan, "2026-11-15", 60000)
		f.sync.clk.add(48 * time.Hour)
		f.exec(`insert into account_balances (account_id, day, balance_cents) values ($1, '2026-11-14', -100000)`, loan)
		f.owes(40000)
		f.days(f.jordan, 17)
		f.wantEntries(bill, waits)
		f.sync.clk.add(24 * time.Hour)
		f.syncAgain()
		f.wantEntries(bill, waits)
	})
}

// TestPrivatePayoffAsBefore: with no split, a payment on the finance day lowers
// the amount due as the balance does.
func TestPrivatePayoffAsBefore(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	promo, bill := f.payoffPromo()
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	f.wantDue(f.jordan, promo, "2026-12-20 0/90000")
	first := f.pay(promo, "2026-12-15", 50000)
	f.wantDue(f.jordan, promo, "2026-12-20 40000/40000 covered")
	f.check(f.svc.Unlink(f.ctx, f.jordan, first))
	f.pay(promo, "2026-12-15", 90000)
	if got := f.dueFor(f.jordan, promo); slices.ContainsFunc(got, func(d accounts.Due) bool { return d.Payoff }) {
		t.Fatalf("due = %s", fmt.Sprint(got))
	}
}

// TestSharedPayoffAndPayment: a regular payment of $100 and the payoff of $900 have
// the same finance day. What pays the one is no payment of the other.
func TestSharedPayoffAndPayment(t *testing.T) {
	t.Parallel()
	const sofa = "2026-11-20 10000/%s Jordan"
	entries := func(f *linkFixture, bill int64, payment, payoff string) {
		f.t.Helper()
		f.wantEntries(bill, fmt.Sprintf(sofa, payment), "2026-11-28 90000/"+payoff+" Jordan")
	}
	details := accounts.Details{DueDay: 20, PaymentCents: cents(10000), PromoEndOn: ptr(day("2026-11-30")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(2)}
	synced := func(t *testing.T) (f *correctionFixture, promo, bill int64) {
		f = newCorrectionFixture(t)
		f.sync.bankAccount("l1", "Sofa", -100000)
		f.syncAgain()
		promo = f.scalar(`select id from accounts where simplefin_id = 'l1'`)
		f.exec(`update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1`, promo)
		f.must(f.svc.UpdateAccount(f.ctx, f.jordan, promo, accounts.AccountUpdate{Kind: ptr(accounts.KindPromotion)}))
		f.days(f.jordan, 15)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, promo, details))
		bill = f.billOf(promo)
		f.split(f.jordan, bill, f.halves("2026-11-20"))
		entries(f.linkFixture, bill, "-", "-")
		return f, promo, bill
	}
	t.Run("synced", func(t *testing.T) {
		f, promo, bill := synced(t)
		f.pay(promo, "2026-11-15", 10000)
		entries(f.linkFixture, bill, "10000", "-")
		f.owes(90000)
		entries(f.linkFixture, bill, "10000", "-")
		f.owes(0)
		entries(f.linkFixture, bill, "10000", "-")
		f.pay(promo, "2026-11-15", 90000)
		entries(f.linkFixture, bill, "10000", "90000")
		f.wantNet(2026, 11, 50000, -50000)
	})
	t.Run("synced, split after the payment", func(t *testing.T) {
		f, promo, bill := synced(t)
		f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
		f.exec(`insert into account_balances (account_id, day, balance_cents) values ($1, '2026-11-14', -100000)`, promo)
		f.pay(promo, "2026-11-15", 10000)
		f.owes(90000)
		f.split(f.jordan, bill, f.halves("2026-11-20"))
		entries(f.linkFixture, bill, "10000", "-")
		f.owes(0)
		entries(f.linkFixture, bill, "10000", "-")
	})
	t.Run("synced, all at once", func(t *testing.T) {
		// The $1,000 goes to the oldest due date, and money beyond it is not shared.
		// The payoff goes once nothing has been owed for 7 days.
		f, promo, bill := synced(t)
		f.pay(promo, "2026-11-15", 100000)
		f.owes(0)
		entries(f.linkFixture, bill, "10000", "-")
		f.sync.clk.add(shareWait)
		f.syncAgain()
		f.wantEntries(bill, fmt.Sprintf(sofa, "10000"))
	})
	t.Run("manual", func(t *testing.T) {
		f := newCorrectionFixture(t)
		promo := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -100000, "2026-11-01")
		f.days(f.jordan, 15)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, promo, details))
		bill := f.billOf(promo)
		f.split(f.jordan, bill, f.halves("2026-11-20"))
		f.pay(promo, "2026-11-15", 10000)
		entries(f.linkFixture, bill, "10000", "-")
		f.pay(promo, "2026-11-15", 90000)
		f.generate()
		entries(f.linkFixture, bill, "10000", "90000")
		f.wantNet(2026, 11, 50000, -50000)
	})
}
