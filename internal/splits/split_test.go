package splits_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// tx runs fn in a transaction with bill id locked after its group.
func (r recurGroup) tx(t *testing.T, id int64, fn func(tx pgx.Tx, b bills.Bill) error) error {
	t.Helper()
	return pgx.BeginFunc(r.f.ctx, r.f.db, func(tx pgx.Tx) error {
		if err := r.svc.LockGroupForLink(r.f.ctx, tx, r.jordan, r.group.ID); err != nil {
			return err
		}
		b, err := bills.Lock(r.f.ctx, tx, id)
		if err != nil {
			return err
		}
		return fn(tx, b)
	})
}

// newBill stores a $900 bill of Jordan's that no group splits.
func (r recurGroup) newBill(t *testing.T, name, first string, repeat bills.Repeat) int64 {
	t.Helper()
	var id int64
	if err := pgx.BeginFunc(r.f.ctx, r.f.db, func(tx pgx.Tx) error {
		b, err := bills.Insert(r.f.ctx, tx, bills.Bill{Owner: r.jordan, Name: name, Expected: cents(90000),
			Schedule: bills.Schedule{First: day(t, first), Repeat: repeat}})
		id = b.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func (r recurGroup) splitInput(t *testing.T, from string) splits.SplitInput {
	t.Helper()
	return splits.SplitInput{GroupID: r.group.ID, BillTypeID: r.electric.ID, Payer: r.jordan, FromOn: day(t, from)}
}

func (r recurGroup) setSplit(t *testing.T, id int64, in splits.SplitInput) (sp splits.Split, err error) {
	t.Helper()
	err = r.tx(t, id, func(tx pgx.Tx, b bills.Bill) (err error) {
		sp, err = r.svc.SetSplit(r.f.ctx, tx, r.jordan, b, in)
		return err
	})
	return sp, err
}

func (r recurGroup) endSplit(t *testing.T, id int64, actor money.PersonID) error {
	t.Helper()
	return r.tx(t, id, func(tx pgx.Tx, b bills.Bill) error { return r.svc.EndSplit(r.f.ctx, tx, actor, b) })
}

func (r recurGroup) sync(t *testing.T, dueID int64, payer *money.PersonID) error {
	t.Helper()
	return pgx.BeginFunc(r.f.ctx, r.f.db, func(tx pgx.Tx) error {
		if err := r.svc.LockGroupForLink(r.f.ctx, tx, r.jordan, r.group.ID); err != nil {
			return err
		}
		return r.svc.SyncEntry(r.f.ctx, tx, &r.jordan, dueID, payer)
	})
}

func (r recurGroup) dueOf(entryID int64) int64 {
	return r.f.scalar(`select bill_due_id from split_entries where id = $1`, entryID)
}

func (r recurGroup) entry(t *testing.T, id int64) splits.Bill {
	t.Helper()
	b, err := r.svc.GetBill(r.f.ctx, r.jordan, r.group.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSetSplit(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	id := r.newBill(t, "Internet", "2026-11-10", bills.Monthly)
	// Nil percentages are the type's.
	sp, err := r.setSplit(t, id, r.splitInput(t, "2026-11-01"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []money.Portion{{Person: r.jordan, BP: 6000}, {Person: r.casey, BP: 4000}}; !slices.Equal(sp.Portions, want) || sp.BillID != id {
		t.Fatalf("split = %+v, want the type's percentages", sp)
	}
	in := r.splitInput(t, "2026-11-01")
	in.Portions = []money.Portion{{Person: r.jordan, BP: 6000}, {Person: r.casey, BP: 3000}}
	_, err = r.setSplit(t, id, in)
	wantValidation(t, err, "portions")

	// A change keeps the split, and a new payer has picked no account.
	account := r.f.scalar(`insert into accounts (owner_id, bank_name, name, kind, manual) values ($1, '', 'Checking', 'checking', true) returning id`, int64(r.jordan))
	r.f.exec(`update bill_splits set paid_from_account_id = $2 where id = $1`, sp.ID, account)
	in.Portions = halves(r.jordan, r.casey)
	changed, err := r.setSplit(t, id, in)
	if err != nil {
		t.Fatal(err)
	}
	if changed.ID != sp.ID || !slices.Equal(changed.Portions, in.Portions) || changed.PaidFrom == nil {
		t.Fatalf("changed split = %+v", changed)
	}
	in.Payer = r.casey
	if changed, err = r.setSplit(t, id, in); err != nil || changed.Payer != r.casey || changed.PaidFrom != nil {
		t.Fatalf("split with a new payer = %+v, %v", changed, err)
	}

	// Another group cannot split it as well.
	other := r.f.house(r.jordan)
	in = splits.SplitInput{GroupID: other.ID, BillTypeID: r.f.billType(other.ID, "Water", map[money.PersonID]int{r.jordan: 10000}),
		Payer: r.jordan, FromOn: day(t, "2026-11-01")}
	_, err = r.setSplit(t, id, in)
	wantConflict(t, err, "already split with another group")
	if err := r.endSplit(t, id, r.casey); err != nil {
		t.Fatal(err)
	}
	if _, err = r.setSplit(t, id, in); err != nil {
		t.Fatalf("split again after the end: %v", err)
	}
}

func TestSetSplitChecks(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	id := r.newBill(t, "Internet", "2026-11-10", bills.Monthly)
	riley := r.f.person("Riley")
	in := r.splitInput(t, "2026-11-01")
	in.Payer = riley
	_, err := r.setSplit(t, id, in)
	wantValidation(t, err, "payerId")
	err = r.tx(t, id, func(tx pgx.Tx, b bills.Bill) error {
		_, err := r.svc.SetSplit(r.f.ctx, tx, riley, b, r.splitInput(t, "2026-11-01"))
		return err
	})
	if !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("split by someone outside the group: %v", err)
	}
	if err := r.endSplit(t, id, r.jordan); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("end no split: %v", err)
	}
	if err := r.svc.ArchiveBillType(r.f.ctx, r.jordan, r.group.ID, r.electric.ID); err != nil {
		t.Fatal(err)
	}
	_, err = r.setSplit(t, id, r.splitInput(t, "2026-11-01"))
	wantValidation(t, err, "billTypeId")
}

func TestSplitChangeKeepsEntriesMade(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	rb := r.createRecurring(t, r.recurInput(t, "2026-11"))
	in := r.splitInput(t, "2026-11-01")
	in.Payer, in.Portions = r.casey, halves(r.jordan, r.casey)
	if _, err := r.setSplit(t, rb.ID, in); err != nil {
		t.Fatal(err)
	}
	r.setNow(t, "2026-12-01")
	r.generate(t)
	got := r.bills(t, rb.ID)
	if len(got) != 2 || got[0].payer != int64(r.jordan) || got[0].portions[0].BP != 6000 ||
		got[1].payer != int64(r.casey) || got[1].portions[0].BP != 5000 {
		t.Fatalf("bills = %+v", got)
	}
}

func TestYearlyBillMakesItsEntryInItsMonth(t *testing.T) {
	r := newRecurGroup(t, "2026-11-28")
	id := r.newBill(t, "Insurance", "2025-12-03", bills.Yearly)
	if _, err := r.setSplit(t, id, r.splitInput(t, "2026-01-01")); err != nil {
		t.Fatal(err)
	}
	// Its due date is stored a week ahead. Its entry waits for December.
	if n := r.generate(t); n != 0 {
		t.Fatalf("made %d in November", n)
	}
	if n := r.f.scalar(`select count(*) from bill_dues where bill_id = $1 and scheduled_on = '2026-12-03'`, id); n != 1 {
		t.Fatalf("%d due dates on 2026-12-03", n)
	}
	r.setNow(t, "2026-12-01")
	if n := r.generate(t); n != 1 {
		t.Fatalf("made %d in December, want 1", n)
	}
	if got := r.bills(t, id); len(got) != 1 || got[0].date != "2026-12-03" || got[0].mon != "2026-12" || got[0].payee != "Insurance" {
		t.Fatalf("bills = %+v", got)
	}
}

func TestSyncEntry(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	rb := r.createRecurring(t, r.recurInput(t, "2026-11"))
	id := r.bills(t, rb.ID)[0].id
	due := r.dueOf(id)
	before := r.entry(t, id)

	// Already in line: no new revision.
	if err := r.sync(t, due, nil); err != nil {
		t.Fatal(err)
	}
	if got := r.entry(t, id); got.Revision != before.Revision {
		t.Fatalf("revision %d after nothing changed, want %d", got.Revision, before.Revision)
	}

	r.f.exec(`update bill_dues set name = 'New landlord', due_on = '2026-12-02', expected_cents = 91000, actual_cents = 92000, comment = 'Late' where id = $1`, due)
	if err := r.sync(t, due, &r.casey); err != nil {
		t.Fatal(err)
	}
	got := r.entry(t, id)
	if got.Payee != "New landlord" || !got.Date.Equal(day(t, "2026-12-02")) || got.Month != dec || *got.Expected != 91000 ||
		*got.Actual != 92000 || got.Comment != "Late" || got.Payer != r.casey || got.Revision != before.Revision+1 ||
		!slices.Equal(got.Portions, before.Portions) {
		t.Fatalf("entry = %+v", got)
	}

	riley := r.f.person("Riley")
	wantConflict(t, r.sync(t, due, &riley), "must be a member of the group")

	r.f.settle(r.group.ID, "2026-12-01", r.jordan)
	r.f.exec(`update bill_dues set actual_cents = 93000 where id = $1`, due)
	wantConflict(t, r.sync(t, due, nil), "month is settled")
	if got := r.f.scalar(`select actual_cents from split_entries where id = $1`, id); got != 92000 {
		t.Fatalf("settled entry changed to %d", got)
	}
}

// TestEndSplit: a paid entry and a settled month stay. The unpaid entry goes
// and lets go of its due date, which a new split can cover.
func TestEndSplit(t *testing.T) {
	r := newRecurGroup(t, "2026-09-05")
	rb := r.createRecurring(t, r.recurInput(t, "2026-09"))
	r.setNow(t, "2026-11-05")
	r.generate(t)
	made := r.bills(t, rb.ID)
	r.f.settle(r.group.ID, "2026-09-01", r.jordan)
	r.f.exec(`update split_entries set actual_cents = 90000 where id = $1`, made[1].id)
	if err := r.endSplit(t, rb.ID, r.casey); err != nil {
		t.Fatal(err)
	}
	kept := r.bills(t, rb.ID)
	if len(kept) != 2 || kept[0].id != made[0].id || kept[1].id != made[1].id || kept[0].deleted || kept[1].deleted {
		t.Fatalf("bills after the end = %+v", kept)
	}
	if n := r.f.scalar(`select count(*) from split_entries where id = $1 and deleted_at is not null`, made[2].id); n != 1 {
		t.Fatal("the unpaid bill is still there")
	}
	r.setNow(t, "2026-12-01")
	if n := r.generate(t); n != 0 {
		t.Fatalf("made %d after the end", n)
	}
	if n := r.f.scalar(`select count(*) from bill_dues where bill_id = $1`, rb.ID); n != 4 {
		t.Fatalf("%d due dates, want 4: the bill goes on", n)
	}
	if _, err := r.setSplit(t, rb.ID, r.splitInput(t, "2026-11-01")); err != nil {
		t.Fatal(err)
	}
	if n := r.generate(t); n != 2 {
		t.Fatalf("made %d for the new split, want November and December", n)
	}
}

// TestGenerateMakesDueDatesOfBillsNoGroupSplits: the hourly run stores them,
// and they give no entries.
func TestGenerateMakesDueDatesOfBillsNoGroupSplits(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	id := r.newBill(t, "Phone", "2026-10-10", bills.Monthly)
	if n := r.generate(t); n != 0 {
		t.Fatalf("made %d entries", n)
	}
	if n := r.f.scalar(`select count(*) from bill_dues where bill_id = $1`, id); n != 2 {
		t.Fatalf("%d due dates, want October and November", n)
	}
}

// TestRenameKeepsNamesOfBillsMade: a renamed recurring bill, and a change to
// one bill's own name, leave the others alone.
func TestRenameKeepsNamesOfBillsMade(t *testing.T) {
	r := newRecurGroup(t, "2026-10-05")
	rb := r.createRecurring(t, r.recurInput(t, "2026-10"))
	r.setNow(t, "2026-11-05")
	r.generate(t)
	in := r.recurInput(t, "2026-10")
	in.Payee = "New landlord"
	if _, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, rb.ID, in); err != nil {
		t.Fatal(err)
	}
	one := r.input(t, "2026-11-12")
	one.Payee = "Deposit"
	made := r.bills(t, rb.ID)
	if _, err := r.svc.UpdateBill(r.f.ctx, r.jordan, r.group.ID, made[1].id, one); err != nil {
		t.Fatal(err)
	}
	r.setNow(t, "2026-12-05")
	r.generate(t)
	for _, b := range r.bills(t, rb.ID) {
		if err := r.sync(t, r.dueOf(b.id), nil); err != nil {
			t.Fatal(err)
		}
	}
	var names []string
	for _, b := range r.bills(t, rb.ID) {
		names = append(names, b.payee)
	}
	if want := []string{"Landlord", "Deposit", "New landlord"}; !slices.Equal(names, want) {
		t.Fatalf("names = %q, want %q", names, want)
	}
}

// TestChangedDayGivesEachMonthOneBill: moving the day leaves the bills made
// and gives no month a second one. An earlier start gives the months before.
func TestChangedDayGivesEachMonthOneBill(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	r.create(t, r.input(t, "2026-09-10")) // September is the current month.
	rb := r.createRecurring(t, r.recurInput(t, "2026-10"))
	in := r.recurInput(t, "2026-09")
	in.DayOfMonth = 31
	got, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, rb.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.DayOfMonth != 31 || got.StartMonth.String() != "2026-09" {
		t.Fatalf("recurring bill = %+v", got)
	}
	r.setNow(t, "2026-12-05")
	r.generate(t)
	if got, want := dates(r.bills(t, rb.ID)), []string{"2026-09-30", "2026-10-12", "2026-11-12", "2026-12-31"}; !slices.Equal(got, want) {
		t.Fatalf("dates = %v, want %v", got, want)
	}
}

// TestTypePercentagesReachRunningSplits: bills not made yet take a type's new
// percentages, unless their split has its own.
func TestTypePercentagesReachRunningSplits(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	follows := r.createRecurring(t, r.recurInput(t, "2026-11"))
	own := r.createRecurring(t, r.recurInput(t, "2026-11"))
	in := r.splitInput(t, "2026-11-01")
	in.Portions = []money.Portion{{Person: r.jordan, BP: 9000}, {Person: r.casey, BP: 1000}}
	if _, err := r.setSplit(t, own.ID, in); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.UpdateBillType(r.f.ctx, r.jordan, r.group.ID, r.electric.ID, "Electric", halves(r.jordan, r.casey)); err != nil {
		t.Fatal(err)
	}
	r.setNow(t, "2026-12-05")
	r.generate(t)
	for id, want := range map[int64][]money.BasisPoints{follows.ID: {6000, 5000}, own.ID: {6000, 9000}} {
		var got []money.BasisPoints
		for _, b := range r.bills(t, id) {
			got = append(got, b.portions[0].BP)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("Jordan's percentages = %v, want %v", got, want)
		}
	}
}

// TestOneTimeBill: a shared bill typed by hand is a bill that never repeats,
// with one due date and a split. Its entry and those three stay in line.
func TestOneTimeBill(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	stored := func() string {
		t.Helper()
		var out string
		if err := r.f.db.QueryRow(r.f.ctx, `select concat_ws(' ', b.name, b.repeat, b.first_on, d.scheduled_on, d.due_on, d.actual_cents, d.comment, sp.payer_id = $1, p.bp, d.deleted_at is not null)
			from bills b join bill_dues d on d.bill_id = b.id join bill_splits sp on sp.bill_id = b.id
			join bill_split_portions p on p.split_id = sp.id and p.person_id = $1`, int64(r.jordan)).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := func(want string) {
		t.Helper()
		if got := stored(); got != want {
			t.Fatalf("bill = %q, want %q", got, want)
		}
	}
	b, err := r.svc.CreateBill(r.f.ctx, r.jordan, r.group.ID, r.input(t, "2026-11-03"))
	if err != nil {
		t.Fatal(err)
	}
	if b.RecurringBillID != nil || b.DueID == nil || *b.Actual != 12000 {
		t.Fatalf("entry = %+v", b)
	}
	want("Utility Co never 2026-11-03 2026-11-03 2026-11-03 12000  t 6000 f")

	in := r.input(t, "2026-10-28")
	in.Payee, in.Comment, in.Payer, in.Actual, in.Portions = "Plumber", "Sink", r.casey, cents(20000), halves(r.jordan, r.casey)
	got, err := r.svc.UpdateBill(r.f.ctx, r.jordan, r.group.ID, b.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Payee != "Plumber" || got.Month != oct || *got.Actual != 20000 || got.Payer != r.casey {
		t.Fatalf("entry = %+v", got)
	}
	want("Plumber never 2026-10-28 2026-10-28 2026-10-28 20000 Sink f 5000 f")

	if n := r.generate(t); n != 0 {
		t.Fatalf("made %d", n)
	}
	if err := r.svc.DeleteBill(r.f.ctx, r.jordan, r.group.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	want("Plumber never 2026-10-28 2026-10-28 2026-10-28 20000 Sink f 5000 t")
	if n := r.generate(t); n != 0 {
		t.Fatalf("made %d after the delete", n)
	}
}

// TestSplitTransactionHasNoDueDate: a transaction split alone stays an entry.
func TestSplitTransactionHasNoDueDate(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	var b splits.Bill
	if err := pgx.BeginFunc(r.f.ctx, r.f.db, func(tx pgx.Tx) (err error) {
		if err = r.svc.LockGroupForLink(r.f.ctx, tx, r.jordan, r.group.ID); err != nil {
			return err
		}
		b, err = r.svc.CreateBillForLink(r.f.ctx, tx, r.jordan, r.group.ID, r.input(t, "2026-11-03"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := r.f.scalar(`select count(*) from bills`); b.DueID != nil || n != 0 {
		t.Fatalf("entry %+v with %d bills, want no due date and no bill", b, n)
	}
}

// TestOneTimeBillMovesItsEntry: a new date moves the entry with the due date.
// It is never shared twice.
func TestOneTimeBillMovesItsEntry(t *testing.T) {
	r := newRecurGroup(t, "2026-12-26")
	id := r.newBill(t, "Plumber", "2026-12-30", bills.Never)
	if _, err := r.setSplit(t, id, r.splitInput(t, "2026-12-30")); err != nil {
		t.Fatal(err)
	}
	r.generate(t)
	made := r.bills(t, id)
	due := r.dueOf(made[0].id)
	if err := r.tx(t, id, func(tx pgx.Tx, b bills.Bill) error {
		if _, err := bills.Reschedule(r.f.ctx, tx, b, bills.Schedule{First: day(t, "2027-01-02"), Repeat: bills.Never}, day(t, "2026-12-26"), time.Time{}, nil); err != nil {
			return err
		}
		return r.svc.SyncEntry(r.f.ctx, tx, &r.jordan, due, nil)
	}); err != nil {
		t.Fatal(err)
	}
	r.generate(t)
	r.setNow(t, "2027-01-05")
	r.generate(t)
	got := r.bills(t, id)
	if len(got) != 1 || got[0].id != made[0].id || got[0].date != "2027-01-02" || got[0].mon != "2027-01" || got[0].expected != 90000 {
		t.Fatalf("bills = %+v, want the one entry on 2027-01-02", got)
	}
	if n := r.f.scalar(`select count(*) from bill_dues where bill_id = $1`, id); n != 1 {
		t.Fatalf("%d due dates, want 1", n)
	}
}

// TestEntryOfAnEndedSplitLeavesTheNewSplit: a change to an entry made under a
// split that ended does not touch the bill's split with another group.
func TestEntryOfAnEndedSplitLeavesTheNewSplit(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	b, err := r.svc.CreateBill(r.f.ctx, r.jordan, r.group.ID, r.input(t, "2026-11-03"))
	if err != nil {
		t.Fatal(err)
	}
	id := r.f.scalar(`select bill_id from bill_dues where id = $1`, *b.DueID)
	if err := r.endSplit(t, id, r.jordan); err != nil {
		t.Fatal(err)
	}
	cabin, err := r.svc.CreateGroup(r.f.ctx, r.jordan, "Cabin")
	if err != nil {
		t.Fatal(err)
	}
	repairs, err := r.svc.CreateBillType(r.f.ctx, r.jordan, cabin.ID, "Repairs", []money.Portion{{Person: r.jordan, BP: 10000}})
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(r.f.ctx, r.f.db, func(tx pgx.Tx) error {
		if err := r.svc.LockGroupForLink(r.f.ctx, tx, r.jordan, cabin.ID); err != nil {
			return err
		}
		b, err := bills.Lock(r.f.ctx, tx, id)
		if err != nil {
			return err
		}
		_, err = r.svc.SetSplit(r.f.ctx, tx, r.jordan, b, splits.SplitInput{GroupID: cabin.ID, BillTypeID: repairs.ID, Payer: r.jordan,
			FromOn: day(t, "2026-12-01")})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	in := r.input(t, "2026-11-04")
	in.Payer = r.casey
	if _, err := r.svc.UpdateBill(r.f.ctx, r.jordan, r.group.ID, b.ID, in); err != nil {
		t.Fatal(err)
	}
	sp, err := splits.SplitOf(r.f.ctx, r.f.db, id)
	if err != nil {
		t.Fatal(err)
	}
	if sp.GroupID != cabin.ID || sp.BillTypeID != repairs.ID || sp.Payer != r.jordan || !sp.FromOn.Equal(day(t, "2026-12-01")) {
		t.Fatalf("split = %+v, want it unchanged", sp)
	}
}
