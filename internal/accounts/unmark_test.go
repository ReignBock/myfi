package accounts_test

import (
	"errors"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// markable is a loan of $1,850 a month whose November nobody paid, on December 10.
func markable(t *testing.T) (f *linkFixture, loan, bill int64) {
	t.Helper()
	f = newLinkFixture(t)
	f.moveTo("2026-12-10")
	f.days(f.jordan, 1, 15)
	loan = f.syncedAccount(f.jordan, accounts.KindLoan, "Mortgage")
	f.exec(`update accounts set created_at = '2026-10-20T00:00:00Z' where id = $1`, loan)
	f.balance(loan, "2026-12-01", -25000000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
	return f, loan, f.billOf(loan)
}

// mark marks the loan's November Paid another way.
func (f *linkFixture) mark(loan int64) {
	f.t.Helper()
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-11-15"), accounts.DueItem{}))
}

func (f *linkFixture) unmark(loan int64) error {
	return f.svc.UnmarkHandled(f.ctx, f.jordan, loan, day("2026-11-15"), accounts.DueItem{})
}

// TestUnmarkHandled: Undo Paid another way makes a payment due again, for everyone.
func TestUnmarkHandled(t *testing.T) {
	t.Parallel()
	const open, dec = "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan"
	last := func(f *linkFixture, loan int64) accounts.HistoryEntry {
		h := f.history(loan)
		return h[len(h)-1]
	}
	t.Run("nobody shares it", func(t *testing.T) {
		f, loan, _ := markable(t)
		f.mark(loan)
		f.wantDue(f.jordan, loan, "2026-11-15 0/185000 handled", "2026-12-15 0/185000")
		f.check(f.svc.Share(f.ctx, f.jordan, loan, f.casey, accounts.RightsView))
		if err := f.svc.UnmarkHandled(f.ctx, f.casey, loan, day("2026-11-15"), accounts.DueItem{}); !errors.Is(err, accounts.ErrForbidden) {
			t.Fatalf("view rights: %v", err)
		}
		if err := f.svc.UnmarkHandled(f.ctx, f.riley, loan, day("2026-11-15"), accounts.DueItem{}); !isNotFound(err) {
			t.Fatalf("an outsider: %v", err)
		}
		f.check(f.unmark(loan))
		f.wantDue(f.jordan, loan, "2026-11-15 0/185000 overdue", "2026-12-15 0/185000")
		if h := last(f, loan); h.Action != accounts.ActionUnhandled || rec(t, h.Before, "dueOn") != "2026-11-15" || h.ActorID == nil || *h.ActorID != f.jordan {
			t.Fatalf("history = %+v", h)
		}
		n := len(f.history(loan))
		f.check(f.unmark(loan)) // twice is fine
		if got := len(f.history(loan)); got != n {
			t.Fatalf("%d history rows, want %d", got, n)
		}
	})
	t.Run("a payoff is apart from the payment of its day", func(t *testing.T) {
		f, loan, _ := markable(t)
		f.mark(loan)
		f.check(f.svc.UnmarkHandled(f.ctx, f.jordan, loan, day("2026-11-15"), accounts.DueItem{Payoff: true}))
		f.wantDue(f.jordan, loan, "2026-11-15 0/185000 handled", "2026-12-15 0/185000")
	})
	t.Run("a group shares it", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.mark(loan)
		f.wantEntries(bill, "2026-11-15 185000/185000 Jordan", dec)
		f.check(f.unmark(loan))
		f.wantEntries(bill, open, dec)
		f.wantDue(f.jordan, loan, "2026-11-15 0/185000 overdue", "2026-12-15 0/185000")
		f.wantNet(2026, 11, 0, 0)
		f.pay(loan, "2026-12-09", mortgagePayment)
		f.wantEntries(bill, "2026-11-15 185000/185000 Jordan", dec)
	})
	t.Run("a payment that passed it by takes it", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.mark(loan)
		f.pay(loan, "2026-12-09", mortgagePayment)
		f.wantPays(loan, "2026-12-09 for 2026-12-15")
		f.check(f.unmark(loan))
		f.wantPays(loan, "2026-12-09 for 2026-11-15")
		f.wantEntries(bill, "2026-11-15 185000/185000 Jordan", dec)
	})
	t.Run("a settled month", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.mark(loan)
		f.settleMonth(2026, time.November)
		n := len(f.history(loan))
		if err := f.unmark(loan); conflictReason(err) != "This bill's month is settled. Reopen the month to change it." {
			t.Fatalf("settled: %v", err)
		}
		f.wantEntries(bill, "2026-11-15 185000/185000 Jordan", dec)
		if got := len(f.history(loan)); got != n || f.count(`due_handled where account_id = $1`, loan) != 1 {
			t.Fatal("a refused undo left its mark")
		}
		_, err := f.sp.ReopenMonth(f.ctx, f.jordan, f.group, months.Month{Year: 2026, Month: time.November})
		f.check(err)
		f.check(f.unmark(loan))
		f.wantEntries(bill, open, dec)
	})
	t.Run("kept by a split that ended", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.mark(loan)
		_, err := f.svc.EndBillSplit(f.ctx, f.jordan, bill)
		f.check(err)
		f.wantEntries(bill, "2026-11-15 185000/185000 Jordan")
		f.check(f.unmark(loan))
		f.wantEntries(bill)
		f.wantDue(f.jordan, loan, "2026-11-15 0/185000 overdue", "2026-12-15 0/185000")
	})
}

// TestUnmarkIsOffered: the bill offers Undo where it offers the mark, and not while the
// month is settled. The account's amounts due say that it is.
func TestUnmarkIsOffered(t *testing.T) {
	t.Parallel()
	f, loan, bill := markable(t)
	f.split(f.jordan, bill, f.halves("2026-11-15"))
	f.mark(loan)
	can := func(who money.PersonID) bool {
		t.Helper()
		_, dues := f.readBill(who, bill)
		if dues[0].Status != accounts.BillClosed || !dues[0].On.Equal(day("2026-11-15")) {
			t.Fatalf("due = %+v", dues[0])
		}
		return dues[0].Can.Handle
	}
	if !can(f.jordan) || can(f.casey) {
		t.Fatalf("Jordan %v, Casey %v", can(f.jordan), can(f.casey))
	}
	november := func() accounts.Due { return f.dueOn(f.dueFor(f.jordan, loan), "2026-11-15") }
	if d := november(); !d.Handled || d.Settled {
		t.Fatalf("due = %+v", d)
	}
	f.settleMonth(2026, time.November)
	if can(f.jordan) {
		t.Fatal("a settled month offers Undo")
	}
	if d := november(); !d.Handled || !d.Settled {
		t.Fatalf("settled, due = %+v", d)
	}
	_, err := f.svc.EndBillSplit(f.ctx, f.jordan, bill)
	f.check(err)
	if d := november(); !d.Settled {
		t.Fatalf("settled, and the split ended, due = %+v", d)
	}
}
