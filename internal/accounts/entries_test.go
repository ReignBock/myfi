package accounts_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

const (
	onItsBill   = "Change this due date on its bill."
	linkedPayer = "The account that pays this bill decides who paid."
	fixedAmount = "The amount and the date come from the linked transaction."
	onlyDue     = "This is the bill's only due date. Stop or delete the bill instead."
	paidDue     = "This due date is paid, so it cannot be removed."
	dayRemoved  = "The due date on that day was removed. Choose another day."
)

func (f *linkFixture) readEntry(who money.PersonID, id int64) accounts.EntryView {
	f.t.Helper()
	v, err := f.svc.ReadEntry(f.ctx, who, f.group, id)
	f.check(err)
	return v
}

func (f *linkFixture) changeEntry(who money.PersonID, id int64, in accounts.EntryUpdate) (accounts.EntryView, error) {
	return f.svc.ChangeEntry(f.ctx, who, f.group, id, in)
}

// endedPhone is a phone bill of Jordan's whose split with House ended after
// Oct 10 was paid, and the entry of that date.
func (f *linkFixture) endedPhone() (bill, entry int64) {
	f.t.Helper()
	bill = f.addBill(f.jordan, f.shared(phone("2026-10-10"))).ID
	f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{Actual: cents(6500)}))
	entry = f.entryAt(bill, "2026-10-10").ID
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	return bill, entry
}

var everyAction = accounts.EntryActions{Change: true, Payer: true, Text: true, Amount: true, Remove: true}

// TestEntryActions has a case for each kind of entry, with what a member can do.
func TestEntryActions(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		make   func(f *linkFixture) int64
		can    accounts.EntryActions
		reason string // of a change
	}{
		"of an ended split": {make: func(f *linkFixture) int64 { _, e := f.endedPhone(); return e }, can: everyAction},
		"of a running split": {make: func(f *linkFixture) int64 {
			return f.entryAt(f.addBill(f.jordan, f.shared(phone("2026-11-10"))).ID, "2026-11-10").ID
		}, reason: onItsBill},
		"before the split of today": {make: func(f *linkFixture) int64 {
			bill, e := f.endedPhone()
			f.split(f.jordan, bill, f.halves("2026-12-10"))
			return e
		}, can: everyAction},
		"of a transaction": {make: func(f *linkFixture) int64 {
			return f.splitTx(f.jordan, f.dinner(), f.halves("2026-11-12")).ID
		}, can: accounts.EntryActions{Change: true, Payer: true, Text: true, Remove: true}},
		"of an ended split, linked": {make: func(f *linkFixture) int64 {
			bill := f.addBill(f.jordan, f.shared(phone("2026-10-10"))).ID
			f.linkDue(f.jordan, f.tx(f.everyday, "2026-10-10", -6500, "PHONE CO"), bill, "2026-10-10")
			e := f.entryAt(bill, "2026-10-10").ID
			f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
			return e
		}, can: accounts.EntryActions{Change: true, Text: true, Remove: true}},
		"of an ended loan split": {make: func(f *linkFixture) int64 { return f.endedLoan() }, reason: splits.ReasonAccountBill,
			can: accounts.EntryActions{Change: true}},
		"in a settled month": {make: func(f *linkFixture) int64 {
			_, e := f.endedPhone()
			f.settle("2026-10-01")
			return e
		}, reason: monthSettled},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			id := c.make(f)
			v := f.readEntry(f.casey, id)
			if v.Can != c.can || v.Settled != (c.reason == monthSettled) {
				t.Fatalf("Casey can %+v, settled %v", v.Can, v.Settled)
			}
			if names := len(v.People); names != 2 || v.People[0].Name == "" {
				t.Fatalf("people = %+v", v.People)
			}
			other := []money.Portion{{Person: f.jordan, BP: 1000}, {Person: f.casey, BP: 9000}}
			got, err := f.changeEntry(f.casey, id, accounts.EntryUpdate{EntryChange: splits.EntryChange{Portions: other}})
			if c.can.Change {
				f.check(err)
				if !slices.Equal(got.Portions, other) || got.Revision != v.Revision+1 {
					t.Fatalf("entry = %+v", got.Entry)
				}
			} else if conflictReason(err) != c.reason {
				t.Fatalf("change = %v, want %q", err, c.reason)
			}
			// What a refused change says: why nothing changes, or why this does not.
			refused := func(what string, err error, can bool, why string) {
				t.Helper()
				if !c.can.Change {
					why = c.reason
				}
				if can {
					why = ""
				}
				if (err == nil) != can || conflictReason(err) != why {
					t.Fatalf("%s = %v, want %q", what, err, why)
				}
			}
			_, err = f.changeEntry(f.casey, id, accounts.EntryUpdate{EntryChange: splits.EntryChange{Name: ptr("Shared"), Comment: ptr("Ours")}})
			refused("name", err, c.can.Text, splits.ReasonAccountBill)
			_, err = f.changeEntry(f.casey, id, accounts.EntryUpdate{EntryChange: splits.EntryChange{Payer: &f.casey}})
			refused("payer", err, c.can.Payer, linkedPayer)
			_, err = f.changeEntry(f.casey, id, accounts.EntryUpdate{Actual: cents(6111)})
			refused("amount", err, c.can.Amount, fixedAmount)
			err = f.svc.RemoveEntry(f.ctx, f.casey, f.group, id)
			if (err == nil) != c.can.Remove || !c.can.Remove && conflictReason(err) != c.reason {
				t.Fatalf("remove = %v", err)
			}
			if _, err := f.svc.ReadEntry(f.ctx, f.casey, f.group, id); isNotFound(err) != c.can.Remove {
				t.Fatalf("read after = %v", err)
			}
		})
	}
}

// TestEntryIsForItsGroup: an entry answers only to members of its group, under
// that group.
func TestEntryIsForItsGroup(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	_, id := f.endedPhone()
	cabin := f.cabin("2026-11-12", f.jordan).GroupID
	type place struct {
		who   money.PersonID
		group int64
		entry int64
	}
	for name, p := range map[string]place{
		"an outsider":      {f.riley, f.group, id},
		"another group":    {f.jordan, cabin, id},
		"no such entry":    {f.jordan, f.group, id + 1000},
		"no such group":    {f.jordan, 999, id},
		"no person at all": {0, f.group, id},
	} {
		_, read := f.svc.ReadEntry(f.ctx, p.who, p.group, p.entry)
		_, change := f.svc.ChangeEntry(f.ctx, p.who, p.group, p.entry, accounts.EntryUpdate{Actual: cents(1)})
		remove := f.svc.RemoveEntry(f.ctx, p.who, p.group, p.entry)
		for op, err := range map[string]error{"read": read, "change": change, "remove": remove} {
			if !isNotFound(err) {
				t.Errorf("%s: %s = %v", name, op, err)
			}
		}
	}
}

// TestEntryOfAnEndedSplitChanges: a member's change of an entry reaches the due
// date of the owner's bill, and leaves the bill and a new split alone.
func TestEntryOfAnEndedSplitChanges(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, id := f.endedPhone()
	cabin := f.cabin("2026-11-10", f.jordan)
	f.split(f.jordan, bill, cabin)
	v := f.readEntry(f.casey, id)
	if v.Opens.BillID != nil || v.Opens.TransactionID != nil || len(v.Links) != 0 {
		t.Fatalf("Casey opens %+v", v.Opens)
	}
	if v := f.readEntry(f.jordan, id); v.Opens.BillID == nil || *v.Opens.BillID != bill {
		t.Fatalf("Jordan opens %+v", v.Opens)
	}
	got, err := f.changeEntry(f.casey, id, accounts.EntryUpdate{
		EntryChange: splits.EntryChange{Name: ptr(" Old phone "), Comment: ptr("Paid in cash"), Payer: &f.casey},
		On:          ptr(day("2026-10-12")), Actual: cents(6300)})
	f.check(err)
	if got.Payee != "Old phone" || got.Comment != "Paid in cash" || got.Payer != f.casey || !got.Date.Equal(day("2026-10-12")) || actual(got.Entry) != 6300 {
		t.Fatalf("entry = %+v", got.Entry)
	}
	b, dues := f.readBill(f.jordan, bill)
	if b.Name != "Phone" || b.Split.Payer != f.jordan || b.Split.GroupID != cabin.GroupID || !b.Split.FromOn.Equal(day("2026-11-10")) {
		t.Fatalf("bill = %+v %+v", b.Bill, b.Split)
	}
	d := dues[0]
	if !d.On.Equal(day("2026-10-12")) || *d.Actual != 6300 || d.Comment != "Paid in cash" || d.Status != accounts.BillPaid {
		t.Fatalf("due date = %+v", d)
	}
	// Nothing new stores nothing.
	again, err := f.changeEntry(f.casey, id, accounts.EntryUpdate{EntryChange: splits.EntryChange{Name: ptr("Old phone")}, Actual: cents(6300)})
	f.check(err)
	if again.Revision != got.Revision {
		t.Fatalf("revision %d after no change", again.Revision)
	}
	for field, in := range map[string]accounts.EntryUpdate{
		"name":        {EntryChange: splits.EntryChange{Name: ptr(" ")}},
		"comment":     {EntryChange: splits.EntryChange{Comment: ptr(strings.Repeat("x", 501))}},
		"payerId":     {EntryChange: splits.EntryChange{Payer: &f.riley}},
		"actualCents": {Actual: cents(0)},
	} {
		if _, err := f.changeEntry(f.casey, id, in); validationField(err) != field {
			t.Errorf("%s = %v", field, err)
		}
	}
}

// TestRemoveEntryOfAnEndedSplit: the group's part goes, and the due date stays
// with its owner's bill as it was paid.
func TestRemoveEntryOfAnEndedSplit(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, id := f.endedPhone()
	_, err := f.changeEntry(f.casey, id, accounts.EntryUpdate{Actual: cents(6300)})
	f.check(err)
	f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, id))
	if n := f.count(`split_entries where deleted_at is null`); n != 0 {
		t.Fatalf("%d entries", n)
	}
	_, dues := f.readBill(f.jordan, bill)
	if dues[0].Entry != nil || dues[0].Actual == nil || *dues[0].Actual != 6300 {
		t.Fatalf("due date = %+v", dues[0])
	}
	f.generate()
	if n := f.count(`split_entries where deleted_at is null`); n != 0 {
		t.Fatal("the generator made it again")
	}

	// A linked one keeps its payment too.
	f = newLinkFixture(t)
	bill = f.addBill(f.jordan, f.shared(phone("2026-10-10"))).ID
	tx := f.tx(f.everyday, "2026-10-10", -6400, "PHONE CO")
	f.linkDue(f.jordan, tx, bill, "2026-10-10")
	id = f.entryAt(bill, "2026-10-10").ID
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, id))
	_, dues = f.readBill(f.jordan, bill)
	if d := dues[0]; d.Entry != nil || d.Actual == nil || *d.Actual != 6400 || len(d.Links) != 1 || d.Links[0].TransactionID == nil || *d.Links[0].TransactionID != tx {
		t.Fatalf("due date = %+v", d)
	}
}

// TestEntryOfATransaction: the name and comment a person types are the entry's,
// and the bank's text stays. A member who does not see the account reads the
// entry and not the way to it.
func TestEntryOfATransaction(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	tx := f.dinner()
	in := alone(f.halves("2026-11-12"))
	in.Name, in.Comment = ptr(" Birthday dinner "), ptr("Casey's treat")
	b, err := f.svc.SplitTransaction(f.ctx, f.jordan, tx, in)
	f.check(err)
	if b.Payee != "Birthday dinner" || b.Comment != "Casey's treat" {
		t.Fatalf("entry = %+v", b)
	}
	// Left out, they stay, also in another group.
	in.Name, in.Comment, in.Payer = nil, nil, f.casey
	b, err = f.svc.SplitTransaction(f.ctx, f.jordan, tx, in)
	f.check(err)
	if b.Payee != "Birthday dinner" || b.Comment != "Casey's treat" || b.Payer != f.casey {
		t.Fatalf("changed entry = %+v", b)
	}
	moved, err := f.svc.SplitTransaction(f.ctx, f.jordan, tx, alone(f.cabin("2026-11-12", f.jordan)))
	f.check(err)
	if moved.Payee != "Birthday dinner" || moved.Comment != "Casey's treat" {
		t.Fatalf("moved entry = %+v", moved)
	}
	b, err = f.svc.SplitTransaction(f.ctx, f.jordan, tx, in)
	f.check(err)

	v := f.readEntry(f.casey, b.ID)
	if v.Opens != (accounts.EntryTarget{}) || len(v.Links) != 1 || v.Links[0].TransactionID != nil {
		t.Fatalf("Casey opens %+v, links %+v", v.Opens, v.Links)
	}
	if v := f.readEntry(f.jordan, b.ID); v.Opens.TransactionID == nil || *v.Opens.TransactionID != tx || *v.Opens.AccountID != f.everyday {
		t.Fatalf("Jordan opens %+v", v.Opens)
	}
	got, err := f.changeEntry(f.casey, b.ID, accounts.EntryUpdate{EntryChange: splits.EntryChange{Name: ptr("Dinner"), Comment: ptr("")}})
	f.check(err)
	if got.Payee != "Dinner" || got.Comment != "" || actual(got.Entry) != 6000 {
		t.Fatalf("entry = %+v", got.Entry)
	}
	if desc := f.txList(f.jordan, f.everyday)[tx].Description; desc != "THAI PALACE" {
		t.Fatalf("the account shows %q", desc)
	}
	if _, err := f.changeEntry(f.casey, b.ID, accounts.EntryUpdate{On: ptr(day("2026-11-13"))}); conflictReason(err) != fixedAmount {
		t.Fatalf("a new date = %v", err)
	}
	for field, bad := range map[string]accounts.TransactionSplit{
		"name":    {GroupID: f.group, BillTypeID: f.electric, Name: ptr("")},
		"comment": {GroupID: f.group, BillTypeID: f.electric, Comment: ptr(strings.Repeat("x", 501))},
	} {
		fresh := f.dinner()
		if _, err := f.svc.SplitTransaction(f.ctx, f.jordan, fresh, bad); validationField(err) != field {
			t.Errorf("%s = %v", field, err)
		}
		if n := f.count(`bill_links where transaction_id = $1`, fresh); n != 0 {
			t.Errorf("%s: a refused split left a link", field)
		}
	}

	// Removing it frees the transaction, and the account's history says so.
	f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, b.ID))
	if n := f.count(`bill_links`); n != 0 {
		t.Fatalf("%d links after the removal", n)
	}
	if a := f.actions(f.everyday); a[len(a)-1] != accounts.ActionUnlink {
		t.Fatalf("account history = %v", a)
	}
	f.splitTx(f.jordan, tx, f.halves("2026-11-12"))
}

// TestDuePayerAndType: the payer and bill type of one due date change on the
// bill, and only there. A linked transaction decides the payer.
func TestDuePayerAndType(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	water := f.billType("Water", money.Portion{Person: f.jordan, BP: 2500}, money.Portion{Person: f.casey, BP: 7500})
	bill := f.addBill(f.jordan, f.shared(phone("2026-10-10"))).ID
	can := func(on string) accounts.DueActions {
		t.Helper()
		_, dues := f.readBill(f.casey, bill)
		i := slices.IndexFunc(dues, func(d accounts.BillDue) bool { return d.ScheduledOn.Equal(day(on)) })
		return dues[i].Can
	}
	if c := can("2026-10-10"); !c.Payer || !c.Percentages {
		t.Fatalf("Casey can %+v", c)
	}
	d, err := f.changeDue(f.casey, bill, "2026-10-10", accounts.DueInput{Split: splits.EntryChange{Payer: &f.casey, BillTypeID: &water}})
	f.check(err)
	if d.Entry.Payer != f.casey || d.Entry.BillTypeID != water || d.Entry.Portions[0].BP != 2500 {
		t.Fatalf("entry = %+v", d.Entry)
	}
	if next := f.entryAt(bill, "2026-11-10"); next.Payer != f.jordan || next.BillTypeID != f.electric {
		t.Fatalf("the next entry = %+v", next)
	}
	for field, in := range map[string]splits.EntryChange{"payerId": {Payer: &f.riley}, "billTypeId": {BillTypeID: ptr[int64](999)}} {
		if _, err := f.changeDue(f.casey, bill, "2026-10-10", accounts.DueInput{Split: in}); validationField(err) != field {
			t.Errorf("%s = %v", field, err)
		}
	}
	if _, err := f.changeDue(f.casey, bill, "2026-12-10", accounts.DueInput{Split: splits.EntryChange{Payer: &f.casey}}); conflictReason(err) != "This due date is not split yet, so its split cannot change." {
		t.Fatalf("one that is not split yet = %v", err)
	}
	f.payDue(bill, "2026-11-10", f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO"))
	if c := can("2026-11-10"); c.Payer || !c.Percentages {
		t.Fatalf("once linked Casey can %+v", c)
	}
	if _, err := f.changeDue(f.casey, bill, "2026-11-10", accounts.DueInput{Split: splits.EntryChange{Payer: &f.casey}}); conflictReason(err) != linkedPayer {
		t.Fatalf("the payer of a linked one = %v", err)
	}

	// The payment of a loan changes in the same way.
	_, loan := f.splitHomeLoan()
	d, err = f.changeDue(f.casey, loan, "2026-12-15", accounts.DueInput{Split: splits.EntryChange{Payer: &f.casey, BillTypeID: &water}})
	f.check(err)
	if d.Entry.Payer != f.casey || d.Entry.BillTypeID != water {
		t.Fatalf("a loan's entry = %+v", d.Entry)
	}
	// So does a promotion's. Once one is paid, its payment names the payer.
	loanBill, _ := f.readBill(f.jordan, loan)
	f.pay(*loanBill.AccountID, "2026-12-15", 185000)
	promo, chair := f.payoffPromo()
	_, dues := f.readBill(f.casey, chair)
	on := dues[0].ScheduledOn.Format(time.DateOnly)
	d, err = f.changeDue(f.casey, chair, on, accounts.DueInput{Split: splits.EntryChange{Payer: &f.casey}})
	f.check(err)
	if d.Entry.Payer != f.casey {
		t.Fatalf("a promotion's entry = %+v", d.Entry)
	}
	f.pay(promo, on, *d.Expected)
	for name, c := range map[string]struct {
		bill int64
		on   string
	}{"loan": {loan, "2026-12-15"}, "promotion": {chair, on}} {
		if _, err := f.changeDue(f.casey, c.bill, c.on, accounts.DueInput{Split: splits.EntryChange{Payer: &f.casey}}); conflictReason(err) != linkedPayer {
			t.Errorf("the payer of a paid %s = %v", name, err)
		}
	}
}

// scheduled returns the scheduled dates of the bill that who sees.
func (f *linkFixture) scheduled(who money.PersonID, bill int64) []string {
	f.t.Helper()
	_, dues := f.readBill(who, bill)
	var out []string
	for _, d := range dues {
		out = append(out, d.ScheduledOn.Format(time.DateOnly))
	}
	return out
}

// TestRemovedDueStaysGone: nothing that makes due dates or entries brings a
// removed one back.
func TestRemovedDueStaysGone(t *testing.T) {
	t.Parallel()
	for name, after := range map[string]func(f *linkFixture, bill int64){
		"the generator": func(f *linkFixture, _ int64) { f.generate() },
		"a new amount": func(f *linkFixture, bill int64) {
			in := phone("2026-10-10")
			in.Expected = 7000
			f.must(f.update(f.jordan, bill, in))
		},
		"another day and back": func(f *linkFixture, bill int64) {
			f.must(f.update(f.jordan, bill, phone("2026-10-12")))
			f.must(f.update(f.jordan, bill, phone("2026-10-10")))
		},
		"another Repeat and back": func(f *linkFixture, bill int64) {
			in := phone("2026-10-10")
			in.Repeat = bills.Yearly
			f.must(f.update(f.jordan, bill, in))
			f.must(f.update(f.jordan, bill, phone("2026-10-10")))
		},
		"a stop": func(f *linkFixture, bill int64) { f.check(f.svc.StopBill(f.ctx, f.jordan, bill)) },
		"a sync": func(f *linkFixture, _ int64) {
			f.tx(f.everyday, "2026-10-10", -6500, "PHONE")
			f.suggestRun(f.jordan)
			if s := f.suggestions(f.jordan); slices.ContainsFunc(s, func(s accounts.Suggestion) bool {
				return s.ScheduledOn != nil && s.ScheduledOn.Equal(day("2026-10-10"))
			}) {
				f.t.Fatalf("suggestions = %+v", s)
			}
		},
		"a new split": func(f *linkFixture, bill int64) {
			f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
			f.split(f.jordan, bill, f.halves("2026-10-10"))
		},
		"the next month": func(f *linkFixture, _ int64) { f.moveTo("2026-12-20") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			bill := f.addBill(f.jordan, f.shared(f.paidFrom(phone("2026-10-10"), f.everyday))).ID
			f.days(f.jordan, 1, 15)
			f.balance(f.everyday, "2026-11-15", 100000)
			if v, _ := f.readBill(f.casey, bill); v.OverdueCount != 2 {
				t.Fatalf("%d overdue", v.OverdueCount)
			}
			f.check(f.svc.RemoveDue(f.ctx, f.casey, bill, day("2026-10-10")))
			gone := func(when string) {
				t.Helper()
				if got := f.scheduled(f.jordan, bill); slices.Contains(got, "2026-10-10") {
					t.Fatalf("%s: the bill has %v", when, got)
				}
				if n := f.count(`split_entries where deleted_at is null and bill_date between '2026-10-01' and '2026-10-31'`); n != 0 {
					t.Fatalf("%s: %d entries in October", when, n)
				}
				for _, a := range f.attention(f.jordan) {
					if a.On != nil && a.On.Equal(day("2026-10-10")) {
						t.Fatalf("%s: an alert %+v", when, a)
					}
				}
				for _, it := range f.panelDay(f.financeDay(f.jordan, ""), f.jordan).ToPay {
					if it.On.Equal(day("2026-10-10")) {
						t.Fatalf("%s: the finance day has %+v", when, it)
					}
				}
			}
			gone("at once")
			if v, _ := f.readBill(f.casey, bill); v.OverdueCount != 1 {
				t.Fatalf("%d overdue after the removal", v.OverdueCount)
			}
			after(f, bill)
			gone("after")
			if err := f.svc.RemoveDue(f.ctx, f.casey, bill, day("2026-10-10")); !isNotFound(err) {
				t.Fatalf("removed twice = %v", err)
			}
		})
	}
}

// TestRemovedComingDueStaysGone: a removed date of this month or the next one does
// not come back when the bill changes, on a private and on a split bill. The new day
// is checked before it changes back.
func TestRemovedComingDueStaysGone(t *testing.T) {
	t.Parallel()
	for _, shared := range []bool{false, true} {
		for name, c := range map[string]struct {
			gone  string
			after func(f *linkFixture, bill int64)
			want  []string // by January 25
		}{
			"this month": {"2026-11-20", nil, []string{"2026-10-20", "2026-12-20", "2027-01-20"}},
			"next month": {"2026-12-20", nil, []string{"2026-10-20", "2026-11-20", "2027-01-20"}},
			"then a new amount": {"2026-11-20", func(f *linkFixture, bill int64) {
				in := phone("2026-10-20")
				in.Expected = 7000
				f.must(f.update(f.jordan, bill, in))
			}, []string{"2026-10-20", "2026-12-20", "2027-01-20"}},
			"then another day": {"2026-11-20", func(f *linkFixture, bill int64) {
				f.must(f.update(f.jordan, bill, phone("2026-10-22")))
			}, []string{"2026-10-20", "2026-12-22", "2027-01-22"}},
			"next month, then another day": {"2026-12-20", func(f *linkFixture, bill int64) {
				f.must(f.update(f.jordan, bill, phone("2026-10-22")))
			}, []string{"2026-10-20", "2026-11-22", "2027-01-22"}},
			"then another day and back": {"2026-11-20", func(f *linkFixture, bill int64) {
				f.must(f.update(f.jordan, bill, phone("2026-10-22")))
				f.must(f.update(f.jordan, bill, phone("2026-10-20")))
			}, []string{"2026-10-20", "2026-12-20", "2027-01-20"}},
			// The one already to come keeps its date.
			"then every year": {"2026-11-20", func(f *linkFixture, bill int64) {
				in := phone("2026-10-20")
				in.Repeat = bills.Yearly
				f.must(f.update(f.jordan, bill, in))
			}, []string{"2026-10-20", "2026-12-20"}},
			"then a stop": {"2026-11-20", func(f *linkFixture, bill int64) {
				f.check(f.svc.StopBill(f.ctx, f.jordan, bill))
			}, []string{"2026-10-20"}},
		} {
			t.Run(fmt.Sprintf("%s, split %v", name, shared), func(t *testing.T) {
				f := newLinkFixture(t)
				in := f.paidFrom(phone("2026-10-20"), f.everyday)
				if shared {
					in = f.shared(in)
				}
				bill := f.addBill(f.jordan, in).ID
				f.days(f.jordan, 1, 15)
				f.balance(f.everyday, "2026-11-15", 100000)
				f.check(f.svc.RemoveDue(f.ctx, f.jordan, bill, day(c.gone)))
				if c.after != nil {
					c.after(f, bill)
				}
				check := func(when string) {
					t.Helper()
					got := f.scheduled(f.jordan, bill)
					if slices.Contains(got, c.gone) {
						t.Fatalf("%s the bill has %v", when, got)
					}
					for _, it := range aheadOf(f.panelDay(f.financeDay(f.jordan, ""), f.jordan), bill) {
						if it.On.Equal(day(c.gone)) {
							t.Fatalf("%s the look-ahead has %+v", when, it)
						}
					}
				}
				check("at once")
				f.moveTo("2027-01-25")
				check("in January")
				got := slices.DeleteFunc(f.scheduled(f.jordan, bill), func(on string) bool { return on > "2027-01-31" })
				if !slices.Equal(got, c.want) {
					t.Fatalf("by January 25 the bill has %v, want %v", got, c.want)
				}
			})
		}
	}
}

// TestRemovedDueTakesNoCharge: a charge that comes on the day of a removed due date
// of a private bill does not link to it, nor to another one.
func TestRemovedDueTakesNoCharge(t *testing.T) {
	t.Parallel()
	for _, removed := range []bool{false, true} {
		f := newLinkFixture(t)
		bill := f.addBill(f.jordan, f.paidFrom(phone("2026-11-10"), f.everyday)).ID
		if removed {
			f.check(f.svc.RemoveDue(f.ctx, f.jordan, bill, day("2026-11-10")))
		}
		f.tx(f.everyday, "2026-11-10", -6500, "PHONE")
		f.suggestRun(f.jordan)
		if n := len(f.linkedTo(bill)); (n == 0) != removed {
			t.Errorf("removed %v: %d links", removed, n)
		}
	}
}

// TestRemoveDueRefusals has a case for each due date that cannot be removed. The
// page offers what the operation does.
func TestRemoveDueRefusals(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		bill   func(f *linkFixture) int64
		reason string
	}{
		"private":         {bill: func(f *linkFixture) int64 { return f.addBill(f.jordan, phone("2026-11-10")).ID }},
		"one to come":     {bill: func(f *linkFixture) int64 { return f.addBill(f.jordan, f.shared(phone("2026-11-20"))).ID }},
		"does not repeat": {func(f *linkFixture) int64 { return f.addBill(f.jordan, plumber("2026-11-10")).ID }, onlyDue},
		"actual amount": {func(f *linkFixture) int64 {
			in := f.shared(phone("2026-11-10"))
			in.Actual = cents(6500)
			return f.addBill(f.jordan, in).ID
		}, paidDue},
		"paid another way": {func(f *linkFixture) int64 {
			id := f.addBill(f.jordan, phone("2026-11-10")).ID
			f.must(f.changeDue(f.jordan, id, "2026-11-10", accounts.DueInput{Closed: ptr(true)}))
			return id
		}, paidDue},
		"linked": {func(f *linkFixture) int64 {
			id := f.addBill(f.jordan, phone("2026-11-10")).ID
			f.payDue(id, "2026-11-10", f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO"))
			return id
		}, paidDue},
		"settled month": {func(f *linkFixture) int64 {
			id := f.addBill(f.jordan, f.shared(phone("2026-11-10"))).ID
			f.settle("2026-11-01")
			return id
		}, monthSettled},
		"a loan's payment": {func(f *linkFixture) int64 { _, id := f.splitHomeLoan(); return id }, splits.ReasonAccountBill},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			id := c.bill(f)
			_, dues := f.readBill(f.jordan, id)
			if dues[0].Can.Remove != (c.reason == "") {
				t.Errorf("the page offers it: %v", dues[0].Can.Remove)
			}
			before := len(f.billHistory(f.jordan, id))
			err := f.svc.RemoveDue(f.ctx, f.jordan, id, dues[0].ScheduledOn)
			if conflictReason(err) != c.reason || (err == nil) != (c.reason == "") {
				t.Fatalf("remove = %v, want %q", err, c.reason)
			}
			h := f.billHistory(f.jordan, id)
			if c.reason != "" {
				if len(h) != before {
					t.Fatal("a refusal is in the history")
				}
				return
			}
			if h[0].Action != splits.KindSharedDueRemoved || h[0].Before == nil || h[0].After != nil {
				t.Fatalf("history = %+v", h[0])
			}
		})
	}
}

// TestRemoveDueRights: whoever can change the bill removes a due date, and the
// group's history has it when the group splits it.
func TestRemoveDueRights(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	private := f.addBill(f.jordan, f.paidFrom(phone("2026-11-10"), f.everyday)).ID
	shared := f.addBill(f.jordan, f.shared(phone("2026-11-10"))).ID
	if err := f.svc.RemoveDue(f.ctx, f.casey, private, day("2026-11-10")); !isNotFound(err) {
		t.Fatalf("a private bill = %v", err)
	}
	if err := f.svc.RemoveDue(f.ctx, f.riley, shared, day("2026-11-10")); !isNotFound(err) {
		t.Fatalf("an outsider = %v", err)
	}
	f.share(f.everyday, f.casey, accounts.RightsView)
	if err := f.svc.RemoveDue(f.ctx, f.casey, private, day("2026-11-10")); !errors.Is(err, accounts.ErrBillForbidden) {
		t.Fatalf("view rights = %v", err)
	}
	f.check(f.svc.RemoveDue(f.ctx, f.jordan, private, day("2026-11-10")))
	if got := f.groupKinds(); slices.Contains(got, splits.KindSharedDueRemoved) {
		t.Fatalf("the group's history has %v of a private bill", got)
	}
	f.check(f.svc.RemoveDue(f.ctx, f.casey, shared, day("2026-12-10")))
	if got := f.groupKinds(); got[0] != splits.KindSharedDueRemoved {
		t.Fatalf("the group's history has %v", got)
	}
	// One with an entry is in it as that entry.
	f.check(f.svc.RemoveDue(f.ctx, f.casey, shared, day("2026-11-10")))
	if got := f.groupKinds(); got[0] != splits.KindBillDeleted {
		t.Fatalf("the group's history has %v", got)
	}
	// Its day is not free for the bill's one date.
	once := phone("2026-11-10")
	once.Repeat = bills.Never
	if _, err := f.update(f.jordan, private, once); conflictReason(err) != dayRemoved {
		t.Fatalf("a bill due once on the day of the removed one = %v", err)
	}
}

// TestStopBeforeTheSplitStarts: a stop by a member of a split that starts later
// ends what the group shares and leaves the dates before that to the owner.
func TestStopBeforeTheSplitStarts(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, phone("2026-10-20")).ID
	f.split(f.jordan, bill, f.halves("2027-01-20"))
	f.check(f.svc.StopBill(f.ctx, f.casey, bill))
	f.moveTo("2027-03-01")
	want := []string{"2026-10-20", "2026-11-20", "2026-12-20"}
	if got := f.scheduled(f.jordan, bill); !slices.Equal(got, want) {
		t.Fatalf("Jordan has %v, want %v", got, want)
	}
	if n := f.count(`split_entries`); n != 0 {
		t.Fatalf("%d entries", n)
	}
}

// TestStopMakesMissedEntries: a missed date that the stop stores gets its entry,
// also when the percentages fit the members only later.
func TestStopMakesMissedEntries(t *testing.T) {
	t.Parallel()
	for name, gone := range map[string]bool{"percentages that fit": false, "percentages that do not fit": true} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			bill := f.addBill(f.jordan, f.shared(phone("2026-11-10"))).ID
			if gone {
				f.leave(f.casey)
			}
			f.today("2027-01-05")
			f.check(f.svc.StopBill(f.ctx, f.jordan, bill))
			if gone {
				f.must(f.sp.AddMember(f.ctx, f.jordan, f.group, f.casey))
			}
			f.moveTo("2027-02-20")
			f.wantDues(f.jordan, bill, "2026-11-10 6500 overdue entry 2026-11-10 2026-11 6500", "2026-12-10 6500 overdue entry 2026-12-10 2026-12 6500")
		})
	}
}

// TestGroupHistoryNamesOnlyBillsOneCanOpen: the changes of a bill that a group
// split keep its ID for its owner, and lose it for a member once the split has
// ended.
func TestGroupHistoryNamesOnlyBillsOneCanOpen(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	rows := func(who money.PersonID) (named, unnamed int) {
		t.Helper()
		page, err := f.svc.GroupHistory(f.ctx, who, f.group, 0, 100)
		f.check(err)
		for i, e := range page.Entries {
			key := map[string]string{"bill.added": "id", "bill.changed": "id", "bill.due": "billId", "recurring.created": "id"}[e.Kind]
			if key == "" {
				continue
			}
			var v map[string]any
			f.check(json.Unmarshal(e.After, &v))
			_, has := v[key]
			if has != (page.Opens[i].BillID != nil) {
				t.Errorf("%s: %s in the record is %v, opens %+v", e.Kind, key, has, page.Opens[i])
			}
			if has {
				named++
			} else {
				unnamed++
			}
		}
		return named, unnamed
	}
	bill := f.addBill(f.jordan, f.shared(phone("2026-10-10"))).ID
	f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{Actual: cents(6500)}))
	f.exec(`insert into history (group_id, actor_id, kind, after) values ($1, $2, 'recurring.created', jsonb_build_object('id', $3::bigint, 'payee', 'Phone'))`,
		f.group, int64(f.jordan), bill)
	if named, unnamed := rows(f.casey); named < 2 || unnamed != 0 {
		t.Errorf("while it is split, Casey reads %d changes with the bill and %d without", named, unnamed)
	}
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	if named, unnamed := rows(f.casey); named != 0 || unnamed < 2 {
		t.Errorf("after the split, Casey reads %d changes with the bill and %d without", named, unnamed)
	}
	if named, unnamed := rows(f.jordan); named < 2 || unnamed != 0 {
		t.Errorf("after the split, Jordan reads %d changes with the bill and %d without", named, unnamed)
	}
}

// TestEntryDateIsNamedDate: a refused day names the field of an entry, not the one of a
// due date.
func TestEntryDateIsNamedDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	_, entry := f.endedPhone()
	if _, err := f.changeEntry(f.casey, entry, accounts.EntryUpdate{On: ptr(day("2036-01-01"))}); validationField(err) != "date" {
		t.Errorf("a far day = %v", err)
	}
}
