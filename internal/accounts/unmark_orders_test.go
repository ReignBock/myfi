package accounts_test

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// TestMarksInAnyOrder: a loan is paid, marked and split from month to month with one group
// or another, and two bills move to it, in a random order for each seed. After every step:
//
//   - Each mark and undo that the loan offers works, and the bill offers the same undo. A
//     mark on a paid due date gives its payment to another one.
//   - A month that a moved bill has is marked on the loan, for good while one has it. Any
//     other mark can be taken back, and the month is due then, so none is owed nowhere.
//   - The amount of a due date is that of its entry.
//
// MYFI_TEST_TWO_PAYER_RUNS sets how many orders run.
func TestMarksInAnyOrder(t *testing.T) {
	t.Parallel()
	runs := int64(12)
	if n, err := strconv.ParseInt(os.Getenv("MYFI_TEST_TWO_PAYER_RUNS"), 10, 64); err == nil {
		runs = n
	}
	for seed := range runs {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			marksInOrder(t, seed)
		})
	}
}

func marksInOrder(t *testing.T, seed int64) {
	r := rand.New(rand.NewSource(seed)) //nolint:gosec // the same orders on every run
	f := newLinkFixture(t)
	f.moveTo("2026-09-10")
	// Two bills that a person entered for the loan, and whether each moved to it.
	var old [2]int64
	var moved [2]bool
	for i := range old {
		old[i] = f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Home payment", Expected: 90000, FirstOn: day("2026-09-18"), Repeat: bills.Monthly}, f.everyday)).ID
	}
	if seed%2 == 1 {
		f.split(f.jordan, old[0], f.halves("2026-09-18"))
	}
	loan, today := f.oldLoan(nil), "2026-12-10"
	bill := f.billOf(loan)
	cabin := f.cabin("2026-10-15", f.jordan, f.casey)
	dues := []string{"2026-09-15", "2026-10-15", "2026-11-15", "2026-12-15", "2027-01-15"}
	var log []string
	var txs []int64
	own := map[string]bool{} // the due dates of the loan that were paid or shared when a bill moved
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("%s\nlog %s", fmt.Sprintf(format, args...), strings.Join(log, "\n    "))
	}
	// try makes a change that can be refused, and nothing else.
	try := func(name string, act func() error) bool {
		t.Helper()
		err := act()
		var conflict *accounts.ConflictError
		var invalid *accounts.ValidationError
		if log = append(log, fmt.Sprintf("%s: %v", name, err)); err != nil && !isNotFound(err) && !errors.As(err, &conflict) && !errors.As(err, &invalid) {
			fail("%s: %v", name, err)
		}
		return err == nil
	}
	// movedHas reports whether a bill that moved has the month of on.
	movedHas := func(on string) bool {
		for i, id := range old {
			if moved[i] && f.count(`bill_dues where bill_id = $1 and deleted_at is null and to_char(scheduled_on, 'YYYY-MM') = $2`, id, on[:7]) > 0 {
				return true
			}
		}
		return false
	}
	// paidElsewhere returns the due date on, and what is paid of the others.
	paidElsewhere := func(on string) (due accounts.Due, paid money.Cents) {
		for _, d := range f.dueFor(f.jordan, loan) {
			if d.DueOn.Equal(day(on)) {
				due = d
			} else {
				paid += d.Paid
			}
		}
		return due, paid
	}
	check := func() {
		t.Helper()
		_, onBill := f.readBill(f.jordan, bill)
		for _, d := range f.dueFor(f.jordan, loan) {
			on := d.DueOn.Format(time.DateOnly)
			i := slices.IndexFunc(onBill, func(o accounts.BillDue) bool { return o.On.Equal(d.DueOn) })
			if canUndo := d.Handled && !d.Moved && !d.Settled; i >= 0 && d.Handled && onBill[i].Can.Handle != canUndo {
				fail("the bill offers Undo on %s: %v, the loan: %v", on, onBill[i].Can.Handle, canUndo)
			}
			if !d.Handled && !d.Settled && (d.Overdue || d.Movable) {
				if err := f.svc.TryMark(f.ctx, f.jordan, loan, d.DueOn); err != nil {
					fail("the mark on %s is offered and fails: %v", on, err)
				}
			}
			if d.Handled && !d.Settled {
				_, err := f.svc.PreviewUnmark(f.ctx, f.jordan, loan, d.DueOn, accounts.DueItem{})
				if d.Moved && conflictReason(err) != movedMonth || !d.Moved && err != nil {
					fail("the undo of %s, moved %v: %v", on, d.Moved, err)
				}
			}
			if has := movedHas(on); has && !d.Handled && !own[on] || !has && d.Moved {
				fail("%s: a moved bill has it %v, the loan %+v", on, has, d)
			}
		}
		if n := f.count(`split_entries e join bill_dues d on d.id = e.bill_due_id cross join lateral
			(select coalesce(sum(counted_cents), 0) as paid from payment_links l where l.bill_due_id = d.id) l
			where d.bill_id = $1 and e.deleted_at is null and (e.actual_cents is distinct from d.actual_cents
				or (l.paid >= d.expected_cents or d.closed_at is not null) <> (d.actual_cents is not null))`, bill); n != 0 {
			fail("%d entries differ from their due dates: %q", n, f.entryAmounts(bill))
		}
	}
	// likely returns the due date of an amount due that want takes, or now and then on.
	likely := func(on string, want func(accounts.Due) bool) string {
		var some []string
		for _, d := range f.dueFor(f.jordan, loan) {
			if want(d) {
				some = append(some, d.DueOn.Format(time.DateOnly))
			}
		}
		if len(some) == 0 || r.Intn(4) == 0 {
			return on
		}
		return some[r.Intn(len(some))]
	}
	var settled []months.Month
	for range 40 {
		on, which := dues[r.Intn(len(dues))], r.Intn(len(old))
		switch n := r.Intn(20); {
		case n < 3 && !moved[which]:
			tx := f.tx(f.everyday, on[:8]+"14", -90000, "HOME LENDER")
			if try(fmt.Sprintf("%d pays the %s of bill %d", tx, on, which), func() error { return f.svc.LinkToDue(f.ctx, f.jordan, tx, old[which], day(on[:8]+"18")) }) {
				txs = append(txs, tx)
			}
		case n < 5:
			amount := []money.Cents{90000, mortgagePayment}[r.Intn(2)]
			tx := f.tx(f.everyday, dues[r.Intn(4)][:8]+"09", -amount, "HOME LENDER")
			if try(fmt.Sprintf("%d pays the loan %d", tx, amount), func() error { return f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil) }) {
				txs = append(txs, tx)
			}
		case n < 7 && len(txs) > 0:
			i := r.Intn(len(txs))
			if try(fmt.Sprintf("unlink %d", txs[i]), func() error { return f.svc.Unlink(f.ctx, f.jordan, txs[i]) }) {
				txs = slices.Delete(txs, i, i+1)
			}
		case n == 7 && len(txs) > 0:
			tx, amount := txs[r.Intn(len(txs))], []money.Cents{100000, mortgagePayment}[r.Intn(2)]
			f.exec(`update transactions set amount_cents = $2 where id = $1`, tx, -int64(amount))
			try(fmt.Sprintf("%d is %d now", tx, amount), func() error {
				return f.svc.FollowPayments(f.ctx, f.scalar(`select connection_id from accounts where id = $1`, f.everyday))
			})
		case n == 8 && !moved[which]:
			for _, d := range f.dueFor(f.jordan, loan) {
				on := d.DueOn.Format(time.DateOnly)
				own[on] = own[on] || d.Covered || f.entryAt(bill, on) != nil
			}
			moved[which] = try(fmt.Sprintf("bill %d moves", which), func() error { _, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, old[which], loan); return err })
		case n == 9 && moved[which]:
			try(fmt.Sprintf("delete bill %d", which), func() error { return f.svc.DeleteBill(f.ctx, f.jordan, old[which]) })
		case n == 10 && moved[which]:
			try(fmt.Sprintf("remove the %s of bill %d", on, which), func() error { return f.svc.RemoveDue(f.ctx, f.jordan, old[which], day(on[:8]+"18")) })
		case n < 13:
			in := f.halves(on)
			if r.Intn(3) == 0 {
				in = cabin
				in.FromOn = day(on)
			}
			try(fmt.Sprintf("split with group %d from %s", in.GroupID, on), func() error { _, err := f.svc.SplitBill(f.ctx, f.jordan, bill, in); return err })
		case n == 13:
			try("end the split", func() error { _, err := f.svc.EndBillSplit(f.ctx, f.jordan, bill); return err })
		case n < 16:
			on = likely(on, func(d accounts.Due) bool { return d.Overdue || d.Movable })
			was, before := paidElsewhere(on)
			if ok := try("mark "+on, func() error { return f.svc.MarkHandled(f.ctx, f.jordan, loan, day(on), accounts.DueItem{}) }); ok && was.Covered && !was.Handled && !was.Movable {
				if _, after := paidElsewhere(on); after <= before {
					fail("the mark on %s took a payment away for nothing: %+v", on, was)
				}
			}
		case n < 18:
			on = likely(on, func(d accounts.Due) bool { return d.Handled })
			if try("undo "+on, func() error { return f.svc.UnmarkHandled(f.ctx, f.jordan, loan, day(on), accounts.DueItem{}) }) {
				if d, _ := paidElsewhere(on); d.Handled || d.DueOn.Before(day(today)) && d.Amount > 0 && !d.Covered && !d.Overdue {
					fail("%s is not due after its undo: %+v", on, d)
				}
			}
		case n == 18 && len(settled) > 0 && r.Intn(2) == 0:
			m := settled[len(settled)-1]
			settled = settled[:len(settled)-1]
			try(fmt.Sprint("open ", m), func() error { _, err := f.sp.ReopenMonth(f.ctx, f.jordan, f.group, m); return err })
		case n == 18:
			m := months.Of(day(on))
			if _, err := f.sp.SettleMonth(f.ctx, f.jordan, f.group, m, f.month(m.Year, m.Month).Version); err == nil {
				log = append(log, fmt.Sprint("settle ", m))
				settled = append(settled, m)
			}
		case n == 19 && r.Intn(3) == 0:
			today = "2027-01-20"
			log = append(log, "today is "+today)
			f.moveTo(today)
		}
		check()
	}
}
