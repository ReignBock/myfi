package accounts_test

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
)

// Where the money of a loan with older due dates goes while a group splits it.

// oldLoan is homeLoan added on August 20, so it is due from September 15 on.
// paid are the payments linked before anything else, by date.
func (f *linkFixture) oldLoan(paid map[string]money.Cents) int64 {
	f.t.Helper()
	loan := f.homeLoan()
	f.exec(`update accounts set created_at = '2026-08-20T00:00:00Z' where id = $1`, loan)
	for _, on := range slices.Sorted(maps.Keys(paid)) {
		f.pay(loan, on, paid[on])
	}
	return loan
}

// wantDue compares the loan's amounts due as who sees them, each as "date
// paid/amount state", with nothing for one that waits.
func (f *linkFixture) wantDue(who money.PersonID, loan int64, want ...string) {
	f.t.Helper()
	got := []string{}
	for _, d := range f.dueFor(who, loan) {
		state := ""
		switch {
		case d.Handled:
			state = " handled"
		case d.Covered:
			state = " covered"
		case d.Overdue:
			state = " overdue"
		}
		got = append(got, fmt.Sprintf("%s %d/%d%s", d.DueOn.Format(time.DateOnly), d.Paid, d.Amount, state))
	}
	if !slices.Equal(got, want) {
		f.t.Fatalf("due = %q, want %q", got, want)
	}
}

// TestSharedPaymentsGoToTheSplit: while the split runs, a payment goes to the due
// date the group shares, and counts there alone. Older private ones wait. Once no
// shared one waits, they get the next payment.
func TestSharedPaymentsGoToTheSplit(t *testing.T) {
	t.Parallel()
	const sep, oct = "2026-09-15 185000/185000 covered", "2026-10-15 185000/185000 covered"
	for _, c := range []struct {
		name     string
		november money.Cents // paid before the split
		before   string
		after    string // with one more payment, once December is paid
	}{
		{"paid", 185000, "2026-11-15 185000/185000 covered", "2026-11-15 185000/185000 covered"},
		{"nothing paid", 0, "2026-11-15 0/185000 overdue", "2026-11-15 185000/185000 covered"},
		{"$900 left", 95000, "2026-11-15 95000/185000 overdue", "2026-11-15 185000/185000 covered"},
		{"$1,000 left", 85000, "2026-11-15 85000/185000 overdue", "2026-11-15 185000/185000 covered"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newLinkFixture(t)
			paid := map[string]money.Cents{"2026-09-10": 185000, "2026-10-10": 185000}
			if c.november > 0 {
				paid["2026-11-10"] = c.november
			}
			loan := f.oldLoan(paid)
			bill := f.billOf(loan)
			f.split(f.jordan, bill, f.halves("2026-12-15"))
			f.wantDue(f.jordan, loan, sep, oct, c.before, "2026-12-15 0/185000")
			// A part, then more than the rest.
			f.pay(loan, "2026-12-08", 100000)
			f.wantEntries(bill, "2026-12-15 185000/- Jordan")
			f.wantDue(f.jordan, loan, sep, oct, c.before, "2026-12-15 100000/185000")
			f.pay(loan, "2026-12-09", 185000)
			f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
			f.wantDue(f.jordan, loan, sep, oct, c.before, "2026-12-15 185000/185000 covered")
			// None that the group shares waits now.
			f.pay(loan, "2026-12-10", 185000)
			f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
			f.wantDue(f.jordan, loan, sep, oct, c.after, "2026-12-15 185000/185000 covered")
		})
	}
	// Of one date, the shared due date takes the payment of its amount, and the older
	// one gets the other.
	for _, amounts := range [][]money.Cents{{100000, 185000}, {185000, 100000}} {
		t.Run(fmt.Sprint("of one date ", amounts), func(t *testing.T) {
			f := newLinkFixture(t)
			loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000, "2026-10-10": 185000})
			bill := f.billOf(loan)
			f.split(f.jordan, bill, f.halves("2026-12-15"))
			for _, a := range amounts {
				f.pay(loan, "2026-12-10", a)
			}
			f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
			f.wantDue(f.jordan, loan, sep, oct, "2026-11-15 100000/185000 overdue", "2026-12-15 185000/185000 covered")
		})
	}
}

// TestSharedPaymentOnItsWay: a payment typed on the loan counts for the shared
// due date too, and not a second time for an older one.
func TestSharedPaymentOnItsWay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000, "2026-10-10": 185000})
	f.split(f.jordan, f.billOf(loan), f.halves("2026-12-15"))
	f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, loan, f.everyday, accounts.EntryInput{PostedOn: day("2026-12-10"), Amount: mortgagePayment, Description: "Payment"}))
	f.wantDue(f.jordan, loan, "2026-09-15 185000/185000 covered", "2026-10-15 185000/185000 covered", "2026-11-15 0/185000 overdue", "2026-12-15 185000/185000 covered")
	p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if rows := payRows(p.ToPay); slices.ContainsFunc(rows, func(r payRow) bool { return r.Kind == accounts.PayBill && !r.Covered }) {
		t.Fatalf("to pay = %+v", rows)
	}
	// The bill lists it too, for everyone in the group, on the due date it goes to.
	bill := f.billOf(loan)
	for _, who := range []money.PersonID{f.jordan, f.casey} {
		_, dues := f.readBill(who, bill)
		d := dues[slices.IndexFunc(dues, func(d accounts.BillDue) bool { return d.On.Equal(day("2026-12-15")) })]
		if len(d.Links) != 1 || d.Links[0].Amount != -mortgagePayment || d.Links[0].Description != "Payment" || d.Status != accounts.BillPaid || d.Left != 0 || d.Can.Handle {
			t.Errorf("%d sees %+v", who, d)
		}
	}
	f.wantEntries(bill, "2026-12-15 185000/- Jordan")
	f.today("2026-12-16")
	if got := f.billAlerts(f.jordan); len(got) != 0 {
		t.Fatalf("alerts = %+v", got)
	}
}

// TestSharedPartOnItsWay: a part on its way leaves the rest to pay, and is listed after
// a payment that is linked.
func TestSharedPartOnItsWay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, bill := f.splitHomeLoan()
	f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, loan, f.everyday, accounts.EntryInput{PostedOn: day("2026-12-09"), Amount: 60000, Description: "On its way"}))
	f.pay(loan, "2026-12-10", 100000)
	_, dues := f.readBill(f.jordan, bill)
	if d := dues[0]; len(d.Links) != 2 || d.Links[0].Amount != -100000 || d.Links[1].Amount != -60000 || d.Status != accounts.BillNotPaid || d.Left != 25000 {
		t.Fatalf("due = %+v", d)
	}
}

// TestSharedPaymentAhead: the due date of a later month that is paid in part
// follows the account too, and later months are not stored early.
func TestSharedPaymentAhead(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-16")
	f.days(f.jordan, 15)
	loan := f.manualOf(f.jordan, accounts.KindLoan, "Mortgage", -25000000, "2026-12-02")
	terms := mortgageTerms
	terms.DueDay = 1
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2027-01-01"))
	f.pay(loan, "2026-12-16", 90000)
	terms.PaymentCents = cents(170000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	if n := f.count(`bill_dues where bill_id = $1 and due_on = '2027-01-01' and expected_cents = 170000 and actual_cents is null`, bill); n != 1 {
		t.Fatal("January does not follow the new payment")
	}
	f.pay(loan, "2026-12-16", 80000)
	f.moveTo("2027-01-02")
	f.generate()
	f.wantEntries(bill, "2027-01-01 170000/170000 Jordan")
	if n := f.count(`bill_dues where bill_id = $1`, bill); n != 1 {
		t.Fatalf("%d stored due dates, want January alone", n)
	}
}

// TestSharedPaymentAheadUnlinked: an entry made after a member paid its due date is
// back with the split's payer once that payment is unlinked.
func TestSharedPaymentAheadUnlinked(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-16")
	f.days(f.jordan, 15)
	loan := f.manualOf(f.jordan, accounts.KindLoan, "Mortgage", -25000000, "2026-12-02")
	terms := mortgageTerms
	terms.DueDay = 1
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2027-01-01"))
	f.share(loan, f.casey, accounts.RightsEdit)
	tx := f.tx(f.syncedAccount(f.casey, accounts.KindChecking, "Joint"), "2026-12-16", -mortgagePayment, "HOME LENDER")
	f.check(f.svc.LinkPayment(f.ctx, f.casey, tx, loan, nil))
	f.moveTo("2027-01-02")
	f.generate()
	f.wantEntries(bill, "2027-01-01 185000/185000 Casey")
	f.check(f.svc.Unlink(f.ctx, f.casey, tx))
	f.wantEntries(bill, "2027-01-01 185000/- Jordan")
}

// TestSplitStartKeepsOldPayments: at the start of a split, a payment stays with
// an older due date that takes as much of it as the shared one would.
func TestSplitStartKeepsOldPayments(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000, "2026-10-10": 185000, "2026-12-01": 185000, "2026-12-05": 185000})
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	f.wantDue(f.jordan, loan, "2026-09-15 185000/185000 covered", "2026-10-15 185000/185000 covered", "2026-11-15 185000/185000 covered", "2026-12-15 185000/185000 covered")
}

// TestNewDueDayOwesNothingOld: another due day gives no past due date that was
// not owed before, with and without a split.
func TestNewDueDayOwesNothingOld(t *testing.T) {
	t.Parallel()
	terms := mortgageTerms
	terms.DueDay = 22
	t.Run("before the first", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.splitHomeLoan()
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		for _, d := range f.dueFor(f.jordan, loan) {
			if d.Overdue {
				t.Fatalf("overdue = %+v", d)
			}
		}
		f.pay(loan, "2026-12-16", mortgagePayment)
		f.wantEntries(bill, "2026-12-22 185000/185000 Jordan")
	})
	t.Run("private", func(t *testing.T) {
		f := newLinkFixture(t)
		loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000, "2026-11-10": 185000})
		f.wantDue(f.jordan, loan, "2026-09-15 185000/185000 covered", "2026-10-15 185000/185000 covered", "2026-11-15 0/185000 overdue", "2026-12-15 0/185000")
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		overdue := []string{}
		for _, d := range f.dueFor(f.jordan, loan) {
			if d.Overdue {
				overdue = append(overdue, d.DueOn.Format(time.DateOnly))
			}
		}
		if !slices.Equal(overdue, []string{"2026-11-22"}) {
			t.Fatalf("overdue = %v, want November alone", overdue)
		}
	})
}

// balanceLoan makes a synced loan of Jordan's that owes less than its payment,
// so its amount due is its balance on Jordan's finance day, December 1. It is
// split from December 15 on.
func (f *linkFixture) balanceLoan(owed money.Cents) (loan, bill int64) {
	f.t.Helper()
	f.moveTo("2026-12-10")
	f.days(f.jordan, 1)
	loan = f.syncedAccount(f.jordan, accounts.KindLoan, "Car loan")
	f.exec(`update accounts set created_at = '2026-11-20T00:00:00Z' where id = $1`, loan)
	f.balance(loan, "2026-12-01", -owed)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
	bill = f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	f.wantEntries(bill, fmt.Sprintf("2026-12-15 %d/- Jordan", owed))
	return loan, bill
}

// TestSharedPaymentUsesTheAmountNow: a payment meets the amount due as it is when
// the payment is linked. A lower one waits for 7 days.
func TestSharedPaymentUsesTheAmountNow(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (f *linkFixture, loan, bill int64, owes func(money.Cents)) {
		f = newLinkFixture(t)
		loan, bill = f.balanceLoan(100000)
		return f, loan, bill, func(owed money.Cents) {
			f.exec(`update account_balances set balance_cents = $2 where account_id = $1`, loan, -int64(owed))
			f.generate()
		}
	}
	t.Run("rises", func(t *testing.T) {
		f, loan, bill, _ := setup(t)
		f.exec(`update account_balances set balance_cents = -120000 where account_id = $1`, loan)
		f.pay(loan, "2026-12-10", 120000)
		f.wantEntries(bill, "2026-12-15 120000/120000 Jordan")
		f.wantDue(f.jordan, loan, "2026-12-15 120000/120000 covered")
	})
	t.Run("falls", func(t *testing.T) {
		f, loan, bill, owes := setup(t)
		owes(80000)
		f.pay(loan, "2026-12-10", 80000)
		owes(0)
		f.moveTo("2026-12-16")
		f.wantEntries(bill, "2026-12-15 100000/- Jordan")
		f.moveTo("2026-12-17")
		f.wantEntries(bill, "2026-12-15 80000/80000 Jordan")
		f.wantDue(f.jordan, loan, "2026-12-15 80000/80000 covered")
	})
	t.Run("a part, then a lower amount", func(t *testing.T) {
		// The lender takes $200 off, then the $900: the account has $100 too much.
		f, loan, bill, owes := setup(t)
		f.pay(loan, "2026-12-10", 90000)
		owes(80000)
		owes(-10000)
		f.wantEntries(bill, "2026-12-15 100000/- Jordan")
		f.moveTo("2026-12-17")
		f.wantEntries(bill, "2026-12-15 80000/80000 Jordan")
	})
	t.Run("Paid another way, lower", func(t *testing.T) {
		f, loan, bill, owes := setup(t)
		f.pay(loan, "2026-12-10", 30000)
		owes(40000)
		f.today("2026-12-16")
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-12-15"), accounts.DueItem{}))
		f.wantEntries(bill, "2026-12-15 70000/70000 Jordan")
	})
	t.Run("Paid another way, the balance not lower yet", func(t *testing.T) {
		f, loan, bill, _ := setup(t)
		f.pay(loan, "2026-12-10", 30000)
		f.today("2026-12-16")
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-12-15"), accounts.DueItem{}))
		f.wantEntries(bill, "2026-12-15 100000/100000 Jordan")
	})
	t.Run("Paid another way, nothing owed", func(t *testing.T) {
		f, loan, bill, owes := setup(t)
		owes(0)
		f.today("2026-12-16")
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-12-15"), accounts.DueItem{}))
		f.wantEntries(bill, "2026-12-15 100000/100000 Jordan")
	})
}

// TestSharedEntryFollowsAtOnce: an unpaid entry follows a change by a person, and a
// balance that rises, with no run of the generator between.
func TestSharedEntryFollowsAtOnce(t *testing.T) {
	t.Parallel()
	t.Run("escrow", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.balanceLoan(50000)
		f.check(f.svc.SetEscrow(f.ctx, f.jordan, loan, day("2026-12-01"), 10000))
		f.wantEntries(bill, "2026-12-15 60000/- Jordan")
		f.check(f.svc.RemoveEscrow(f.ctx, f.jordan, loan, day("2026-12-01")))
		f.wantEntries(bill, "2026-12-15 50000/- Jordan")
	})
	t.Run("typed balance", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.splitHomeLoan()
		f.check(f.svc.Confirm(f.ctx, f.jordan, loan, nil, day("2026-12-01"), -70000))
		f.wantEntries(bill, "2026-12-15 185000/- Jordan") // a payment can still be linked
		f.moveTo("2026-12-17")
		f.wantEntries(bill, "2026-12-15 70000/- Jordan")
		f.check(f.svc.Confirm(f.ctx, f.jordan, loan, nil, day("2026-12-02"), -80000))
		f.wantEntries(bill, "2026-12-15 80000/- Jordan")
	})
	t.Run("typed transaction", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.splitHomeLoan()
		f.check(f.svc.Confirm(f.ctx, f.jordan, loan, nil, day("2026-11-30"), -70000))
		f.moveTo("2026-12-17")
		f.wantEntries(bill, "2026-12-15 70000/- Jordan")
		e, err := f.svc.AddEntry(f.ctx, f.jordan, loan, accounts.EntryInput{PostedOn: day("2026-12-01"), Amount: -5000, Description: "Fee"})
		f.check(err)
		f.wantEntries(bill, "2026-12-15 75000/- Jordan")
		f.check(f.svc.DeleteEntry(f.ctx, f.jordan, e.ID))
		f.wantEntries(bill, "2026-12-15 75000/- Jordan") // it can be a payment to link
		f.moveTo("2026-12-24")
		f.wantEntries(bill, "2026-12-15 70000/- Jordan")
	})
	t.Run("bank sync", func(t *testing.T) {
		f := newCorrectionFixture(t)
		f.sync.bankAccount("l1", "Car loan", -100000)
		f.syncAgain()
		loan := f.scalar(`select id from accounts where simplefin_id = 'l1'`)
		f.exec(`update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1`, loan)
		f.must(f.svc.UpdateAccount(f.ctx, f.jordan, loan, accounts.AccountUpdate{Kind: ptr(accounts.KindLoan)}))
		f.days(f.jordan, 15)
		terms := mortgageTerms
		terms.DueDay = 25
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		bill := f.billOf(loan)
		f.split(f.jordan, bill, f.halves("2026-11-25"))
		f.wantEntries(bill, "2026-11-25 100000/- Jordan")
		f.bank.SetBalance("l1", -120000)
		f.syncAgain()
		f.wantEntries(bill, "2026-11-25 120000/- Jordan")
	})
}

// TestCorrectedAmountKeepsASettledEntry: the bank corrects a payment of a settled
// month.
func TestCorrectedAmountKeepsASettledEntry(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	loan := f.manualOf(f.jordan, accounts.KindLoan, "Mortgage", -25000000, "2026-11-01")
	terms := mortgageTerms
	terms.DueDay = 20
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-11-20"))
	charge := func(amount money.Cents) simplefin.Transaction {
		return simplefin.Transaction{ID: "h1", Posted: start.Add(10 * time.Hour), Amount: amount, Description: "HOME LENDER"}
	}
	f.bank.AddTransaction("a1", charge(-185000))
	f.syncAgain()
	tx := f.scalar(`select id from transactions where simplefin_id = 'h1'`)
	if f.count(`payment_links where transaction_id = $1`, tx) == 0 {
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil))
	}
	f.wantEntries(bill, "2026-11-20 185000/185000 Jordan")
	f.moveTo("2026-12-02")
	f.settleMonth(2026, time.November)
	was := *f.entryAt(bill, "2026-11-20")
	f.bank.RemoveTransaction("a1", "h1")
	f.bank.AddTransaction("a1", charge(-100000))
	f.syncAgain()
	if n := f.count(`transactions where id = $1 and amount_cents = -100000`, tx); n != 1 {
		t.Fatal("the sync did not correct the payment")
	}
	f.generate()
	if got := *f.entryAt(bill, "2026-11-20"); actual(got) != mortgagePayment || got.Revision != was.Revision {
		t.Fatalf("entry = %+v, was %+v", got, was)
	}
}

// TestPaidEntryAfterItsSplit: a paid entry that outlives its split stands for its
// due date on the finance day, also when a new split starts later.
func TestPaidEntryAfterItsSplit(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000, "2026-10-10": 185000, "2026-11-10": 185000})
	f.balance(f.everyday, "2026-12-10", 1000000)
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	f.pay(loan, "2026-12-10", mortgagePayment)
	once := func(when string) {
		t.Helper()
		p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
		if got := payRows(p.ToPay); len(got) != 1 || got[0].Kind != accounts.PayBill || !got[0].Covered || got[0].Amount != mortgagePayment {
			t.Fatalf("%s: to pay = %+v", when, got)
		}
		if got := pointAt(t, p.LookAhead.Points, "2026-12-15").Balance; got != 1000000 {
			t.Fatalf("%s: Dec 15 = %d", when, got)
		}
		if got := pointAt(t, p.LookAhead.Points, "2027-01-15").Balance; got != 1000000-mortgagePayment {
			t.Fatalf("%s: Jan 15 = %d", when, got)
		}
		f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	}
	once("split")
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	once("split ended")
	f.split(f.jordan, bill, f.halves("2027-01-15"))
	once("split again")
	// Once it has passed, nobody is alerted.
	f.today("2026-12-16")
	for _, a := range f.attention(f.jordan) {
		if a.Kind == accounts.KindAttentionDue || a.Kind == accounts.KindAttentionBill {
			t.Fatalf("alert = %+v", a)
		}
	}
}

// TestSettledDueDateStaysInTheSplit: another due day does not take a settled due
// date away from the members.
func TestSettledDueDateStaysInTheSplit(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000, "2026-10-10": 185000, "2026-11-10": 185000})
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	f.pay(loan, "2026-12-10", mortgagePayment)
	f.moveTo("2027-01-02")
	f.settleMonth(2026, time.December)
	terms := mortgageTerms
	terms.DueDay = 20
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	v, dues := f.readBill(f.casey, bill)
	if !v.Split.FromOn.Equal(day("2026-12-15")) {
		t.Fatalf("the split starts %s", v.Split.FromOn)
	}
	if len(dues) != 2 || !dues[0].On.Equal(day("2026-12-15")) || dues[0].Status != accounts.BillPaid || dues[0].Entry == nil || !dues[1].On.Equal(day("2027-01-20")) {
		t.Fatalf("Casey's due dates = %+v", dues)
	}
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan", "2027-01-20 185000/- Jordan")
}

// typedMortgage is a typed bill for the payments of a loan added on August 20,
// both due from September on. The bill is split with House from the first. paid
// are its months paid.
func (f *linkFixture) typedMortgage(paid ...string) (bill, loan int64) {
	f.t.Helper()
	f.moveTo("2026-09-10")
	b := f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Home payment", Expected: 180000, FirstOn: day("2026-09-18"), Repeat: bills.Monthly}, f.everyday))
	f.split(f.jordan, b.ID, f.halves("2026-09-18"))
	loan = f.oldLoan(nil)
	f.generate()
	for _, m := range paid {
		f.linkDue(f.jordan, f.tx(f.everyday, m+"-14", -180000, "HOME LENDER"), b.ID, m+"-18")
	}
	return b.ID, loan
}

// TestMoveBillClosesWhatItPaid: what the entered bill paid or closed is not owed
// on the loan, and the next payment pays the due date the group shares.
func TestMoveBillClosesWhatItPaid(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, loan := f.typedMortgage("2026-09", "2026-10")
	f.must(f.changeDue(f.jordan, bill, "2026-11-18", accounts.DueInput{Closed: ptr(true)}))
	v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
	f.check(err)
	f.wantDue(f.jordan, loan, "2026-09-15 0/185000 handled", "2026-10-15 0/185000 handled", "2026-11-15 0/185000 handled", "2026-12-15 0/185000")
	f.pay(loan, "2026-12-10", mortgagePayment)
	f.wantEntries(v.ID, "2026-12-15 185000/185000 Jordan")
	if n := len(f.history(loan)); n == 0 {
		t.Fatal("the loan's history says nothing of it")
	}
}

// TestMoveBillStartsWithTheOldestUnpaid: the split goes on from the oldest month that
// nobody paid. A later one that is paid stays out of it, whatever happens to its
// payment, to the due day, or to the split.
func TestMoveBillStartsWithTheOldestUnpaid(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, loan := f.typedMortgage("2026-09", "2026-11")
	november := f.scalar(`select l.transaction_id from bill_links l join bill_dues d on d.id = l.bill_due_id where d.scheduled_on = '2026-11-18'`)
	v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
	f.check(err)
	if !v.Split.FromOn.Equal(day("2026-10-15")) {
		t.Fatalf("the split starts on %s", v.Split.FromOn)
	}
	f.wantDue(f.jordan, loan, "2026-09-15 0/185000 handled", "2026-10-15 0/185000 overdue", "2026-11-15 0/185000 handled", "2026-12-15 0/185000")
	want := func(october, december string) {
		t.Helper()
		f.generate()
		f.wantEntries(v.ID, "2026-10-15 185000/"+october+" Jordan", "2026-12-15 185000/"+december+" Jordan")
	}
	want("-", "-")
	f.wantEntries(bill, "2026-09-18 180000/180000 Jordan", "2026-11-18 180000/180000 Jordan")
	if _, dues := f.readBill(f.casey, v.ID); len(dues) != 2 || !dues[0].On.Equal(day("2026-10-15")) || !dues[1].On.Equal(day("2026-12-15")) {
		t.Fatalf("Casey sees %+v", dues)
	}
	f.pay(loan, "2026-12-10", mortgagePayment)
	want("185000", "-")
	f.pay(loan, "2026-12-11", mortgagePayment)
	want("185000", "185000")
	f.wantDue(f.jordan, loan, "2026-09-15 0/185000 handled", "2026-10-15 185000/185000 covered", "2026-11-15 0/185000 handled", "2026-12-15 185000/185000 covered")

	f.check(f.svc.Unlink(f.ctx, f.jordan, november))
	want("185000", "185000")

	terms := mortgageTerms
	terms.DueDay = 20
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	want("185000", "185000")

	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, v.ID))
	f.split(f.jordan, v.ID, f.halves("2026-10-15"))
	want("185000", "185000")
}

// TestMoveBillWithAMovedDate: a due date that someone moved into another month is still
// that of its own month, so the group does not owe a paid month again.
func TestMoveBillWithAMovedDate(t *testing.T) {
	t.Parallel()
	const overdue = "2026-10-15 0/185000 overdue"
	for _, c := range []struct {
		name, to string
		paid     []string // the months paid on the typed bill
		entries  []string
		dues     []string
	}{
		{"October into the paid November", "2026-11-02", []string{"2026-09", "2026-11"},
			[]string{"2026-10-15 185000/- Jordan", "2026-12-15 185000/- Jordan"},
			[]string{"2026-09-15 0/185000 handled", overdue, "2026-11-15 0/185000 handled", "2026-12-15 0/185000"}},
		{"October into the paid September", "2026-09-30", []string{"2026-09", "2026-11"},
			[]string{"2026-10-15 185000/- Jordan", "2026-12-15 185000/- Jordan"},
			[]string{"2026-09-15 0/185000 handled", overdue, "2026-11-15 0/185000 handled", "2026-12-15 0/185000"}},
		{"October past the unpaid November", "2026-12-02", []string{"2026-09"},
			[]string{"2026-10-15 185000/- Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan"},
			[]string{"2026-09-15 0/185000 handled", overdue, "2026-11-15 0/185000 overdue", "2026-12-15 0/185000"}},
		{"October into the unpaid November", "2026-11-02", []string{"2026-09"},
			[]string{"2026-10-15 185000/- Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan"},
			[]string{"2026-09-15 0/185000 handled", overdue, "2026-11-15 0/185000 overdue", "2026-12-15 0/185000"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newLinkFixture(t)
			bill, loan := f.typedMortgage(c.paid...)
			f.must(f.changeDue(f.jordan, bill, "2026-10-18", accounts.DueInput{On: ptr(day(c.to))}))
			v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
			f.check(err)
			f.generate()
			f.wantEntries(v.ID, c.entries...)
			f.wantDue(f.jordan, loan, c.dues...)
			left := []string{}
			for _, m := range c.paid {
				left = append(left, m+"-18 180000/180000 Jordan")
			}
			f.wantEntries(bill, left...)
			if n := f.count(fmt.Sprintf(`bill_dues where bill_id = %d`, bill)); n != int64(len(c.paid)) {
				t.Fatalf("%d due dates stay on the typed bill, want %d", n, len(c.paid))
			}
		})
	}
	t.Run("a paid October moved into November", func(t *testing.T) {
		f := newLinkFixture(t)
		bill, loan := f.typedMortgage("2026-09", "2026-10")
		f.exec(`update bill_dues set due_on = '2026-11-02' where bill_id = $1 and scheduled_on = '2026-10-18'`, bill)
		v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
		f.check(err)
		f.generate()
		f.wantEntries(v.ID, "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
		f.wantDue(f.jordan, loan, "2026-09-15 0/185000 handled", "2026-10-15 0/185000 handled", "2026-11-15 0/185000 overdue", "2026-12-15 0/185000")
	})
}

// TestMoveBillMonthsStayOut: no split of the loan ever shares a month that stays on the
// typed bill, also one from before the bill became its payment.
func TestMoveBillMonthsStayOut(t *testing.T) {
	t.Parallel()
	again := func(f *linkFixture, bill int64, want ...string) {
		f.t.Helper()
		f.split(f.jordan, bill, f.halves("2026-09-15"))
		f.generate()
		f.wantEntries(bill, want...)
	}
	const october, november, december = "2026-10-15 185000/- Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan"
	t.Run("split again from an earlier day", func(t *testing.T) {
		f := newLinkFixture(t)
		bill, loan := f.typedMortgage("2026-09", "2026-11")
		v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
		f.check(err)
		f.must(f.svc.EndBillSplit(f.ctx, f.jordan, v.ID))
		again(f, v.ID, october, december)
		f.wantNet(2026, 9, 90000, -90000)
	})
	t.Run("a month from before the typed bill was split", func(t *testing.T) {
		f := newLinkFixture(t)
		f.moveTo("2026-09-10")
		bill := f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Home payment", Expected: 180000, FirstOn: day("2026-09-18"), Repeat: bills.Monthly}, f.everyday)).ID
		loan := f.oldLoan(nil)
		f.linkDue(f.jordan, f.tx(f.everyday, "2026-09-14", -180000, "HOME LENDER"), bill, "2026-09-18")
		f.split(f.jordan, bill, f.halves("2026-10-18"))
		v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
		f.check(err)
		f.must(f.svc.EndBillSplit(f.ctx, f.jordan, v.ID))
		again(f, v.ID, october, november, december)
	})
	t.Run("a typed bill nobody splits", func(t *testing.T) {
		f := newLinkFixture(t)
		f.moveTo("2026-09-10")
		bill := f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Home payment", Expected: 180000, FirstOn: day("2026-09-18"), Repeat: bills.Monthly}, f.everyday)).ID
		loan := f.oldLoan(nil)
		f.linkDue(f.jordan, f.tx(f.everyday, "2026-10-14", -180000, "HOME LENDER"), bill, "2026-10-18")
		v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
		f.check(err)
		again(f, v.ID, "2026-09-15 185000/- Jordan", november, december)
	})
	t.Run("nothing left to pay", func(t *testing.T) {
		f := newLinkFixture(t)
		bill, loan := f.typedMortgage("2026-09", "2026-10", "2026-11", "2026-12")
		f.moveTo("2027-01-02")
		f.generate()
		f.must(f.changeDue(f.jordan, bill, "2027-01-18", accounts.DueInput{Closed: ptr(true)}))
		v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
		f.check(err)
		f.moveTo("2027-02-02")
		if v.Split != nil {
			f.must(f.svc.EndBillSplit(f.ctx, f.jordan, v.ID))
		}
		again(f, v.ID, "2027-02-15 185000/- Jordan")
	})
}

// TestMoveBillPaidAhead: a month paid ahead on the entered bill is not owed on the loan
// when it comes.
func TestMoveBillPaidAhead(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, loan := f.typedMortgage("2026-09", "2026-10", "2026-11")
	f.moveTo("2026-12-10")
	f.linkDue(f.jordan, f.tx(f.everyday, "2026-12-09", -180000, "HOME LENDER"), bill, "2027-01-18")
	v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
	f.check(err)
	f.moveTo("2027-02-02")
	f.generate()
	f.wantEntries(v.ID, "2026-12-15 185000/- Jordan", "2027-02-15 185000/- Jordan")
	f.wantDue(f.jordan, loan, "2026-09-15 0/185000 handled", "2026-10-15 0/185000 handled", "2026-11-15 0/185000 handled", "2026-12-15 0/185000 overdue",
		"2027-01-15 0/185000 handled", "2027-02-15 0/185000")
}

// TestMoveBillHistoryByMonth: the loan's history names the months it closes in order.
func TestMoveBillHistoryByMonth(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, loan := f.typedMortgage("2026-09", "2026-10", "2026-11")
	f.moveTo("2026-12-10")
	for _, on := range []string{"2027-01-18", "2027-02-18", "2027-03-18", "2027-04-18", "2027-05-18", "2027-06-18"} {
		f.linkDue(f.jordan, f.tx(f.everyday, "2026-12-09", -180000, "HOME LENDER"), bill, on)
	}
	f.must(f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan))
	rows, err := f.db.Query(f.ctx, `select after ->> 'dueOn' from account_history where account_id = $1 and action = 'due.handled' order by id`, loan)
	f.check(err)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	f.check(err)
	want := []string{"2026-09-15", "2026-10-15", "2026-11-15", "2027-01-15", "2027-02-15", "2027-03-15", "2027-04-15", "2027-05-15", "2027-06-15"}
	if !slices.Equal(got, want) {
		t.Errorf("months in the history = %q, want %q", got, want)
	}
}

// TestMoveBillPrivate: a bill nobody splits closes the same months.
func TestMoveBillPrivate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-10-10")
	b := f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Home payment", Expected: 180000, FirstOn: day("2026-10-18"), Repeat: bills.Monthly}, f.everyday))
	loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000})
	f.linkDue(f.jordan, f.tx(f.everyday, "2026-10-14", -180000, "HOME LENDER"), b.ID, "2026-10-18")
	f.must(f.svc.MoveBillToAccount(f.ctx, f.jordan, b.ID, loan))
	f.wantDue(f.jordan, loan, "2026-09-15 185000/185000 covered", "2026-10-15 0/185000 handled", "2026-11-15 0/185000 overdue", "2026-12-15 0/185000")
}

// TestAccountBillTwoPaymentsAtOnce: two payments linked while both wait for the
// group's lock count together.
func TestAccountBillTwoPaymentsAtOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000, "2026-10-10": 95000})
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	txs := []int64{f.tx(f.everyday, "2026-12-10", -90000, "HOME LENDER"), f.tx(f.everyday, "2026-12-10", -95000, "HOME LENDER")}
	hold, err := f.db.Begin(f.ctx)
	f.check(err)
	defer func() { _ = hold.Rollback(f.ctx) }()
	_, err = hold.Exec(f.ctx, `select 1 from split_groups where id = $1 for update`, f.group)
	f.check(err)
	done := make(chan error, len(txs))
	for _, tx := range txs {
		go func() { done <- f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil) }()
	}
	f.waitForLock()
	for i := 0; f.count(`pg_stat_activity where datname = current_database() and wait_event_type = 'Lock'`) < 2; i++ {
		if i == 500 {
			t.Fatal("only one payment waits")
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.check(hold.Commit(f.ctx))
	f.check(errors.Join(<-done, <-done))
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	f.wantDue(f.jordan, loan, "2026-09-15 185000/185000 covered", "2026-10-15 95000/185000 overdue", "2026-11-15 0/185000 overdue", "2026-12-15 185000/185000 covered")
}
