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
	"github.com/ReignBock/myfi/internal/splits"
)

const (
	gone         = "This suggestion no longer applies."
	settledMonth = "This bill's month is settled. Reopen the month to change it."
)

// dueID returns the ID of a bill's stored due date.
func (f *linkFixture) dueID(billID int64, on string) int64 {
	f.t.Helper()
	return f.scalar(`select id from bill_dues where bill_id = $1 and scheduled_on = $2`, billID, day(on))
}

// linkDue links a transaction to a due date, as who.
func (f *linkFixture) linkDue(who money.PersonID, tx, billID int64, on string) {
	f.t.Helper()
	f.check(f.svc.LinkToDue(f.ctx, who, tx, billID, day(on)))
}

// openOn returns the unpaid due dates of a bill as its owner sees them.
func (f *linkFixture) openOn(billID int64) []string {
	f.t.Helper()
	_, dues := f.readBill(money.PersonID(f.scalar(`select owner_id from bills where id = $1`, billID)), billID)
	var out []string
	for _, d := range dues {
		if d.Status == accounts.BillNotPaid || d.Status == accounts.BillOverdue {
			out = append(out, d.On.Format(time.DateOnly))
		}
	}
	return out
}

func (f *linkFixture) wantOpen(billID int64, want ...string) {
	f.t.Helper()
	if got := f.openOn(billID); !slices.Equal(got, want) {
		f.t.Fatalf("unpaid due dates = %v, want %v", got, want)
	}
}

// TestConcurrentLinks: two payments of one split due date that arrive together
// both count.
func TestConcurrentLinks(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, utilities("2026-11-20"))
	f.split(f.jordan, b.ID, f.halves("2026-11-20"))
	txs := []int64{f.tx(f.everyday, "2026-11-14", -6000, "CITY UTIL"), f.tx(f.syncedAccount(f.jordan, accounts.KindChecking, "Second"), "2026-11-15", -7840, "CITY UTIL")}
	errs := make(chan error, len(txs))
	for _, tx := range txs {
		go func() { errs <- f.svc.LinkToDue(f.ctx, f.jordan, tx, b.ID, day("2026-11-20")) }()
	}
	for range txs {
		f.check(<-errs)
	}
	f.wantDues(f.jordan, b.ID, "2026-11-20 13840/13840 paid entry 2026-11-20 2026-11 13840/13840", "2026-12-20 13840 notPaid")
	if n := f.count(`bill_links where bill_due_id = $1`, f.dueID(b.ID, "2026-11-20")); n != 2 {
		t.Fatalf("%d links, want 2", n)
	}
}

// TestLinkAndAcceptTogether: a charge that myFi links and another that a person
// accepts for the same due date at the same moment leave one link.
func TestLinkAndAcceptTogether(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.paidFrom(plumber("2026-11-20"), f.everyday))
	accepted := f.tx(f.everyday, "2026-11-14", -19000, "PLUMBER")
	f.exec(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score) values ($1, $2, 'bill', $3, 90)`,
		accepted, int64(f.jordan), f.dueID(b.ID, "2026-11-20"))
	id := f.only(f.jordan, accepted).ID
	f.exec(`update transactions set amount_cents = -10 where id = $1`, accepted) // so the other is the only fit
	f.tx(f.everyday, "2026-11-15", -20000, "PLUMBER CO")
	errs := make(chan error, 2)
	go func() { errs <- f.svc.SuggestAfterSync(f.ctx, f.conns[f.jordan]) }()
	go func() {
		err := f.svc.Accept(f.ctx, f.jordan, id)
		if reason, ok := isConflict(err); ok && reason == gone || isNotFound(err) {
			err = nil
		}
		errs <- err
	}()
	f.check(<-errs)
	f.check(<-errs)
	if n := f.count(`bill_links`); n != 1 {
		t.Fatalf("%d links, want 1", n)
	}
	f.wantOpen(b.ID)
}

// TestLinkPrivateDue: a private due date takes several transactions, from more
// than one person's accounts, and their total is its actual amount. Once the
// last one is unlinked it is open, with nothing left of the payments.
func TestLinkPrivateDue(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.paidFrom(utilities("2026-11-20"), f.everyday))
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	f.share(caseys, f.jordan, accounts.RightsEdit)
	first, second := f.tx(f.everyday, "2026-11-14", -10000, "CITY UTIL"), f.tx(caseys, "2026-11-15", -3000, "CITY UTIL 2")
	_, err := f.changeDue(f.jordan, b.ID, "2026-11-20", accounts.DueInput{Closed: ptr(true), Comment: ptr("Meter read twice")})
	f.check(err)

	f.linkDue(f.jordan, first, b.ID, "2026-11-20")
	f.wantDues(f.jordan, b.ID, "2026-11-20 13840/10000 paid", "2026-12-20 13840 notPaid")
	f.linkDue(f.jordan, second, b.ID, "2026-11-20")
	f.wantDues(f.jordan, b.ID, "2026-11-20 13840/13000 paid", "2026-12-20 13840 notPaid")
	if err := f.svc.LinkToDue(f.ctx, f.jordan, first, b.ID, day("2026-12-20")); err == nil {
		t.Fatal("linked a transaction twice")
	}
	if _, err := f.changeDue(f.jordan, b.ID, "2026-11-20", accounts.DueInput{Actual: cents(5)}); err == nil {
		t.Fatal("typed over the linked amount")
	}

	f.check(f.svc.Unlink(f.ctx, f.jordan, first))
	f.wantDues(f.jordan, b.ID, "2026-11-20 13840/3000 paid", "2026-12-20 13840 notPaid")
	f.check(f.svc.Unlink(f.ctx, f.jordan, second))
	f.wantDues(f.jordan, b.ID, "2026-11-20 13840 notPaid")
	_, dues := f.readBill(f.jordan, b.ID)
	if d := dues[0]; len(d.Links) != 0 || d.Closed || d.Comment != "Meter read twice" {
		t.Fatalf("due date after both are unlinked = %+v", d)
	}
	if got := f.actions(f.everyday); !slices.Equal(got, []string{accounts.ActionLink, accounts.ActionUnlink}) {
		t.Fatalf("history = %v", got)
	}
}

// TestLinkToDueRights has a case for each person who may not link a transaction
// to a due date, and for each due date that takes none.
func TestLinkToDueRights(t *testing.T) {
	f := newLinkFixture(t)
	f.today("2026-11-05")
	f.share(f.everyday, f.riley, accounts.RightsEdit)
	in := f.paidFrom(utilities("2026-11-10"), f.everyday)
	b := f.addBill(f.jordan, in)
	f.split(f.jordan, b.ID, f.halves("2026-12-10"))
	f.exec(`update bill_splits set paid_from_account_id = $1`, f.everyday)
	caseys, rileys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking"), f.syncedAccount(f.riley, accounts.KindChecking, "Riley checking")
	private := f.addBill(f.casey, f.paidFrom(phone("2026-11-10"), caseys))
	f.share(caseys, f.jordan, accounts.RightsView)
	for name, c := range map[string]struct {
		who     money.PersonID
		account int64
		bill    int64
		on      string
		want    error
	}{
		"a member, from before the split":              {f.casey, caseys, b.ID, "2026-11-10", accounts.ErrNotFound},
		"a member, a date the bill is not due":         {f.casey, caseys, b.ID, "2026-12-11", accounts.ErrNotFound},
		"someone who sees the split without names":     {f.riley, rileys, b.ID, "2026-12-10", accounts.ErrForbidden},
		"someone who sees it, from before the split":   {f.riley, rileys, b.ID, "2026-11-10", accounts.ErrNotFound},
		"someone who only sees the paying account":     {f.jordan, f.everyday, private.ID, "2026-11-10", accounts.ErrForbidden},
		"someone who does not see the bill":            {f.riley, rileys, private.ID, "2026-11-10", accounts.ErrNotFound},
		"an account the person may only look at":       {f.jordan, caseys, b.ID, "2026-12-10", accounts.ErrForbidden},
		"an account the person does not see":           {f.casey, rileys, b.ID, "2026-12-10", accounts.ErrNotFound},
		"the owner, a payment from outside the group":  {f.jordan, 0, b.ID, "2026-12-10", &accounts.ConflictError{Reason: payerOutside}},
		"the owner, a due date from before the split":  {f.jordan, f.everyday, b.ID, "2026-11-10", nil},
		"the owner, a due date that is not split yet":  {f.jordan, f.everyday, b.ID, "2026-12-10", nil},
		"a member, another transaction from elsewhere": {f.casey, caseys, b.ID, "2026-12-10", nil},
	} {
		if c.account == 0 {
			f.share(rileys, f.jordan, accounts.RightsEdit)
			c.account = rileys
		}
		tx := f.tx(c.account, "2026-11-04", -13840, "CITY UTIL")
		err := f.svc.LinkToDue(f.ctx, c.who, tx, c.bill, day(c.on))
		if reason, ok := isConflict(c.want); ok {
			if got, _ := isConflict(err); got != reason {
				t.Errorf("%s: %v, want %s", name, err, reason)
			}
		} else if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if err == nil {
			f.check(f.svc.Unlink(f.ctx, c.who, tx))
		}
	}
	// All of a split due date's payments come from one person.
	f.linkDue(f.jordan, f.tx(f.everyday, "2026-11-04", -10000, "CITY UTIL"), b.ID, "2026-12-10")
	if reason, _ := isConflict(f.svc.LinkToDue(f.ctx, f.casey, f.tx(caseys, "2026-11-04", -3840, "CITY UTIL"), b.ID, day("2026-12-10"))); reason != oneOwner {
		t.Errorf("a second person's payment: %q", reason)
	}
}

// TestLinkSplitDue: the first payment makes its account's owner the payer, also
// of a due date whose month has not started. A settled month takes no payment
// and gives none back.
func TestLinkSplitDue(t *testing.T) {
	f := newLinkFixture(t)
	f.today("2026-11-26")
	b := f.addBill(f.jordan, utilities("2026-11-20"))
	f.split(f.jordan, b.ID, f.halves("2026-11-20"))
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	paid := f.tx(caseys, "2026-11-20", -13900, "CITY UTIL")
	f.linkDue(f.casey, paid, b.ID, "2026-11-20")
	if e := f.entryAt(b.ID, "2026-11-20"); e.Payer != f.casey || *e.Actual != 13900 {
		t.Fatalf("entry = %+v", e)
	}
	early := f.tx(caseys, "2026-11-26", -14000, "CITY UTIL")
	f.linkDue(f.casey, early, b.ID, "2026-12-20")
	if f.entryAt(b.ID, "2026-12-20") != nil {
		t.Fatal("December has an entry in November")
	}
	f.moveTo("2026-12-01")
	if e := f.entryAt(b.ID, "2026-12-20"); e == nil || e.Payer != f.casey || *e.Actual != 14000 || e.Month.String() != "2026-12" {
		t.Fatalf("December's entry = %+v", e)
	}
	f.settle("2026-11-01")
	if reason, _ := isConflict(f.svc.Unlink(f.ctx, f.casey, paid)); reason != settledMonth {
		t.Fatalf("unlink in a settled month: %q", reason)
	}
	if reason, _ := isConflict(f.svc.LinkToDue(f.ctx, f.casey, f.tx(caseys, "2026-11-21", -100, "FEE"), b.ID, day("2026-11-20"))); reason != settledMonth {
		t.Fatalf("link in a settled month: %q", reason)
	}
}

// TestLinkBeforeTheMonth: a payment 5 days before a month starts finds the due
// date on its first day.
func TestLinkBeforeTheMonth(t *testing.T) {
	for name, split := range map[string]bool{"private": false, "split": true} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, f.paidFrom(utilities("2026-12-01"), f.everyday))
			if split {
				f.split(f.jordan, b.ID, f.halves("2026-12-01"))
			}
			f.moveTo("2026-11-26")
			tx := f.tx(f.everyday, "2026-11-26", -13840, "CITY UTIL")
			f.suggestRun(f.jordan)
			if split {
				s := f.only(f.jordan, tx)
				if s.TargetKind != accounts.TargetBill || s.TargetID != f.dueID(b.ID, "2026-12-01") || s.EntryID != nil || s.GroupID == nil ||
					*s.GroupID != f.group || *s.GroupName != "House" || centsOf(s.Share) != 6920 || s.BillID == nil || *s.BillID != b.ID {
					t.Fatalf("suggestion = %+v", s)
				}
				f.check(f.svc.Accept(f.ctx, f.jordan, s.ID))
			}
			f.wantOpen(b.ID, "2027-01-01")
			f.moveTo("2026-12-02")
			want := "2026-12-01 13840/13840 paid"
			if split {
				want += " entry 2026-12-01 2026-12 13840/13840"
			}
			f.wantDues(f.jordan, b.ID, want, "2027-01-01 13840 notPaid")
		})
	}
}

// TestNextSplitDueIsSuggestedNearIt: a covered due date with no split entry yet is
// suggested to a transaction near it, and not to the payment of the month before.
func TestNextSplitDueIsSuggestedNearIt(t *testing.T) {
	f := newLinkFixture(t)
	f.today("2026-12-27")
	b := f.addBill(f.jordan, utilities("2026-12-01"))
	f.split(f.jordan, b.ID, f.halves("2026-12-01"))
	december := f.tx(f.everyday, "2026-12-01", -13840, "CITY UTIL")
	early := f.tx(f.everyday, "2026-12-26", -13840, "CITY UTIL")
	f.suggestRun(f.jordan)
	targets := map[int64][]int64{}
	for _, s := range f.suggestions(f.jordan) {
		targets[s.TransactionID] = append(targets[s.TransactionID], s.TargetID)
	}
	if got := targets[december]; !slices.Equal(got, []int64{f.dueID(b.ID, "2026-12-01")}) {
		t.Fatalf("December's payment is suggested for %v", got)
	}
	if got := targets[early]; !slices.Contains(got, f.dueID(b.ID, "2027-01-01")) {
		t.Fatalf("the early payment is suggested for %v", got)
	}
}

// TestSplitBillNeedsItsSwitch: a split bill never links by itself without the
// person's switch for it, and one that does not repeat has no switch.
func TestSplitBillNeedsItsSwitch(t *testing.T) {
	f := newLinkFixture(t)
	monthly := f.addBill(f.jordan, f.paidFrom(utilities("2026-11-10"), f.everyday))
	f.split(f.jordan, monthly.ID, f.halves("2026-11-10"))
	tx := f.tx(f.everyday, "2026-11-10", -13840, "CITY UTIL")
	f.suggestRun(f.jordan)
	if s := f.only(f.jordan, tx); s.TargetID != f.dueID(monthly.ID, "2026-11-10") || f.count(`bill_links`) != 0 {
		t.Fatalf("suggestion = %+v", s)
	}
	once := f.addBill(f.jordan, f.paidFrom(plumber("2026-11-12"), f.everyday))
	f.split(f.jordan, once.ID, f.halves("2026-11-12"))
	f.trust(f.jordan, accounts.AutoBill, monthly.ID)
	if err := f.svc.SetAutoConfirm(f.ctx, f.jordan, accounts.AutoBill, once.ID, false); !isNotFound(err) {
		t.Fatalf("a switch for a bill that does not repeat: %v", err)
	}
	plumbing := f.tx(f.everyday, "2026-11-12", -20000, "PLUMBER")
	f.exec(`delete from suggestions`)
	f.suggestRun(f.jordan)
	if n := f.count(`bill_links where transaction_id = $1 and automatic`, tx); n != 1 {
		t.Fatal("the switch did not link the bill")
	}
	s := f.only(f.jordan, plumbing)
	f.check(f.svc.Accept(f.ctx, f.jordan, s.ID))
	if n := f.count(`auto_confirm where target_id = $1`, once.ID); s.TargetID != f.dueID(once.ID, "2026-11-12") || n != 0 {
		t.Fatalf("suggestion = %+v, %d streaks", s, n)
	}
}

// TestPrivateBillOutsideItsAccount: a bill with no paying account links by
// itself from any account its owner can edit, but only as the one fit among
// them, and nobody else hears of it. One paid from an account never fits a
// charge on another.
func TestPrivateBillOutsideItsAccount(t *testing.T) {
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	second := f.syncedAccount(f.jordan, accounts.KindChecking, "Second")
	loose := f.addBill(f.jordan, phone("2026-11-12"))
	a, b := f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO"), f.tx(second, "2026-11-11", -6500, "PHONE CO")
	f.suggestRun(f.jordan)
	if n := f.count(`bill_links`); n != 0 {
		t.Fatal("linked with two fits on two accounts")
	}
	for _, tx := range []int64{a, b} {
		if s := f.only(f.jordan, tx); s.TargetID != f.dueID(loose.ID, "2026-11-12") || s.TargetName != "Phone" || s.GroupID != nil ||
			s.BillID == nil || *s.BillID != loose.ID || centsOf(s.TargetAmount) != 6500 || dateText(s.TargetOn) != "2026-11-12" {
			t.Fatalf("suggestion = %+v", s)
		}
	}
	if got := f.suggestions(f.casey); len(got) != 0 {
		t.Fatalf("Casey reads %+v", got)
	}
	f.exec(`delete from transactions where id = $1`, b)
	f.suggestRun(f.jordan)
	f.wantOpen(loose.ID, "2026-12-12")

	other := f.addBill(f.jordan, f.paidFrom(plumber("2026-11-12"), second))
	f.tx(f.everyday, "2026-11-12", -20000, "PLUMBER")
	f.suggestRun(f.jordan)
	f.wantOpen(other.ID, "2026-11-12")
	if n := f.count(`suggestions where state = 'open'`); n != 0 {
		t.Fatalf("%d suggestions for a bill paid from another account", n)
	}
}

// TestRejectedDueStaysRejected: a due date turned down for a charge is not
// suggested for it again and never links to it by itself.
func TestRejectedDueStaysRejected(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.paidFrom(plumber("2026-11-12"), f.everyday))
	a, other := f.tx(f.everyday, "2026-11-10", -20000, "PLUMBER"), f.tx(f.everyday, "2026-11-11", -20000, "PLUMBER")
	f.suggestRun(f.jordan)
	f.check(f.svc.Reject(f.ctx, f.jordan, f.only(f.jordan, a).ID))
	f.exec(`delete from transactions where id = $1`, other)
	f.suggestRun(f.jordan)
	if got := f.suggestions(f.jordan); len(got) != 0 || f.count(`bill_links`) != 0 {
		t.Fatalf("suggestions = %+v, %d links", got, f.count(`bill_links`))
	}
	f.wantOpen(b.ID, "2026-11-12")
	if n := f.count(`auto_confirm`); n != 0 {
		t.Fatal("a private bill has a streak")
	}
}

// TestAddExpectedMakesABill: money out typed ahead is a bill, and the other side
// of a manually added transaction stays an expected one.
func TestAddExpectedMakesABill(t *testing.T) {
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	e, err := f.svc.AddExpected(f.ctx, f.casey, f.everyday, accounts.EntryInput{PostedOn: day("2026-11-20"), Amount: -20000, Description: " Plumber "})
	f.check(err)
	if e.ID != 0 || e.BillID == nil || e.ScheduledOn == nil || !e.ScheduledOn.Equal(day("2026-11-20")) || !e.PostedOn.Equal(day("2026-11-20")) ||
		e.Amount != -20000 || e.Description != "Plumber" || e.Source != accounts.SourceExpected || e.Repeat != accounts.RepeatNone || e.AccountID != f.everyday {
		t.Fatalf("answer = %+v", e)
	}
	v, _ := f.readBill(f.casey, *e.BillID)
	if v.Owner != f.casey || v.Schedule.Repeat != bills.Never || *v.PaidFrom != f.everyday || *v.Expected != 20000 {
		t.Fatalf("bill = %+v", v.Bill)
	}
	f.wantDues(f.jordan, *e.BillID, "2026-11-20 20000 notPaid")
	if n := f.count(`transactions`); n != 0 {
		t.Fatalf("%d transactions", n)
	}
	if rows := f.transactions(f.jordan, f.everyday); len(rows) != 1 || rows[0].ID != 0 || *rows[0].BillID != *e.BillID || rows[0].Amount != -20000 {
		t.Fatalf("rows = %+v", rows)
	}

	for _, c := range []struct {
		field string
		in    accounts.EntryInput
	}{
		{"postedOn", accounts.EntryInput{PostedOn: day("2036-11-20"), Amount: -100, Description: "Far"}},
		{"description", accounts.EntryInput{PostedOn: day("2026-11-20"), Amount: -100, Description: strings.Repeat("a", 81)}},
		{"repeat", accounts.EntryInput{PostedOn: day("2026-11-20"), Amount: -100, Description: "Odd", Repeat: "weekly"}},
	} {
		if _, err := f.svc.AddExpected(f.ctx, f.jordan, f.everyday, c.in); validationField(err) != c.field {
			t.Errorf("%+v: %v, want %s", c.in, err, c.field)
		}
	}
	f.share(f.everyday, f.riley, accounts.RightsView)
	if _, err := f.svc.AddExpected(f.ctx, f.riley, f.everyday, accounts.EntryInput{}); !errors.Is(err, accounts.ErrForbidden) {
		t.Errorf("with view rights: %v", err)
	}
	if _, err := f.svc.AddExpected(f.ctx, f.riley, f.manual(f.jordan, "Cash").ID, accounts.EntryInput{}); !isNotFound(err) {
		t.Errorf("with no rights: %v", err)
	}

	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -50000, "2026-11-01")
	_, err = f.svc.AddEntryBetween(f.ctx, f.jordan, card, f.everyday, accounts.EntryInput{PostedOn: day("2026-11-14"), Amount: 5000, Description: "Payment"})
	f.check(err)
	if n := f.count(`transactions where source = 'expected' and amount_cents = -5000 and other_side_id is not null`); n != 1 || f.count(`bills`) != 1 {
		t.Fatal("the other side of a payment is not an expected transaction")
	}
	deposit := f.expected(f.everyday, "2026-11-25", 5000, "Refund", accounts.RepeatNone)
	if deposit.ID == 0 || deposit.BillID != nil {
		t.Fatalf("deposit = %+v", deposit)
	}
	if _, err := f.svc.UpdateEntry(f.ctx, f.jordan, deposit.ID, accounts.EntryInput{PostedOn: day("2026-11-25"), Amount: -5000, Description: "Refund"}); validationField(err) != "amountCents" {
		t.Fatalf("a deposit turned into money out: %v", err)
	}
}

// TestBillRowsOnAnAccount: an account's list has the unpaid due dates of the
// private bills paid from it: every one so far, then the next. A page never
// repeats or drops one.
func TestBillRowsOnAnAccount(t *testing.T) {
	f := newLinkFixture(t)
	gym := f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Gym", Expected: 4000, FirstOn: day("2026-10-10"), Repeat: bills.Monthly}, f.everyday))
	once := f.addBill(f.jordan, f.paidFrom(plumber("2026-11-10"), f.everyday))
	split := f.addBill(f.jordan, f.paidFrom(utilities("2026-11-10"), f.everyday))
	f.split(f.jordan, split.ID, f.halves("2026-12-10"))
	paid := f.tx(f.everyday, "2026-10-12", -4000, "GYM CLUB")
	f.tx(f.everyday, "2026-11-10", -700, "COFFEE")
	f.linkDue(f.jordan, paid, gym.ID, "2026-10-10")
	f.share(f.everyday, f.casey, accounts.RightsView)
	names := map[int64]string{gym.ID: "gym", once.ID: "once", split.ID: "split"}
	read := func(ts []accounts.Transaction) []string {
		out := []string{}
		for _, x := range ts {
			name := "tx"
			if x.BillID != nil {
				name = names[*x.BillID]
				if x.ID != 0 || x.Source != accounts.SourceExpected || !x.ScheduledOn.Equal(x.PostedOn) {
					t.Fatalf("bill row = %+v", x)
				}
			}
			out = append(out, x.PostedOn.Format("01-02 ")+name)
		}
		return out
	}
	all := []string{"12-10 gym", "11-10 tx", "11-10 gym", "11-10 once", "11-10 split", "10-12 tx"}
	if got := read(f.transactions(f.jordan, f.everyday)); !slices.Equal(got, all) {
		t.Fatalf("Jordan reads %v, want %v", got, all)
	}
	// What the split does not cover is the owner's alone.
	if got := read(f.transactions(f.casey, f.everyday)); slices.Contains(got, "11-10 split") || len(got) != len(all)-1 {
		t.Fatalf("Casey reads %v", got)
	}
	for limit := 1; limit <= len(all); limit++ {
		var got []string
		var after *accounts.TxCursor
		for {
			page, next, err := f.svc.TransactionPage(f.ctx, f.jordan, f.everyday, nil, nil, after, limit)
			f.check(err)
			got = append(got, read(page)...)
			if after = next; next == nil {
				break
			}
		}
		if !slices.Equal(got, all) {
			t.Fatalf("pages of %d = %v, want %v", limit, got, all)
		}
	}
	page, _, err := f.svc.TransactionPage(f.ctx, f.jordan, f.everyday, ptr(day("2026-11-01")), ptr(day("2026-11-30")), nil, 100)
	f.check(err)
	if got := read(page); !slices.Equal(got, all[1:5]) {
		t.Fatalf("November = %v, want %v", got, all[1:5])
	}
}

// TestNewBillFromTransaction: a new bill takes the transaction as the payment
// of its first due date, and is paid from its account.
func TestNewBillFromTransaction(t *testing.T) {
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsView)
	tx := f.tx(f.everyday, "2026-11-09", -6500, "PHONE CO")
	for who, want := range map[money.PersonID]error{f.casey: accounts.ErrForbidden, f.riley: accounts.ErrNotFound} {
		if _, err := f.svc.CreateBillFromTransaction(f.ctx, who, tx, phone("2026-11-09")); !errors.Is(err, want) {
			t.Fatalf("person %d: %v, want %v", who, err, want)
		}
	}
	v, err := f.svc.CreateBillFromTransaction(f.ctx, f.jordan, tx, phone("2026-11-09"))
	f.check(err)
	if v.PaidFrom == nil || *v.PaidFrom != f.everyday || v.Next == nil || !v.Next.On.Equal(day("2026-12-09")) {
		t.Fatalf("bill = %+v", v)
	}
	f.wantDues(f.jordan, v.ID, "2026-11-09 6500/6500 paid", "2026-12-09 6500 notPaid")
	_, err = f.svc.CreateBillFromTransaction(f.ctx, f.jordan, tx, phone("2026-11-09"))
	if _, ok := isConflict(err); !ok || f.count(`bills`) != 1 {
		t.Fatalf("from a linked transaction: %v, %d bills", err, f.count(`bills`))
	}
	if _, err := f.svc.CreateBillFromTransaction(f.ctx, f.jordan, f.tx(f.everyday, "2026-11-09", 6500, "REFUND"), phone("2026-11-09")); !isValidation(err) || f.count(`bills`) != 1 {
		t.Fatalf("from money in: %v", err)
	}
	shared, err := f.svc.CreateBillFromTransaction(f.ctx, f.jordan, f.tx(f.everyday, "2026-11-20", -13900, "CITY UTIL"), f.shared(utilities("2026-11-20")))
	f.check(err)
	if e := f.entryAt(shared.ID, "2026-11-20"); e == nil || *e.Actual != 13900 || e.Payer != f.jordan {
		t.Fatalf("entry = %+v", e)
	}
}

// TestDifferenceOfSeveralPayments: the total of a due date's payments is what
// differs, the newest one asks, and a new amount reaches the later due dates.
func TestDifferenceOfSeveralPayments(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-14"), f.everyday))
	f.share(f.everyday, f.casey, accounts.RightsView)
	first, second := f.tx(f.everyday, "2026-11-13", -4000, "PHONE CO"), f.tx(f.everyday, "2026-11-14", -4000, "PHONE CO")
	f.linkDue(f.jordan, first, b.ID, "2026-11-14")
	if m := f.matchOf(f.jordan, f.everyday, first); m.State != accounts.MatchDifferent || m.Actual != -4000 || m.Difference != 2500 || !m.AmountOffer {
		t.Fatalf("one payment = %+v", m)
	}
	f.linkDue(f.jordan, second, b.ID, "2026-11-14")
	if m := f.matchOf(f.jordan, f.everyday, first); m.State != accounts.MatchDone || m.AmountOffer {
		t.Fatalf("the first of two = %+v", m)
	}
	if m := f.matchOf(f.casey, f.everyday, second); m.State != accounts.MatchDifferent || m.Actual != -8000 || m.Difference != -1500 || m.Undoable ||
		m.Description != "Phone" || m.Repeat != accounts.RepeatMonthly {
		t.Fatalf("the second of two = %+v", m)
	}
	answer := accounts.MatchUpdate{Acknowledge: true, Amount: ptr(accounts.AmountChange)}
	if err := f.svc.AnswerDifference(f.ctx, f.casey, second, answer); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("an answer with view rights: %v", err)
	}
	if _, ok := isConflict(f.svc.AnswerDifference(f.ctx, f.jordan, first, answer)); !ok {
		t.Fatal("answered the first payment")
	}
	f.check(f.svc.AnswerDifference(f.ctx, f.jordan, second, answer))
	f.wantDues(f.jordan, b.ID, "2026-11-14 6500/8000 paid", "2026-12-14 8000 notPaid")
	if m := f.matchOf(f.jordan, f.everyday, second); m.State != accounts.MatchDone {
		t.Fatalf("after the answer = %+v", m)
	}
	h := f.billHistory(f.jordan, b.ID)
	if h[0].Action != splits.KindSharedChanged || rec(t, h[0].After, "expectedCents") != float64(8000) {
		t.Fatalf("the bill's history = %s %s", h[0].Action, h[0].After)
	}
	if _, ok := isConflict(f.svc.AnswerDifference(f.ctx, f.jordan, f.tx(f.everyday, "2026-11-14", -1, "x"), answer)); !ok {
		t.Fatal("answered a transaction with no link")
	}
}

// TestPaymentOfABillOthersCannotSee: someone who sees the paying account but not
// the bill reads neither its name nor its ID, in the list or the history.
func TestPaymentOfABillOthersCannotSee(t *testing.T) {
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	in := phone("2026-11-10")
	in.Name = "Secret gift"
	b := f.addBill(f.jordan, in)
	tx := f.tx(f.everyday, "2026-11-10", -8500, "SHOP")
	f.linkDue(f.jordan, tx, b.ID, "2026-11-10")
	f.check(f.svc.AnswerDifference(f.ctx, f.jordan, tx, accounts.MatchUpdate{Acknowledge: true, Amount: ptr(accounts.AmountChange)}))
	read := func(who money.PersonID) (accounts.Transaction, string) {
		h, err := f.svc.History(f.ctx, who, f.everyday)
		f.check(err)
		text := ""
		for _, e := range h {
			text += string(e.Before) + string(e.After)
		}
		return f.txList(who, f.everyday)[tx], text
	}
	row, text := read(f.jordan)
	if len(row.Links) != 1 || row.Links[0].Kind != "expected" || row.Links[0].TargetName != "Secret gift" || row.Match == nil ||
		!strings.Contains(text, "Secret gift") || !strings.Contains(text, "8500") {
		t.Fatalf("Jordan reads %+v and %s", row, text)
	}
	row, text = read(f.casey)
	if len(row.Links) != 1 || row.Links[0] != (accounts.LinkSummary{Kind: "bill"}) || row.Match != nil {
		t.Fatalf("Casey reads %+v", row)
	}
	if strings.Contains(text, "Secret gift") || strings.Contains(text, "ownBillId") || strings.Contains(text, "6500") {
		t.Fatalf("Casey reads %s", text)
	}
	if err := f.svc.Unlink(f.ctx, f.casey, tx); !isNotFound(err) {
		t.Fatalf("Casey unlinks it: %v", err)
	}
	if _, ok := isConflict(f.svc.AnswerDifference(f.ctx, f.casey, tx, accounts.MatchUpdate{Acknowledge: true})); !ok {
		t.Fatal("Casey answers for it")
	}
}

// TestPaymentOfARemovedAccount: the owner of a private bill keeps reading what a
// payment was after its account is removed, when they saw that account then.
func TestPaymentOfARemovedAccount(t *testing.T) {
	for name, c := range map[string]struct {
		before func(f *linkFixture, acct int64)
		want   string
	}{
		"they saw it":           {func(*linkFixture, int64) {}, "PHONE CO Casey checking"},
		"it was theirs no more": {func(f *linkFixture, acct int64) { f.check(f.svc.Share(f.ctx, f.casey, acct, f.jordan, "")) }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
			f.share(caseys, f.jordan, accounts.RightsEdit)
			f.share(f.everyday, f.riley, accounts.RightsView)
			b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-10"), f.everyday))
			f.linkDue(f.jordan, f.tx(caseys, "2026-11-10", -6500, "PHONE CO"), b.ID, "2026-11-10")
			c.before(f, caseys)
			f.check(f.svc.RemoveAccount(f.ctx, f.casey, caseys))
			for who, want := range map[money.PersonID]string{f.jordan: c.want, f.riley: ""} {
				_, dues := f.readBill(who, b.ID)
				l := dues[0].Links
				if len(l) != 1 || l[0].Amount != -6500 || l[0].TransactionID != nil || strings.TrimSpace(l[0].Description+" "+l[0].AccountName) != want {
					t.Errorf("person %d reads %+v, want %q", who, l, want)
				}
			}
		})
	}
	t.Run("their own account", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-10"), f.everyday))
		f.linkDue(f.jordan, f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO"), b.ID, "2026-11-10")
		f.check(f.svc.RemoveAccount(f.ctx, f.jordan, f.everyday))
		_, dues := f.readBill(f.jordan, b.ID)
		if l := dues[0].Links; len(l) != 1 || l[0].Description != "PHONE CO" || l[0].AccountName != "Everyday" {
			t.Fatalf("Jordan reads %+v", l)
		}
	})
}

// TestLinkLockOrder: a link and an unlink take the group, then the bill, then
// the account.
func TestLinkLockOrder(t *testing.T) {
	link := func(f *linkFixture, bill, tx int64) error {
		return f.svc.LinkToDue(f.ctx, f.jordan, tx, bill, day("2026-11-21"))
	}
	auto := func(f *linkFixture, _, tx int64) error { return f.svc.SuggestLinks(f.ctx, []int64{tx}) }
	unlink := func(f *linkFixture, _, tx int64) error { return f.svc.Unlink(f.ctx, f.jordan, tx) }
	locks := map[string]string{
		"group":   `select 1 from split_groups where id = $1 for update nowait`,
		"bill":    `select 1 from bills where id = $1 for update nowait`,
		"account": `select 1 from accounts where id = $1 for update nowait`,
	}
	for name, c := range map[string]struct {
		held, free    string
		split, linked bool
		run           func(f *linkFixture, bill, tx int64) error
	}{
		"link, group before bill":      {"group", "bill", true, false, link},
		"link, bill before account":    {"bill", "account", false, false, link},
		"myFi, bill before account":    {"bill", "account", false, false, auto},
		"unlink, group before account": {"group", "account", true, true, unlink},
		"unlink, bill before account":  {"bill", "account", false, true, unlink},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, f.paidFrom(utilities("2026-11-21"), f.everyday))
			if c.split {
				f.split(f.jordan, b.ID, f.halves("2026-11-21"))
			}
			charge := f.tx(f.everyday, "2026-11-15", -13840, "CITY UTIL")
			if c.linked {
				f.linkDue(f.jordan, charge, b.ID, "2026-11-21")
			}
			ids := map[string]int64{"group": f.group, "bill": b.ID, "account": f.everyday}
			tx, err := f.db.Begin(f.ctx)
			f.check(err)
			defer func() { _ = tx.Rollback(f.ctx) }()
			_, err = tx.Exec(f.ctx, locks[c.held], ids[c.held])
			f.check(err)
			done := make(chan error, 1)
			go func() { done <- c.run(f, b.ID, charge) }()
			f.waitForLock()
			if _, err := tx.Exec(f.ctx, locks[c.free], ids[c.free]); err != nil {
				t.Errorf("the later lock is taken: %v", err)
				f.check(tx.Rollback(f.ctx))
			} else {
				f.check(tx.Commit(f.ctx))
			}
			f.check(<-done)
			if n := f.count(`bill_links`); (n == 1) == c.linked {
				t.Errorf("%d links after", n)
			}
		})
	}
}

// TestChangeBeforeAnAutomaticLink: myFi checks a due date again once it holds the
// bill, since a person can change the bill while it waits.
func TestChangeBeforeAnAutomaticLink(t *testing.T) {
	for name, change := range map[string]string{
		"nothing":          `select $1::bigint, $2::bigint`,
		"paid another way": `update bill_dues set closed_at = now(), closed_by = (select owner_id from accounts where id = $2) where bill_id = $1`,
		"paid":             `update bill_dues set actual_cents = 13840 where bill_id = $1 and $2::bigint > 0`,
		"another account":  `update bills set paid_from_account_id = $2 where id = $1`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, f.paidFrom(utilities("2026-11-21"), f.everyday))
			second := f.syncedAccount(f.jordan, accounts.KindChecking, "Second")
			charge := f.tx(f.everyday, "2026-11-15", -13840, "CITY UTIL")
			tx, err := f.db.Begin(f.ctx)
			f.check(err)
			defer func() { _ = tx.Rollback(f.ctx) }()
			_, err = tx.Exec(f.ctx, `select 1 from bills where id = $1 for update`, b.ID)
			f.check(err)
			done := make(chan error, 1)
			go func() { done <- f.svc.SuggestLinks(f.ctx, []int64{charge}) }()
			f.waitForLock()
			_, err = tx.Exec(f.ctx, change, b.ID, second)
			f.check(err)
			f.check(tx.Commit(f.ctx))
			f.check(<-done)
			if n := f.count(`bill_links`); (n == 1) != (name == "nothing") {
				t.Fatalf("%d links", n)
			}
		})
	}
}

// TestAnswerWithoutTheBill: someone who can edit the account that paid, but only
// see the bill, says Got it. The bill's amount and the link are not theirs.
func TestAnswerWithoutTheBill(t *testing.T) {
	f := newLinkFixture(t)
	second := f.syncedAccount(f.jordan, accounts.KindChecking, "Second")
	b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-14"), second))
	f.share(second, f.casey, accounts.RightsView)
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	paid := f.tx(f.everyday, "2026-11-13", -8000, "PHONE CO")
	f.linkDue(f.jordan, paid, b.ID, "2026-11-14")
	if m := f.matchOf(f.casey, f.everyday, paid); m.State != accounts.MatchDifferent || m.AmountOffer || m.Undoable {
		t.Fatalf("Casey's comparison = %+v", m)
	}
	f.check(f.svc.AnswerDifference(f.ctx, f.casey, paid, accounts.MatchUpdate{Acknowledge: true}))
	if err := f.svc.AnswerDifference(f.ctx, f.casey, paid, accounts.MatchUpdate{Amount: ptr(accounts.AmountChange)}); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("a new amount for the bill: %v", err)
	}
	if err := f.svc.Unlink(f.ctx, f.casey, paid); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("unlink: %v", err)
	}
	f.check(f.svc.AnswerDifference(f.ctx, f.jordan, paid, accounts.MatchUpdate{Amount: ptr(accounts.AmountChange)}))
}
