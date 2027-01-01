package accounts_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
)

const movedMonth = "This month stays on the bill that moved to this account."

// TestUnmarkMovedMonth: a month that a bill paid before it moved to a loan is owed once.
// Nobody can take back the mark of its due date on the loan, past or paid ahead.
func TestUnmarkMovedMonth(t *testing.T) {
	t.Parallel()
	const sep, oct, nov, dec, jan = "2026-09-15 0/185000 handled", "2026-10-15 0/185000 handled", "2026-11-15 0/185000 handled", "2026-12-15 0/185000", "2027-01-15 0/185000 handled"
	for name, split := range map[string]bool{"a group shares it": true, "nobody shares it": false} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			bill, loan := f.typedMortgage("2026-09", "2026-10", "2026-11")
			if !split {
				f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
			}
			f.moveTo("2026-12-10")
			f.linkDue(f.jordan, f.tx(f.everyday, "2026-12-09", -180000, "HOME LENDER"), bill, "2027-01-18")
			v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
			f.check(err)
			refused := func(on string) {
				t.Helper()
				n := len(f.history(loan))
				if err := f.svc.UnmarkHandled(f.ctx, f.jordan, loan, day(on), accounts.DueItem{}); conflictReason(err) != movedMonth {
					t.Fatalf("undo of %s: %v", on, err)
				}
				if got := len(f.history(loan)); got != n {
					t.Fatalf("%d history rows, want %d", got, n)
				}
			}
			for _, on := range []string{"2026-09-15", "2026-11-15", "2027-01-15"} {
				refused(on)
			}
			f.moveTo("2027-01-05") // the finance day of January 15 lists it
			f.generate()
			f.wantDue(f.jordan, loan, sep, oct, nov, dec+" overdue", jan)
			_, dues := f.readBill(f.jordan, v.ID)
			closed := 0
			for _, d := range dues {
				if d.Status == accounts.BillClosed {
					closed++
					if d.Can.Handle {
						t.Errorf("the bill offers Undo on %s", d.On)
					}
				}
			}
			if closed != 4 {
				t.Errorf("%d closed due dates, want 4", closed)
			}
			for _, d := range f.dueFor(f.jordan, loan) {
				if d.Moved != d.Handled {
					t.Errorf("due = %+v", d)
				}
			}

			// A new due day keeps the months, also the one still to come.
			f.moveTo("2027-01-02")
			terms := mortgageTerms
			terms.DueDay = 20
			f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
			f.moveTo("2027-01-25")
			refused("2026-11-15")
			refused("2027-01-20")
			if d := f.dueOn(f.dueFor(f.jordan, loan), "2027-01-20"); !d.Handled || !d.Moved {
				t.Errorf("January = %+v", d)
			}
		})
	}
	t.Run("a mark of the person's own", func(t *testing.T) {
		f, loan, _ := markable(t)
		f.mark(loan)
		if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-11-15"); !d.Handled || d.Moved {
			t.Fatalf("due = %+v", d)
		}
		f.check(f.unmark(loan))
	})
	t.Run("marked by a person before the bill moved", func(t *testing.T) {
		f := newLinkFixture(t)
		bill, loan := f.typedMortgage("2026-09", "2026-10", "2026-11")
		f.mark(loan)
		f.must(f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan))
		if err := f.unmark(loan); conflictReason(err) != movedMonth {
			t.Fatalf("undo: %v", err)
		}
	})
}

// TestUnmarkMonthThatLeftTheMovedBill: once the moved bill no longer has a month, the
// mark on the loan can be taken back, so the month is not owed nowhere.
func TestUnmarkMonthThatLeftTheMovedBill(t *testing.T) {
	t.Parallel()
	// offers checks whether the loan's bill and amounts due offer Undo on a due date.
	offers := func(f *linkFixture, loan, bill int64, on string, want bool) {
		f.t.Helper()
		if d := f.dueOn(f.dueFor(f.jordan, loan), on); !d.Handled || d.Moved == want {
			f.t.Fatalf("Undo on %s is not as wanted (%v): %+v", on, want, d)
		}
		_, dues := f.readBill(f.jordan, bill)
		for _, d := range dues {
			if d.On.Equal(day(on)) && d.Can.Handle != want {
				f.t.Fatalf("the bill offers Undo on %s: %v, want %v", on, d.Can.Handle, want)
			}
		}
	}
	t.Run("the bill is deleted", func(t *testing.T) {
		f, loan, _ := markable(t)
		old := f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Home payment", Expected: 180000, FirstOn: day("2026-11-18"), Repeat: bills.Monthly}, f.everyday))
		tx := f.tx(f.everyday, "2026-11-14", -180000, "HOME LENDER")
		f.linkDue(f.jordan, tx, old.ID, "2026-11-18")
		v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, old.ID, loan)
		f.check(err)
		offers(f, loan, v.ID, "2026-11-15", false)
		f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
		offers(f, loan, v.ID, "2026-11-15", false) // the bill still has November
		if err := f.unmark(loan); conflictReason(err) != movedMonth {
			t.Fatalf("undo: %v", err)
		}
		f.check(f.svc.DeleteBill(f.ctx, f.jordan, old.ID))
		offers(f, loan, v.ID, "2026-11-15", true)
		f.check(f.unmark(loan))
		f.wantDue(f.jordan, loan, "2026-11-15 0/185000 overdue", "2026-12-15 0/185000")
	})
	t.Run("another bill that moved has it", func(t *testing.T) {
		f, loan, bill := markable(t)
		var halves, txs [2]int64
		for i := range halves {
			halves[i] = f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Half payment", Expected: 92500, FirstOn: day("2026-11-18"), Repeat: bills.Monthly}, f.everyday)).ID
			txs[i] = f.tx(f.everyday, "2026-11-14", -92500, "HOME LENDER")
			f.linkDue(f.jordan, txs[i], halves[i], "2026-11-18")
		}
		for _, id := range halves {
			f.must(f.svc.MoveBillToAccount(f.ctx, f.jordan, id, loan))
		}
		for i, last := range []bool{false, true} {
			f.check(f.svc.Unlink(f.ctx, f.jordan, txs[1-i]))
			f.check(f.svc.DeleteBill(f.ctx, f.jordan, halves[1-i]))
			offers(f, loan, bill, "2026-11-15", last)
		}
		f.check(f.unmark(loan))
		f.wantDue(f.jordan, loan, "2026-11-15 0/185000 overdue", "2026-12-15 0/185000")
	})
	t.Run("the due date is removed", func(t *testing.T) {
		f := newLinkFixture(t)
		old, loan := f.typedMortgage("2026-09", "2026-10", "2026-11")
		f.moveTo("2026-12-10")
		tx := f.tx(f.everyday, "2026-12-09", -180000, "HOME LENDER")
		f.linkDue(f.jordan, tx, old, "2027-01-18")
		v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, old, loan)
		f.check(err)
		f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
		f.check(f.svc.RemoveDue(f.ctx, f.jordan, old, day("2027-01-18")))
		f.moveTo("2027-01-05")
		f.generate()
		offers(f, loan, v.ID, "2027-01-15", true)
		offers(f, loan, v.ID, "2026-11-15", false)
		f.check(f.svc.UnmarkHandled(f.ctx, f.jordan, loan, day("2027-01-15"), accounts.DueItem{}))
		if d := f.dueOn(f.dueFor(f.jordan, loan), "2027-01-15"); d.Handled || d.Amount != mortgagePayment {
			t.Fatalf("January = %+v", d)
		}
	})
}
