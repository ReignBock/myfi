package accounts_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/simplefin"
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
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, utilities("2026-11-20"))
	f.split(f.jordan, b.ID, f.halves("2026-11-20"))
	txs := []int64{f.tx(f.everyday, "2026-11-14", -6000, "CITY UTIL"), f.tx(f.syncedAccount(f.jordan, accounts.KindChecking, "Second"), "2026-11-15", -7840, "CITY UTIL")}
	hold, err := f.db.Begin(f.ctx)
	f.check(err)
	defer func() { _ = hold.Rollback(f.ctx) }()
	_, err = hold.Exec(f.ctx, `select 1 from split_groups where id = $1 for update`, f.group)
	f.check(err)
	errs := make(chan error, len(txs))
	for _, tx := range txs {
		go func() { errs <- f.svc.LinkToDue(f.ctx, f.jordan, tx, b.ID, day("2026-11-20")) }()
	}
	f.waitForLocks(2)
	f.check(hold.Commit(f.ctx))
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
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.paidFrom(plumber("2026-11-20"), f.everyday))
	accepted := f.tx(f.everyday, "2026-11-14", -19000, "PLUMBER")
	f.exec(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score) values ($1, $2, 'bill', $3, 90)`,
		accepted, int64(f.jordan), f.dueID(b.ID, "2026-11-20"))
	id := f.only(f.jordan, accepted).ID
	// So the other is the only fit.
	f.exec(`update transactions set amount_cents = -10 where id = $1`, accepted)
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
	t.Parallel()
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
	t.Parallel()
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
		"someone who sees it, from before the split":   {f.riley, rileys, b.ID, "2026-11-10", accounts.ErrForbidden},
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
	t.Parallel()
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

// TestUnlinkOpensASplitBill: once a person unlinks the last transaction of a due date
// that a group splits, it is as it was before the link: overdue, with its payer, and
// nobody owes a share.
func TestUnlinkOpensASplitBill(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T, automatic bool) (f *linkFixture, bill, groceries int64) {
		f = newLinkFixture(t)
		joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
		f.share(joint, f.jordan, accounts.RightsEdit)
		bill = f.addBill(f.jordan, f.shared(utilities("2026-11-10"))).ID
		f.wantEntries(bill, "2026-11-10 13840/- Jordan")
		if automatic {
			f.trust(f.casey, accounts.AutoBill, bill)
			groceries = f.tx(joint, "2026-11-10", -13000, "GREEN BASKET MARKET")
			f.suggestRun(f.casey)
			if n := f.count(`bill_links where transaction_id = $1 and automatic`, groceries); n != 1 {
				t.Fatalf("%d automatic links", n)
			}
			return f, bill, groceries
		}
		groceries = f.tx(joint, "2026-11-10", -13000, "GREEN BASKET MARKET")
		f.linkDue(f.jordan, groceries, bill, "2026-11-10")
		return f, bill, groceries
	}
	for name, automatic := range map[string]bool{"a person's link": false, "an automatic link": true} {
		t.Run(name, func(t *testing.T) {
			f, bill, groceries := setup(t, automatic)
			f.wantEntries(bill, "2026-11-10 13840/13000 Casey")
			f.wantNet(2026, 11, -7800, 7800)
			if n := len(f.billAlerts(f.jordan)); n != 0 {
				t.Fatalf("paid, with %d alerts", n)
			}
			f.check(f.svc.Unlink(f.ctx, f.jordan, groceries))
			f.wantEntries(bill, "2026-11-10 13840/- Jordan")
			f.wantNet(2026, 11, 0, 0)
			if n := len(f.billAlerts(f.jordan)); n != 1 {
				t.Fatalf("open again, with %d alerts", n)
			}
			if v, _ := f.readBill(f.jordan, bill); v.LeftThisMonth != 13840 || v.OverdueCount != 1 {
				t.Fatalf("left this month = %d, %d overdue", v.LeftThisMonth, v.OverdueCount)
			}
			h, err := f.sp.ListHistory(f.ctx, f.jordan, f.group, 0, 50)
			f.check(err)
			if e := h.Entries[0]; e.Actor == nil || e.Actor.ID != f.jordan || e.Kind != splits.KindBillUpdated ||
				rec(t, e.Before, "actualCents") != 13000.0 || rec(t, e.After, "actualCents") != nil || rec(t, e.After, "payerId") != float64(f.jordan) {
				t.Fatalf("history = %s > %s by %v", e.Before, e.After, e.Actor)
			}
			// The right one pays it.
			f.linkDue(f.jordan, f.tx(f.everyday, "2026-11-12", -13840, "CITY UTILITIES"), bill, "2026-11-10")
			f.wantEntries(bill, "2026-11-10 13840/13840 Jordan")
		})
	}
	t.Run("one of two", func(t *testing.T) {
		f, bill, groceries := setup(t, false)
		joint := f.scalar(`select account_id from transactions where id = $1`, groceries)
		f.linkDue(f.jordan, f.tx(joint, "2026-11-11", -840, "CITY UTILITIES"), bill, "2026-11-10")
		f.check(f.svc.Unlink(f.ctx, f.jordan, groceries))
		f.wantEntries(bill, "2026-11-10 13840/840 Casey")
	})
	t.Run("a settled month", func(t *testing.T) {
		f, bill, groceries := setup(t, false)
		f.settle("2026-11-01")
		if reason, _ := isConflict(f.svc.Unlink(f.ctx, f.jordan, groceries)); reason != settledMonth {
			t.Fatalf("unlink = %q", reason)
		}
		f.wantEntries(bill, "2026-11-10 13840/13000 Casey")
	})
	t.Run("without an expected amount", func(t *testing.T) {
		for name, open := range map[string]func(f *linkFixture, tx int64) error{
			"unlinked": func(f *linkFixture, tx int64) error { return f.svc.Unlink(f.ctx, f.jordan, tx) },
			"corrected": func(f *linkFixture, tx int64) error {
				f.exec(`update transactions set amount_cents = 100 where id = $1`, tx)
				return f.svc.FollowAmounts(f.ctx, f.scalar(`select connection_id from accounts where id = $1`, f.everyday))
			},
		} {
			t.Run(name, func(t *testing.T) {
				f := newLinkFixture(t)
				bill := f.addBill(f.jordan, f.shared(plumber("2026-11-10"))).ID
				tx := f.tx(f.everyday, "2026-11-10", -18000, "PLUMBER")
				f.linkDue(f.jordan, tx, bill, "2026-11-10")
				for _, sql := range []string{`update bills set expected_cents = null`, `update bill_dues set expected_cents = null`, `update split_entries set expected_cents = null`} {
					f.exec(sql)
				}
				f.check(open(f, tx))
				f.wantEntries(bill, "2026-11-10 18000/- Jordan")
				if v, _ := f.readBill(f.jordan, bill); centsOf(v.Expected) != 18000 {
					t.Fatalf("the bill expects %d, want 18000", centsOf(v.Expected))
				}
			})
		}
	})
}

// TestLinkBeforeTheMonth: a payment 5 days before a month starts finds the due
// date on its first day.
func TestLinkBeforeTheMonth(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// TestAddExpectedTakesMoneyIn: money to pay is a bill, and the other side of a
// manually added transaction is an expected one.
func TestAddExpectedTakesMoneyIn(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	out := accounts.EntryInput{PostedOn: day("2026-11-20"), Amount: -20000, Description: "Plumber"}
	if _, err := f.svc.AddExpected(f.ctx, f.casey, f.everyday, out); validationField(err) != "amountCents" {
		t.Fatalf("money out: %v", err)
	}
	if n := f.count(`transactions`) + f.count(`bills`); n != 0 {
		t.Fatalf("%d rows from a refused one", n)
	}
	f.share(f.everyday, f.riley, accounts.RightsView)
	if _, err := f.svc.AddExpected(f.ctx, f.riley, f.everyday, out); !errors.Is(err, accounts.ErrForbidden) {
		t.Errorf("with view rights: %v", err)
	}
	if _, err := f.svc.AddExpected(f.ctx, f.riley, f.manual(f.jordan, "Cash").ID, out); !isNotFound(err) {
		t.Errorf("with no rights: %v", err)
	}

	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -50000, "2026-11-01")
	_, err := f.svc.AddEntryBetween(f.ctx, f.jordan, card, f.everyday, accounts.EntryInput{PostedOn: day("2026-11-14"), Amount: 5000, Description: "Payment"})
	f.check(err)
	if n := f.count(`transactions where source = 'expected' and amount_cents = -5000 and other_side_id is not null`); n != 1 || f.count(`bills`) != 0 {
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
// bills paid from it: every one so far, then the next. A page never
// repeats or drops one.
func TestBillRowsOnAnAccount(t *testing.T) {
	t.Parallel()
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
	all := []string{"12-10 gym", "12-10 split", "11-10 tx", "11-10 gym", "11-10 once", "11-10 split", "10-12 tx"}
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
	if got := read(page); !slices.Equal(got, all[2:6]) {
		t.Fatalf("November = %v, want %v", got, all[2:6])
	}
}

// TestNewBillFromTransaction: a new bill takes the transaction as the payment
// of its first due date, and is paid from its account.
func TestNewBillFromTransaction(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	if len(row.Links) != 1 || row.Links[0].Kind != "bill" || row.Links[0].TargetName != "Secret gift" || row.Match == nil || !row.Match.Bill ||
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
	t.Parallel()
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

// TestLoanPaymentOfARemovedAccount: so does the owner of a loan, on the loan's bill.
func TestLoanPaymentOfARemovedAccount(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		before func(f *linkFixture, acct int64)
		want   string
	}{
		"they saw it":           {func(*linkFixture, int64) {}, "HOME LENDER Casey checking"},
		"it was theirs no more": {func(f *linkFixture, acct int64) { f.check(f.svc.Share(f.ctx, f.casey, acct, f.jordan, "")) }, ""},
		"it was hidden":         {func(f *linkFixture, acct int64) { f.exec(`update accounts set hidden = true where id = $1`, acct) }, ""},
	} {
		for _, split := range []bool{false, true} {
			t.Run(fmt.Sprint(name, ", split since ", split), func(t *testing.T) {
				f := newLinkFixture(t)
				loan := f.homeLoan()
				bill := f.billOf(loan)
				caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
				f.share(caseys, f.jordan, accounts.RightsEdit)
				f.share(loan, f.riley, accounts.RightsView)
				f.pay(loan, "2026-12-10", 100)
				f.check(f.svc.LinkPayment(f.ctx, f.jordan, f.tx(caseys, "2026-12-10", -mortgagePayment+100, "HOME LENDER"), loan, nil))
				if split {
					f.split(f.jordan, bill, f.halves("2027-01-15"))
				}
				c.before(f, caseys)
				f.check(f.svc.RemoveAccount(f.ctx, f.casey, caseys))
				for who, want := range map[money.PersonID]string{f.jordan: c.want, f.riley: ""} {
					_, dues := f.readBill(who, bill)
					var got []splits.BillLink
					for _, l := range dues[0].Links {
						if l.Amount != -100 {
							got = append(got, l)
						}
					}
					if len(got) != 1 || got[0].TransactionID != nil || strings.TrimSpace(got[0].Description+" "+got[0].AccountName) != want {
						t.Errorf("person %d reads %+v, want %q", who, got, want)
					}
				}
			})
		}
	}
}

// TestLinkLockOrder: a link and an unlink take the group, then the bill, then
// the account.
func TestLinkLockOrder(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// TestStoredDueBeforeTheFirstDate: a bill whose open due date is before its first
// date is due on the dates an expected transaction with that date and anchor counts
// on, once each.
func TestStoredDueBeforeTheFirstDate(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, repeat, on, anchor, today string }{
		{"overdue, before the anchor", accounts.RepeatMonthly, "2026-10-01", "2026-11-05", "2026-10-20"},
		{"overdue, after the anchor", accounts.RepeatMonthly, "2026-10-01", "2026-11-05", "2026-11-20"},
		{"still to come", accounts.RepeatMonthly, "2026-11-01", "2026-11-05", "2026-10-20"},
		{"today", accounts.RepeatMonthly, "2026-10-01", "2026-11-30", "2026-10-01"},
		{"yearly", accounts.RepeatYearly, "2026-10-01", "2027-02-28", "2026-10-20"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newLinkFixture(t)
			f.moveTo(c.today)
			id := f.scalar(`insert into bills (owner_id, name, expected_cents, repeat, first_on, due_day, paid_from_account_id)
				values ($1, 'Rent', 90000, $2, $3, extract(day from $3::date), $4) returning id`, int64(f.jordan), c.repeat, day(c.anchor), f.everyday)
			f.exec(`insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, $2, $2, 90000)`, id, day(c.on))
			to := day(c.today).AddDate(2, 0, 0)
			anchor := day(c.anchor)
			want := accounts.ExpectedDates(accounts.Transaction{PostedOn: day(c.on), Repeat: c.repeat, RepeatAnchor: &anchor}, day(c.today), to)
			if len(want) < 3 {
				t.Fatalf("too few dates to compare: %v", want)
			}
			check := func(when string) {
				t.Helper()
				b, err := bills.Load(f.ctx, f.db, id)
				f.check(err)
				dues, err := bills.Dues(f.ctx, f.db, b, day(c.today), time.Time{}, to)
				f.check(err)
				var got []time.Time
				for _, d := range dues {
					got = append(got, d.On)
				}
				if !slices.EqualFunc(got, want, time.Time.Equal) {
					t.Fatalf("%s: due on %v, want %v", when, got, want)
				}
			}
			check("before any are made")
			if open := f.openOn(id); open[0] != c.on || len(open) != len(slices.Compact(slices.Clone(open))) {
				t.Fatalf("on the bill = %v", open)
			}
			f.check(pgx.BeginFunc(f.ctx, f.db, func(tx pgx.Tx) error {
				b, err := bills.Lock(f.ctx, tx, id)
				if err != nil {
					return err
				}
				_, err = bills.MakeDues(f.ctx, tx, b, day(c.today), to.AddDate(0, -3, 0))
				return err
			}))
			check("after some are made")
		})
	}
}

// correctionFixture is a synced account whose charge "p1" of $40.00 pays the due
// date of 2026-11-14 of a monthly $40.00 bill, linked by myFi.
type correctionFixture struct {
	*linkFixture
	sync             *syncFixture
	conn, acct, bill int64
	charge           int64
	details          accounts.Details // of splitSynced
}

func newCorrectionFixture(t *testing.T) *correctionFixture {
	t.Helper()
	y := newSyncFixture(t, time.UTC, start.Add(15*time.Hour))
	sp := splits.NewService(y.db, time.UTC, y.clk.now).WithAccessGroups([]string{"family"}, []string{"admins"})
	y.svc = y.svc.WithSplits(sp)
	l := &linkFixture{dueFixture: &dueFixture{fixture: y.fixture, clk: y.clk, conns: map[money.PersonID]int64{}}, sp: sp}
	l.jordan, l.casey = l.person("Jordan"), l.person("Casey")
	g, err := sp.CreateGroup(l.ctx, l.jordan, "House")
	l.check(err)
	_, err = sp.AddMember(l.ctx, l.jordan, g.ID, l.casey)
	l.check(err)
	l.group = g.ID
	bt, err := sp.CreateBillType(l.ctx, l.jordan, g.ID, "Electric", []money.Portion{{Person: l.jordan, BP: 5000}, {Person: l.casey, BP: 5000}})
	l.check(err)
	l.electric = bt.ID
	f := &correctionFixture{linkFixture: l, sync: y}
	y.bankAccount("a1", "Everyday Checking", 100000)
	f.conn = y.connect(f.jordan).ID
	y.syncNow(f.jordan, f.conn)
	f.acct = f.scalar(`select id from accounts where simplefin_id = 'a1'`)
	f.everyday = f.acct
	in := f.paidFrom(phone("2026-11-14"), f.acct)
	in.Expected = 4000
	f.bill = f.addBill(f.jordan, in).ID
	f.bank.AddTransaction("a1", f.charged("p1", -4000))
	f.syncAgain()
	f.charge = f.scalar(`select id from transactions where simplefin_id = 'p1'`)
	f.wantDues(f.jordan, f.bill, "2026-11-14 4000/4000 paid", "2026-12-14 4000 notPaid")
	return f
}

func (f *correctionFixture) charged(id string, amount money.Cents) simplefin.Transaction {
	return simplefin.Transaction{ID: id, Posted: start.Add(10 * time.Hour), Amount: amount, Description: "PHONE CO"}
}

func (f *correctionFixture) syncAgain() {
	f.t.Helper()
	f.sync.clk.add(15 * time.Minute)
	f.sync.syncNow(f.jordan, f.conn)
}

// correct changes the charge at the bank, then syncs.
func (f *correctionFixture) correct(to money.Cents) {
	f.t.Helper()
	f.bank.RemoveTransaction("a1", "p1")
	f.bank.AddTransaction("a1", f.charged("p1", to))
	f.syncAgain()
}

// TestCorrectedPayment: a bank's new amount for a payment of a private due date is
// the due date's actual amount, and asks again for a difference already answered.
func TestCorrectedPayment(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	answers := `select count(*) from bill_links where acknowledged_by is not null or acknowledged_at is not null or amount_answer is not null`
	f.correct(-4800)
	f.wantDues(f.jordan, f.bill, "2026-11-14 4000/4800 paid", "2026-12-14 4000 notPaid")
	if m := f.matchOf(f.jordan, f.acct, f.charge); m.State != accounts.MatchDifferent || m.Actual != -4800 || m.Difference != -800 || !m.Automatic || !m.AmountOffer {
		t.Fatalf("after the correction = %+v", m)
	}
	f.check(f.svc.AnswerDifference(f.ctx, f.jordan, f.charge, accounts.MatchUpdate{Acknowledge: true, Amount: ptr(accounts.AmountKeep)}))
	f.syncAgain()
	if m := f.matchOf(f.jordan, f.acct, f.charge); m.State != accounts.MatchDone || f.scalar(answers) != 1 {
		t.Fatalf("a sync with the same amount = %+v", m)
	}
	f.correct(-5000)
	if m := f.matchOf(f.jordan, f.acct, f.charge); m.State != accounts.MatchDifferent || m.Actual != -5000 || !m.AmountOffer || f.scalar(answers) != 0 {
		t.Fatalf("a second correction = %+v", m)
	}
	f.correct(-4000)
	f.wantDues(f.jordan, f.bill, "2026-11-14 4000/4000 paid", "2026-12-14 4000 notPaid")
	if m := f.matchOf(f.jordan, f.acct, f.charge); m.State != accounts.MatchPaid {
		t.Fatalf("corrected back = %+v", m)
	}
}

// TestCorrectionOfOneOfSeveralPayments: the total follows, and the answer on the
// newest payment was for the old total.
func TestCorrectionOfOneOfSeveralPayments(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	second := f.tx(f.acct, "2026-11-14", -1000, "PHONE CO")
	f.linkDue(f.jordan, second, f.bill, "2026-11-14")
	f.check(f.svc.AnswerDifference(f.ctx, f.jordan, second, accounts.MatchUpdate{Acknowledge: true}))
	f.correct(-4800)
	f.wantDues(f.jordan, f.bill, "2026-11-14 4000/5800 paid", "2026-12-14 4000 notPaid")
	if m := f.matchOf(f.jordan, f.acct, second); m.State != accounts.MatchDifferent || m.Actual != -5800 {
		t.Fatalf("the newest payment = %+v", m)
	}
	f.correct(0)
	f.wantDues(f.jordan, f.bill, "2026-11-14 4000/1000 paid", "2026-12-14 4000 notPaid")
	if m := f.matchOf(f.jordan, f.acct, second); m.State != accounts.MatchDifferent || m.Actual != -1000 {
		t.Fatalf("the payment left = %+v", m)
	}
}

// TestCorrectionToMoneyInUnlinks: a payment that becomes 0 or money in pays
// nothing, so its due date waits again.
func TestCorrectionToMoneyInUnlinks(t *testing.T) {
	t.Parallel()
	for _, to := range []money.Cents{0, 4000} {
		t.Run(fmt.Sprint(to), func(t *testing.T) {
			f := newCorrectionFixture(t)
			f.correct(to)
			f.wantDues(f.jordan, f.bill, "2026-11-14 4000 overdue", "2026-12-14 4000 notPaid")
			if n := f.count(`bill_links`); n != 0 {
				t.Fatalf("%d links", n)
			}
			if m := f.matchOf(f.jordan, f.acct, f.charge); m != nil {
				t.Fatalf("still compared: %+v", m)
			}
			h := f.history(f.acct)
			if last := h[len(h)-1]; last.Action != accounts.ActionUnlink || last.ActorID != nil || rec(t, last.Before, "transactionId") != float64(f.charge) {
				t.Fatalf("history = %+v", last)
			}
			f.bank.AddTransaction("a1", f.charged("p2", -4000))
			f.syncAgain()
			f.wantDues(f.jordan, f.bill, "2026-11-14 4000/4000 paid", "2026-12-14 4000 notPaid")
		})
	}
}

// splitCorrection is a correctionFixture whose bill a group splits from the paid due
// date on.
func splitCorrection(t *testing.T) *correctionFixture {
	t.Helper()
	f := newCorrectionFixture(t)
	f.split(f.jordan, f.bill, f.halves("2026-11-14"))
	f.wantEntries(f.bill, "2026-11-14 4000/4000 Jordan")
	f.wantNet(2026, 11, 2000, -2000)
	return f
}

// TestCorrectedSplitPayment: the bank's new amount of a payment is the actual amount of
// a split due date and its entry too, and of the entry a group keeps after its split.
func TestCorrectedSplitPayment(t *testing.T) {
	t.Parallel()
	f := splitCorrection(t)
	f.correct(-4800)
	f.wantEntries(f.bill, "2026-11-14 4000/4800 Jordan")
	f.wantNet(2026, 11, 2400, -2400)
	if n := f.count(`bill_links where snap_amount_cents = -4800`); n != 1 {
		t.Fatalf("%d links with the new amount", n)
	}
	h, err := f.sp.ListHistory(f.ctx, f.jordan, f.group, 0, 50)
	f.check(err)
	if last := h.Entries[0]; last.Actor != nil || last.Kind != splits.KindBillUpdated || rec(t, last.Before, "actualCents") != 4000.0 || rec(t, last.After, "actualCents") != 4800.0 {
		t.Fatalf("history = %+v", last)
	}
	was := f.scalar(`select revision from split_entries where deleted_at is null`)
	f.syncAgain()
	if now := f.scalar(`select revision from split_entries where deleted_at is null`); now != was {
		t.Fatal("a sync with the same amount changed the entry")
	}
	f.endSplit(f.bill)
	f.correct(-5200)
	f.wantEntries(f.bill, "2026-11-14 4000/5200 Jordan")
	f.wantNet(2026, 11, 2600, -2600)
}

// TestCorrectedSplitPart: one of two payments of a split due date changes the total.
func TestCorrectedSplitPart(t *testing.T) {
	t.Parallel()
	f := splitCorrection(t)
	f.linkDue(f.jordan, f.tx(f.acct, "2026-11-14", -1000, "PHONE CO"), f.bill, "2026-11-14")
	f.correct(-4800)
	f.wantEntries(f.bill, "2026-11-14 4000/5800 Jordan")
	f.correct(0)
	f.wantEntries(f.bill, "2026-11-14 4000/1000 Jordan")
	f.wantNet(2026, 11, 500, -500)
}

// TestCorrectedSplitPaymentToMoneyIn: a payment that is no longer money out leaves the
// entry unpaid.
func TestCorrectedSplitPaymentToMoneyIn(t *testing.T) {
	t.Parallel()
	f := splitCorrection(t)
	f.correct(100)
	f.wantEntries(f.bill, "2026-11-14 4000/- Jordan")
	if n := f.count(`bill_links`); n != 0 {
		t.Fatalf("%d links", n)
	}
	h := f.history(f.acct)
	if last := h[len(h)-1]; last.Action != accounts.ActionUnlink || last.ActorID != nil || rec(t, last.Before, "transactionId") != float64(f.charge) {
		t.Fatalf("history = %+v", last)
	}
}

// TestCorrectedPaymentGivesThePayerBack: the first payment makes its account's owner the
// payer. Once a correction or a person takes the amount away too, the entry has the
// payer from before again.
func TestCorrectedPaymentGivesThePayerBack(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T, in accounts.BillInput) (f *linkFixture, bill, tx int64, correct func(tx int64, amount money.Cents)) {
		f = newLinkFixture(t)
		joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
		in.Expected = 4000
		bill = f.addBill(f.jordan, in).ID
		f.split(f.jordan, bill, f.halves("2026-11-14"))
		tx = f.tx(joint, "2026-11-14", -4000, "PHONE CO")
		f.linkDue(f.casey, tx, bill, "2026-11-14")
		f.wantEntries(bill, "2026-11-14 4000/4000 Casey")
		f.wantNet(2026, 11, -2000, 2000)
		return f, bill, tx, func(tx int64, amount money.Cents) {
			t.Helper()
			f.exec(`update transactions set amount_cents = $2 where id = $1`, tx, int64(amount))
			f.check(f.svc.FollowAmounts(f.ctx, f.scalar(`select connection_id from accounts where id = $1`, joint)))
		}
	}
	const unpaid, closed = "2026-11-14 4000/- Jordan", "2026-11-14 4000/4000 Jordan"
	another := accounts.DueInput{Closed: ptr(true)}
	for name, in := range map[string]accounts.BillInput{"monthly": phone("2026-11-14"), "once": plumber("2026-11-14")} {
		t.Run(name, func(t *testing.T) {
			f, bill, tx, correct := setup(t, in)
			correct(tx, 100)
			f.wantEntries(bill, unpaid)
			h, err := f.sp.ListHistory(f.ctx, f.jordan, f.group, 0, 50)
			f.check(err)
			if e := h.Entries[0]; e.Actor != nil || e.Kind != splits.KindBillUpdated || rec(t, e.Before, "payerId") != float64(f.casey) ||
				rec(t, e.After, "payerId") != float64(f.jordan) || rec(t, e.After, "actualCents") != nil {
				t.Fatalf("history = %s > %s by %v", e.Before, e.After, e.Actor)
			}
			f.must(f.changeDue(f.jordan, bill, "2026-11-14", another))
			f.wantEntries(bill, closed)
			f.wantNet(2026, 11, 2000, -2000)
		})
	}
	t.Run("one of two payments", func(t *testing.T) {
		f, bill, tx, correct := setup(t, phone("2026-11-14"))
		second := f.tx(f.scalar(`select account_id from transactions where id = $1`, tx), "2026-11-15", -1000, "PHONE CO")
		f.linkDue(f.casey, second, bill, "2026-11-14")
		correct(tx, 100)
		f.wantEntries(bill, "2026-11-14 4000/1000 Casey")
		f.must(f.changeDue(f.jordan, bill, "2026-11-14", accounts.DueInput{Comment: ptr("Late")}))
		f.wantEntries(bill, "2026-11-14 4000/1000 Casey")
		correct(second, 100)
		f.wantEntries(bill, unpaid)
	})
	t.Run("a payer someone typed", func(t *testing.T) {
		f, bill, tx, correct := setup(t, phone("2026-11-14"))
		f.check(f.svc.Unlink(f.ctx, f.casey, tx))
		f.wantEntries(bill, unpaid)
		f.must(f.changeDue(f.jordan, bill, "2026-11-14", accounts.DueInput{Split: splits.EntryChange{Payer: &f.casey}}))
		f.linkDue(f.casey, tx, bill, "2026-11-14")
		correct(tx, 100)
		f.wantEntries(bill, "2026-11-14 4000/- Casey")
	})
	t.Run("unlinked, then paid with cash", func(t *testing.T) {
		f, bill, tx, _ := setup(t, phone("2026-11-14"))
		f.check(f.svc.Unlink(f.ctx, f.casey, tx))
		f.wantEntries(bill, unpaid)
		f.must(f.changeDue(f.jordan, bill, "2026-11-14", accounts.DueInput{Actual: cents(4200)}))
		f.must(f.changeDue(f.jordan, bill, "2026-11-14", accounts.DueInput{Comment: ptr("Cash")}))
		f.wantEntries(bill, "2026-11-14 4000/4200 Jordan")
	})
	t.Run("paid before the split", func(t *testing.T) {
		f := newLinkFixture(t)
		joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
		f.share(joint, f.jordan, accounts.RightsEdit)
		bill := f.addBill(f.jordan, phone("2026-11-14")).ID
		tx := f.tx(joint, "2026-11-14", -6500, "PHONE CO")
		f.linkDue(f.jordan, tx, bill, "2026-11-14")
		f.split(f.jordan, bill, f.halves("2026-11-14"))
		f.wantEntries(bill, "2026-11-14 6500/6500 Casey")
		f.must(f.changeDue(f.jordan, bill, "2026-11-14", accounts.DueInput{Comment: ptr("Late")}))
		f.wantEntries(bill, "2026-11-14 6500/6500 Casey")
		f.exec(`update transactions set amount_cents = 0 where id = $1`, tx)
		f.check(f.svc.FollowAmounts(f.ctx, f.scalar(`select connection_id from accounts where id = $1`, joint)))
		f.wantEntries(bill, "2026-11-14 6500/- Jordan")
	})
}

// TestCorrectedSplitPaymentKeeps: a settled entry never changes, and an amount that a
// person typed stays.
func TestCorrectedSplitPaymentKeeps(t *testing.T) {
	t.Parallel()
	t.Run("a settled month", func(t *testing.T) {
		f := splitCorrection(t)
		f.moveTo("2026-12-02")
		f.settleMonth(2026, time.November)
		was := f.scalar(`select revision from split_entries where bill_date = '2026-11-14'`)
		for _, to := range []money.Cents{-4800, 100} {
			f.correct(to)
			if f.entryAmounts(f.bill)[0] != "2026-11-14 4000/4000 Jordan" || f.scalar(`select revision from split_entries where bill_date = '2026-11-14'`) != was ||
				f.count(`bill_links where snap_amount_cents = -4000`) != 1 {
				t.Fatalf("after %d: %q", to, f.entryAmounts(f.bill))
			}
		}
		f.correct(-4800)
		_, err := f.sp.ReopenMonth(f.ctx, f.jordan, f.group, months.Month{Year: 2026, Month: time.November})
		f.check(err)
		if got := f.entryAmounts(f.bill)[0]; got != "2026-11-14 4000/4800 Jordan" {
			t.Fatalf("the month is open again: %q", got)
		}
	})
	t.Run("a typed amount", func(t *testing.T) {
		f := splitCorrection(t)
		f.exec(`update bill_dues set actual_cents = 4100 where actual_cents = 4000`)
		f.exec(`update split_entries set actual_cents = 4100 where actual_cents = 4000`)
		f.correct(-4800)
		f.correct(-5000)
		f.wantEntries(f.bill, "2026-11-14 4000/4100 Jordan")
		f.correct(100)
		f.wantEntries(f.bill, "2026-11-14 4000/4100 Jordan")
		if n := f.count(`bill_links`); n != 0 {
			t.Fatalf("%d links", n)
		}
	})
}

// aloneCorrection is a correctionFixture with a dinner of $60 at the bank that Jordan
// split alone, in halves with Casey.
func aloneCorrection(t *testing.T) (f *correctionFixture, tx int64, correct func(money.Cents)) {
	t.Helper()
	f = newCorrectionFixture(t)
	dinner := func(amount money.Cents) simplefin.Transaction {
		return simplefin.Transaction{ID: "d1", Posted: start.Add(9 * time.Hour), Amount: amount, Description: "THAI PALACE"}
	}
	f.bank.AddTransaction("a1", dinner(-6000))
	f.syncAgain()
	tx = f.scalar(`select id from transactions where simplefin_id = 'd1'`)
	in := f.halves("2026-01-01")
	in.Portions = []money.Portion{{Person: f.jordan, BP: 2500}, {Person: f.casey, BP: 7500}}
	f.splitTx(f.jordan, tx, in)
	f.wantNet(2026, 11, 4500, -4500)
	return f, tx, func(to money.Cents) {
		f.t.Helper()
		f.bank.RemoveTransaction("a1", "d1")
		f.bank.AddTransaction("a1", dinner(to))
		f.syncAgain()
	}
}

// TestCorrectedTransactionSplitAlone: the entry of a transaction split alone has the
// amount that the bank gives now, with the same percentages.
func TestCorrectedTransactionSplitAlone(t *testing.T) {
	t.Parallel()
	amount := `select coalesce(max(actual_cents), 0) from split_entries where deleted_at is null and bill_due_id is null`
	t.Run("another amount", func(t *testing.T) {
		f, _, correct := aloneCorrection(t)
		correct(-6500)
		if got := f.scalar(amount); got != 6500 {
			t.Fatalf("the entry has %d", got)
		}
		f.wantNet(2026, 11, 4875, -4875)
		h, err := f.sp.ListHistory(f.ctx, f.jordan, f.group, 0, 50)
		f.check(err)
		if last := h.Entries[0]; last.Actor != nil || last.Kind != splits.KindBillUpdated || rec(t, last.Before, "actualCents") != 6000.0 || rec(t, last.After, "actualCents") != 6500.0 {
			t.Fatalf("history = %+v", last)
		}
		f.syncAgain()
		again, err := f.sp.ListHistory(f.ctx, f.jordan, f.group, 0, 50)
		f.check(err)
		if len(again.Entries) != len(h.Entries) {
			t.Fatal("a sync with the same amount changed the entry")
		}
	})
	t.Run("no longer money out", func(t *testing.T) {
		for _, to := range []money.Cents{0, 6000} {
			f, tx, correct := aloneCorrection(t)
			correct(to)
			if n := f.count(`split_entries where deleted_at is null and bill_due_id is null`); n != 0 || f.count(`bill_links where transaction_id = $1`, tx) != 0 {
				t.Fatalf("%d: %d entries", to, n)
			}
			f.wantNet(2026, 11, 0, 0)
			h := f.history(f.acct)
			if last := h[len(h)-1]; last.Action != accounts.ActionUnlink || last.ActorID != nil || rec(t, last.Before, "transactionId") != float64(tx) {
				t.Fatalf("history = %+v", last)
			}
		}
	})
	t.Run("a settled month", func(t *testing.T) {
		f, _, correct := aloneCorrection(t)
		f.moveTo("2026-12-02")
		f.settleMonth(2026, time.November)
		correct(-6500)
		if got := f.scalar(amount); got != 6000 {
			t.Fatalf("the settled entry has %d", got)
		}
		_, err := f.sp.ReopenMonth(f.ctx, f.jordan, f.group, months.Month{Year: 2026, Month: time.November})
		f.check(err)
		if got := f.scalar(amount); got != 6500 {
			t.Fatalf("the month is open again: %d", got)
		}
	})
	t.Run("in another currency", func(t *testing.T) {
		for _, typed := range []bool{false, true} {
			f, tx, _ := aloneCorrection(t)
			if typed {
				f.exec(`update split_entries set actual_cents = 7000 where bill_due_id is null`)
			}
			f.inCurrency("EUR")
			if n := f.count(`split_entries where deleted_at is null and bill_due_id is null`); n != 0 || f.count(`bill_links where transaction_id = $1`, tx) != 0 {
				t.Fatalf("%d entries", n)
			}
			f.wantNet(2026, 11, 0, 0)
			h := f.history(f.acct)
			if last := h[len(h)-1]; last.Action != accounts.ActionUnlink || last.ActorID != nil || rec(t, last.Before, "transactionId") != float64(tx) {
				t.Fatalf("history = %+v", last)
			}
			g, err := f.sp.ListHistory(f.ctx, f.jordan, f.group, 0, 50)
			f.check(err)
			if last := g.Entries[0]; last.Actor != nil || last.Kind != splits.KindBillDeleted {
				t.Fatalf("the group's history = %+v", last)
			}
		}
	})
	t.Run("in another currency, in a settled month", func(t *testing.T) {
		f, _, _ := aloneCorrection(t)
		f.moveTo("2026-12-02")
		f.settleMonth(2026, time.November)
		f.inCurrency("EUR")
		if got := f.scalar(amount); got != 6000 {
			t.Fatalf("the settled entry has %d", got)
		}
		_, err := f.sp.ReopenMonth(f.ctx, f.jordan, f.group, months.Month{Year: 2026, Month: time.November})
		f.check(err)
		if n := f.count(`split_entries where deleted_at is null and bill_due_id is null`); n != 0 {
			t.Fatalf("the month is open again: %d entries", n)
		}
	})
	t.Run("a typed amount", func(t *testing.T) {
		f, _, correct := aloneCorrection(t)
		f.exec(`update split_entries set actual_cents = 7000 where bill_due_id is null`)
		for _, to := range []money.Cents{-6500, -6800} {
			correct(to)
			if got := f.scalar(amount); got != 7000 {
				t.Fatalf("the typed amount is %d", got)
			}
		}
	})
	t.Run("a typed amount, no longer money out", func(t *testing.T) {
		for _, to := range []money.Cents{0, 6000} {
			f, tx, correct := aloneCorrection(t)
			f.exec(`update split_entries set actual_cents = 7000 where bill_due_id is null`)
			correct(to)
			if n := f.count(`split_entries where deleted_at is null and bill_due_id is null`); n != 0 || f.count(`bill_links where transaction_id = $1`, tx) != 0 {
				t.Fatalf("%d: %d entries", to, n)
			}
			f.wantNet(2026, 11, 0, 0)
			h, err := f.sp.ListHistory(f.ctx, f.jordan, f.group, 0, 50)
			f.check(err)
			if last := h.Entries[0]; last.Actor != nil || last.Kind != splits.KindBillDeleted || rec(t, last.Before, "actualCents") != 7000.0 {
				t.Fatalf("history = %+v", last)
			}
		}
	})
	t.Run("a typed amount, no longer money out, in a settled month", func(t *testing.T) {
		f, _, correct := aloneCorrection(t)
		f.exec(`update split_entries set actual_cents = 7000 where bill_due_id is null`)
		f.moveTo("2026-12-02")
		f.settleMonth(2026, time.November)
		correct(6000)
		if got := f.scalar(amount); got != 7000 {
			t.Fatalf("the settled entry has %d", got)
		}
	})
}

// TestCorrectionFinishedByTheNextSync: a correction that failed after the account
// was stored is made by the next sync, though the bank sends nothing new.
func TestCorrectionFinishedByTheNextSync(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	f.exec(`alter table bill_links add constraint no_change check (snap_amount_cents <> -4800)`)
	f.correct(-4800)
	if got := f.scalar(`select amount_cents from transactions where id = $1`, f.charge); got != -4800 {
		t.Fatalf("the sync stored %d", got)
	}
	f.wantDues(f.jordan, f.bill, "2026-11-14 4000/4000 paid", "2026-12-14 4000 notPaid")
	f.exec(`alter table bill_links drop constraint no_change`)
	f.syncAgain()
	f.wantDues(f.jordan, f.bill, "2026-11-14 4000/4800 paid", "2026-12-14 4000 notPaid")
}

// TestCorrectionLockOrder: a correction takes the group that splits the bill, the bill,
// then the account.
func TestCorrectionLockOrder(t *testing.T) {
	t.Parallel()
	t.Run("a split bill", func(t *testing.T) {
		f := splitCorrection(t)
		f.exec(`update transactions set amount_cents = -4800 where id = $1`, f.charge)
		tx, err := f.db.Begin(f.ctx)
		f.check(err)
		defer func() { _ = tx.Rollback(f.ctx) }()
		_, err = tx.Exec(f.ctx, `select 1 from split_groups where id = $1 for update`, f.group)
		f.check(err)
		done := make(chan error, 1)
		go func() { done <- f.svc.FollowAmounts(f.ctx, f.conn) }()
		f.waitForLock()
		if _, err := tx.Exec(f.ctx, `select 1 from bills where id = $1 for update nowait`, f.bill); err != nil {
			t.Errorf("the bill is taken: %v", err)
		}
		f.check(tx.Rollback(f.ctx))
		f.check(<-done)
		f.wantEntries(f.bill, "2026-11-14 4000/4800 Jordan")
	})
	f := newCorrectionFixture(t)
	f.exec(`update transactions set amount_cents = -4800 where id = $1`, f.charge)
	tx, err := f.db.Begin(f.ctx)
	f.check(err)
	defer func() { _ = tx.Rollback(f.ctx) }()
	_, err = tx.Exec(f.ctx, `select 1 from bills where id = $1 for update`, f.bill)
	f.check(err)
	done := make(chan error, 1)
	go func() { done <- f.svc.FollowAmounts(f.ctx, f.conn) }()
	f.waitForLock()
	if _, err := tx.Exec(f.ctx, `select 1 from accounts where id = $1 for update nowait`, f.acct); err != nil {
		t.Errorf("the account is taken: %v", err)
	}
	f.check(tx.Rollback(f.ctx))
	f.check(<-done)
	f.wantDues(f.jordan, f.bill, "2026-11-14 4000/4800 paid", "2026-12-14 4000 notPaid")
}

const oneCurrency = "The transaction and the bill must be in the same currency."

// inEuros makes a checking account of Jordan's in euros.
func (f *linkFixture) inEuros() int64 {
	f.t.Helper()
	id := f.syncedAccount(f.jordan, accounts.KindChecking, "Euros")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, id)
	return id
}

// TestLinkOneCurrency: a transaction links by hand only to a bill in its currency.
// A group's due dates and a bill with no account are in US dollars.
func TestLinkOneCurrency(t *testing.T) {
	t.Parallel()
	const on = "2026-11-20"
	for name, c := range map[string]struct {
		bill func(f *linkFixture, euros int64) accounts.BillInput
		euro bool // the transaction is in euros
		want string
	}{
		"euros to a split bill":              {func(f *linkFixture, _ int64) accounts.BillInput { return f.shared(phone(on)) }, true, oneCurrency},
		"euros to a bill without an account": {func(*linkFixture, int64) accounts.BillInput { return phone(on) }, true, oneCurrency},
		"euros to a bill paid from dollars":  {func(f *linkFixture, _ int64) accounts.BillInput { return f.paidFrom(phone(on), f.everyday) }, true, oneCurrency},
		"euros to a bill paid from euros":    {func(f *linkFixture, euros int64) accounts.BillInput { return f.paidFrom(phone(on), euros) }, true, ""},
		"dollars to a bill paid from euros":  {func(f *linkFixture, euros int64) accounts.BillInput { return f.paidFrom(phone(on), euros) }, false, oneCurrency},
		"dollars to a split bill":            {func(f *linkFixture, _ int64) accounts.BillInput { return f.shared(phone(on)) }, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			euros := f.inEuros()
			bill := f.addBill(f.jordan, c.bill(f, euros)).ID
			acct := f.everyday
			if c.euro {
				acct = euros
			}
			tx := f.tx(acct, on, -6500, "PHONE CO")
			if err := f.svc.LinkToDue(f.ctx, f.jordan, tx, bill, day(on)); conflictReason(err) != c.want || c.want == "" && err != nil {
				t.Errorf("link = %v, want %q", err, c.want)
			}
			if n := f.count(`bill_links`); (n == 1) != (c.want == "") {
				t.Errorf("%d links", n)
			}
			if n := f.count(`bill_dues where actual_cents is not null`); (n == 1) != (c.want == "") {
				t.Errorf("%d paid due dates", n)
			}
		})
	}
}

// TestDueBeforeSplitInDollars: while a split runs, the whole bill is in US dollars,
// also what was due before the split, whatever its account is in.
func TestDueBeforeSplitInDollars(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	euros := f.syncedAccount(f.jordan, accounts.KindChecking, "Euros")
	bill := f.addBill(f.jordan, f.paidFrom(phone("2026-11-10"), euros)).ID
	f.split(f.jordan, bill, f.halves("2026-12-10"))
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	if v, _ := f.readBill(f.jordan, bill); v.Currency != "USD" {
		t.Fatalf("the bill is in %s", v.Currency)
	}
	tx := f.tx(euros, "2026-11-10", -6500, "PHONE CO")
	f.suggestRun(f.jordan)
	if n := f.count(`suggestions`) + f.count(`bill_links`); n != 0 {
		t.Errorf("%d suggestions and links", n)
	}
	if err := f.svc.LinkToDue(f.ctx, f.jordan, tx, bill, day("2026-11-10")); conflictReason(err) != oneCurrency {
		t.Errorf("euros = %v", err)
	}
	f.linkDue(f.jordan, f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO"), bill, "2026-11-10")
}

// TestKeptDueInDollars: a due date that keeps its group entry after the split ends
// shows in US dollars and counts apart, whatever the bill's account is in.
func TestKeptDueInDollars(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.paidFrom(phone("2026-11-10"), f.everyday)).ID
	f.split(f.jordan, bill, f.halves("2026-11-10"))
	paid := accounts.DueInput{Actual: ptr(money.Cents(6400))}
	if _, err := f.svc.UpdateDue(f.ctx, f.jordan, bill, day("2026-11-10"), paid); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EndBillSplit(f.ctx, f.jordan, bill); err != nil {
		t.Fatal(err)
	}
	f.must(f.update(f.jordan, bill, f.paidFrom(phone("2026-11-10"), f.inEuros())))
	v, dues := f.readBill(f.jordan, bill)
	if v.Currency != "EUR" || dues[0].Currency != "USD" || v.Last == nil || v.Last.Currency != "USD" {
		t.Errorf("bill in %s, paid due date in %s, last %+v", v.Currency, dues[0].Currency, v.Last)
	}
	if v.Next == nil || v.Next.Currency != "EUR" {
		t.Errorf("next = %+v", v.Next)
	}
	// Not paid after all: it is overdue in dollars, and no euros are.
	d, err := f.svc.UpdateDue(f.ctx, f.jordan, bill, day("2026-11-10"), accounts.DueInput{ClearActual: ptr(true)})
	if err != nil || d.Currency != "USD" {
		t.Fatalf("cleared = %+v, %v", d, err)
	}
	v, _ = f.readBill(f.jordan, bill)
	if v.Overdue != 0 || v.LeftThisMonth != 0 || v.SharedOverdue != 6500 || v.SharedLeft != 6500 || v.OverdueCount != 1 {
		t.Errorf("totals = %+v", v)
	}
}

// TestLinkEntryOneCurrency: so does a link to a group's entry, and one of a new bill.
func TestLinkEntryOneCurrency(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	euros := f.inEuros()
	f.addBill(f.jordan, f.shared(phone("2026-11-10")))
	entry := f.scalar(`select id from split_entries`)
	if err := f.linkEntry(f.jordan, f.tx(euros, "2026-11-10", -6500, "PHONE CO"), entry); conflictReason(err) != oneCurrency {
		t.Errorf("link to an entry = %v", err)
	}
	if _, err := f.svc.CreateBillFromTransaction(f.ctx, f.jordan, f.tx(euros, "2026-11-12", -9000, "CAFE"), f.paidFrom(plumber("2026-11-12"), f.everyday)); conflictReason(err) != oneCurrency {
		t.Errorf("a new bill = %v", err)
	}
	if n := f.count(`bills`) + f.count(`bill_links`); n != 1 {
		t.Errorf("%d bills and links", n)
	}
}

// TestLinkStaysInAnotherCurrency: a link made before an account changed its currency
// stays, and can be removed.
func TestLinkStaysInAnotherCurrency(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.shared(phone("2026-11-10"))).ID
	tx := f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO")
	f.linkDue(f.jordan, tx, bill, "2026-11-10")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, f.everyday)
	if _, d := f.readBill(f.jordan, bill); d[0].Actual == nil || *d[0].Actual != 6500 || len(d[0].Links) != 1 {
		t.Errorf("due = %+v", d[0])
	}
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
	if n := f.count(`bill_links`); n != 0 {
		t.Errorf("%d links", n)
	}
	if got := f.suggestions(f.jordan); len(got) != 0 {
		t.Errorf("suggested again: %+v", got)
	}
}

// TestSuggestOneCurrency: no transaction is suggested for a bill in another currency
// or linked to it by itself, and a suggestion from before is not offered.
func TestSuggestOneCurrency(t *testing.T) {
	t.Parallel()
	bill := map[string]func(f *linkFixture) accounts.BillInput{
		"split":   func(f *linkFixture) accounts.BillInput { return f.shared(phone("2026-11-10")) },
		"private": func(*linkFixture) accounts.BillInput { return phone("2026-11-10") },
	}
	for name, in := range bill {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			euros := f.inEuros()
			id := f.addBill(f.jordan, in(f)).ID
			if name == "split" {
				f.trust(f.jordan, accounts.AutoBill, id)
			}
			f.tx(euros, "2026-11-10", -6500, "PHONE CO")
			f.suggestRun(f.jordan)
			if n := f.count(`suggestions`) + f.count(`bill_links`); n != 0 {
				t.Errorf("%d suggestions and links", n)
			}
		})
	}
	t.Run("from before", func(t *testing.T) {
		f := newLinkFixture(t)
		f.addBill(f.jordan, bill["split"](f))
		tx := f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO")
		f.suggestRun(f.jordan)
		old := f.only(f.jordan, tx)
		f.exec(`update accounts set currency = 'EUR' where id = $1`, f.everyday)
		if got := f.suggestions(f.jordan); len(got) != 0 {
			t.Errorf("offered %+v", got)
		}
		if err := f.svc.Accept(f.ctx, f.jordan, old.ID); conflictReason(err) != oneCurrency {
			t.Errorf("accept = %v", err)
		}
		if n := f.count(`bill_links`); n != 0 {
			t.Errorf("%d links", n)
		}
	})
}

// TestChargeInAnotherCurrencyBlocksNoLink: a charge in euros does not keep the one
// in dollars from linking to a private bill by itself.
func TestChargeInAnotherCurrencyBlocksNoLink(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.tx(f.inEuros(), "2026-11-10", -6500, "PHONE EU")
	tx := f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO")
	f.addBill(f.jordan, phone("2026-11-10"))
	if n := f.count(`bill_links where transaction_id = $1 and automatic`, tx); n != 1 {
		t.Errorf("%d links", n)
	}
}
