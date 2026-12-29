package accounts_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// dueRows returns the due dates among an account's transactions, as a person reads
// them: "date amount name", with "bill" when it opens one.
func (f *linkFixture) dueRows(who money.PersonID, account int64) []string {
	f.t.Helper()
	out := []string{}
	for _, x := range f.transactions(who, account) {
		if x.BillDue != (x.ID == 0) || x.BillID != nil && !x.BillDue || (x.BillID == nil) != (x.ScheduledOn == nil) {
			f.t.Fatalf("row = %+v", x)
		}
		if !x.BillDue {
			continue
		}
		s := fmt.Sprintf("%s %d %s", x.PostedOn.Format("01-02"), x.Amount, x.Description)
		if x.BillID != nil {
			s += " bill"
		}
		out = append(out, s)
	}
	return out
}

// TestSplitBillRowsOnAnAccount: the due dates of a split bill are on the account that
// its payer picked, for a member of the group with the bill, and for anyone else who
// sees the account as a Split bill. The balance and the finance day stay as they are.
func TestSplitBillRowsOnAnAccount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsView)
	f.share(f.everyday, f.riley, accounts.RightsView)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	bill := f.addBill(f.jordan, f.shared(f.paidFrom(phone("2026-11-10"), f.everyday))).ID
	f.addBill(f.jordan, f.shared(utilities("2026-11-12"))) // no pick, so on no account
	want := []string{"12-10 -6500 Phone bill", "11-10 -6500 Phone bill"}
	for _, who := range []money.PersonID{f.jordan, f.casey} {
		if got := f.dueRows(who, f.everyday); !slices.Equal(got, want) {
			t.Errorf("%d reads %v, want %v", who, got, want)
		}
	}
	if got := f.dueRows(f.riley, f.everyday); !slices.Equal(got, []string{"12-10 -6500 Split bill", "11-10 -6500 Split bill"}) {
		t.Errorf("Riley reads %v", got)
	}

	// Another pick moves it. One that can no longer pay has none.
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, bill, &savings))
	if a, b := f.dueRows(f.jordan, f.everyday), f.dueRows(f.jordan, savings); len(a) != 0 || !slices.Equal(b, want) {
		t.Errorf("after another pick Everyday has %v and Savings %v", a, b)
	}
	f.exec(`update accounts set hidden = true where id = $1`, savings)
	if got := f.dueRows(f.jordan, savings); len(got) != 0 {
		t.Errorf("a hidden account has %v", got)
	}
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, bill, &f.everyday))

	// A paid one goes, and the next one shows.
	f.must(f.changeDue(f.casey, bill, "2026-11-10", accounts.DueInput{Actual: cents(6500)}))
	if got := f.dueRows(f.casey, f.everyday); !slices.Equal(got, []string{"12-10 -6500 Phone bill"}) {
		t.Errorf("once paid Casey reads %v", got)
	}
	// So does one marked Paid another way.
	f.must(f.changeDue(f.casey, bill, "2026-12-10", accounts.DueInput{Closed: ptr(true)}))
	if got := f.dueRows(f.casey, f.everyday); slices.Contains(got, "12-10 -6500 Phone bill") {
		t.Errorf("once Paid another way Casey reads %v", got)
	}
}

// TestEndedSplitRowsOnAnAccount: an unpaid entry of a split that ended stays on the
// account its payer picked, by the entry's name and without the bill for a member.
// What the owner's bill has after that is private.
func TestEndedSplitRowsOnAnAccount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsView)
	bill, id := f.endedPhone()
	f.exec(`update bill_splits set paid_from_account_id = $1`, f.everyday)
	f.must(f.changeEntry(f.casey, id, accounts.EntryUpdate{ClearActual: true}))
	in := phone("2026-10-10")
	in.Name = "Surprise trip"
	f.must(f.update(f.jordan, bill, in))
	if got := f.dueRows(f.jordan, f.everyday); !slices.Equal(got, []string{"10-10 -6500 Phone bill"}) {
		t.Errorf("Jordan reads %v", got)
	}
	if got := f.dueRows(f.casey, f.everyday); !slices.Equal(got, []string{"10-10 -6500 Split bill"}) {
		t.Errorf("Casey reads %v", got)
	}
	// The owner's own Paid from is for the rest of the bill, once each.
	in.PaidFrom = &f.everyday
	f.must(f.update(f.jordan, bill, in))
	if got := f.dueRows(f.jordan, f.everyday); !slices.Equal(got, []string{"12-10 -6500 Surprise trip bill", "11-10 -6500 Surprise trip bill", "10-10 -6500 Phone bill"}) {
		t.Errorf("with the bill's own account Jordan reads %v", got)
	}
}

// TestSplitBillRowsPage: a page never repeats or drops a Split bill, which has no ID to
// name it.
func TestSplitBillRowsPage(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.share(f.everyday, f.riley, accounts.RightsView)
	for range 3 {
		f.addBill(f.jordan, f.shared(f.paidFrom(phone("2026-11-10"), f.everyday)))
	}
	f.tx(f.everyday, "2026-11-10", -700, "COFFEE")
	f.tx(f.everyday, "2026-11-09", -700, "COFFEE")
	for limit := 1; limit <= 9; limit++ {
		rows := 0
		var after *accounts.TxCursor
		for {
			page, next, err := f.svc.TransactionPage(f.ctx, f.riley, f.everyday, nil, nil, after, limit)
			f.check(err)
			rows += len(page)
			if after = next; next == nil {
				break
			}
		}
		if rows != 8 {
			t.Errorf("pages of %d have %d rows, want 8", limit, rows)
		}
	}
}

// TestLinkNamesItsBill: a payment has its bill for whoever can open it, and says when
// the bill can still be split. A transaction split alone has a kind of its own.
func TestLinkNamesItsBill(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.share(f.everyday, f.riley, accounts.RightsEdit)
	link := func(who money.PersonID, tx int64) accounts.LinkSummary {
		t.Helper()
		l := f.txList(who, f.everyday)[tx].Links
		if len(l) != 1 {
			t.Fatalf("links = %+v", l)
		}
		return l[0]
	}
	want := func(name string, l accounts.LinkSummary, kind string, bill int64, on string, can bool) {
		t.Helper()
		if l.Kind != kind || l.CanSplit != can || (l.BillID != nil) != (bill != 0) || bill != 0 && *l.BillID != bill ||
			(l.ScheduledOn != nil) != (on != "") || on != "" && !l.ScheduledOn.Equal(day(on)) {
			t.Errorf("%s = %+v", name, l)
		}
	}
	private := f.addBill(f.jordan, phone("2026-11-10")).ID
	tx := f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO")
	f.linkDue(f.jordan, tx, private, "2026-11-10")
	want("a private bill's", link(f.jordan, tx), "bill", private, "2026-11-10", true)
	want("a private bill's for Casey", link(f.casey, tx), "bill", 0, "", false)

	shared := f.addBill(f.jordan, f.shared(utilities("2026-11-10"))).ID
	paid := f.tx(f.everyday, "2026-11-11", -13840, "CITY UTIL")
	f.linkDue(f.jordan, paid, shared, "2026-11-10")
	for _, who := range []money.PersonID{f.jordan, f.casey} {
		want("a split bill's", link(who, paid), "bill", shared, "2026-11-10", false)
	}
	want("a split bill's for Riley", link(f.riley, paid), "bill", 0, "", false)

	dinner := f.dinner()
	f.splitTx(f.jordan, dinner, f.halves("2026-11-12"))
	want("a split transaction", link(f.jordan, dinner), "split", 0, "", false)
	want("a split transaction for Riley", link(f.riley, dinner), "split", 0, "", false)
	if l := link(f.riley, dinner); l.TargetName != "" || l.EntryID != nil {
		t.Errorf("Riley reads %+v", l)
	}

	loan := f.homeLoan()
	payment := f.pay(loan, "2026-12-10", 185000)
	want("a loan's", link(f.jordan, payment), "payment", f.billOf(loan), "", true)
	want("a loan's for Riley", link(f.riley, payment), "payment", 0, "", false)
	f.split(f.jordan, f.billOf(loan), f.halves("2026-12-15"))
	want("a split loan's", link(f.casey, payment), "payment", f.billOf(loan), "2026-12-15", false)
	visa := f.visa()
	card := f.pay(visa, "2026-12-10", 5000)
	want("a card's", link(f.jordan, card), "payment", f.billOf(visa), "", false)

	// Without a group there is nobody to split with.
	g := newLinkFixture(t)
	g.leave(g.jordan)
	alone := g.addBill(g.jordan, phone("2026-11-10")).ID
	tx = g.tx(g.everyday, "2026-11-10", -6500, "PHONE CO")
	g.linkDue(g.jordan, tx, alone, "2026-11-10")
	if l, _ := summary(g.txList(g.jordan, g.everyday)[tx], "bill"); l.BillID == nil || l.CanSplit {
		t.Errorf("without a group = %+v", l)
	}
}

// TestPayItemNamesTheDueDate: the finance day names a due date whose day was moved by
// its day on the schedule, before and after it is paid.
func TestPayItemNamesTheDueDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	private := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday)).ID
	shared := f.addBill(f.jordan, f.shared(f.paidFrom(utilities("2026-11-21"), f.everyday))).ID
	on := map[int64]string{private: "2026-11-20", shared: "2026-11-21"}
	for id, scheduled := range on {
		f.must(f.changeDue(f.jordan, id, scheduled, accounts.DueInput{On: ptr(day("2026-11-23"))}))
	}
	check := func(when string) {
		t.Helper()
		n := 0
		for _, it := range f.panelDay(f.financeDay(f.jordan, ""), f.jordan).ToPay {
			if it.BillID == nil {
				continue
			}
			n++
			if it.ScheduledOn == nil || !it.ScheduledOn.Equal(day(on[*it.BillID])) || !it.On.Equal(day("2026-11-23")) {
				t.Errorf("%s: %+v", when, it)
			}
		}
		if n != 2 {
			t.Errorf("%s: %d payments", when, n)
		}
	}
	check("unpaid")
	f.linkDue(f.jordan, f.tx(f.everyday, "2026-11-15", -6500, "PHONE CO"), private, on[private])
	check("paid")
}

// TestStoppedBillStillOwesEntries: a stopped bill with a missed date still has to make
// its entry, so its bill type and the people in its split stay until then, and new
// percentages of the type reach it.
func TestStoppedBillStillOwesEntries(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.shared(phone("2026-12-10"))).ID
	f.leave(f.casey)
	f.today("2027-01-05")
	f.check(f.svc.StopBill(f.ctx, f.jordan, bill))
	if n := f.count(`split_entries`); n != 0 {
		t.Fatalf("%d entries before the percentages fit", n)
	}
	f.exec(`insert into group_members (group_id, person_id) values ($1, $2)`, f.group, int64(f.casey))
	if err := f.sp.ArchiveBillType(f.ctx, f.jordan, f.group, f.electric); err == nil {
		t.Error("its bill type was archived")
	}
	if _, err := f.sp.RemoveMember(f.ctx, f.jordan, f.group, f.casey); err == nil {
		t.Error("Casey, who has a share, was removed")
	}
	if _, err := f.sp.RemoveMember(f.ctx, f.casey, f.group, f.jordan); err == nil {
		t.Error("Jordan, who pays, was removed")
	}

	f.leave(f.casey)
	f.must(f.sp.UpdateBillType(f.ctx, f.jordan, f.group, f.electric, "Electric", []money.Portion{{Person: f.jordan, BP: 10000}}))
	f.generate()
	f.wantDues(f.jordan, bill, "2026-12-10 6500 overdue entry 2026-12-10 2026-12 6500")
}

// TestDeleteHidesWhatTheOwnerKeeps: a member cannot delete a bill on which the owner
// has a payment of their own, and the refusal does not say that it is there.
func TestDeleteHidesWhatTheOwnerKeeps(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, id := f.endedPhone()
	f.split(f.jordan, bill, f.cabinWith(f.casey, "2026-10-10"))
	f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, id))
	if _, ok := f.dueSeen(f.casey, bill, "2026-10-10"); ok {
		t.Fatal("Casey sees the owner's due date")
	}
	f.exec(`update split_entries set deleted_at = now()`)
	f.exec(`update bill_dues set deleted_at = now() where scheduled_on > '2026-10-10'`)
	v, _ := f.readBill(f.casey, bill)
	if err := f.svc.DeleteBill(f.ctx, f.casey, bill); v.Can.Delete || conflictReason(err) == "" || conflictReason(err) == "This bill has a payment, so it cannot be deleted. Stop it instead." {
		t.Errorf("Casey deletes it: %v, offered %v", err, v.Can.Delete)
	}
}

// cabinWith is a split from from on with a new group of Jordan and who.
func (f *linkFixture) cabinWith(who money.PersonID, from string) splits.SplitInput {
	f.t.Helper()
	return f.cabin(from, f.jordan, who)
}

// TestHistoryHasPayerAndType: a due date's new payer alone, and its new type alone,
// is a change in the bill's own history.
func TestHistoryHasPayerAndType(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	same := f.billType("Water", money.Portion{Person: f.jordan, BP: 6000}, money.Portion{Person: f.casey, BP: 4000})
	bill := f.addBill(f.jordan, f.shared(phone("2026-11-10"))).ID
	for key, c := range map[string]struct {
		in   splits.EntryChange
		want float64
	}{
		"payerId":    {splits.EntryChange{Payer: &f.casey}, float64(f.casey)},
		"billTypeId": {splits.EntryChange{BillTypeID: &same}, float64(same)},
	} {
		n := len(f.billHistory(f.jordan, bill))
		f.must(f.changeDue(f.casey, bill, "2026-11-10", accounts.DueInput{Split: c.in}))
		h := f.billHistory(f.jordan, bill)
		if len(h) != n+1 || h[0].Action != splits.KindSharedDue {
			t.Fatalf("%s: %d changes, newest %s", key, len(h)-n, h[0].Action)
		}
		before, _ := rec(t, h[0].Before, "split").(map[string]any)
		after, _ := rec(t, h[0].After, "split").(map[string]any)
		if after[key] != c.want || before[key] == after[key] {
			t.Errorf("%s: %v became %v", key, before, after)
		}
	}
}

// TestPaidSplitBillInHistory: a split bill that is paid when it is added gives the
// group one line for the bill and one for its payment.
func TestPaidSplitBillInHistory(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	in := f.shared(plumber("2026-11-10"))
	in.Actual = cents(9000)
	f.addBill(f.jordan, in)
	if got := f.groupKinds(); !slices.Equal(got[:2], []string{splits.KindBillPaid, splits.KindSharedAdded}) &&
		!slices.Equal(got[:2], []string{splits.KindSharedAdded, splits.KindBillPaid}) {
		t.Errorf("history = %v", got)
	}
	f.addBill(f.jordan, f.shared(phone("2026-11-10")))
	if got := f.groupKinds(); slices.Contains(got[:2], splits.KindBillPaid) {
		t.Errorf("history of an unpaid one = %v", got)
	}
}
