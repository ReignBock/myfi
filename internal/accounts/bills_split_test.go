package accounts_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

const (
	payerOutside = "The account's owner must be a member of the group to pay this bill."
	oneOwner     = "All of a bill's transactions must come from one person's accounts."
	paysABill    = "This transaction pays a bill. Split the bill instead."
	notSplit     = "This transaction is not split."
)

// utilities is a $138.40 monthly bill due from first.
func utilities(first string) accounts.BillInput {
	return accounts.BillInput{Name: "City Utilities", Expected: 13840, FirstOn: day(first), Repeat: bills.Monthly}
}

// halves splits with House from from on as Electric, 50/50, paid by Jordan.
func (f *linkFixture) halves(from string) splits.SplitInput {
	return splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan, FromOn: day(from),
		Portions: []money.Portion{{Person: f.jordan, BP: 5000}, {Person: f.casey, BP: 5000}}}
}

// cabin makes a second group of the people given, first of them first, and
// returns a split with it from from on, paid by the first.
func (f *linkFixture) cabin(from string, people ...money.PersonID) splits.SplitInput {
	f.t.Helper()
	g, err := f.sp.CreateGroup(f.ctx, people[0], "Cabin")
	f.check(err)
	for _, p := range people[1:] {
		_, err := f.sp.AddMember(f.ctx, people[0], g.ID, p)
		f.check(err)
	}
	portions := []money.Portion{{Person: people[0], BP: 10000}}
	for _, p := range people[1:] {
		portions = append(portions, money.Portion{Person: p})
	}
	bt, err := f.sp.CreateBillType(f.ctx, people[0], g.ID, "Repairs", portions)
	f.check(err)
	return splits.SplitInput{GroupID: g.ID, BillTypeID: bt.ID, Payer: people[0], FromOn: day(from)}
}

func (f *linkFixture) split(who money.PersonID, id int64, in splits.SplitInput) accounts.BillView {
	f.t.Helper()
	v, err := f.svc.SplitBill(f.ctx, who, id, in)
	f.check(err)
	return v
}

// payDue links a transaction to a due date of a bill, as a payment of a bill
// that no group splits.
func (f *linkFixture) payDue(billID int64, on string, tx int64) {
	f.t.Helper()
	f.exec(`insert into bill_links (bill_due_id, transaction_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, payer_id)
		select d.id, t.id, a.owner_id, t.posted_on, t.amount_cents, t.description, a.name, a.owner_id
		from bill_dues d, transactions t join accounts a on a.id = t.account_id
		where d.bill_id = $1 and d.scheduled_on = $2 and t.id = $3`, billID, day(on), tx)
}

// entryAt returns the entry of a due date as Jordan reads it, nil for none.
func (f *linkFixture) entryAt(id int64, on string) *splits.Entry {
	f.t.Helper()
	_, dues := f.readBill(f.jordan, id)
	for _, d := range dues {
		if d.ScheduledOn.Equal(day(on)) {
			return d.Entry
		}
	}
	f.t.Fatalf("no due date on %s", on)
	return nil
}

func (f *linkFixture) month(y int, m time.Month) splits.MonthView {
	f.t.Helper()
	v, err := f.sp.GetMonth(f.ctx, f.jordan, f.group, months.Month{Year: y, Month: m})
	f.check(err)
	return v
}

func TestSplitBill(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, utilities("2026-11-21"))
	f.moveTo("2026-12-05")
	v := f.split(f.jordan, b.ID, f.halves("2026-12-01"))
	if v.Split == nil || v.GroupName != "House" || !v.Split.FromOn.Equal(day("2026-12-21")) || v.Rights != (accounts.BillRights{See: true, Edit: true, EditSplit: true, End: true}) {
		t.Fatalf("bill = %+v, split %+v", v, v.Split)
	}
	if v.Name != "City Utilities" || *v.Expected != 13840 || v.Schedule != b.Schedule {
		t.Fatalf("the split changed the bill: %+v", v.Bill)
	}
	f.wantDues(f.jordan, b.ID, "2026-11-21 13840 overdue", "2026-12-21 13840 notPaid entry 2026-12-21 2026-12 13840")
	f.wantDues(f.casey, b.ID, "2026-12-21 13840 notPaid entry 2026-12-21 2026-12 13840")
	if n := f.count(`split_entries`); n != 1 {
		t.Fatalf("%d entries, want 1", n)
	}
	_, err := f.changeDue(f.casey, b.ID, "2026-12-21", accounts.DueInput{Actual: cents(13840)})
	f.check(err)
	if got := f.month(2026, time.December).Transfers; len(got) != 1 || got[0] != (money.Transfer{From: f.casey, To: f.jordan, Amount: 6920}) {
		t.Fatalf("transfers = %+v, want $69.20 from Casey", got)
	}
}

// TestSplitBillChange: a change is for the entries still to be made.
func TestSplitBillChange(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, utilities("2026-11-21"))
	f.split(f.jordan, b.ID, f.halves("2026-11-21"))
	in := f.halves("2026-11-21")
	in.Payer, in.Portions, in.FromOn = f.casey, nil, time.Time{}
	v := f.split(f.casey, b.ID, in)
	if v.Split.Payer != f.casey || v.Split.Portions[0].BP != 6000 || !v.Split.FromOn.Equal(day("2026-11-21")) {
		t.Fatalf("split = %+v", v.Split)
	}
	f.moveTo("2026-12-05")
	nov, dec := f.entryAt(b.ID, "2026-11-21"), f.entryAt(b.ID, "2026-12-21")
	if nov.Payer != f.jordan || nov.Portions[0].BP != 5000 || dec.Payer != f.casey || dec.Portions[0].BP != 6000 {
		t.Fatalf("November %+v, December %+v", nov, dec)
	}
	in.Payer = f.riley
	if _, err := f.svc.SplitBill(f.ctx, f.jordan, b.ID, in); validationField(err) != "payerId" {
		t.Fatalf("a payer outside the group = %v", err)
	}
	in = f.halves("2026-11-21")
	in.Portions[0].BP = 4000
	if _, err := f.svc.SplitBill(f.ctx, f.jordan, b.ID, in); validationField(err) != "portions" {
		t.Fatalf("90%% = %v", err)
	}
}

// TestSplitBillStart: a split's start moves later as long as nothing shared
// leaves it. It never moves earlier, over the owner's own due dates.
func TestSplitBillStart(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, utilities("2026-10-21"))
	none := f.halves("2026-11-21")
	none.FromOn = time.Time{}
	if _, err := f.svc.SplitBill(f.ctx, f.jordan, b.ID, none); validationField(err) != "fromOn" {
		t.Fatalf("a first split with no start = %v", err)
	}
	f.split(f.jordan, b.ID, f.halves("2026-11-21"))
	var said []string
	for _, who := range []money.PersonID{f.jordan, f.casey} {
		for _, on := range []string{"2026-10-21", "2026-11-20", "2025-01-01"} {
			_, err := f.svc.SplitBill(f.ctx, who, b.ID, f.halves(on))
			if validationField(err) != "fromOn" {
				t.Fatalf("an earlier start on %s = %v", on, err)
			}
			said = append(said, err.Error())
		}
	}
	if len(slices.Compact(said)) != 1 {
		t.Fatalf("refusals = %q", said)
	}
	if _, err := f.svc.SplitBill(f.ctx, f.casey, b.ID, f.halves("2026-11-22")); validationField(err) != "fromOn" {
		t.Fatalf("a start after an entry = %v", err)
	}
	f.wantDues(f.jordan, b.ID, "2026-10-21 13840 overdue", "2026-11-21 13840 notPaid entry 2026-11-21 2026-11 13840")

	later := f.addBill(f.jordan, utilities("2026-12-21"))
	f.split(f.jordan, later.ID, f.halves("2026-12-21"))
	if v := f.split(f.casey, later.ID, f.halves("2027-01-01")); !v.Split.FromOn.Equal(day("2027-01-21")) {
		t.Fatalf("split = %+v", v.Split)
	}
	f.wantDues(f.jordan, later.ID, "2026-12-21 13840 notPaid")
}

// TestSplitKeepsThePaidDueDate: a due date paid before the split counts as it
// does for one that was split all along.
func TestSplitKeepsThePaidDueDate(t *testing.T) {
	t.Parallel()
	t.Run("paid another way", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, utilities("2026-11-10"))
		_, err := f.changeDue(f.jordan, b.ID, "2026-11-10", accounts.DueInput{Closed: ptr(true)})
		f.check(err)
		f.wantDues(f.jordan, b.ID, "2026-11-10 13840 closed", "2026-12-10 13840 notPaid")
		f.split(f.jordan, b.ID, f.halves("2026-11-10"))
		f.wantDues(f.casey, b.ID, "2026-11-10 13840/13840 closed entry 2026-11-10 2026-11 13840/13840", "2026-12-10 13840 notPaid")
		// The entry stays when the split ends, and nothing is owed again.
		_, err = f.svc.EndBillSplit(f.ctx, f.jordan, b.ID)
		f.check(err)
		f.wantDues(f.jordan, b.ID, "2026-11-10 13840/13840 closed entry 2026-11-10 2026-11 13840/13840", "2026-12-10 13840 notPaid")
	})
	t.Run("typed amount", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, utilities("2026-11-10"))
		_, err := f.changeDue(f.jordan, b.ID, "2026-11-10", accounts.DueInput{Actual: cents(14000)})
		f.check(err)
		f.split(f.jordan, b.ID, f.halves("2026-11-10"))
		f.wantDues(f.casey, b.ID, "2026-11-10 13840/14000 paid entry 2026-11-10 2026-11 13840/14000", "2026-12-10 13840 notPaid")
	})
	t.Run("before the split", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, utilities("2026-10-10"))
		_, err := f.changeDue(f.jordan, b.ID, "2026-10-10", accounts.DueInput{Closed: ptr(true)})
		f.check(err)
		f.split(f.jordan, b.ID, f.halves("2026-11-10"))
		f.wantDues(f.jordan, b.ID, "2026-10-10 13840 closed", "2026-11-10 13840 overdue entry 2026-11-10 2026-11 13840", "2026-12-10 13840 notPaid")
	})
}

// TestSplitOfAPaidBill: the person whose account paid a due date is its entry's
// payer, and must be in the group.
func TestSplitOfAPaidBill(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*linkFixture, int64) {
		f := newLinkFixture(t)
		return f, f.addBill(f.jordan, utilities("2026-11-10")).ID
	}
	refused := func(t *testing.T, f *linkFixture, id int64, want string) {
		t.Helper()
		if _, err := f.svc.SplitBill(f.ctx, f.jordan, id, f.halves("2026-11-10")); conflictReason(err) != want {
			t.Fatalf("SplitBill = %v, want %q", err, want)
		}
		if n := f.count(`bill_splits`) + f.count(`split_entries`); n != 0 {
			t.Fatal("the refused split is stored")
		}
	}
	t.Run("a member's account", func(t *testing.T) {
		f, id := setup(t)
		caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
		f.payDue(id, "2026-11-10", f.tx(caseys, "2026-11-10", -7000, "UTILITY 1"))
		f.payDue(id, "2026-11-10", f.tx(caseys, "2026-11-11", -7100, "UTILITY 2"))
		f.split(f.jordan, id, f.halves("2026-11-10"))
		f.wantDues(f.jordan, id, "2026-11-10 13840/14100 paid entry 2026-11-10 2026-11 13840/14100", "2026-12-10 13840 notPaid")
		if e := f.entryAt(id, "2026-11-10"); e.Payer != f.casey {
			t.Fatalf("entry = %+v, want Casey's payment", e)
		}
		if v, _ := f.readBill(f.casey, id); v.Split.Payer != f.jordan {
			t.Fatalf("split = %+v, want Jordan as the payer", v.Split)
		}
	})
	t.Run("an account outside the group", func(t *testing.T) {
		f, id := setup(t)
		rileys := f.syncedAccount(f.riley, accounts.KindChecking, "Riley checking")
		f.payDue(id, "2026-11-10", f.tx(rileys, "2026-11-10", -13840, "UTILITY"))
		refused(t, f, id, payerOutside)
		// It pays no due date that the split covers from December on.
		f.split(f.jordan, id, f.halves("2026-12-10"))
	})
	t.Run("a payment ahead of its month", func(t *testing.T) {
		f, id := setup(t)
		_, err := f.changeDue(f.jordan, id, "2026-12-10", accounts.DueInput{Comment: ptr("Early")})
		f.check(err)
		rileys := f.syncedAccount(f.riley, accounts.KindChecking, "Riley checking")
		f.payDue(id, "2026-12-10", f.tx(rileys, "2026-11-14", -13840, "UTILITY"))
		refused(t, f, id, payerOutside)
	})
	t.Run("two people's accounts", func(t *testing.T) {
		f, id := setup(t)
		f.payDue(id, "2026-11-10", f.tx(f.everyday, "2026-11-10", -7000, "UTILITY 1"))
		f.payDue(id, "2026-11-10", f.tx(f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking"), "2026-11-10", -6840, "UTILITY 2"))
		refused(t, f, id, oneOwner)
	})
	t.Run("a payer who left since", func(t *testing.T) {
		f, id := setup(t)
		_, err := f.changeDue(f.jordan, id, "2026-12-10", accounts.DueInput{Comment: ptr("Early")})
		f.check(err)
		_, err = f.sp.AddMember(f.ctx, f.jordan, f.group, f.riley)
		f.check(err)
		rileys := f.syncedAccount(f.riley, accounts.KindChecking, "Riley checking")
		f.payDue(id, "2026-12-10", f.tx(rileys, "2026-11-14", -13840, "UTILITY"))
		in := f.halves("2026-11-10")
		in.Portions = append(in.Portions, money.Portion{Person: f.riley})
		f.split(f.jordan, id, in)
		f.leave(f.riley)
		// The hourly run leaves December without an entry, and goes on.
		f.moveTo("2027-01-05")
		if e := f.entryAt(id, "2026-12-10"); e != nil {
			t.Fatalf("December = %+v", e)
		}
		if e := f.entryAt(id, "2027-01-10"); e == nil {
			t.Fatal("January has no entry")
		}
	})
}

func TestSplitBillPaidFrom(t *testing.T) {
	t.Parallel()
	stored := func(f *linkFixture, id int64) *int64 {
		sp, err := splits.SplitOf(f.ctx, f.db, id)
		f.check(err)
		return sp.PaidFrom
	}
	t.Run("a new payer and the end", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, f.paidFrom(utilities("2026-11-21"), f.everyday))
		if v := f.split(f.jordan, b.ID, f.halves("2026-11-21")); v.PaidFrom == nil || *v.PaidFrom != f.everyday {
			t.Fatalf("Jordan still pays, from %v", v.PaidFrom)
		}
		in := f.halves("2026-11-21")
		in.Payer = f.casey
		f.split(f.jordan, b.ID, in)
		if got := stored(f, b.ID); got != nil {
			t.Fatalf("Casey pays from account %d", *got)
		}
		caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
		f.check(f.svc.SetSplitPaidFrom(f.ctx, f.casey, b.ID, &caseys))
		if v, _ := f.readBill(f.casey, b.ID); v.PaidFrom == nil || *v.PaidFrom != caseys {
			t.Fatalf("Casey reads %v", v.PaidFrom)
		}
		if v, _ := f.readBill(f.jordan, b.ID); v.PaidFrom != nil || v.PaidFromName != "" || v.Split.PaidFrom != nil {
			t.Fatalf("Jordan reads Casey's account: %+v", v)
		}
		v, err := f.svc.EndBillSplit(f.ctx, f.jordan, b.ID)
		f.check(err)
		if v.PaidFrom == nil || *v.PaidFrom != f.everyday || v.PaidFromName != "Everyday" {
			t.Fatalf("after the end the bill = %+v", v)
		}
	})
	t.Run("another payer from the start", func(t *testing.T) {
		f := newLinkFixture(t)
		f.share(f.everyday, f.casey, accounts.RightsEdit)
		b := f.addBill(f.jordan, f.paidFrom(utilities("2026-11-21"), f.everyday))
		in := f.halves("2026-11-21")
		in.Payer = f.casey
		f.split(f.jordan, b.ID, in)
		if got := stored(f, b.ID); got != nil {
			t.Fatalf("Casey pays from account %d", *got)
		}
	})
	t.Run("a card", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, f.paidFrom(utilities("2026-11-21"), f.syncedAccount(f.jordan, accounts.KindCard, "Visa")))
		if v := f.split(f.jordan, b.ID, f.halves("2026-11-21")); v.PaidFrom != nil {
			t.Fatalf("a split is paid from a card: %+v", v)
		}
	})
	t.Run("another group", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, utilities("2026-11-21"))
		f.split(f.jordan, b.ID, f.halves("2026-11-21"))
		f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, b.ID, &f.everyday))
		if v := f.split(f.jordan, b.ID, f.cabin("2026-11-21", f.jordan)); v.PaidFrom == nil || *v.PaidFrom != f.everyday {
			t.Fatalf("Jordan still pays, from %v", v.PaidFrom)
		}
	})
	t.Run("checks", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, utilities("2026-11-21"))
		if err := f.svc.SetSplitPaidFrom(f.ctx, f.jordan, b.ID, &f.everyday); !errors.Is(err, accounts.ErrNotSplit) {
			t.Fatalf("with no split = %v", err)
		}
		f.split(f.jordan, b.ID, f.halves("2026-11-21"))
		caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
		visa := f.syncedAccount(f.jordan, accounts.KindCard, "Visa")
		for _, account := range []int64{caseys, visa, 999999} {
			if err := f.svc.SetSplitPaidFrom(f.ctx, f.jordan, b.ID, &account); validationField(err) != "paidFromAccountId" {
				t.Fatalf("account %d = %v", account, err)
			}
		}
		f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, b.ID, &f.everyday))
		f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, b.ID, nil))
		if got := stored(f, b.ID); got != nil {
			t.Fatalf("cleared, but paid from %d", *got)
		}
	})
}

// TestSplitStaleRevision: a form opened before a split changed cannot save, so
// it never stores the payer's pick as the owner's own.
func TestSplitStaleRevision(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, utilities("2026-11-21"))
	seen := b
	stale := func(what string, now int64) {
		t.Helper()
		if now == seen.Revision {
			t.Fatalf("%s left the revision at %d", what, now)
		}
		in := utilities("2026-11-21")
		in.Revision, in.PaidFrom = seen.Revision, seen.PaidFrom
		if _, err := f.svc.UpdateBill(f.ctx, f.jordan, b.ID, in); conflictReason(err) != "This bill changed. Check it and save again." {
			t.Fatalf("a save from before %s = %v", what, err)
		}
		seen, _ = f.readBill(f.jordan, b.ID)
		if seen.Revision != now {
			t.Fatalf("%s returned revision %d, and the bill has %d", what, now, seen.Revision)
		}
	}
	stale("the split", f.split(f.jordan, b.ID, f.halves("2026-11-21")).Revision)
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, b.ID, &f.everyday))
	v, _ := f.readBill(f.jordan, b.ID)
	stale("the pick", v.Revision)
	in := f.halves("2026-11-21")
	in.Portions = nil
	stale("the change", f.split(f.casey, b.ID, in).Revision)
	v, err := f.svc.EndBillSplit(f.ctx, f.jordan, b.ID)
	f.check(err)
	stale("the end", v.Revision)
	if seen.PaidFrom != nil {
		t.Fatalf("Jordan's own pick = %d", *seen.PaidFrom)
	}
}

// TestEndSplitKeepsPaidEntries: the bill goes on without the group.
func TestEndSplitKeepsPaidEntries(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, utilities("2026-12-21"))
	f.split(f.jordan, b.ID, f.halves("2026-12-21"))
	f.moveTo("2026-12-22")
	_, err := f.changeDue(f.casey, b.ID, "2026-12-21", accounts.DueInput{Actual: cents(13840)})
	f.check(err)
	v, err := f.svc.EndBillSplit(f.ctx, f.jordan, b.ID)
	f.check(err)
	if v.Split != nil || v.GroupName != "" || v.Rights != (accounts.BillRights{See: true, Edit: true, EditSplit: true, End: true}) {
		t.Fatalf("bill = %+v", v)
	}
	f.moveTo("2027-01-05")
	f.wantDues(f.jordan, b.ID, "2026-12-21 13840/13840 paid entry 2026-12-21 2026-12 13840/13840", "2027-01-21 13840 notPaid")
	if _, err := f.svc.EndBillSplit(f.ctx, f.jordan, b.ID); !errors.Is(err, accounts.ErrNotSplit) {
		t.Fatalf("a second end = %v", err)
	}
	// The same group can split it again.
	f.split(f.jordan, b.ID, f.halves("2026-12-21"))
	f.wantDues(f.casey, b.ID, "2026-12-21 13840/13840 paid entry 2026-12-21 2026-12 13840/13840", "2027-01-21 13840 notPaid entry 2027-01-21 2027-01 13840")
}

// TestEndSplitCountsAPaymentAhead: a due date paid before its month began has
// its entry, also when the hourly run has not made it yet.
func TestEndSplitCountsAPaymentAhead(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, utilities("2026-12-02"))
	f.split(f.jordan, b.ID, f.halves("2026-12-02"))
	_, err := f.changeDue(f.casey, b.ID, "2026-12-02", accounts.DueInput{Actual: cents(13840)})
	f.check(err)
	f.today("2026-12-01")
	_, err = f.svc.EndBillSplit(f.ctx, f.jordan, b.ID)
	f.check(err)
	f.wantDues(f.jordan, b.ID, "2026-12-02 13840/13840 paid entry 2026-12-02 2026-12 13840/13840", "2027-01-02 13840 notPaid")
}

// TestEndSplitAfterSettling: an unpaid entry that settling moved on goes, and
// the settled month keeps its transfers.
func TestEndSplitAfterSettling(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.bill(f.jordan, "2026-11-05", 10000)
	b := f.addBill(f.jordan, utilities("2026-11-10"))
	f.split(f.jordan, b.ID, f.halves("2026-11-10"))
	f.moveTo("2026-12-05")
	nov := f.month(2026, time.November)
	settled, err := f.sp.SettleMonth(f.ctx, f.jordan, f.group, nov.Month, nov.Version)
	f.check(err)
	if e := f.entryAt(b.ID, "2026-11-10"); e.Month != (months.Month{Year: 2026, Month: time.December}) {
		t.Fatalf("November's entry counts in %s", e.Month)
	}
	_, err = f.svc.EndBillSplit(f.ctx, f.casey, b.ID)
	f.check(err)
	f.wantDues(f.jordan, b.ID, "2026-11-10 13840 overdue", "2026-12-10 13840 notPaid")
	if got := f.month(2026, time.November).Transfers; len(got) != 1 || !slices.Equal(got, settled.Transfers) || got[0].Amount != 4000 {
		t.Fatalf("November's transfers = %+v, were %+v", got, settled.Transfers)
	}
}

// TestSplitMovesToAnotherGroup: the first group keeps what was paid, and the
// second shares what comes after.
func TestSplitMovesToAnotherGroup(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*linkFixture, int64) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, utilities("2026-11-10"))
		f.split(f.jordan, b.ID, f.halves("2026-11-10"))
		_, err := f.changeDue(f.casey, b.ID, "2026-11-10", accounts.DueInput{Actual: cents(14000), Comment: ptr("From the joint account")})
		f.check(err)
		f.moveTo("2026-12-05")
		return f, b.ID
	}
	t.Run("the owner", func(t *testing.T) {
		f, id := setup(t)
		in := f.cabin("2026-11-10", f.jordan, f.riley)
		v := f.split(f.jordan, id, in)
		if v.Split.GroupID != in.GroupID || v.GroupName != "Cabin" || !v.Split.FromOn.Equal(day("2026-12-10")) {
			t.Fatalf("split = %+v, want the first due date House does not hold", v.Split)
		}
		f.wantDues(f.riley, id, "2026-12-10 13840 notPaid entry 2026-12-10 2026-12 13840")
		f.wantDues(f.jordan, id, "2026-11-10 13840/14000 paid entry 2026-11-10 2026-11 13840/14000", "2026-12-10 13840 notPaid entry 2026-12-10 2026-12 13840")
		if e := f.entryAt(id, "2026-11-10"); e.GroupID != f.group {
			t.Fatalf("November = %+v", e)
		}
		if _, _, err := f.svc.GetBill(f.ctx, f.casey, id); !isNotFound(err) {
			t.Fatalf("Casey still reads the bill: %v", err)
		}
		// Riley reads nothing of House.
		h := f.billHistory(f.riley, id)
		page, err := f.sp.ListHistory(f.ctx, f.riley, in.GroupID, 0, 100)
		f.check(err)
		said := ""
		for _, e := range h {
			said += string(e.Before) + string(e.After)
		}
		for _, e := range page.Entries {
			said += string(e.Before) + string(e.After)
		}
		if len(h) != 1 || strings.Contains(said, "2026-11-10") || strings.Contains(said, "joint") || strings.Contains(said, "14000") {
			t.Fatalf("Riley reads %d changes: %s", len(h), said)
		}
	})
	t.Run("a member of both", func(t *testing.T) {
		f, id := setup(t)
		in := f.cabin("2026-12-10", f.casey, f.riley)
		v := f.split(f.casey, id, in)
		if v.Owner != f.jordan || v.Split.GroupID != in.GroupID {
			t.Fatalf("bill = %+v", v)
		}
		if v, _ := f.readBill(f.jordan, id); v.Rights != (accounts.BillRights{See: true, Edit: true, End: true}) {
			t.Fatalf("Jordan's rights = %+v", v.Rights)
		}
	})
	t.Run("a member of one", func(t *testing.T) {
		f, id := setup(t)
		in := f.cabin("2026-12-10", f.riley)
		if _, err := f.svc.SplitBill(f.ctx, f.casey, id, in); !isNotFound(err) {
			t.Fatalf("Casey, not in Cabin = %v", err)
		}
		if _, err := f.svc.SplitBill(f.ctx, f.riley, id, in); !isNotFound(err) {
			t.Fatalf("Riley, not in House = %v", err)
		}
		if sp, err := splits.SplitOf(f.ctx, f.db, id); err != nil || sp == nil || sp.GroupID != f.group {
			t.Fatalf("split = %+v, %v", sp, err)
		}
	})
	t.Run("nothing left to share", func(t *testing.T) {
		f := newLinkFixture(t)
		in := f.shared(plumber("2026-11-10"))
		in.Actual = cents(20000)
		b := f.addBill(f.jordan, in)
		if _, err := f.svc.SplitBill(f.ctx, f.jordan, b.ID, f.cabin("2026-11-10", f.jordan)); validationField(err) != "fromOn" {
			t.Fatalf("a bill House paid = %v", err)
		}
		if _, err := f.svc.SplitBill(f.ctx, f.jordan, b.ID, f.cabin("2026-11-10", f.riley)); !isNotFound(err) {
			t.Fatalf("a group Jordan is not in = %v", err)
		}
	})
	t.Run("not to the first group's private dates", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, utilities("2026-10-10"))
		f.split(f.jordan, b.ID, f.halves("2026-12-10"))
		if _, err := f.svc.SplitBill(f.ctx, f.casey, b.ID, f.cabin("2026-10-10", f.casey, f.riley)); validationField(err) != "fromOn" {
			t.Fatalf("a start on a private date = %v", err)
		}
	})
}

// TestSplitRights has a case for each kind of person and each operation on a
// bill's split. A refused one changes nothing.
func TestSplitRights(t *testing.T) {
	t.Parallel()
	riley := func(f *linkFixture) money.PersonID { return f.riley }
	jordan := func(f *linkFixture) money.PersonID { return f.jordan }
	casey := func(f *linkFixture) money.PersonID { return f.casey }
	shared := func(r accounts.Rights) func(*linkFixture) money.PersonID {
		return func(f *linkFixture) money.PersonID { f.share(f.everyday, f.riley, r); return f.riley }
	}
	for name, c := range map[string]struct {
		split          bool
		who            func(f *linkFixture) money.PersonID
		set, end, pick error
	}{
		"owner":                          {who: jordan, end: accounts.ErrNotSplit, pick: accounts.ErrNotSplit},
		"owner outside the group":        {who: func(f *linkFixture) money.PersonID { f.leave(f.jordan); return f.jordan }, set: accounts.ErrNotFound, end: accounts.ErrNotSplit, pick: accounts.ErrNotSplit},
		"account viewer":                 {who: shared(accounts.RightsView), set: accounts.ErrForbidden, end: accounts.ErrForbidden, pick: accounts.ErrForbidden},
		"account editor":                 {who: shared(accounts.RightsEdit), set: accounts.ErrForbidden, end: accounts.ErrForbidden, pick: accounts.ErrForbidden},
		"account editor in the group":    {who: func(f *linkFixture) money.PersonID { f.share(f.everyday, f.casey, accounts.RightsEdit); return f.casey }, set: accounts.ErrForbidden, end: accounts.ErrForbidden, pick: accounts.ErrForbidden},
		"group member":                   {who: casey, set: accounts.ErrNotFound, end: accounts.ErrNotFound, pick: accounts.ErrNotFound},
		"stranger":                       {who: riley, set: accounts.ErrNotFound, end: accounts.ErrNotFound, pick: accounts.ErrNotFound},
		"administrator":                  {who: func(*linkFixture) money.PersonID { return 0 }, set: accounts.ErrNotFound, end: accounts.ErrNotFound, pick: accounts.ErrNotFound},
		"split, owner and payer":         {split: true, who: jordan},
		"split, group member":            {split: true, who: casey, pick: accounts.ErrForbidden},
		"split, owner outside the group": {split: true, who: func(f *linkFixture) money.PersonID { f.leave(f.jordan); return f.jordan }, set: accounts.ErrForbidden, end: accounts.ErrForbidden, pick: accounts.ErrForbidden},
		"split, account viewer":          {split: true, who: shared(accounts.RightsView), set: accounts.ErrForbidden, end: accounts.ErrForbidden, pick: accounts.ErrForbidden},
		"split, account editor":          {split: true, who: shared(accounts.RightsEdit), set: accounts.ErrForbidden, end: accounts.ErrForbidden, pick: accounts.ErrForbidden},
		"split, former member":           {split: true, who: func(f *linkFixture) money.PersonID { f.leave(f.casey); return f.casey }, set: accounts.ErrNotFound, end: accounts.ErrNotFound, pick: accounts.ErrNotFound},
		"split, stranger":                {split: true, who: riley, set: accounts.ErrNotFound, end: accounts.ErrNotFound, pick: accounts.ErrNotFound},
		"split, administrator":           {split: true, who: func(*linkFixture) money.PersonID { return 0 }, set: accounts.ErrNotFound, end: accounts.ErrNotFound, pick: accounts.ErrNotFound},
	} {
		for op, run := range map[string]struct {
			want error
			do   func(f *linkFixture, who money.PersonID, id int64) error
		}{
			"set": {c.set, func(f *linkFixture, who money.PersonID, id int64) error {
				in := f.halves("2026-11-20")
				in.Payer = f.casey
				_, err := f.svc.SplitBill(f.ctx, who, id, in)
				return err
			}},
			"end": {c.end, func(f *linkFixture, who money.PersonID, id int64) error {
				_, err := f.svc.EndBillSplit(f.ctx, who, id)
				return err
			}},
			"pick": {c.pick, func(f *linkFixture, who money.PersonID, id int64) error {
				return f.svc.SetSplitPaidFrom(f.ctx, who, id, nil)
			}},
		} {
			t.Run(name+", "+op, func(t *testing.T) {
				f := newLinkFixture(t)
				in := f.paidFrom(phone("2026-11-20"), f.everyday)
				if c.split {
					in = f.shared(in)
				}
				id := f.addBill(f.jordan, in).ID
				who := c.who(f)
				state := func() (string, int64) {
					var out string
					f.check(f.db.QueryRow(f.ctx, `select concat_ws(' ', b.revision, b.paid_from_account_id, sp.payer_id, sp.ended_on, sp.paid_from_account_id)
						from bills b left join bill_splits sp on sp.bill_id = b.id where b.id = $1`, id).Scan(&out))
					return out, f.count(`split_entries where deleted_at is null`)
				}
				before, entries := state()
				if err := run.do(f, who, id); !errors.Is(err, run.want) {
					t.Fatalf("%v, want %v", err, run.want)
				}
				after, now := state()
				if same := after == before && now == entries; same != (run.want != nil) {
					t.Fatalf("the bill was %q with %d entries, and is %q with %d", before, entries, after, now)
				}
			})
		}
	}
}

// TestSplitShowsNoPrivatePart: splitting, changing and ending a split tell a
// member nothing of the owner's due dates from before it.
func TestSplitShowsNoPrivatePart(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	in := f.paidFrom(phone("2026-10-20"), f.everyday)
	b := f.addBill(f.jordan, in)
	_, err := f.changeDue(f.jordan, b.ID, "2026-10-20", accounts.DueInput{Actual: cents(6543), Comment: ptr("Private")})
	f.check(err)
	in.Expected, in.Name = 6100, "Old name"
	_, err = f.update(f.jordan, b.ID, in)
	f.check(err)
	in.Expected, in.Name = 6500, "Phone"
	_, err = f.update(f.jordan, b.ID, in)
	f.check(err)
	f.split(f.jordan, b.ID, f.halves("2026-12-20"))

	f.wantDues(f.casey, b.ID, "2026-12-20 6500 notPaid")
	read := func() string {
		t.Helper()
		said := ""
		for _, e := range f.billHistory(f.casey, b.ID) {
			said += string(e.Before) + string(e.After)
		}
		page, err := f.sp.ListHistory(f.ctx, f.casey, f.group, 0, 100)
		f.check(err)
		for _, e := range page.Entries {
			said += string(e.Before) + string(e.After)
		}
		for _, e := range f.feed(f.casey).Entries {
			said += string(e.Before) + string(e.After)
		}
		for _, private := range []string{"2026-10-20", "6543", "6100", "Old name", "Private", "paidFrom"} {
			if strings.Contains(said, private) {
				t.Fatalf("Casey reads %s in %s", private, said)
			}
		}
		return said
	}
	if said := read(); !strings.Contains(said, "2026-12-20") {
		t.Fatalf("Casey reads %s", said)
	}
	if h := f.billHistory(f.casey, b.ID); len(h) != 1 || h[0].Before != nil || h[0].After == nil {
		t.Fatalf("Casey reads %+v, want the split alone", h)
	}
	if got, want := f.groupKinds(), []string{"bill.added"}; !slices.Equal(got, want) {
		t.Fatalf("the group's history has %v, want %v", got, want)
	}

	change := f.halves("2026-12-20")
	change.Payer = f.casey
	v := f.split(f.casey, b.ID, change)
	if !v.Schedule.First.Equal(day("2026-12-20")) || v.MadeThrough != nil || v.PaidFrom != nil || v.OverdueCount != 0 || !v.Next.On.Equal(day("2026-12-20")) {
		t.Fatalf("Casey reads %+v", v)
	}
	if h := f.billHistory(f.casey, b.ID); len(h) != 2 || !strings.Contains(string(h[0].Before), "payerId") {
		t.Fatalf("Casey reads %d changes", len(h))
	}
	read()

	// A member who ends the split loses the bill.
	v, err = f.svc.EndBillSplit(f.ctx, f.casey, b.ID)
	f.check(err)
	if v.ID != b.ID || v.Rights != (accounts.BillRights{}) || v.Name != "" || v.Expected != nil || !v.Schedule.First.IsZero() ||
		v.PaidFrom != nil || v.Next != nil || v.OverdueCount != 0 || v.Split != nil {
		t.Fatalf("Casey, who ended the split, gets %+v", v)
	}
	if _, _, err := f.svc.GetBill(f.ctx, f.casey, b.ID); !isNotFound(err) {
		t.Fatalf("Casey still reads the bill: %v", err)
	}
	if got, want := f.groupKinds(), []string{"bill.removed", "bill.changed", "bill.added"}; !slices.Equal(got, want) {
		t.Fatalf("the group's history has %v, want %v", got, want)
	}

	// Split again, Casey reads the times it was shared and nothing between.
	in.Expected, in.Name = 6100, "Old name"
	_, err = f.update(f.jordan, b.ID, in)
	f.check(err)
	in.Expected, in.Name = 6500, "Phone"
	_, err = f.update(f.jordan, b.ID, in)
	f.check(err)
	f.split(f.jordan, b.ID, f.halves("2026-12-20"))
	read()
	if h := f.billHistory(f.casey, b.ID); len(h) != 4 || h[1].Before == nil || h[1].After != nil {
		t.Fatalf("Casey reads %d changes", len(h))
	}
}

// TestSplitLockOrder: the groups are locked before the bill, in the order of
// their IDs, and the bill before the account.
func TestSplitLockOrder(t *testing.T) {
	t.Parallel()
	const (
		group   = `select 1 from split_groups where id = $1 for update nowait`
		bill    = `select 1 from bills where id = $1 for update nowait`
		account = `select 1 from accounts where id = $1 for update nowait`
	)
	splitBill := func(f *linkFixture, id, _ int64, in splits.SplitInput) error {
		_, err := f.svc.SplitBill(f.ctx, f.jordan, id, in)
		return err
	}
	pick := func(f *linkFixture, id, _ int64, _ splits.SplitInput) error {
		return f.svc.SetSplitPaidFrom(f.ctx, f.jordan, id, &f.everyday)
	}
	splitTx := func(f *linkFixture, _, tx int64, in splits.SplitInput) error {
		_, err := f.svc.SplitTransaction(f.ctx, f.jordan, tx, alone(in))
		return err
	}
	unsplit := func(f *linkFixture, _, tx int64, _ splits.SplitInput) error {
		return f.svc.UnsplitTransaction(f.ctx, f.jordan, tx)
	}
	for name, c := range map[string]struct {
		held, free     string
		heldOn, freeOn string // House, Cabin, bill or account
		run            func(f *linkFixture, id, tx int64, in splits.SplitInput) error
	}{
		"the new group before the bill":        {group, bill, "Cabin", "bill", splitBill},
		"the lower group first":                {group, group, "House", "Cabin", splitBill},
		"the bill before the account":          {bill, account, "bill", "account", pick},
		"a transaction, the lower group first": {group, group, "House", "Cabin", splitTx},
		"a transaction, group before account":  {group, account, "Cabin", "account", splitTx},
		"a transaction, unsplit":               {group, account, "House", "account", unsplit},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, utilities("2026-11-21"))
			f.split(f.jordan, b.ID, f.halves("2026-11-21"))
			dinner := f.dinner()
			f.splitTx(f.jordan, dinner, f.halves("2026-11-12"))
			in := f.cabin("2026-11-21", f.jordan)
			ids := map[string]int64{"House": f.group, "Cabin": in.GroupID, "bill": b.ID, "account": f.everyday}
			tx, err := f.db.Begin(f.ctx)
			f.check(err)
			defer func() { _ = tx.Rollback(f.ctx) }()
			_, err = tx.Exec(f.ctx, c.held, ids[c.heldOn])
			f.check(err)
			done := make(chan error, 1)
			go func() { done <- c.run(f, b.ID, dinner, in) }()
			f.waitForLock()
			if _, err := tx.Exec(f.ctx, c.free, ids[c.freeOn]); err != nil {
				t.Errorf("the later lock is taken: %v", err)
				f.check(tx.Rollback(f.ctx))
			} else {
				f.check(tx.Commit(f.ctx))
			}
			f.check(<-done)
		})
	}
}

// dinner is a $60 card purchase of Jordan's.
func (f *linkFixture) dinner() int64 {
	return f.tx(f.everyday, "2026-11-12", -6000, "THAI PALACE")
}

// alone is the split of a transaction with the group, type, payer and
// percentages of in.
func alone(in splits.SplitInput) accounts.TransactionSplit {
	return accounts.TransactionSplit{GroupID: in.GroupID, BillTypeID: in.BillTypeID, Payer: in.Payer, Portions: in.Portions}
}

func (f *linkFixture) splitTx(who money.PersonID, tx int64, in splits.SplitInput) splits.Entry {
	f.t.Helper()
	v, err := f.svc.SplitTransaction(f.ctx, who, tx, alone(in))
	f.check(err)
	return v.Entry
}

func TestSplitTransaction(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	tx := f.dinner()
	in := f.halves("2026-01-01")
	in.Payer = 0
	b := f.splitTx(f.jordan, tx, in)
	if b.Payee != "THAI PALACE" || b.Comment != "" || actual(b) != 6000 || b.Expected != nil || !b.Date.Equal(day("2026-11-12")) ||
		b.Payer != f.jordan || b.DueID != nil || b.BillID != nil || b.Portions[0].BP != 5000 {
		t.Fatalf("entry = %+v", b)
	}
	if n := f.count(`bills`) + f.count(`bill_dues`); n != 0 {
		t.Fatal("the transaction made a bill")
	}
	if got := f.month(2026, time.November).Transfers; len(got) != 1 || got[0].Amount != 3000 || got[0].From != f.casey {
		t.Fatalf("transfers = %+v", got)
	}

	// Again changes the split.
	in.Payer, in.Portions = f.casey, nil
	again := f.splitTx(f.jordan, tx, in)
	if again.ID != b.ID || again.Payer != f.casey || again.Portions[0].BP != 6000 || actual(again) != 6000 || again.Payee != b.Payee || again.Revision != b.Revision+1 {
		t.Fatalf("changed entry = %+v", again)
	}
	if n := f.count(`bill_links`); n != 1 {
		t.Fatalf("%d links", n)
	}

	f.check(f.svc.UnsplitTransaction(f.ctx, f.jordan, tx))
	if n := f.count(`split_entries where deleted_at is null`) + f.count(`bill_links`); n != 0 {
		t.Fatal("the entry or its link is still there")
	}
	if a := f.actions(f.everyday); !slices.Equal(a, []string{accounts.ActionLink, accounts.ActionUnlink}) {
		t.Fatalf("account history = %v", a)
	}
	if err := f.svc.UnsplitTransaction(f.ctx, f.jordan, tx); conflictReason(err) != notSplit {
		t.Fatalf("a second unsplit = %v", err)
	}
	f.splitTx(f.jordan, tx, in)
}

func TestSplitTransactionName(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	for desc, want := range map[string]string{
		"  CAFE  ":                     "CAFE",
		strings.Repeat("é", 79) + " x": strings.Repeat("é", 79),
		"":                             "Transaction",
	} {
		if b := f.splitTx(f.jordan, f.tx(f.everyday, "2026-11-12", -100, desc), f.halves("2026-11-12")); b.Payee != want {
			t.Errorf("%q gives %q, want %q", desc, b.Payee, want)
		}
	}
}

func TestSplitTransactionChecks(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	in := f.halves("2026-11-12")
	refund := f.tx(f.everyday, "2026-11-12", 6000, "REFUND")
	if _, err := f.svc.SplitTransaction(f.ctx, f.jordan, refund, alone(in)); validationField(err) != "transactionId" {
		t.Fatalf("money in = %v", err)
	}
	outside := in
	outside.Payer = f.riley
	if _, err := f.svc.SplitTransaction(f.ctx, f.jordan, f.dinner(), alone(outside)); validationField(err) != "payerId" {
		t.Fatalf("a payer outside the group = %v", err)
	}
	if _, err := f.svc.SplitTransaction(f.ctx, f.jordan, 999999, alone(in)); !isNotFound(err) {
		t.Fatalf("no such transaction = %v", err)
	}
	payment := f.dinner()
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, payment, f.visa(), nil))
	if _, err := f.svc.SplitTransaction(f.ctx, f.jordan, payment, alone(in)); conflictReason(err) != "This transaction is already linked." {
		t.Fatalf("a card payment = %v", err)
	}

	// One that pays a bill, split or not.
	split := f.addBill(f.jordan, f.shared(phone("2026-11-10")))
	private := f.addBill(f.jordan, phone("2026-11-10"))
	for name, id := range map[string]int64{"split": split.ID, "private": private.ID} {
		tx := f.dinner()
		f.payDue(id, "2026-11-10", tx)
		if _, err := f.svc.SplitTransaction(f.ctx, f.jordan, tx, alone(in)); conflictReason(err) != paysABill {
			t.Fatalf("one that pays a %s bill = %v", name, err)
		}
		if err := f.svc.UnsplitTransaction(f.ctx, f.jordan, tx); conflictReason(err) != notSplit {
			t.Fatalf("unsplit of one that pays a %s bill = %v", name, err)
		}
	}
}

func TestSplitTransactionInSettledMonth(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	tx := f.dinner()
	b := f.splitTx(f.jordan, tx, f.halves("2026-11-12"))
	f.settle("2026-11-01")
	in := f.halves("2026-11-12")
	in.Payer = f.casey
	_, change := f.svc.SplitTransaction(f.ctx, f.jordan, tx, alone(in))
	_, move := f.svc.SplitTransaction(f.ctx, f.jordan, tx, alone(f.cabin("2026-11-12", f.jordan)))
	for op, err := range map[string]error{"change": change, "move": move, "unsplit": f.svc.UnsplitTransaction(f.ctx, f.jordan, tx)} {
		if conflictReason(err) != monthSettled {
			t.Errorf("%s = %v", op, err)
		}
	}
	if got := f.getBill(b.ID); got.Payer != f.jordan || got.Revision != b.Revision || f.count(`bill_links`) != 1 {
		t.Fatalf("entry = %+v", got)
	}
	// One not split yet counts in the next month.
	if b := f.splitTx(f.jordan, f.dinner(), f.halves("2026-11-12")); b.Month != (months.Month{Year: 2026, Month: time.December}) {
		t.Fatalf("entry = %+v", b)
	}
}

func TestSplitTransactionMovesToAnotherGroup(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	tx := f.dinner()
	old := f.splitTx(f.jordan, tx, f.halves("2026-11-12"))
	in := f.cabin("2026-11-12", f.jordan)
	b := f.splitTx(f.jordan, tx, in)
	if b.GroupID != in.GroupID || b.ID == old.ID || actual(b) != 6000 {
		t.Fatalf("entry = %+v", b)
	}
	if n := f.count(`split_entries where deleted_at is null`); n != 1 || f.count(`bill_links where entry_id = $1`, b.ID) != 1 {
		t.Fatalf("%d entries", n)
	}
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	if _, err := f.svc.SplitTransaction(f.ctx, f.casey, tx, alone(f.halves("2026-11-12"))); !isNotFound(err) {
		t.Fatalf("Casey, not in Cabin, takes it back = %v", err)
	}
	if err := f.svc.UnsplitTransaction(f.ctx, f.casey, tx); !isNotFound(err) {
		t.Fatalf("Casey, not in Cabin, removes it = %v", err)
	}
}

// TestSplitTransactionRights: splitting takes edit rights on the transaction's
// account and membership of the group.
func TestSplitTransactionRights(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		who  func(f *linkFixture) money.PersonID
		want error
	}{
		"account owner":           {func(f *linkFixture) money.PersonID { return f.jordan }, nil},
		"editor in the group":     {func(f *linkFixture) money.PersonID { f.share(f.everyday, f.casey, accounts.RightsEdit); return f.casey }, nil},
		"viewer in the group":     {func(f *linkFixture) money.PersonID { f.share(f.everyday, f.casey, accounts.RightsView); return f.casey }, accounts.ErrForbidden},
		"group member":            {func(f *linkFixture) money.PersonID { return f.casey }, accounts.ErrNotFound},
		"editor outside":          {func(f *linkFixture) money.PersonID { f.share(f.everyday, f.riley, accounts.RightsEdit); return f.riley }, accounts.ErrNotFound},
		"owner outside the group": {func(f *linkFixture) money.PersonID { f.leave(f.jordan); return f.jordan }, accounts.ErrNotFound},
		"stranger":                {func(f *linkFixture) money.PersonID { return f.riley }, accounts.ErrNotFound},
		"administrator":           {func(*linkFixture) money.PersonID { return 0 }, accounts.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			fresh, tx := f.dinner(), f.dinner()
			b := f.splitTx(f.jordan, tx, f.halves("2026-11-12"))
			who := c.who(f)
			in := f.halves("2026-11-12")
			in.Payer = f.casey
			_, split := f.svc.SplitTransaction(f.ctx, who, fresh, alone(in))
			_, change := f.svc.SplitTransaction(f.ctx, who, tx, alone(in))
			payer := f.scalar(`select payer_id from split_entries where id = $1`, b.ID)
			for op, err := range map[string]error{"split": split, "change": change, "unsplit": f.svc.UnsplitTransaction(f.ctx, who, tx)} {
				if !errors.Is(err, c.want) {
					t.Errorf("%s = %v, want %v", op, err, c.want)
				}
			}
			if c.want == nil {
				return
			}
			if n := f.count(`bill_links`); n != 1 || payer != int64(f.jordan) || f.count(`split_entries where deleted_at is null`) != 1 {
				t.Fatalf("%d links, payer %d", n, payer)
			}
		})
	}
	// The group sees the entry and its transaction, and nothing else of the
	// account.
	f := newLinkFixture(t)
	tx := f.dinner()
	b := f.splitTx(f.jordan, tx, f.halves("2026-11-12"))
	l := f.links(f.casey, b.ID)
	if len(l) != 1 || l[0].Description != "THAI PALACE" || l[0].AccountName != "Everyday" || l[0].Amount != -6000 {
		t.Fatalf("Casey reads %+v", l)
	}
	if _, err := f.svc.GetAccount(f.ctx, f.casey, f.everyday); !isNotFound(err) {
		t.Fatalf("Casey reads the account: %v", err)
	}
	if _, err := f.svc.ReadEntry(f.ctx, f.riley, f.group, b.ID); !isNotFound(err) {
		t.Fatalf("Riley reads the entry: %v", err)
	}
}

// TestSplitHistoryOfThePrivateTime: a change from between two splits that also
// renamed the group's entry is in the group's history as that, and not in the
// bill's own for a member.
func TestSplitHistoryOfThePrivateTime(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	in := f.shared(plumber("2026-11-10"))
	in.Actual = cents(20000)
	b := f.addBill(f.jordan, in)
	_, err := f.svc.EndBillSplit(f.ctx, f.jordan, b.ID)
	f.check(err)
	in = plumber("2026-11-10")
	in.Name = "Plumbing"
	_, err = f.update(f.jordan, b.ID, in)
	f.check(err)
	f.split(f.jordan, b.ID, f.halves("2026-11-10"))
	h := f.billHistory(f.casey, b.ID)
	for _, e := range h {
		if e.Before == nil && e.After == nil {
			t.Fatal("Casey reads a change with nothing in it")
		}
	}
	if len(h) != 3 || len(f.billHistory(f.jordan, b.ID)) != 4 {
		t.Fatalf("Casey reads %d changes, want 3 of the 4", len(h))
	}
	if n := f.count(`history where kind = 'bill.updated'`); n != 1 {
		t.Fatalf("the group's entry has %d changes", n)
	}
}

// held is a bill whose December House paid, with a comment, before Cabin shares
// it from November on. Riley is only in Cabin.
func (f *linkFixture) held(endFirst bool) (int64, splits.SplitInput) {
	f.t.Helper()
	b := f.addBill(f.jordan, utilities("2026-11-10"))
	f.split(f.jordan, b.ID, f.halves("2026-11-10"))
	f.moveTo("2026-12-05")
	_, err := f.changeDue(f.casey, b.ID, "2026-12-10", accounts.DueInput{Actual: cents(14777), Comment: ptr("From the joint account")})
	f.check(err)
	if endFirst {
		_, err := f.svc.EndBillSplit(f.ctx, f.jordan, b.ID)
		f.check(err)
	}
	in := f.cabin("2026-11-10", f.jordan, f.riley)
	f.split(f.jordan, b.ID, in)
	return b.ID, in
}

// said is all that a person reads in the bill's history, the history of the
// group, 0 for none, and their feed.
func (f *linkFixture) said(who money.PersonID, id, group int64) string {
	f.t.Helper()
	entries := f.billHistory(who, id)
	out := ""
	for _, e := range entries {
		out += string(e.Before) + string(e.After)
	}
	if group != 0 {
		page, err := f.sp.ListHistory(f.ctx, who, group, 0, 100)
		f.check(err)
		for _, e := range page.Entries {
			out += string(e.Before) + string(e.After)
		}
	}
	for _, e := range f.feed(who).Entries {
		out += string(e.Before) + string(e.After)
	}
	return out
}

// listed returns the one bill in a person's list.
func (f *linkFixture) listed(who money.PersonID) accounts.BillView {
	f.t.Helper()
	list, err := f.svc.ListBills(f.ctx, who)
	f.check(err)
	if len(list) != 1 {
		f.t.Fatalf("%d bills listed, want 1", len(list))
	}
	return list[0]
}

// TestGroupSeesNoDueOfAnotherGroup: a due date that holds House's entry is
// nowhere for someone who is only in Cabin.
func TestGroupSeesNoDueOfAnotherGroup(t *testing.T) {
	t.Parallel()
	for name, endFirst := range map[string]bool{"moved": false, "split again after the end": true} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			id, in := f.held(endFirst)
			const nov, jan = "2026-11-10 13840 overdue entry 2026-11-10 2026-11 13840", "2027-01-10 13840 notPaid"
			f.wantDues(f.riley, id, nov, jan)
			f.wantDues(f.jordan, id, nov, "2026-12-10 13840/14777 paid entry 2026-12-10 2026-12 13840/14777", jan)
			if e := f.entryAt(id, "2026-12-10"); e.GroupID != f.group {
				t.Fatalf("December = %+v", e)
			}
			for what, change := range map[string]accounts.DueInput{"nothing": {}, "a comment": {Comment: ptr("x")}, "a bad amount": {Actual: cents(0)}} {
				if _, err := f.changeDue(f.riley, id, "2026-12-10", change); !isNotFound(err) {
					t.Errorf("Riley changes %s = %v", what, err)
				}
			}
			if err := f.svc.DeleteBill(f.ctx, f.riley, id); strings.Contains(conflictReason(err), "payment") || conflictReason(err) == "" {
				t.Errorf("Riley deletes the bill = %v", err)
			}

			// The owner's change to December is House's to read.
			_, err := f.changeDue(f.jordan, id, "2026-12-10", accounts.DueInput{Comment: ptr("From the joint savings")})
			f.check(err)
			reads := func() {
				t.Helper()
				said := f.said(f.riley, id, in.GroupID)
				for _, hidden := range []string{"joint", "14777", "2026-12-10"} {
					if strings.Contains(said, hidden) {
						t.Errorf("Riley reads %s in %s", hidden, said)
					}
				}
			}
			reads()
			if n := f.count(`history where group_id = $1 and after->>'comment' = 'From the joint savings'`, f.group); n != 1 {
				t.Errorf("House has %d records of the change", n)
			}
			if said := f.said(f.jordan, id, 0); !strings.Contains(said, "joint savings") {
				t.Errorf("Jordan reads %s", said)
			}

			// December opens again, and is neither Riley's next nor overdue.
			_, err = f.changeDue(f.jordan, id, "2026-12-10", accounts.DueInput{ClearActual: ptr(true)})
			f.check(err)
			f.wantDues(f.riley, id, nov, jan)
			_, err = f.changeDue(f.riley, id, "2026-11-10", accounts.DueInput{Actual: cents(13840)})
			f.check(err)
			f.today("2026-12-20")
			if v := f.listed(f.riley); v.OverdueCount != 0 || v.Next == nil || !v.Next.On.Equal(day("2027-01-10")) {
				t.Errorf("Riley lists %d overdue, next %+v", v.OverdueCount, v.Next)
			}
			if v := f.listed(f.jordan); v.OverdueCount != 1 || !v.Next.On.Equal(day("2026-12-10")) {
				t.Errorf("Jordan lists %d overdue, next %+v", v.OverdueCount, v.Next)
			}
			reads()

			// Who sees only the paying account sees the date and amount.
			f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, id, &f.everyday))
			sam := f.person("Sam")
			f.share(f.everyday, sam, accounts.RightsView)
			f.wantDues(sam, id, "2026-11-10 13840/13840 paid", "2026-12-10 13840 overdue", jan)
			_, dues := f.readBill(sam, id)
			for _, d := range dues {
				if d.Comment != "" {
					t.Errorf("Sam reads %q", d.Comment)
				}
			}
		})
	}
}

// TestSplitStartsAfterADueOfAnotherGroup: the first date a split covers is one
// that no other group holds.
func TestSplitStartsAfterADueOfAnotherGroup(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	id, in := f.held(false)
	f.check(f.svc.RemoveDue(f.ctx, f.riley, id, day("2026-11-10")))
	in.FromOn = day("2026-11-11")
	v := f.split(f.riley, id, in)
	if !v.Split.FromOn.Equal(day("2027-01-10")) || !v.Schedule.First.Equal(day("2027-01-10")) {
		t.Fatalf("the split starts on %s, and the bill on %s", v.Split.FromOn, v.Schedule.First)
	}
	f.wantDues(f.riley, id, "2027-01-10 13840 notPaid")
	if said := f.said(f.riley, id, in.GroupID); strings.Contains(said, "2026-12-10") {
		t.Fatalf("Riley reads %s", said)
	}

	// A split may start on a day with no due date, such as a month's first.
	f.exec(`update bill_splits set from_on = '2026-12-01' where ended_on is null`)
	v, _ = f.readBill(f.riley, id)
	if !v.Schedule.First.Equal(day("2027-01-10")) {
		t.Fatalf("the first date Riley sees is %s", v.Schedule.First)
	}
	next := utilities("2026-12-15")
	next.Revision = v.Revision
	if _, err := f.svc.UpdateBill(f.ctx, f.riley, id, next); validationField(err) != "firstOn" || !strings.Contains(err.Error(), "2027-01-01") {
		t.Fatalf("a first date in December = %v", err)
	}
	in.FromOn, in.Portions = time.Time{}, []money.Portion{{Person: f.jordan, BP: 5000}, {Person: f.riley, BP: 5000}}
	f.split(f.riley, id, in)
	if said := f.said(f.riley, id, in.GroupID); strings.Contains(said, "2026-12-10") {
		t.Fatalf("Riley reads %s", said)
	}
}

// TestCommentOfASplitDueDate: the comment of a due date with an entry is for the
// owner and the entry's group, also after the split ended.
func TestCommentOfASplitDueDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.paidFrom(utilities("2026-10-10"), f.everyday))
	_, err := f.changeDue(f.jordan, b.ID, "2026-10-10", accounts.DueInput{Comment: ptr("Before the split")})
	f.check(err)
	f.split(f.jordan, b.ID, f.halves("2026-11-10"))
	_, err = f.changeDue(f.casey, b.ID, "2026-11-10", accounts.DueInput{Actual: cents(14777), Comment: ptr("From the joint account")})
	f.check(err)
	_, err = f.svc.EndBillSplit(f.ctx, f.jordan, b.ID)
	f.check(err)
	sam := f.person("Sam")
	f.share(f.everyday, sam, accounts.RightsEdit)
	f.share(f.everyday, f.casey, accounts.RightsView)
	for who, want := range map[money.PersonID][]string{
		f.jordan: {"Before the split", "From the joint account", ""},
		f.casey:  {"Before the split", "From the joint account", ""},
		sam:      {"Before the split", "", ""},
	} {
		f.wantComments(who, b.ID, want)
	}
	// The owner's change after the end is the entry's too.
	_, err = f.changeDue(f.jordan, b.ID, "2026-11-10", accounts.DueInput{Comment: ptr("From the joint savings")})
	f.check(err)
	f.wantComments(sam, b.ID, []string{"Before the split", "", ""})
	if d, err := f.changeDue(sam, b.ID, "2026-11-10", accounts.DueInput{}); err != nil || d.Comment != "" {
		t.Fatalf("Sam changes nothing and reads %q, %v", d.Comment, err)
	}
	if said := f.said(sam, b.ID, 0); strings.Contains(said, "joint") || !strings.Contains(said, "Before the split") {
		t.Fatalf("Sam reads %s", said)
	}
	if said := f.said(f.casey, b.ID, f.group); !strings.Contains(said, "joint savings") {
		t.Fatalf("Casey reads %s", said)
	}
}

func (f *linkFixture) wantComments(who money.PersonID, id int64, want []string) {
	f.t.Helper()
	_, dues := f.readBill(who, id)
	var got []string
	for _, d := range dues {
		got = append(got, d.Comment)
	}
	if !slices.Equal(got, want) {
		f.t.Errorf("person %d reads the comments %q, want %q", who, got, want)
	}
}

// TestSplitChangeAfterAPayerLeft: a payment that a running split already covered
// does not stop a change to it.
func TestSplitChangeAfterAPayerLeft(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	id := f.addBill(f.jordan, utilities("2026-11-10")).ID
	_, err := f.changeDue(f.jordan, id, "2026-12-10", accounts.DueInput{Comment: ptr("Early")})
	f.check(err)
	_, err = f.sp.AddMember(f.ctx, f.jordan, f.group, f.riley)
	f.check(err)
	rileys := f.syncedAccount(f.riley, accounts.KindChecking, "Riley checking")
	f.payDue(id, "2026-12-10", f.tx(rileys, "2026-11-14", -13840, "UTILITY"))
	in := f.halves("2026-11-10")
	in.Portions = append(in.Portions, money.Portion{Person: f.riley})
	f.split(f.jordan, id, in)
	f.leave(f.riley)
	in = f.halves("2026-11-10")
	in.Payer = f.casey
	if v := f.split(f.jordan, id, in); v.Split.Payer != f.casey {
		t.Fatalf("split = %+v", v.Split)
	}
	// A new split covers the payment anew.
	_, err = f.svc.EndBillSplit(f.ctx, f.jordan, id)
	f.check(err)
	if _, err := f.svc.SplitBill(f.ctx, f.jordan, id, in); conflictReason(err) != payerOutside {
		t.Fatalf("a new split = %v", err)
	}
}

// TestSplitTransactionIsNotSuggested: no other transaction is suggested for the
// entry of a transaction split alone.
func TestSplitTransactionIsNotSuggested(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	dinner := f.dinner()
	b := f.splitTx(f.jordan, dinner, f.halves("2026-11-12"))
	made, err := f.svc.SplitTransaction(f.ctx, f.jordan, f.dinner(), accounts.TransactionSplit{GroupID: f.group, BillTypeID: f.electric, Name: ptr("Lunch")})
	f.check(err)
	for _, id := range []int64{b.ID, made.ID} {
		if got := f.getBill(id); actual(got) != 6000 || len(f.links(f.jordan, id)) != 1 {
			t.Fatalf("entry = %+v", got)
		}
	}
	f.tx(f.everyday, "2026-11-12", -6000, "THAI PALACE")
	f.suggestRun(f.jordan)
	if s := f.suggestions(f.jordan); len(s) != 0 || f.count(`bill_links`) != 2 {
		t.Fatalf("suggestions = %+v", s)
	}
}

// TestUnlinkOfASplitTransaction: without its transaction the entry goes, so a
// new split does not count twice.
func TestUnlinkOfASplitTransaction(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	tx := f.dinner()
	f.splitTx(f.jordan, tx, f.halves("2026-11-12"))
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
	if n := f.count(`split_entries where deleted_at is null`) + f.count(`bill_links`); n != 0 {
		t.Fatal("the entry or its link is still there")
	}
	if a := f.actions(f.everyday); !slices.Equal(a, []string{accounts.ActionLink, accounts.ActionUnlink}) {
		t.Fatalf("account history = %v", a)
	}
	if got, want := f.groupKinds(), []string{"bill.deleted", "bill.created"}; !slices.Equal(got, want) {
		t.Fatalf("the group's history has %v, want %v", got, want)
	}
	f.splitTx(f.jordan, tx, f.halves("2026-11-12"))
	if got := f.month(2026, time.November).Transfers; len(got) != 1 || got[0] != (money.Transfer{From: f.casey, To: f.jordan, Amount: 3000}) {
		t.Fatalf("transfers = %+v, want $30 from Casey", got)
	}
	f.settle("2026-11-01")
	if err := f.svc.Unlink(f.ctx, f.jordan, tx); conflictReason(err) != monthSettled {
		t.Fatalf("in a settled month = %v", err)
	}
	if n := f.count(`split_entries where deleted_at is null`); n != 1 || f.count(`bill_links`) != 1 {
		t.Fatalf("%d entries", n)
	}
}

// TestUnlinkOneOfTwo: an entry that has two transactions keeps the other.
func TestUnlinkOneOfTwo(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	tx, tip := f.dinner(), f.tx(f.everyday, "2026-11-12", -1500, "TIP")
	b := f.splitTx(f.jordan, tx, f.halves("2026-11-12"))
	f.exec(`insert into bill_links (entry_id, transaction_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name)
		values ($1, $2, $3, '2026-11-12', -1500, 'TIP', 'Everyday')`, b.ID, tip, int64(f.jordan))
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
	if got := f.getBill(b.ID); actual(got) != 1500 || len(f.links(f.jordan, b.ID)) != 1 {
		t.Fatalf("entry = %+v", got)
	}
}

// TestSplitNeedsDollars: groups count in US dollars, so nothing in another
// currency can be split, and a refusal stores nothing.
func TestSplitNeedsDollars(t *testing.T) {
	t.Parallel()
	const billOnly, paymentOnly = "Only a bill in US dollars can be split.", "Only a payment in US dollars can be split."
	for name, c := range map[string]struct {
		do            func(f *linkFixture, euros int64) error
		field, reason string
	}{
		"a bill": {func(f *linkFixture, euros int64) error {
			_, err := f.svc.SplitBill(f.ctx, f.jordan, f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), euros)).ID, f.halves("2026-11-20"))
			return err
		}, "", billOnly},
		"a new bill": {func(f *linkFixture, euros int64) error {
			_, err := f.svc.CreateBill(f.ctx, f.jordan, f.shared(f.paidFrom(phone("2026-11-20"), euros)))
			return err
		}, "paidFromAccountId", ""},
		"a new bill that another pays": {func(f *linkFixture, euros int64) error {
			in := f.shared(f.paidFrom(phone("2026-11-20"), euros))
			in.Split.Payer = f.casey
			_, err := f.svc.CreateBill(f.ctx, f.jordan, in)
			return err
		}, "paidFromAccountId", ""},
		"a transaction": {func(f *linkFixture, euros int64) error {
			_, err := f.svc.SplitTransaction(f.ctx, f.jordan, f.tx(euros, "2026-11-12", -9000, "CAFE"), alone(f.halves("2026-11-12")))
			return err
		}, "", paymentOnly},
		"a named entry of a transaction": {func(f *linkFixture, euros int64) error {
			_, err := f.svc.SplitTransaction(f.ctx, f.jordan, f.tx(euros, "2026-11-12", -9000, "CAFE"), accounts.TransactionSplit{GroupID: f.group, BillTypeID: f.electric, Name: ptr("Lunch")})
			return err
		}, "", paymentOnly},
		"a new bill of a transaction": {func(f *linkFixture, euros int64) error {
			_, err := f.svc.CreateBillFromTransaction(f.ctx, f.jordan, f.tx(euros, "2026-11-12", -9000, "CAFE"), f.shared(phone("2026-11-12")))
			return err
		}, "", paymentOnly},
		"a new bill of a transaction, paid from euros": {func(f *linkFixture, euros int64) error {
			_, err := f.svc.CreateBillFromTransaction(f.ctx, f.jordan, f.tx(euros, "2026-11-12", -9000, "CAFE"), f.paidFrom(f.shared(phone("2026-11-12")), euros))
			return err
		}, "", paymentOnly},
		"a new bill of a transaction, paid from dollars": {func(f *linkFixture, euros int64) error {
			_, err := f.svc.CreateBillFromTransaction(f.ctx, f.jordan, f.tx(euros, "2026-11-12", -9000, "CAFE"), f.paidFrom(f.shared(phone("2026-11-12")), f.everyday))
			return err
		}, "", paymentOnly},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			euros := f.syncedAccount(f.jordan, accounts.KindChecking, "Euros")
			f.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
			err := c.do(f, euros)
			if validationField(err) != c.field || conflictReason(err) != c.reason {
				t.Errorf("error = %v", err)
			}
			if c.field != "" && !strings.Contains(validationMessage(err), "US dollars") {
				t.Errorf("message = %q", validationMessage(err))
			}
			if n := f.count(`bill_splits`) + f.count(`split_entries`); n != 0 {
				t.Errorf("%d splits and entries", n)
			}
		})
	}
}

// TestSplitPaidFromDollars: a split bill is never paid from an account in
// another currency, whoever pays it.
func TestSplitPaidFromDollars(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	euros := f.syncedAccount(f.jordan, accounts.KindChecking, "Euros")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	bill := f.addBill(f.jordan, f.shared(f.paidFrom(phone("2026-11-20"), f.everyday))).ID
	if _, err := f.update(f.jordan, bill, f.paidFrom(phone("2026-11-20"), euros)); validationField(err) != "paidFromAccountId" {
		t.Errorf("a change of the bill = %v", err)
	}
	if err := f.svc.SetSplitPaidFrom(f.ctx, f.jordan, bill, &euros); validationField(err) != "paidFromAccountId" {
		t.Errorf("Paid from = %v", err)
	}
	// The owner's own pick turned to euros under a split that runs. The split
	// goes on, and never takes that account.
	f.exec(`update accounts set currency = 'EUR' where id = $1`, f.everyday)
	in := f.halves("2026-11-20")
	in.Payer = f.casey
	f.split(f.jordan, bill, in)
	in.Payer = f.jordan
	if _, err := f.svc.SplitBill(f.ctx, f.jordan, bill, f.cabin("2026-11-20", f.jordan)); conflictReason(err) != "Only a bill in US dollars can be split." {
		t.Errorf("a move to another group = %v", err)
	}
	if v := f.split(f.jordan, bill, in); v.PaidFrom != nil || v.Currency != "USD" || !v.Can.Split {
		t.Errorf("paid from %v in %s, can split %v", v.PaidFrom, v.Currency, v.Can.Split)
	}
}

// TestSplitPayerInEuros: when the account that a split names turned to another
// currency, the bill moves to no other group either.
func TestSplitPayerInEuros(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.shared(f.paidFrom(phone("2026-11-20"), f.everyday))).ID
	f.exec(`update bills set paid_from_account_id = null where id = $1`, bill)
	f.exec(`update bill_splits set paid_from_account_id = $2 where bill_id = $1`, bill, f.everyday)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, f.everyday)
	if _, err := f.svc.SplitBill(f.ctx, f.jordan, bill, f.cabin("2026-11-20", f.jordan)); conflictReason(err) != "Only a bill in US dollars can be split." {
		t.Errorf("a move to another group = %v", err)
	}
}

// TestSplitTransactionInEuros: the split a transaction in another currency already
// has can change and end, and cannot move to another group.
func TestSplitTransactionInEuros(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	tx := f.dinner()
	entry := f.splitTx(f.jordan, tx, f.halves("2026-11-12"))
	f.exec(`update accounts set currency = 'EUR' where id = $1`, f.everyday)
	in := f.halves("2026-11-12")
	in.Payer = f.casey
	if got := f.splitTx(f.jordan, tx, in); got.ID != entry.ID || got.Payer != f.casey {
		t.Errorf("changed = %+v", got)
	}
	if _, err := f.svc.SplitTransaction(f.ctx, f.jordan, tx, alone(f.cabin("2026-11-12", f.jordan))); conflictReason(err) != "Only a payment in US dollars can be split." {
		t.Errorf("moved = %v", err)
	}
	if got := f.getBill(entry.ID); got.Payer != f.casey {
		t.Errorf("entry = %+v", got)
	}
	f.check(f.svc.UnsplitTransaction(f.ctx, f.jordan, tx))
}

// TestSplitLoanInEuros: a split loan whose account turned to another currency can
// change its percentages, and cannot move to another group.
func TestSplitLoanInEuros(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, bill := f.splitHomeLoan()
	f.exec(`update accounts set currency = 'EUR' where id = $1`, loan)
	v, _ := f.readBill(f.jordan, bill)
	if !v.Can.Split {
		t.Error("the split cannot be changed")
	}
	in := f.halves(v.Split.FromOn.Format(time.DateOnly))
	in.Portions = []money.Portion{{Person: f.jordan, BP: 7000}, {Person: f.casey, BP: 3000}}
	if v = f.split(f.jordan, bill, in); v.Split.Portions[0].BP != 7000 {
		t.Errorf("split = %+v", v.Split)
	}
	if _, err := f.svc.SplitBill(f.ctx, f.jordan, bill, f.cabin("2026-11-20", f.jordan)); conflictReason(err) != "Only a payment in US dollars can be split." {
		t.Errorf("a move to another group = %v", err)
	}
}

// TestSplitBillKeepsTheRest: with KeepRest a change of a split names only what changes.
// The bill as it is under the lock gives the rest.
func TestSplitBillKeepsTheRest(t *testing.T) {
	t.Parallel()
	for name, first := range map[string]func(f *linkFixture) int64{
		"entered bill":  func(f *linkFixture) int64 { return f.addBill(f.jordan, phone("2026-12-15")).ID },
		"account's own": func(f *linkFixture) int64 { return f.billOf(f.homeLoan()) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			id := first(f)
			f.split(f.jordan, id, f.halves("2026-12-15"))
			water := f.billType("Water", money.Portion{Person: f.jordan, BP: 7000}, money.Portion{Person: f.casey, BP: 3000})
			want := func(what string, in splits.SplitInput, billType int64, payer money.PersonID, jordan money.BasisPoints) {
				t.Helper()
				in.KeepRest = true
				sp := f.split(f.jordan, id, in).Split
				if sp.GroupID != f.group || sp.BillTypeID != billType || sp.Payer != payer || sp.Portions[0].BP != jordan || !sp.FromOn.Equal(day("2026-12-15")) {
					t.Errorf("%s = %+v", what, sp)
				}
			}
			want("nothing", splits.SplitInput{}, f.electric, f.jordan, 5000)
			want("the payer", splits.SplitInput{Payer: f.casey}, f.electric, f.casey, 5000)
			want("another type brings its percentages", splits.SplitInput{GroupID: f.group, BillTypeID: water}, water, f.casey, 7000)
			want("percentages", splits.SplitInput{Portions: []money.Portion{{Person: f.jordan, BP: 1000}, {Person: f.casey, BP: 9000}}}, water, f.casey, 1000)
			want("the same type", splits.SplitInput{BillTypeID: water}, water, f.casey, 1000)

			// Another group's split has nothing to keep.
			in := splits.SplitInput{GroupID: f.cabin("2026-12-15", f.jordan).GroupID, KeepRest: true}
			if _, err := f.svc.SplitBill(f.ctx, f.jordan, id, in); validationField(err) != "billTypeId" {
				t.Errorf("another group = %v", err)
			}
		})
	}
	t.Run("no split", func(t *testing.T) {
		f := newLinkFixture(t)
		id := f.addBill(f.jordan, phone("2026-12-15")).ID
		if _, err := f.svc.SplitBill(f.ctx, f.jordan, id, splits.SplitInput{KeepRest: true, FromOn: day("2026-12-15")}); validationField(err) != "groupId" {
			t.Errorf("no group = %v", err)
		}
	})
}

// TestViewsNamePeople: every answer with a split names the payer and those with a
// percentage, whom the reader may see through the group.
func TestViewsNamePeople(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	want := func(what string, people []splits.Member) {
		t.Helper()
		var names []string
		for _, p := range people {
			names = append(names, p.Name)
		}
		slices.Sort(names)
		if !slices.Equal(names, []string{"Casey", "Jordan"}) {
			t.Errorf("%s names %v", what, names)
		}
	}
	v := f.addBill(f.jordan, f.shared(phone("2026-11-20")))
	want("a new bill", v.People)
	want("a split bill", f.split(f.jordan, v.ID, f.halves("2026-11-20")).People)
	list, err := f.svc.ListBills(f.ctx, f.casey)
	f.check(err)
	want("the list", list[0].People)
	d, err := f.changeDue(f.casey, v.ID, "2026-11-20", accounts.DueInput{Actual: cents(6500)})
	f.check(err)
	want("a due date", d.People)
	e, err := f.svc.SplitTransaction(f.ctx, f.jordan, f.dinner(), alone(f.halves("2026-11-12")))
	f.check(err)
	want("a transaction", e.People)
	if e.Opens.TransactionID == nil || len(e.Links) != 1 {
		t.Errorf("a transaction opens %+v, links %+v", e.Opens, e.Links)
	}
	if v := f.addBill(f.jordan, phone("2026-12-20")); len(v.People) != 0 {
		t.Errorf("a bill of one's own names %+v", v.People)
	}
}

// TestBillTypeUseCount: a type counts each split a person made once. A bill's
// entries add nothing, and a deleted bill takes its split with it. A split with no
// entries left, which makes none, does not count.
func TestBillTypeUseCount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	uses := func(want int) {
		t.Helper()
		list, err := f.sp.ListBillTypes(f.ctx, f.jordan, f.group)
		f.check(err)
		if i := slices.IndexFunc(list, func(bt splits.BillType) bool { return bt.ID == f.electric }); list[i].UseCount != want {
			t.Fatalf("use count = %d, want %d", list[i].UseCount, want)
		}
	}
	sp := splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan}
	uses(0)
	f.monthly(f.jordan, "Power", 9000, "2026-09-20", sp)
	uses(1)
	once := f.oneTime(f.jordan, accounts.BillInput{Name: "Repair", Expected: 5000, FirstOn: day("2026-11-20")}, sp)
	uses(2)
	f.check(f.svc.DeleteBill(f.ctx, f.jordan, *once.BillID))
	uses(1)
	// Only a deleted entry is left of a bill due once.
	gone := f.oneTime(f.jordan, accounts.BillInput{Name: "Repair", Expected: 5000, FirstOn: day("2026-11-20")}, sp)
	uses(2)
	f.exec(`update split_entries set deleted_at = now() where id = $1`, gone.ID)
	uses(1)
	// A split that ended counts for what it left: the paid month.
	power := f.scalar(`select id from bills where expected_cents = 9000`)
	f.exec(`update bill_dues set actual_cents = 9000 where bill_id = $1 and scheduled_on = '2026-09-20'`, power)
	f.exec(`update split_entries e set actual_cents = 9000 from bill_dues d where d.id = e.bill_due_id and d.bill_id = $1 and d.scheduled_on = '2026-09-20'`, power)
	_, err := f.svc.EndBillSplit(f.ctx, f.casey, power)
	f.check(err)
	uses(1)
	f.exec(`update split_entries set deleted_at = now() where deleted_at is null`)
	uses(0)
}
