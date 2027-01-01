package accounts_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// together runs operations on a bill at the same time: each has started and waits for
// a lock before the first one goes on. It returns their errors in the order given.
func (f *linkFixture) together(bill int64, run ...func() error) []error {
	f.t.Helper()
	tx, err := f.db.Begin(f.ctx)
	f.check(err)
	defer func() { _ = tx.Rollback(f.ctx) }()
	_, err = tx.Exec(f.ctx, `select 1 from bills where id = $1 for update`, bill)
	f.check(err)
	done := make([]chan error, len(run))
	for i := range run {
		done[i] = make(chan error, 1)
		go func() { done[i] <- run[i]() }()
	}
	for i := 0; f.count(`pg_stat_activity where datname = current_database() and wait_event_type = 'Lock'`) < int64(len(run)); i++ {
		if i == 500 {
			f.t.Fatal("not every operation waits")
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.check(tx.Commit(f.ctx))
	errs := make([]error, len(run))
	for i := range run {
		errs[i] = <-done[i]
	}
	return errs
}

// succeeded returns the indexes of the operations without an error.
func succeeded(errs []error) []int {
	var out []int
	for i, err := range errs {
		if err == nil {
			out = append(out, i)
		}
	}
	return out
}

// TestBillChangesTogether: two operations on one bill at the same time end as they do
// one after the other.
func TestBillChangesTogether(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*linkFixture, int64) {
		f := newLinkFixture(t)
		return f, f.addBill(f.jordan, f.shared(phone("2026-11-20"))).ID
	}
	actual := func(f *linkFixture, who money.PersonID, bill int64, amount money.Cents) func() error {
		return func() error {
			_, err := f.changeDue(who, bill, "2026-11-20", accounts.DueInput{Actual: &amount})
			return err
		}
	}
	t.Run("two edits of one revision", func(t *testing.T) {
		f, bill := setup(t)
		rename := func(who money.PersonID, name string) func() error {
			in := phone("2026-11-20")
			in.Name, in.Revision = name, f.scalar(`select revision from bills where id = $1`, bill)
			return func() error { _, err := f.svc.UpdateBill(f.ctx, who, bill, in); return err }
		}
		names := []string{"Mobile", "Cell"}
		errs := f.together(bill, rename(f.jordan, names[0]), rename(f.casey, names[1]))
		won := succeeded(errs)
		if len(won) != 1 || conflictReason(errs[1-won[0]]) == "" {
			t.Fatalf("errors = %v, want one conflict", errs)
		}
		if v, _ := f.readBill(f.jordan, bill); v.Name != names[won[0]] {
			t.Fatalf("name = %q, want %q", v.Name, names[won[0]])
		}
	})
	t.Run("two amounts of one due date", func(t *testing.T) {
		f, bill := setup(t)
		if errs := f.together(bill, actual(f, f.jordan, bill, 6400), actual(f, f.casey, bill, 6600)); len(succeeded(errs)) != 2 {
			t.Fatalf("errors = %v", errs)
		}
		_, dues := f.readBill(f.jordan, bill)
		if d := dues[0]; d.Actual == nil || d.Entry.Actual == nil || *d.Actual != *d.Entry.Actual || *d.Actual != 6400 && *d.Actual != 6600 {
			t.Fatalf("due = %+v, entry = %+v", d, d.Entry)
		}
	})
	t.Run("two stops", func(t *testing.T) {
		f, bill := setup(t)
		stop := func(who money.PersonID) func() error {
			return func() error { return f.svc.StopBill(f.ctx, who, bill) }
		}
		if errs := f.together(bill, stop(f.jordan), stop(f.casey)); len(succeeded(errs)) != 2 {
			t.Fatalf("errors = %v", errs)
		}
		if n := f.count(`history where kind = 'bill.stopped'`); n != 1 {
			t.Fatalf("%d stops in history, want 1", n)
		}
	})
	t.Run("a payment and a delete", func(t *testing.T) {
		f := newLinkFixture(t)
		bill := f.addBill(f.jordan, phone("2026-11-20")).ID
		errs := f.together(bill, actual(f, f.jordan, bill, 6400), func() error { return f.svc.DeleteBill(f.ctx, f.jordan, bill) })
		if won := succeeded(errs); len(won) != 1 || won[0] == 0 && conflictReason(errs[1]) == "" || won[0] == 1 && !isNotFound(errs[0]) {
			t.Fatalf("errors = %v, want the second one refused", errs)
		}
	})
}

// TestSplitsTogether: a bill has one running split whoever splits it at the same time,
// and each due date one entry when it is split while the generator runs.
func TestSplitsTogether(t *testing.T) {
	t.Parallel()
	split := func(f *linkFixture, who money.PersonID, bill int64, in splits.SplitInput) func() error {
		return func() error { _, err := f.svc.SplitBill(f.ctx, who, bill, in); return err }
	}
	running := func(f *linkFixture, bill int64, group int64) {
		f.t.Helper()
		if n := f.count(`bill_splits where bill_id = $1 and ended_on is null`, bill); n != 1 {
			f.t.Fatalf("%d running splits, want 1", n)
		}
		if n := f.count(`split_entries e join bill_dues d on d.id = e.bill_due_id where d.bill_id = $1 and e.deleted_at is null and e.group_id <> $2`, bill, group); n != 0 {
			f.t.Fatalf("%d entries of a group that does not split the bill", n)
		}
	}
	// Both can win, one after the other. One that loses is refused by a rule of myFi: the
	// loan is split already, by someone else or with another group.
	oneWins := func(t *testing.T, errs []error) {
		t.Helper()
		for _, err := range errs {
			if err != nil && conflictReason(err) == "" && !errors.Is(err, accounts.ErrForbidden) {
				t.Fatalf("errors = %v, want a refusal", errs)
			}
		}
		if len(succeeded(errs)) == 0 {
			t.Fatalf("errors = %v, want one that wins", errs)
		}
	}
	t.Run("two people, one loan", func(t *testing.T) {
		f := newLinkFixture(t)
		loan := f.homeLoan()
		bill := f.billOf(loan)
		f.share(loan, f.casey, accounts.RightsEdit)
		cabin := f.cabin("2026-12-15", f.casey, f.jordan)
		errs := f.together(bill, split(f, f.jordan, bill, f.halves("2026-12-15")),
			split(f, f.casey, bill, cabin))
		oneWins(t, errs)
		running(f, bill, f.scalar(`select group_id from bill_splits where bill_id = $1 and ended_on is null`, bill))
	})
	t.Run("two groups, one bill", func(t *testing.T) {
		f := newLinkFixture(t)
		bill := f.addBill(f.jordan, phone("2026-11-20")).ID
		cabin := f.cabinWith(f.casey, "2026-11-20")
		errs := f.together(bill, split(f, f.jordan, bill, f.halves("2026-11-20")),
			split(f, f.jordan, bill, cabin))
		oneWins(t, errs)
		running(f, bill, f.scalar(`select group_id from bill_splits where bill_id = $1 and ended_on is null`, bill))
	})
	t.Run("the generator", func(t *testing.T) {
		f := newLinkFixture(t)
		bill := f.addBill(f.jordan, phone("2026-11-20")).ID
		f.today("2027-01-22")
		generate := func() error { _, err := f.sp.GenerateDue(f.ctx); return err }
		if errs := f.together(bill, split(f, f.jordan, bill, f.halves("2026-12-20")), generate); len(succeeded(errs)) != 2 {
			t.Fatalf("errors = %v", errs)
		}
		f.generate()
		want := []string{"2026-11-20", "2026-12-20 entry", "2027-01-20 entry"}
		if got := f.storedDues(bill); !slices.Equal(got, want) {
			t.Fatalf("due dates = %v, want %v", got, want)
		}
		if n := f.count(`split_entries`); n != 2 {
			t.Fatalf("%d entries, want 2", n)
		}
	})
}
