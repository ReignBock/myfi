package accounts_test

import (
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

const (
	paidEntry   = "This is already paid. Clear the actual amount first."
	unlinkClear = "A linked transaction pays this bill. Unlink it and clear the actual amount, then delete the bill."
	unlinkFirst = "A linked transaction pays this bill. Unlink it, then delete the bill."
	clearFirst  = "This bill has an actual amount. Clear it, then delete the bill."
	openFirst   = "This bill is marked Paid another way. Undo that, then delete the bill."
)

// entriesToLink returns the names of the entries a person can link by themselves.
func (f *linkFixture) entriesToLink(who money.PersonID) []accounts.EntryToLink {
	f.t.Helper()
	got, err := f.svc.EntriesToLink(f.ctx, who)
	f.check(err)
	return got
}

// TestClearAndLinkAnEndedEntry: a member who cannot open the bill any more clears the
// amount of its entry, and links a transaction of their own account to it. The bill
// keeps its secrets on the way.
func TestClearAndLinkAnEndedEntry(t *testing.T) {
	f := newLinkFixture(t)
	bill, id := f.endedPhone()
	secret := phone("2026-10-10")
	secret.Name = "Surprise trip"
	f.must(f.update(f.jordan, bill, secret))
	card := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	tx := f.tx(card, "2026-10-10", -6400, "PHONE CO")

	if got := f.entriesToLink(f.casey); len(got) != 0 {
		t.Fatalf("a paid entry is offered: %+v", got)
	}
	if err := f.svc.LinkToEntry(f.ctx, f.casey, tx, f.group, id); conflictReason(err) != paidEntry {
		t.Fatalf("link to a paid entry = %v", err)
	}
	if _, err := f.changeEntry(f.casey, id, accounts.EntryUpdate{Actual: cents(1), ClearActual: true}); validationField(err) != "actualCents" {
		t.Fatalf("an amount and none = %v", err)
	}
	v, err := f.changeEntry(f.casey, id, accounts.EntryUpdate{ClearActual: true})
	f.check(err)
	if v.Actual != nil || *v.Expected != 6500 || v.Payee != "Phone" {
		t.Fatalf("entry = %+v", v.Entry)
	}
	if d, _ := f.dueSeen(f.jordan, bill, "2026-10-10"); d.Actual != nil || d.Status != accounts.BillOverdue || d.Entry == nil {
		t.Fatalf("due date = %+v", d)
	}
	again, err := f.changeEntry(f.casey, id, accounts.EntryUpdate{ClearActual: true})
	f.check(err)
	if again.Revision != v.Revision {
		t.Error("clearing nothing stored something")
	}

	got := f.entriesToLink(f.casey)
	if len(got) != 1 || got[0].EntryID != id || got[0].GroupID != f.group || got[0].GroupName != "House" || got[0].Name != "Phone" ||
		!got[0].On.Equal(day("2026-10-10")) || *got[0].Expected != 6500 {
		t.Fatalf("offered = %+v", got)
	}
	if got := f.entriesToLink(f.jordan); len(got) != 0 {
		t.Errorf("the owner has the bill, and is offered %+v", got)
	}
	if got := f.entriesToLink(f.riley); len(got) != 0 {
		t.Errorf("an outsider is offered %+v", got)
	}
	for name, err := range map[string]error{
		"an outsider":         f.svc.LinkToEntry(f.ctx, f.riley, tx, f.group, id),
		"another group":       f.svc.LinkToEntry(f.ctx, f.casey, tx, f.group+100, id),
		"someone else's":      f.svc.LinkToEntry(f.ctx, f.casey, f.tx(f.everyday, "2026-10-10", -6400, "PHONE CO"), f.group, id),
		"the bill by its ID":  f.svc.LinkToDue(f.ctx, f.casey, tx, bill, day("2026-10-10")),
		"no such entry":       f.svc.LinkToEntry(f.ctx, f.casey, tx, f.group, id+100),
		"no such transaction": f.svc.LinkToEntry(f.ctx, f.casey, tx+100, f.group, id),
	} {
		if !isNotFound(err) {
			t.Errorf("%s = %v", name, err)
		}
	}
	f.check(f.svc.LinkToEntry(f.ctx, f.casey, tx, f.group, id))
	v = f.readEntry(f.casey, id)
	if v.Payer != f.casey || actual(v.Entry) != 6400 || len(v.Links) != 1 || v.Opens.BillID != nil {
		t.Fatalf("entry = %+v opens %+v", v.Entry, v.Opens)
	}
	if err := f.svc.LinkToEntry(f.ctx, f.casey, f.tx(card, "2026-10-11", -100, "PHONE CO"), f.group, id); conflictReason(err) != "A linked transaction already pays this due date." {
		t.Errorf("a second link = %v", err)
	}
	if l, _ := summary(f.txList(f.casey, card)[tx], "bill"); l.TargetName != "Phone" || l.BillID != nil || l.EntryID == nil {
		t.Errorf("the row names %+v", l)
	}
	f.check(f.svc.Unlink(f.ctx, f.casey, tx))
	f.must(f.changeEntry(f.casey, id, accounts.EntryUpdate{ClearActual: true}))
}

// TestEntriesOnlyTheirBillTakes: an entry that a running split has, in a settled
// month, of an account's payment, or split alone takes no link by itself.
func TestEntriesOnlyTheirBillTakes(t *testing.T) {
	for name, c := range map[string]struct {
		make   func(f *linkFixture) int64
		reason string
	}{
		"of a running split": {func(f *linkFixture) int64 {
			return f.entryAt(f.addBill(f.jordan, f.shared(phone("2026-11-10"))).ID, "2026-11-10").ID
		}, onItsBill},
		"in a settled month": {func(f *linkFixture) int64 {
			_, id := f.endedPhone()
			f.must(f.changeEntry(f.casey, id, accounts.EntryUpdate{ClearActual: true}))
			f.settle("2026-10-01")
			// Settling moves an unpaid entry on; this one stays.
			f.exec(`update split_entries set month = '2026-10-01' where id = $1`, id)
			return id
		}, monthSettled},
		"of an ended loan split": {func(f *linkFixture) int64 { return f.endedLoan() }, splits.ReasonAccountBill},
		"of a transaction": {func(f *linkFixture) int64 {
			return f.splitTx(f.jordan, f.dinner(), f.halves("2026-11-12")).ID
		}, "A linked transaction already pays this due date."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			id := c.make(f)
			tx := f.tx(f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking"), "2026-11-10", -6400, "PHONE CO")
			if err := f.svc.LinkToEntry(f.ctx, f.casey, tx, f.group, id); conflictReason(err) != c.reason {
				t.Errorf("link = %v, want %q", err, c.reason)
			}
			if got := f.entriesToLink(f.casey); len(got) != 0 {
				t.Errorf("offered = %+v", got)
			}
		})
	}
}

// endedLoan is the entry of a paid loan payment whose split has ended.
func (f *linkFixture) endedLoan() int64 {
	f.t.Helper()
	loan, bill := f.splitHomeLoan()
	f.pay(loan, "2026-12-15", 185000)
	entry := f.scalar(`select e.id from split_entries e join bill_dues d on d.id = e.bill_due_id
		where d.bill_id = $1 and e.actual_cents is not null order by e.id limit 1`, bill)
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	return entry
}

// TestOverdueEntryNamesNoHiddenBill: the payer of an unpaid entry of an ended split
// gets an alert that opens the entry, not the bill.
func TestOverdueEntryNamesNoHiddenBill(t *testing.T) {
	f := newLinkFixture(t)
	bill, id := f.endedPhone()
	f.must(f.changeEntry(f.casey, id, accounts.EntryUpdate{EntryChange: splits.EntryChange{Payer: &f.casey}, ClearActual: true}))
	secret := phone("2026-10-10")
	secret.Name = "Surprise trip"
	f.must(f.update(f.jordan, bill, secret))
	got := f.billAlerts(f.casey)
	if len(got) != 1 || got[0].Name != "Phone" || got[0].EntryID == nil || *got[0].EntryID != id || got[0].BillID != nil || got[0].ScheduledOn != nil {
		t.Fatalf("Casey's alerts = %+v", got)
	}
	f.must(f.changeEntry(f.casey, id, accounts.EntryUpdate{EntryChange: splits.EntryChange{Payer: &f.jordan}}))
	got = f.billAlerts(f.jordan)
	if len(got) != 2 || got[0].BillID == nil || *got[0].BillID != bill || got[0].ScheduledOn == nil {
		t.Fatalf("Jordan's alerts = %+v", got)
	}
}

// TestDeletePaidOneTimeBill: what pays a bill that does not repeat goes first, and
// the refusal says how. Then any member of its split deletes it, entry included.
func TestDeletePaidOneTimeBill(t *testing.T) {
	const on = "2026-11-10"
	for name, c := range map[string]struct {
		shared bool
		pay    func(f *linkFixture, bill int64)
		undo   func(f *linkFixture, who money.PersonID, bill int64)
		reason string
	}{
		"split, typed": {true, func(f *linkFixture, bill int64) {
			f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Actual: cents(9000)}))
		}, (*linkFixture).clear, clearFirst},
		"split, linked": {true, func(f *linkFixture, bill int64) {
			f.linkDue(f.jordan, f.tx(f.everyday, on, -9000, "PLUMBER"), bill, on)
		}, func(f *linkFixture, who money.PersonID, bill int64) {
			f.check(f.svc.Unlink(f.ctx, f.jordan, f.linkedTo(bill)[0]))
			if err := f.svc.DeleteBill(f.ctx, who, bill); conflictReason(err) != clearFirst {
				f.t.Fatalf("after Unlink = %v", err)
			}
			f.clear(who, bill)
		}, unlinkClear},
		"split, Paid another way": {true, func(f *linkFixture, bill int64) {
			f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Closed: ptr(true)}))
		}, func(f *linkFixture, who money.PersonID, bill int64) {
			f.must(f.changeDue(who, bill, on, accounts.DueInput{Closed: ptr(false)}))
		}, openFirst},
		"private, linked": {false, func(f *linkFixture, bill int64) {
			f.linkDue(f.jordan, f.tx(f.everyday, on, -9000, "PLUMBER"), bill, on)
		}, func(f *linkFixture, _ money.PersonID, bill int64) {
			f.check(f.svc.Unlink(f.ctx, f.jordan, f.linkedTo(bill)[0]))
		}, unlinkFirst},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			in, who := plumber(on), f.jordan
			if c.shared {
				in, who = f.shared(in), f.casey
			}
			bill := f.addBill(f.jordan, in).ID
			c.pay(f, bill)
			if v, _ := f.readBill(who, bill); v.Can.Delete {
				t.Error("the page offers it while it is paid")
			}
			if err := f.svc.DeleteBill(f.ctx, who, bill); conflictReason(err) != c.reason {
				t.Fatalf("delete while paid = %v, want %q", err, c.reason)
			}
			c.undo(f, who, bill)
			if v, _ := f.readBill(who, bill); !v.Can.Delete {
				t.Error("the page does not offer it once nothing pays it")
			}
			f.check(f.svc.DeleteBill(f.ctx, who, bill))
			if n := f.count(`bills`) + f.count(`split_entries where deleted_at is null`); n != 0 {
				t.Errorf("%d bills and entries are left", n)
			}
			if c.shared {
				if got := f.groupKinds(); !slices.Contains(got[:2], splits.KindBillDeleted) || !slices.Contains(got[:2], splits.KindSharedRemoved) {
					t.Errorf("the group's history has %v", got)
				}
			}
		})
	}
}

// clear removes the actual amount of the plumber's due date.
func (f *linkFixture) clear(who money.PersonID, bill int64) {
	f.t.Helper()
	f.must(f.changeDue(who, bill, "2026-11-10", accounts.DueInput{ClearActual: ptr(true)}))
}

// TestDeleteOneTimeBillInASettledMonth: the settled month keeps its entry, so the bill
// stays too.
func TestDeleteOneTimeBillInASettledMonth(t *testing.T) {
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.shared(plumber("2026-11-10"))).ID
	f.exec(`insert into settled_months (group_id, month, settled_at, settled_by, transfers) values ($1, '2026-11-01', now(), $2, '[]')`, f.group, int64(f.jordan))
	if err := f.svc.DeleteBill(f.ctx, f.casey, bill); conflictReason(err) != "This bill has a month shared with a group, so it cannot be deleted. Stop it instead." {
		t.Fatalf("delete = %v", err)
	}
}

// TestOneTimeSplitFollowsItsEntry: a bill that does not repeat has one due date, so a
// new payer, type or share of that one is the split's too. A bill that repeats keeps
// its split.
func TestOneTimeSplitFollowsItsEntry(t *testing.T) {
	f := newLinkFixture(t)
	water := f.billType("Water", money.Portion{Person: f.jordan, BP: 2500}, money.Portion{Person: f.casey, BP: 7500})
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	once, monthly := f.addBill(f.jordan, f.shared(plumber("2026-11-10"))).ID, f.addBill(f.jordan, f.shared(phone("2026-11-10"))).ID
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, once, &savings))
	change := accounts.DueInput{Split: splits.EntryChange{Payer: &f.casey, BillTypeID: &water}}
	f.must(f.changeDue(f.casey, once, "2026-11-10", change))
	f.must(f.changeDue(f.casey, monthly, "2026-11-10", change))
	v, _ := f.readBill(f.casey, once)
	if v.Split.Payer != f.casey || v.Split.BillTypeID != water || v.Split.Portions[0].BP != 2500 || f.count(`bill_splits where paid_from_account_id is not null`) != 0 {
		t.Errorf("the split of a bill due once = %+v", v.Split)
	}
	if v, _ := f.readBill(f.casey, monthly); v.Split.Payer != f.jordan || v.Split.BillTypeID != f.electric {
		t.Errorf("the split of a monthly bill = %+v", v.Split)
	}
	// A payment makes its account's owner the payer of both.
	f.linkDue(f.jordan, f.tx(f.everyday, "2026-11-10", -9000, "PLUMBER"), once, "2026-11-10")
	if v, _ := f.readBill(f.casey, once); v.Split.Payer != f.jordan {
		t.Errorf("after a payment of Jordan's the payer is %d", v.Split.Payer)
	}
	// Also when the payment was there before the split.
	paid := f.addBill(f.jordan, f.paidFrom(plumber("2026-11-11"), f.everyday)).ID
	f.linkDue(f.jordan, f.tx(f.everyday, "2026-11-11", -9000, "PLUMBER"), paid, "2026-11-11")
	in := f.halves("2026-11-11")
	in.Payer = f.casey
	if v := f.split(f.jordan, paid, in); v.Split.Payer != f.jordan || f.entryAt(paid, "2026-11-11").Payer != f.jordan {
		t.Errorf("a bill paid before its split has the payer %d", v.Split.Payer)
	}
}

// TestSameTypeKeepsTheShares: the bill type an entry has, sent again, changes
// nothing. Another one brings its percentages, and the split of a transaction takes
// those of its type each time.
func TestSameTypeKeepsTheShares(t *testing.T) {
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.shared(phone("2026-11-10"))).ID
	own := []money.Portion{{Person: f.jordan, BP: 1000}, {Person: f.casey, BP: 9000}}
	d, err := f.changeDue(f.casey, bill, "2026-11-10", accounts.DueInput{Split: splits.EntryChange{Portions: own}})
	f.check(err)
	again, err := f.changeDue(f.casey, bill, "2026-11-10", accounts.DueInput{Split: splits.EntryChange{BillTypeID: &f.electric}})
	f.check(err)
	if !slices.Equal(again.Entry.Portions, own) || again.Entry.Revision != d.Entry.Revision {
		t.Errorf("entry = %+v", again.Entry)
	}
	tx := f.dinner()
	in := accounts.TransactionSplit{GroupID: f.group, BillTypeID: f.electric, Portions: own}
	f.must(f.svc.SplitTransaction(f.ctx, f.jordan, tx, in))
	in.Portions = nil
	e, err := f.svc.SplitTransaction(f.ctx, f.jordan, tx, in)
	f.check(err)
	if e.Portions[0].BP != 6000 {
		t.Errorf("a transaction's split = %+v", e.Portions)
	}
}

// TestRemoveDueLooksForMatches: a charge that was suggested for a removed due date
// links to the one it fits now.
func TestRemoveDueLooksForMatches(t *testing.T) {
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.paidFrom(phone("2026-11-08"), f.everyday)).ID
	other := f.addBill(f.jordan, f.paidFrom(phone("2026-11-10"), f.everyday)).ID
	tx := f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO")
	f.suggestRun(f.jordan)
	if n := f.count(`bill_links`); n != 0 {
		t.Fatalf("%d links with two bills that fit", n)
	}
	f.check(f.svc.RemoveDue(f.ctx, f.jordan, bill, day("2026-11-08")))
	if got := f.linkedTo(other); !slices.Equal(got, []int64{tx}) {
		t.Errorf("the only bill that fits has the links %v", got)
	}
}

// TestDueInASettledMonth: a due date moved into a settled month counts in the next
// one that is not, and moving it on to December follows.
func TestDueInASettledMonth(t *testing.T) {
	for name, move := range map[string]func(f *linkFixture, bill, entry int64, on string) error{
		"on its bill": func(f *linkFixture, bill, _ int64, on string) error {
			_, err := f.changeDue(f.casey, bill, "2026-11-10", accounts.DueInput{On: ptr(day(on))})
			return err
		},
		"as an entry": func(f *linkFixture, bill, entry int64, on string) error {
			if f.count(`bill_splits where ended_on is null`) == 1 {
				f.must(f.changeDue(f.jordan, bill, "2026-11-10", accounts.DueInput{Actual: cents(6500)}))
				f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
			}
			_, err := f.changeEntry(f.casey, entry, accounts.EntryUpdate{On: ptr(day(on))})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			f.splitTx(f.jordan, f.tx(f.everyday, "2026-10-05", -6000, "THAI PALACE"), f.halves("2026-10-05"))
			bill := f.addBill(f.jordan, f.shared(phone("2026-11-10"))).ID
			entry := f.entryAt(bill, "2026-11-10").ID
			f.settle("2026-10-01")
			for on, month := range map[string]string{"2026-10-28": "2026-11", "2026-12-03": "2026-12"} {
				f.check(move(f, bill, entry, on))
				if e := f.readEntry(f.casey, entry); e.Month.String() != month || !e.Date.Equal(day(on)) {
					t.Errorf("moved to %s it counts in %s, want %s", on, e.Month, month)
				}
			}
		})
	}
}

// TestDueDateWindow: a date may be 24 months back to 12 months ahead. A save that
// keeps an older one is accepted, and one that changes it is not.
func TestDueDateWindow(t *testing.T) {
	f := newLinkFixture(t)
	_, entry := f.endedPhone()
	private := f.addBill(f.jordan, phone("2026-10-10")).ID
	f.exec(`update bill_dues set due_on = '2024-10-01' where scheduled_on = '2026-10-10'`)
	f.exec(`update split_entries set bill_date = '2024-10-01' where id = $1`, entry)
	old := ptr(day("2024-10-01"))
	d, err := f.changeDue(f.jordan, private, "2026-10-10", accounts.DueInput{On: old, Comment: ptr("late")})
	if err != nil || d.Comment != "late" || !d.On.Equal(*old) {
		t.Errorf("the old date again = %+v, %v", d, err)
	}
	v, err := f.changeEntry(f.casey, entry, accounts.EntryUpdate{On: old, EntryChange: splits.EntryChange{Comment: ptr("late")}})
	if err != nil || v.Comment != "late" || !v.Date.Equal(*old) {
		t.Errorf("the old date of an entry again = %+v, %v", v.Entry, err)
	}
	for _, on := range []string{"2024-10-02", "2027-11-16"} {
		if _, err := f.changeDue(f.jordan, private, "2026-10-10", accounts.DueInput{On: ptr(day(on))}); validationField(err) != "dueOn" {
			t.Errorf("a due date on %s = %v", on, err)
		}
		if _, err := f.changeEntry(f.casey, entry, accounts.EntryUpdate{On: ptr(day(on))}); validationField(err) != "dueOn" {
			t.Errorf("an entry on %s = %v", on, err)
		}
	}
}

// TestLargestAmount: an amount is at most $999,999,999.99, on a due date and an entry.
func TestLargestAmount(t *testing.T) {
	f := newLinkFixture(t)
	bill, entry := f.endedPhone()
	over := cents(money.MaxBillCents + 1)
	for field, in := range map[string]accounts.DueInput{"actualCents": {Actual: over}, "expectedCents": {Expected: over}} {
		if _, err := f.changeDue(f.jordan, bill, "2026-10-10", in); validationField(err) != field {
			t.Errorf("%s = %v", field, err)
		}
	}
	if _, err := f.changeEntry(f.casey, entry, accounts.EntryUpdate{Actual: over}); validationField(err) != "actualCents" {
		t.Errorf("an entry = %v", err)
	}
	f.must(f.changeEntry(f.casey, entry, accounts.EntryUpdate{Actual: cents(money.MaxBillCents)}))
}

// TestEntryAfterSomeoneLeft: a person who left keeps their share of an entry until a
// member changes it, and can no longer read it. Percentages name every member once.
func TestEntryAfterSomeoneLeft(t *testing.T) {
	f := newLinkFixture(t)
	_, id := f.endedPhone()
	for name, p := range map[string][]money.Portion{
		"90%":        {{Person: f.jordan, BP: 5000}, {Person: f.casey, BP: 4000}},
		"110%":       {{Person: f.jordan, BP: 5000}, {Person: f.casey, BP: 6000}},
		"one person": {{Person: f.jordan, BP: 10000}},
	} {
		if _, err := f.changeEntry(f.casey, id, accounts.EntryUpdate{EntryChange: splits.EntryChange{Portions: p}}); validationField(err) != "portions" {
			t.Errorf("%s = %v", name, err)
		}
	}
	f.leave(f.casey)
	if _, err := f.svc.ReadEntry(f.ctx, f.casey, f.group, id); !isNotFound(err) {
		t.Errorf("Casey reads it: %v", err)
	}
	if _, err := f.changeEntry(f.casey, id, accounts.EntryUpdate{Actual: cents(1)}); !isNotFound(err) {
		t.Errorf("Casey changes it: %v", err)
	}
	if err := f.svc.RemoveEntry(f.ctx, f.casey, f.group, id); !isNotFound(err) {
		t.Errorf("Casey removes it: %v", err)
	}
	v, err := f.changeEntry(f.jordan, id, accounts.EntryUpdate{Actual: cents(6000)})
	f.check(err)
	if len(v.Portions) != 2 || len(v.People) != 2 || actual(v.Entry) != 6000 {
		t.Errorf("entry = %+v, people %+v", v.Entry, v.People)
	}
	if _, err := f.changeEntry(f.jordan, id, accounts.EntryUpdate{EntryChange: splits.EntryChange{Payer: &f.casey}}); validationField(err) != "payerId" {
		t.Errorf("a payer who left = %v", err)
	}
}
