package accounts_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

const markPaid = "This due date is paid, and its payment can count for no other one."

// moves returns what the undo of the loan's November would move, as "payment day for due
// dates", with a * for the viewer's own.
func (f *linkFixture) moves(who money.PersonID, loan int64) []string {
	f.t.Helper()
	got, err := f.svc.PreviewUnmark(f.ctx, who, loan, day("2026-11-15"), accounts.DueItem{})
	f.check(err)
	out := []string{}
	for _, m := range got {
		dates := []string{}
		for _, on := range m.For {
			dates = append(dates, on.Format(time.DateOnly))
		}
		s := m.On.Format(time.DateOnly) + " for " + strings.Join(dates, ",")
		if m.Yours {
			s = "*" + s
		}
		out = append(out, s)
	}
	return out
}

func (f *linkFixture) wantMoves(who money.PersonID, loan int64, want ...string) {
	f.t.Helper()
	before := f.count(`account_history where account_id = $1`, loan)
	if got := f.moves(who, loan); !slices.Equal(got, want) {
		f.t.Fatalf("the undo moves %q, want %q", got, want)
	}
	if f.count(`account_history where account_id = $1`, loan) != before || f.count(`due_handled where account_id = $1`, loan) != 1 {
		f.t.Fatal("the preview changed something")
	}
}

// offered reports whether the bill and the account's amounts due offer Paid another way,
// or its undo, on November.
func (f *linkFixture) offered(loan, bill int64) (onBill, movable bool) {
	f.t.Helper()
	_, dues := f.readBill(f.jordan, bill)
	i := slices.IndexFunc(dues, func(d accounts.BillDue) bool { return d.On.Equal(day("2026-11-15")) })
	return dues[i].Can.Handle, f.dueOn(f.dueFor(f.jordan, loan), "2026-11-15").Movable
}

// TestUnmarkAndMarkAgain: an undo says which payments it moves, and the same mark puts
// them back, split or not.
func TestUnmarkAndMarkAgain(t *testing.T) {
	t.Parallel()
	const nov, dec = "2026-11-15 0/185000 handled", "2026-12-15 185000/185000 covered"
	t.Run("nobody shares it", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.mark(loan)
		f.wantMoves(f.jordan, loan)
		f.pay(loan, "2026-12-09", mortgagePayment)
		f.wantDue(f.jordan, loan, nov, dec)
		f.wantMoves(f.jordan, loan, "*2026-12-09 for 2026-11-15")
		f.wantDue(f.jordan, loan, nov, dec)
		f.check(f.unmark(loan))
		f.wantDue(f.jordan, loan, "2026-11-15 185000/185000 covered", "2026-12-15 0/185000")
		if onBill, movable := f.offered(loan, bill); !onBill || !movable {
			t.Fatalf("the mark is offered: bill %v, account %v", onBill, movable)
		}
		f.mark(loan)
		f.wantDue(f.jordan, loan, nov, dec)
	})
	t.Run("the payment counted for nobody", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.mark(loan)
		f.pay(loan, "2026-12-08", mortgagePayment)
		f.pay(loan, "2026-12-09", mortgagePayment)
		f.wantDue(f.jordan, loan, nov, dec)
		f.wantMoves(f.jordan, loan, "*2026-12-08 for 2026-11-15", "*2026-12-09 for 2026-12-15")
		f.check(f.unmark(loan))
		if onBill, movable := f.offered(loan, bill); !onBill || !movable {
			t.Fatalf("the mark is offered: bill %v, account %v", onBill, movable)
		}
		f.mark(loan)
		f.wantDue(f.jordan, loan, nov, dec)
	})
	t.Run("paid in time and shared by nobody", func(t *testing.T) {
		f, loan, _ := markable(t)
		f.pay(loan, "2026-11-10", mortgagePayment)
		var refused *accounts.ConflictError
		err := f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-11-15"), accounts.DueItem{})
		if !errors.As(err, &refused) || refused.Reason != markPaid {
			t.Fatalf("mark a paid due date: %v, want %q", err, markPaid)
		}
		if n := f.count(`due_handled where account_id = $1`, loan); n != 0 {
			t.Fatalf("%d marks stored, want 0", n)
		}
	})
	t.Run("a group shares it", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.mark(loan)
		f.wantMoves(f.jordan, loan)
		f.pay(loan, "2026-12-09", mortgagePayment)
		want := func() {
			t.Helper()
			f.wantDue(f.jordan, loan, nov, dec)
			f.wantPays(loan, "2026-12-09 for 2026-12-15")
			f.wantEntries(bill, "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/185000 Jordan")
			f.wantNet(2026, 11, 92500, -92500)
			f.wantNet(2026, 12, 92500, -92500)
		}
		want()
		f.wantMoves(f.jordan, loan, "*2026-12-09 for 2026-11-15")
		want()
		f.check(f.unmark(loan))
		f.wantPays(loan, "2026-12-09 for 2026-11-15")
		if onBill, movable := f.offered(loan, bill); !onBill || !movable {
			t.Fatalf("the mark is offered: bill %v, account %v", onBill, movable)
		}
		f.mark(loan)
		want()

		// Days later, with a new month begun, it still goes back.
		f.check(f.unmark(loan))
		f.moveTo("2027-01-02")
		f.generate()
		f.mark(loan)
		f.wantPays(loan, "2026-12-09 for 2026-12-15")
		f.wantEntries(bill, "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/185000 Jordan", "2027-01-15 185000/- Jordan")
	})
	t.Run("another member paid the later one", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.share(loan, f.casey, accounts.RightsEdit)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.mark(loan)
		joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
		f.check(f.svc.LinkPayment(f.ctx, f.casey, f.tx(joint, "2026-12-09", -mortgagePayment, "HOME LENDER"), loan, nil))
		want := func() {
			t.Helper()
			f.wantPays(loan, "2026-12-09 for 2026-12-15")
			f.wantEntries(bill, "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/185000 Casey")
		}
		want()
		f.wantMoves(f.jordan, loan, "2026-12-09 for 2026-11-15")
		f.wantMoves(f.casey, loan, "*2026-12-09 for 2026-11-15")
		f.check(f.unmark(loan))
		f.wantEntries(bill, "2026-11-15 185000/185000 Casey", "2026-12-15 185000/- Jordan")
		f.mark(loan)
		want()
	})
	t.Run("another member links again what the marked payment moved to", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.share(loan, f.casey, accounts.RightsEdit)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		first := f.pay(loan, "2026-11-14", mortgagePayment)
		joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
		casey := f.tx(joint, "2026-12-09", -90000, "HOME LENDER")
		f.check(f.svc.LinkPayment(f.ctx, f.casey, casey, loan, nil))
		f.wantPays(loan, "2026-11-14 for 2026-11-15", "2026-12-09 for 2026-12-15")
		f.check(f.svc.Unlink(f.ctx, f.casey, casey))
		f.pay(loan, "2026-12-05", 100000)
		f.check(f.svc.Unlink(f.ctx, f.jordan, first))
		f.wantPays(loan, "2026-12-05 for 2026-11-15")
		f.mark(loan)
		f.wantPays(loan, "2026-12-05 for 2026-12-15")
		// Jordan's payment moved there with the mark. It did not wait for a free due date.
		f.check(f.svc.LinkPayment(f.ctx, f.casey, casey, loan, nil))
		f.wantPays(loan, "2026-12-05 for 2026-12-15", "2026-12-09 for none")
	})
	t.Run("a part of it was paid", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.pay(loan, "2026-11-14", 90000)
		f.mark(loan)
		f.pay(loan, "2026-12-09", mortgagePayment)
		want := func() {
			t.Helper()
			f.wantPays(loan, "2026-11-14 for 2026-11-15", "2026-12-09 for 2026-12-15")
			f.wantEntries(bill, "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/185000 Jordan")
		}
		want()
		// Both months would pay less if the December payment moved.
		f.wantMoves(f.jordan, loan)
		f.check(f.unmark(loan))
		f.wantDue(f.jordan, loan, "2026-11-15 90000/185000 overdue", dec)
		f.mark(loan)
		want()
	})
	t.Run("two payments move on", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.mark(loan)
		f.pay(loan, "2026-12-09", mortgagePayment)
		f.moveTo("2027-01-10")
		f.generate()
		f.pay(loan, "2027-01-09", mortgagePayment)
		f.wantMoves(f.jordan, loan, "*2026-12-09 for 2026-11-15", "*2027-01-09 for 2026-12-15")
		f.check(f.unmark(loan))
		f.wantPays(loan, "2026-12-09 for 2026-11-15", "2027-01-09 for 2026-12-15")
		f.mark(loan)
		f.wantPays(loan, "2026-12-09 for 2026-12-15", "2027-01-09 for 2027-01-15")
	})
	for name, settle := range map[string]bool{"paid on time": false, "paid and settled": true} {
		t.Run(name, func(t *testing.T) {
			f, loan, bill := markable(t)
			f.split(f.jordan, bill, f.halves("2026-11-15"))
			f.pay(loan, "2026-11-14", mortgagePayment)
			reason := markPaid
			if settle {
				f.settleMonth(2026, time.November)
				reason = "This bill's month is settled. Reopen the month to change it."
			}
			if onBill, movable := f.offered(loan, bill); onBill || movable {
				t.Fatalf("the mark is offered: bill %v, account %v", onBill, movable)
			}
			if err := f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-11-15"), accounts.DueItem{}); conflictReason(err) != reason {
				t.Fatalf("mark: %v", err)
			}
			if f.count(`due_handled where account_id = $1`, loan) != 0 {
				t.Fatal("a refused mark is stored")
			}
			f.wantPays(loan, "2026-11-14 for 2026-11-15")
		})
	}
	t.Run("the due day changed since", func(t *testing.T) {
		terms := mortgageTerms
		terms.DueDay = 20
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.mark(loan)
		f.pay(loan, "2026-12-09", mortgagePayment)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-11-20"); !d.Handled {
			t.Fatalf("due = %+v", d)
		}
		f.check(f.svc.UnmarkHandled(f.ctx, f.jordan, loan, day("2026-11-20"), accounts.DueItem{}))
		if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-11-20"); d.Handled || !d.Covered || !d.Movable {
			t.Fatalf("after the undo, due = %+v", d)
		}
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-11-20"), accounts.DueItem{}))
		if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-11-20"); !d.Handled {
			t.Fatalf("marked again, due = %+v", d)
		}
		if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-12-20"); !d.Covered {
			t.Fatalf("December = %+v", d)
		}
	})
	t.Run("kept by a split that ended", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.pay(loan, "2026-12-09", mortgagePayment)
		f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
		if err := f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-11-15"), accounts.DueItem{}); conflictReason(err) != markPaid {
			t.Fatalf("mark: %v", err)
		}
	})
	t.Run("kept by a split that ended, before one that runs", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.pay(loan, "2026-11-14", 90000)
		f.mark(loan)
		f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
		f.split(f.jordan, bill, f.halves("2026-12-15"))
		for range 2 {
			f.check(f.unmark(loan))
			f.wantDue(f.jordan, loan, "2026-11-15 90000/185000 overdue", "2026-12-15 0/185000")
			if onBill, _ := f.offered(loan, bill); !onBill {
				t.Fatal("the bill does not offer the mark")
			}
			f.mark(loan)
			f.wantDue(f.jordan, loan, "2026-11-15 0/185000 handled", "2026-12-15 0/185000")
		}
	})
	t.Run("its payment would only add to one that is paid", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		f.pay(loan, "2026-11-10", 100000)
		f.pay(loan, "2026-12-08", 90000)
		f.pay(loan, "2026-12-09", mortgagePayment)
		want := func() {
			t.Helper()
			f.wantPays(loan, "2026-11-10 for 2026-11-15", "2026-12-08 for 2026-11-15", "2026-12-09 for 2026-12-15")
		}
		want()
		if err := f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-11-15"), accounts.DueItem{}); conflictReason(err) != markPaid {
			t.Fatalf("mark: %v", err)
		}
		want()
	})
	t.Run("paid before the split that runs", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.pay(loan, "2026-11-14", mortgagePayment)
		f.split(f.jordan, bill, f.halves("2026-12-15"))
		if err := f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-11-15"), accounts.DueItem{}); conflictReason(err) != markPaid {
			t.Fatalf("mark: %v", err)
		}
		if n := f.count(`due_handled where account_id = $1`, loan); n != 0 {
			t.Fatalf("%d marks stored, want 0", n)
		}
		f.wantDue(f.jordan, loan, "2026-11-15 185000/185000 covered", "2026-12-15 0/185000")
	})
	t.Run("paid in full while it was marked, kept by a split that ended", func(t *testing.T) {
		f, loan, bill := markable(t)
		f.split(f.jordan, bill, f.halves("2026-11-15"))
		tx := f.pay(loan, "2026-11-14", 100000)
		f.mark(loan)
		f.exec(`update transactions set amount_cents = $2 where id = $1`, tx, -mortgagePayment)
		f.check(f.svc.FollowPayments(f.ctx, f.scalar(`select connection_id from accounts where id = $1`, f.everyday)))
		f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
		f.check(f.unmark(loan))
		f.wantDue(f.jordan, loan, "2026-11-15 185000/185000 covered", "2026-12-15 0/185000")
		f.wantEntries(bill, "2026-11-15 185000/185000 Jordan")
		if n := f.count(`bill_dues where bill_id = $1 and due_on = '2026-11-15' and actual_cents = 185000 and name is not null`, bill); n != 1 {
			t.Fatal("the due date does not have the amount of its entry")
		}
	})
}

// TestRemoveAccountForgetsItsPayments: what an undo and an unlink remember of a split
// loan goes with the loan.
func TestRemoveAccountForgetsItsPayments(t *testing.T) {
	t.Parallel()
	f, loan, bill := markable(t)
	f.split(f.jordan, bill, f.halves("2026-11-15"))
	f.pay(loan, "2026-12-08", mortgagePayment)
	f.check(f.svc.Unlink(f.ctx, f.jordan, f.pay(loan, "2026-12-09", mortgagePayment)))
	f.mark(loan)
	f.check(f.unmark(loan))
	remembered := func() int64 {
		return f.count(`undone_marks where account_id = $1`, loan) + f.count(`payment_states where account_id = $1`, loan)
	}
	if n := remembered(); n != 2 {
		t.Fatalf("%d rows remembered, want 2", n)
	}
	f.check(f.svc.RemoveAccount(f.ctx, f.jordan, loan))
	if n := remembered(); n != 0 {
		t.Fatalf("%d rows stay after the loan is removed", n)
	}
}
