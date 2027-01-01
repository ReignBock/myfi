package accounts_test

import (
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
	otherCurrency = "This payment is in another currency than the bill, so it cannot change the bill's amount."
	changeOnDue   = "This bill's due date is in another currency than the bill. Change it on the due date instead."
	paidOnDue     = "This bill's due date is already paid. Change its split on the due date instead."
	stopInstead   = "This bill has a payment, so it cannot be deleted. Stop it instead."
)

// TestNoAmountOfferInAnotherCurrency: a payment never becomes the amount of a bill in
// another currency: a bill that is in euros since, or a payment whose bank corrected its
// account.
func TestNoAmountOfferInAnotherCurrency(t *testing.T) {
	t.Parallel()
	const on = "2026-10-10"
	corrected := func(f *linkFixture, in accounts.BillInput) (int64, int64) {
		bill, card := f.addBill(f.jordan, in).ID, f.syncedAccount(f.jordan, accounts.KindCard, "Card")
		tx := f.tx(card, on, -9500, "PHONE CO")
		f.linkDue(f.jordan, tx, bill, on)
		f.exec(`update accounts set currency = 'EUR' where id = $1`, card)
		return bill, tx
	}
	for name, pay := range map[string]func(f *linkFixture) (bill, tx int64){
		"corrected, no account":      func(f *linkFixture) (int64, int64) { return corrected(f, phone(on)) },
		"corrected, another account": func(f *linkFixture) (int64, int64) { return corrected(f, f.paidFrom(phone(on), f.everyday)) },
		"after a split": func(f *linkFixture) (int64, int64) {
			bill, entry := f.endedPhone()
			tx := f.tx(f.everyday, on, -9500, "PHONE CO")
			f.linkDue(f.jordan, tx, bill, on)
			f.must(f.update(f.jordan, bill, f.paidFrom(phone(on), f.inEuros())))
			f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, entry))
			return bill, tx
		},
		"never split": func(f *linkFixture) (int64, int64) {
			bill := f.addBill(f.jordan, phone(on)).ID
			tx := f.tx(f.everyday, on, -9500, "PHONE CO")
			f.linkDue(f.jordan, tx, bill, on)
			f.must(f.update(f.jordan, bill, f.paidFrom(phone(on), f.inEuros())))
			return bill, tx
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			bill, tx := pay(f)
			acct, was := f.scalar(`select account_id from transactions where id = $1`, tx), "EUR"
			if strings.HasPrefix(name, "corrected") {
				was = "USD"
			}
			if m := f.matchOf(f.jordan, acct, tx); m == nil || m.State != accounts.MatchDifferent || m.AmountOffer {
				t.Errorf("before Got it: %+v", m)
			}
			f.check(f.svc.AnswerDifference(f.ctx, f.jordan, tx, accounts.MatchUpdate{Acknowledge: true}))
			if m := f.matchOf(f.jordan, acct, tx); m == nil || m.State != accounts.MatchDone || m.AmountOffer {
				t.Errorf("after Got it: %+v", m)
			}
			for _, answer := range []string{accounts.AmountChange, accounts.AmountKeep} {
				if err := f.svc.AnswerDifference(f.ctx, f.jordan, tx, accounts.MatchUpdate{Amount: &answer}); conflictReason(err) != otherCurrency {
					t.Errorf("%s = %v", answer, err)
				}
			}
			if v, _ := f.readBill(f.jordan, bill); v.Currency != was || *v.Expected != 6500 {
				t.Errorf("the bill expects %d %s", *v.Expected, v.Currency)
			}
		})
	}
}

// inEurosSince is in, split with House, with an amount typed on its first due date
// before the split ended and the bill got an account in euros.
func (f *linkFixture) inEurosSince(in accounts.BillInput) int64 {
	f.t.Helper()
	on := in.FirstOn.Format(time.DateOnly)
	bill := f.addBill(f.jordan, f.shared(in)).ID
	f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Actual: cents(7000)}))
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	f.must(f.update(f.jordan, bill, f.paidFrom(in, f.inEuros())))
	return bill
}

// TestOneTimeBillKeepsItsCurrency: the dollars expected on the group's entry of a bill
// due once never become the bill's euros.
func TestOneTimeBillKeepsItsCurrency(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.inEurosSince(plumber("2026-11-10"))
	want := func(due money.Cents) {
		t.Helper()
		v, dues := f.readBill(f.jordan, bill)
		if v.Currency != "EUR" || *v.Expected != 20000 || dues[0].Currency != "USD" || *dues[0].Expected != due {
			t.Errorf("the bill expects %d %s, its due date %d %s", *v.Expected, v.Currency, *dues[0].Expected, dues[0].Currency)
		}
	}
	f.must(f.changeDue(f.jordan, bill, "2026-11-10", accounts.DueInput{Expected: cents(7000)}))
	want(7000)
	f.must(f.changeEntry(f.casey, f.entryAt(bill, "2026-11-10").ID, accounts.EntryUpdate{Actual: cents(7200)}))
	want(7000)
}

// TestBillAmountLeavesDollarsAlone: nor do the bill's new euros become the dollars
// that an unpaid entry of an ended split expects.
func TestBillAmountLeavesDollarsAlone(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.inEurosSince(phone("2026-11-20"))
	f.must(f.changeDue(f.jordan, bill, "2026-11-20", accounts.DueInput{ClearActual: ptr(true)}))
	in := f.paidFrom(phone("2026-11-20"), f.scalar(`select paid_from_account_id from bills`))
	in.Expected = 6000
	f.must(f.update(f.jordan, bill, in))
	if e := f.entryAt(bill, "2026-11-20"); *e.Expected != 6500 {
		t.Errorf("the entry expects %d", *e.Expected)
	}
	f.moveTo("2026-12-05")
	f.wantDues(f.jordan, bill, "2026-11-20 6500 overdue entry 2026-11-20 2026-11 6500", "2026-12-20 6000 notPaid")

	f = newLinkFixture(t)
	bill = f.inEurosSince(plumber("2026-11-20"))
	f.must(f.changeDue(f.jordan, bill, "2026-11-20", accounts.DueInput{ClearActual: ptr(true)}))
	in = f.paidFrom(plumber("2026-11-20"), f.scalar(`select paid_from_account_id from bills`))
	in.Expected = 18000
	if _, err := f.update(f.jordan, bill, in); conflictReason(err) != changeOnDue {
		t.Errorf("a new amount for a bill due once = %v", err)
	}
	in.Expected, in.Name = 20000, "Plumbing"
	f.must(f.update(f.jordan, bill, in))
}

// TestMoveLeavesAPrivateMonthOut: a bill that becomes the payment of a loan takes no
// month into its group that the group did not share.
func TestMoveLeavesAPrivateMonthOut(t *testing.T) {
	t.Parallel()
	for _, on := range []string{"2026-11-10", "2026-11-20"} { // overdue, and still to come
		for _, removed := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s removed %v", on, removed), func(t *testing.T) {
				f := newLinkFixture(t)
				first := day(on).AddDate(0, -1, 0)
				bill := f.addBill(f.jordan, accounts.BillInput{Name: "Home payment", Expected: 180000, FirstOn: first, Repeat: bills.Monthly}).ID
				f.split(f.jordan, bill, f.halves(on))
				f.must(f.changeDue(f.casey, bill, on, accounts.DueInput{Actual: cents(180000)}))
				entry := f.entryAt(bill, on).ID
				f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
				f.split(f.jordan, bill, f.cabin(first.Format(time.DateOnly), f.jordan, f.riley))
				f.must(f.changeEntry(f.casey, entry, accounts.EntryUpdate{ClearActual: true}))
				if removed {
					f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, entry))
				}
				if _, ok := f.dueSeen(f.riley, bill, on); ok {
					t.Fatal("Riley sees November")
				}
				loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000, "2026-10-10": 185000})
				v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
				f.check(err)
				f.moveTo("2026-12-05")
				f.generate()
				f.wantEntries(v.ID, "2026-10-15 185000/185000 Jordan", "2026-12-15 185000/- Jordan")
			})
		}
	}
}

// TestMemberMovesNoHiddenMonth: a member who makes a bill the payment of their loan leaves
// the month that only its owner sees.
func TestMemberMovesNoHiddenMonth(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, accounts.BillInput{Name: "Home payment", Expected: 180000, FirstOn: day("2026-10-20"), Repeat: bills.Monthly}).ID
	f.split(f.jordan, bill, f.halves("2026-11-20"))
	f.must(f.changeDue(f.casey, bill, "2026-11-20", accounts.DueInput{Actual: cents(180000)}))
	entry := f.entryAt(bill, "2026-11-20").ID
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	f.split(f.jordan, bill, f.cabin("2026-10-20", f.jordan, f.riley))
	f.must(f.changeEntry(f.casey, entry, accounts.EntryUpdate{ClearActual: true}))
	f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, entry))
	loan := f.oldLoan(nil)
	f.exec(`update accounts set owner_id = $2 where id = $1`, loan, int64(f.riley))
	f.exec(`update bills set owner_id = $2 where account_id = $1`, loan, int64(f.riley))
	f.share(loan, f.jordan, accounts.RightsView)
	f.must(f.svc.MoveBillToAccount(f.ctx, f.riley, bill, loan))
	if _, ok := f.dueSeen(f.jordan, bill, "2026-11-20"); !ok {
		t.Error("the owner's month is gone")
	}
	// So it is not owed on the loan too.
	f.wantDue(f.jordan, loan, "2026-09-15 0/185000 overdue", "2026-10-15 0/185000 overdue", "2026-11-15 0/185000 handled", "2026-12-15 0/185000")
}

// TestClearedDueIsInTheBillsCurrency: the history of a clear has the currency that the
// due date has from then on.
func TestClearedDueIsInTheBillsCurrency(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, entry := f.endedPhone()
	f.must(f.update(f.jordan, bill, f.paidFrom(phone("2026-10-10"), f.inEuros())))
	f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, entry))
	f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{ClearActual: ptr(true)}))
	h := f.billHistory(f.jordan, bill)
	if was, is := rec(t, h[0].Before, "currency"), rec(t, h[0].After, "currency"); was != "USD" || is != "EUR" {
		t.Errorf("the clear goes from %v to %v", was, is)
	}
}

// TestClearedEurosAreShared: a due date that was paid in euros is the group's as soon
// as nothing in euros pays it.
func TestClearedEurosAreShared(t *testing.T) {
	t.Parallel()
	const on = "2026-10-10"
	type undo func(f *linkFixture)
	for name, pay := range map[string]func(f *linkFixture, bill, euros int64) undo{
		"typed": func(f *linkFixture, bill, _ int64) undo {
			f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Actual: cents(6400)}))
			return func(f *linkFixture) {
				f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{ClearActual: ptr(true)}))
			}
		},
		"linked": func(f *linkFixture, bill, euros int64) undo {
			tx := f.tx(euros, on, -6400, "PHONE CO")
			f.linkDue(f.jordan, tx, bill, on)
			return func(f *linkFixture) { f.check(f.svc.Unlink(f.ctx, f.jordan, tx)) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			euros := f.inEuros()
			bill := f.addBill(f.jordan, f.paidFrom(phone("2026-09-10"), euros)).ID
			back := pay(f, bill, euros)
			f.must(f.update(f.jordan, bill, f.paidFrom(phone("2026-09-10"), f.everyday)))
			f.split(f.jordan, bill, f.halves("2026-09-10"))
			if f.entryAt(bill, on) != nil {
				t.Fatal("the group shares euros")
			}
			back(f)
			if e := f.entryAt(bill, on); e == nil || e.Actual != nil {
				t.Errorf("October's entry = %+v", e)
			}
		})
	}
}

// TestCorrectedEurosAreShared: a due date that was paid in euros is the group's as soon
// as the bank says that the payment took no money.
func TestCorrectedEurosAreShared(t *testing.T) {
	t.Parallel()
	const first, on = "2026-10-14", "2026-11-14"
	f := newCorrectionFixture(t)
	f.check(f.svc.Unlink(f.ctx, f.jordan, f.charge))
	f.exec(`update accounts set currency = 'EUR' where id = $1`, f.acct)
	bill := f.addBill(f.jordan, f.paidFrom(phone(first), f.acct)).ID
	f.linkDue(f.jordan, f.charge, bill, on)
	dollars := f.manualOf(f.jordan, accounts.KindChecking, "Dollars", 100000, "2026-11-01")
	f.must(f.update(f.jordan, bill, f.paidFrom(phone(first), dollars)))
	f.split(f.jordan, bill, f.halves(first))
	if f.entryAt(bill, on) != nil {
		t.Fatal("the group shares euros")
	}
	f.correct(0)
	if n := f.count(`bill_links`); n != 0 {
		t.Fatalf("%d links", n)
	}
	if e := f.entryAt(bill, on); e == nil || e.Actual != nil {
		t.Errorf("November's entry = %+v", e)
	}
}

// TestDeleteAfterThePayingAccountIsGone: nothing can be unlinked then, so the reason
// does not ask for it.
func TestDeleteAfterThePayingAccountIsGone(t *testing.T) {
	t.Parallel()
	const on = "2026-11-10"
	for _, shared := range []bool{false, true} {
		f := newLinkFixture(t)
		in := plumber(on)
		if shared {
			in = f.shared(in)
		}
		bill := f.addBill(f.jordan, in).ID
		f.linkDue(f.jordan, f.tx(f.everyday, on, -9000, "PLUMBER"), bill, on)
		f.check(f.svc.RemoveAccount(f.ctx, f.jordan, f.everyday))
		if err := f.svc.DeleteBill(f.ctx, f.jordan, bill); conflictReason(err) != stopInstead {
			t.Errorf("shared %v: delete = %v", shared, err)
		}
	}
}

// TestOneTimeEntryFollowsItsSplit: a bill due once has one due date, so a new payer or
// type of its split is that of its entry too.
func TestOneTimeEntryFollowsItsSplit(t *testing.T) {
	t.Parallel()
	const on = "2026-11-10"
	change := func(f *linkFixture, water int64) splits.SplitInput {
		return splits.SplitInput{GroupID: f.group, BillTypeID: water, Payer: f.casey}
	}
	setup := func(t *testing.T) (f *linkFixture, bill, water int64) {
		f = newLinkFixture(t)
		water = f.billType("Water", money.Portion{Person: f.jordan, BP: 2500}, money.Portion{Person: f.casey, BP: 7500})
		return f, f.addBill(f.jordan, f.shared(plumber(on))).ID, water
	}
	f, bill, water := setup(t)
	v := f.split(f.jordan, bill, change(f, water))
	e := f.entryAt(bill, on)
	if e.Payer != f.casey || e.BillTypeID != water || !slices.Equal(e.Portions, v.Split.Portions) || e.Portions[0].BP != 2500 {
		t.Errorf("the entry = %+v, the split %+v", e, v.Split)
	}
	if v.Split.Payer != f.casey || v.Split.BillTypeID != water {
		t.Errorf("the split = %+v", v.Split)
	}

	for name, c := range map[string]struct {
		pay  func(f *linkFixture, bill int64)
		want string
	}{
		"typed": {func(f *linkFixture, bill int64) {
			f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Actual: cents(9000)}))
		}, paidOnDue},
		"Paid another way": {func(f *linkFixture, bill int64) {
			f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Closed: ptr(true)}))
		}, paidOnDue},
		"linked": {func(f *linkFixture, bill int64) {
			f.linkDue(f.jordan, f.tx(f.everyday, on, -9000, "PLUMBER"), bill, on)
		}, "The account that pays this bill decides who paid."},
		"settled": {func(f *linkFixture, _ int64) { f.settle("2026-11-01") }, "This bill's month is settled. Reopen the month to change it."},
	} {
		t.Run(name, func(t *testing.T) {
			f, bill, water := setup(t)
			c.pay(f, bill)
			before := *f.entryAt(bill, on)
			if _, err := f.svc.SplitBill(f.ctx, f.jordan, bill, change(f, water)); conflictReason(err) != c.want {
				t.Errorf("a new payer and type = %v, want %q", err, c.want)
			}
			v, _ := f.readBill(f.jordan, bill)
			if e := f.entryAt(bill, on); v.Split.Payer != f.jordan || e.Payer != f.jordan || e.Revision != before.Revision {
				t.Errorf("payer %d on the split, %d on the entry", v.Split.Payer, e.Payer)
			}
			// The same split again changes nothing.
			if _, err := f.svc.SplitBill(f.ctx, f.jordan, bill, splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan}); err != nil {
				t.Errorf("the same split = %v", err)
			}
		})
	}

	// A bill that repeats keeps the entries it has.
	f, _, water = setup(t)
	monthly := f.addBill(f.jordan, f.shared(phone(on))).ID
	f.split(f.jordan, monthly, change(f, water))
	if e := f.entryAt(monthly, on); e.Payer != f.jordan || e.BillTypeID != f.electric {
		t.Errorf("the entry of a monthly bill = %+v", e)
	}
}

// TestDueCurrencies: a bill names the currency of every due date that a transaction
// can still pay.
func TestDueCurrencies(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.shared(phone("2026-09-10"))).ID
	for _, on := range []string{"2026-09-10", "2026-10-10"} {
		f.must(f.changeDue(f.jordan, bill, on, accounts.DueInput{Actual: cents(6500)}))
	}
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	want := func(who money.PersonID, currencies ...string) {
		t.Helper()
		v, _ := f.readBill(who, bill)
		if !slices.Equal(v.DueCurrencies, currencies) {
			t.Errorf("due dates in %v, want %v", v.DueCurrencies, currencies)
		}
		list, err := f.svc.ListBills(f.ctx, who)
		f.check(err)
		if len(list) != 1 || !slices.Equal(list[0].DueCurrencies, currencies) {
			t.Errorf("listed with %v, want %v", list[0].DueCurrencies, currencies)
		}
	}
	want(f.jordan, "USD")
	f.must(f.update(f.jordan, bill, f.paidFrom(phone("2026-09-10"), f.inEuros())))
	f.must(f.changeDue(f.jordan, bill, "2026-09-10", accounts.DueInput{ClearActual: ptr(true)}))
	f.must(f.changeDue(f.jordan, bill, "2026-11-10", accounts.DueInput{Actual: cents(6400)}))
	want(f.jordan, "EUR", "USD")
	// The group's months are settled, so no transaction pays them any more.
	f.settle("2026-09-01")
	f.settle("2026-10-01")
	want(f.jordan, "EUR")
}

// archiveRefusal is what archiving a type says while a bill's split uses it.
const archiveRefusal = "A split bill uses this type. Change or end its split first."

// TestArchiveTypeOfAStoppedBill: what the refusal says to do works on a stopped bill
// too.
func TestArchiveTypeOfAStoppedBill(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.shared(phone("2026-12-10"))).ID
	f.leave(f.casey)
	f.today("2027-01-05")
	f.check(f.svc.StopBill(f.ctx, f.jordan, bill))
	var refused *splits.ConflictError
	if err := f.sp.ArchiveBillType(f.ctx, f.jordan, f.group, f.electric); !errors.As(err, &refused) || refused.Reason != archiveRefusal {
		t.Fatalf("archive = %v", err)
	}
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	f.check(f.sp.ArchiveBillType(f.ctx, f.jordan, f.group, f.electric))
}
