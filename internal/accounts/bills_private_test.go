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
	"github.com/ReignBock/myfi/internal/splits"
)

// What each person is told about a bill, and what they may reach through it.

const (
	cannotChangeDue = "You cannot change this due date."
	cannotDelete    = "This bill cannot be deleted. Stop it instead."
	cannotUseDay    = "This bill cannot use that day. Choose another day."
	monthSettled    = "This bill's month is settled. Reopen the month to change it."
)

// leave takes a person out of House.
func (f *linkFixture) leave(who money.PersonID) {
	f.t.Helper()
	f.exec(`delete from group_members where group_id = $1 and person_id = $2`, f.group, int64(who))
}

func (f *linkFixture) settle(month string) {
	f.t.Helper()
	f.exec(`insert into settled_months (group_id, month, settled_at, settled_by, transfers) values ($1, $2, now(), $3, '[]')`,
		f.group, day(month), int64(f.jordan))
}

// groupEntry returns the one entry a group has, as "payee date expected/actual
// comment".
func (f *linkFixture) groupEntry() string {
	f.t.Helper()
	var out string
	f.check(f.db.QueryRow(f.ctx, `select payee || ' ' || bill_date || ' ' || coalesce(expected_cents::text, '') || '/' || coalesce(actual_cents::text, '')
		|| ' ' || comment from split_entries where deleted_at is null`).Scan(&out))
	return out
}

// TestBillEntryOfEndedSplit: the group that split a bill keeps its entry after
// the split ends. Only its members change what the entry copies.
func TestBillEntryOfEndedSplit(t *testing.T) {
	t.Parallel()
	// ended is a $65 bill due on on, paid while House split it. Riley edits the
	// account it is paid from.
	ended := func(t *testing.T, in accounts.BillInput) (*linkFixture, int64) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, f.shared(f.paidFrom(in, f.everyday)))
		_, err := f.changeDue(f.casey, b.ID, in.FirstOn.Format(time.DateOnly), accounts.DueInput{Actual: cents(6500)})
		f.check(err)
		f.endSplit(b.ID)
		f.share(f.everyday, f.riley, accounts.RightsEdit)
		return f, b.ID
	}
	changes := map[string]accounts.DueInput{
		"actual":           {Actual: cents(99900)},
		"clear":            {ClearActual: ptr(true)},
		"comment":          {Comment: ptr("x")},
		"date":             {On: ptr(day("2026-11-12"))},
		"expected":         {Expected: cents(1)},
		"paid another way": {Closed: ptr(true)},
	}
	refused := func(t *testing.T, f *linkFixture, who money.PersonID, id int64) {
		t.Helper()
		before := f.groupEntry()
		for name, in := range changes {
			if _, err := f.changeDue(who, id, "2026-11-10", in); conflictReason(err) != cannotChangeDue {
				t.Errorf("%s = %v, want a refusal", name, err)
			}
		}
		if after := f.groupEntry(); after != before {
			t.Fatalf("the group's entry = %q, was %q", after, before)
		}
		// A save that changes nothing is no change.
		_, err := f.changeDue(who, id, "2026-11-10", accounts.DueInput{Actual: cents(6500)})
		f.check(err)
	}
	t.Run("editor", func(t *testing.T) {
		f, id := ended(t, phone("2026-11-10"))
		refused(t, f, f.riley, id)
		f.settle("2026-11-01")
		refused(t, f, f.riley, id)
		if err := f.svc.DeleteBill(f.ctx, f.riley, id); strings.Contains(conflictReason(err), "group") || conflictReason(err) == "" {
			t.Fatalf("DeleteBill = %v", err)
		}
	})
	t.Run("departed owner", func(t *testing.T) {
		f, id := ended(t, phone("2026-11-10"))
		f.leave(f.jordan)
		refused(t, f, f.jordan, id)
		if _, err := f.changeDue(f.jordan, id, "2026-11-10", accounts.DueInput{Split: splits.EntryChange{Portions: []money.Portion{{Person: f.casey, BP: 10000}}}}); conflictReason(err) != cannotChangeDue {
			t.Fatalf("portions = %v, want a refusal", err)
		}
	})
	t.Run("member", func(t *testing.T) {
		f, id := ended(t, phone("2026-11-10"))
		_, err := f.changeDue(f.jordan, id, "2026-11-10", accounts.DueInput{Actual: cents(6400), Comment: ptr("Refund")})
		f.check(err)
		if got := f.groupEntry(); got != "Phone 2026-11-10 6500/6400 Refund" {
			t.Fatalf("entry = %q", got)
		}
	})
	t.Run("a due date with no entry", func(t *testing.T) {
		f, id := ended(t, phone("2026-11-10"))
		_, err := f.changeDue(f.riley, id, "2026-12-10", accounts.DueInput{Actual: cents(6400)})
		f.check(err)
	})
	// open leaves the group's entry unpaid and still to come.
	open := func(t *testing.T, in accounts.BillInput) (*linkFixture, int64) {
		f, id := ended(t, in)
		_, err := f.changeDue(f.jordan, id, "2026-11-20", accounts.DueInput{ClearActual: ptr(true)})
		f.check(err)
		return f, id
	}
	t.Run("change of the bill", func(t *testing.T) {
		f, id := open(t, phone("2026-11-20"))
		in := f.paidFrom(phone("2026-11-25"), f.everyday)
		in.Name, in.Expected = "Phones", 7000
		_, err := f.update(f.riley, id, in)
		f.check(err)
		if got := f.groupEntry(); got != "Phone 2026-11-20 6500/ " {
			t.Fatalf("after Riley's change the entry = %q", got)
		}
		in.FirstOn, in.Expected = day("2026-11-26"), 7100
		_, err = f.update(f.jordan, id, in)
		f.check(err)
		if got := f.groupEntry(); !strings.HasPrefix(got, "Phone") || !strings.HasSuffix(got, " 2026-11-26 7100/ ") && !strings.HasSuffix(got, " 2026-11-26 6500/ ") {
			t.Fatalf("after Jordan's change the entry = %q", got)
		}
	})
	t.Run("change of a one-time bill", func(t *testing.T) {
		in := phone("2026-11-20")
		in.Repeat = bills.Never
		f, id := open(t, in)
		in = f.paidFrom(in, f.everyday)
		for name, change := range map[string]func(*accounts.BillInput){
			"amount": func(in *accounts.BillInput) { in.Expected = 7000 },
			"date":   func(in *accounts.BillInput) { in.FirstOn = day("2026-11-22") },
		} {
			x := in
			change(&x)
			if _, err := f.update(f.riley, id, x); conflictReason(err) != cannotChangeDue {
				t.Errorf("%s = %v, want a refusal", name, err)
			}
		}
		in.Name = "Phones"
		_, err := f.update(f.riley, id, in)
		f.check(err)
		if got := f.groupEntry(); got != "Phone 2026-11-20 6500/ " {
			t.Fatalf("entry = %q", got)
		}
		in.Expected = 7000
		_, err = f.update(f.jordan, id, in)
		f.check(err)
		if got := f.groupEntry(); !strings.HasSuffix(got, " 2026-11-20 7000/ ") {
			t.Fatalf("after Jordan's change the entry = %q", got)
		}
	})
	t.Run("stop", func(t *testing.T) {
		f, id := open(t, phone("2026-11-20"))
		f.check(f.svc.StopBill(f.ctx, f.riley, id))
		if got := f.groupEntry(); got != "Phone 2026-11-20 6500/ " {
			t.Fatalf("after Riley's stop the entry = %q", got)
		}
		f, id = open(t, phone("2026-11-20"))
		f.check(f.svc.StopBill(f.ctx, f.jordan, id))
		if n := f.count(`split_entries where deleted_at is null`); n != 0 {
			t.Fatal("Jordan's stop left the unpaid entry")
		}
		f.wantDues(f.jordan, id)
	})
	t.Run("delete", func(t *testing.T) {
		f, id := open(t, phone("2026-11-20"))
		if err := f.svc.DeleteBill(f.ctx, f.riley, id); conflictReason(err) != cannotDelete {
			t.Fatalf("Riley deletes = %v", err)
		}
		f.leave(f.jordan)
		if err := f.svc.DeleteBill(f.ctx, f.jordan, id); conflictReason(err) != cannotDelete {
			t.Fatalf("Jordan, who left, deletes = %v", err)
		}
	})
}

// TestBillViewHidesTheAccount: the account a bill is paid from is in no part of
// a view for a person who cannot see it.
func TestBillViewHidesTheAccount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.shared(f.paidFrom(phone("2026-11-20"), f.everyday)))
	if b.Split.PaidFrom == nil || *b.Split.PaidFrom != f.everyday {
		t.Fatalf("Jordan reads %+v", b.Split)
	}
	hidden := func(what string, v accounts.BillView) {
		t.Helper()
		if v.PaidFrom != nil || v.PaidFromName != "" || v.Split.PaidFrom != nil {
			t.Fatalf("%s names the account: %+v, split %+v", what, v.Bill, v.Split)
		}
	}
	v, _ := f.readBill(f.casey, b.ID)
	hidden("GetBill", v)
	list, err := f.svc.ListBills(f.ctx, f.casey)
	f.check(err)
	hidden("ListBills", list[0])
	in := phone("2026-11-20")
	in.Expected = 7000
	v, err = f.update(f.casey, b.ID, in)
	f.check(err)
	hidden("UpdateBill", v)
	if v, _ := f.readBill(f.jordan, b.ID); v.PaidFrom == nil || *v.PaidFrom != f.everyday {
		t.Fatal("Casey's change cleared the account")
	}
}

// TestBillAccountStaysTheOwners: a bill's account is always one its owner can
// edit, whoever picks it and whatever happens to the account later.
func TestBillAccountStaysTheOwners(t *testing.T) {
	t.Parallel()
	pick := func(f *linkFixture, id int64) *int64 {
		var out *int64
		f.check(f.db.QueryRow(f.ctx, `select paid_from_account_id from bills where id = $1`, id).Scan(&out))
		return out
	}
	t.Run("an editor's pick", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday))
		f.share(f.everyday, f.riley, accounts.RightsEdit)
		rileys := f.syncedAccount(f.riley, accounts.KindChecking, "Riley checking")
		in := f.paidFrom(phone("2026-11-20"), rileys)
		if _, err := f.update(f.riley, b.ID, in); validationField(err) != "paidFromAccountId" {
			t.Fatalf("an account Jordan cannot see = %v", err)
		}
		f.share(rileys, f.jordan, accounts.RightsView)
		if _, err := f.update(f.riley, b.ID, in); validationField(err) != "paidFromAccountId" {
			t.Fatalf("an account Jordan only views = %v", err)
		}
		f.share(rileys, f.jordan, accounts.RightsEdit)
		v, err := f.update(f.riley, b.ID, in)
		f.check(err)
		if v.PaidFrom == nil || *v.PaidFrom != rileys {
			t.Fatalf("bill = %+v", v)
		}
	})
	t.Run("an editor clears it", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday))
		f.share(f.everyday, f.riley, accounts.RightsEdit)
		v, err := f.update(f.riley, b.ID, phone("2026-11-20"))
		f.check(err)
		if v.PaidFrom != nil || v.Rights != (accounts.BillRights{}) || pick(f, b.ID) != nil {
			t.Fatalf("bill = %+v, rights %+v", v.Bill, v.Rights)
		}
		if _, _, err := f.svc.GetBill(f.ctx, f.riley, b.ID); !isNotFound(err) {
			t.Fatalf("Riley still reads it: %v", err)
		}
	})
	for name, lose := range map[string]func(f *linkFixture, account int64) error{
		"view alone": func(f *linkFixture, account int64) error {
			return f.svc.Share(f.ctx, f.riley, account, f.jordan, accounts.RightsView)
		},
		"no longer shared": func(f *linkFixture, account int64) error { return f.svc.Share(f.ctx, f.riley, account, f.jordan, "") },
		"hidden": func(f *linkFixture, account int64) error {
			_, err := f.svc.UpdateAccount(f.ctx, f.riley, account, accounts.AccountUpdate{Hidden: ptr(true)})
			return err
		},
		"removed": func(f *linkFixture, account int64) error { return f.svc.RemoveAccount(f.ctx, f.riley, account) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			rileys := f.syncedAccount(f.riley, accounts.KindChecking, "Riley checking")
			f.share(rileys, f.jordan, accounts.RightsEdit)
			f.share(rileys, f.casey, accounts.RightsEdit)
			b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), rileys))
			other := f.addBill(f.riley, f.paidFrom(phone("2026-11-20"), rileys))
			f.check(lose(f, rileys))
			if pick(f, b.ID) != nil {
				t.Fatal("the bill keeps an account its owner cannot edit")
			}
			if v, _ := f.readBill(f.jordan, b.ID); v.Revision == b.Revision {
				t.Fatal("the bill has the revision it had with the account")
			}
			if name != "removed" && pick(f, other.ID) == nil {
				t.Fatal("Riley's own bill lost its account")
			}
		})
	}
	t.Run("another person's share", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday))
		f.share(f.everyday, f.riley, accounts.RightsEdit)
		f.share(f.everyday, f.riley, "")
		if pick(f, b.ID) == nil {
			t.Fatal("the bill lost its account")
		}
	})
}

// TestBillPrivatePart: a member of the group that splits a bill does not reach
// the owner's due dates from before the split, whatever they do.
func TestBillPrivatePart(t *testing.T) {
	t.Parallel()
	// October is paid, and November is private and to come. The split starts
	// with December.
	part := func(t *testing.T) (*linkFixture, int64) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-10-20"))
		_, err := f.changeDue(f.jordan, b.ID, "2026-10-20", accounts.DueInput{Actual: cents(6500)})
		f.check(err)
		f.splitBill(b.ID, "2026-12-20")
		return f, b.ID
	}
	const october = "2026-10-20 6500/6500 paid"
	t.Run("view", func(t *testing.T) {
		f, id := part(t)
		f.wantDues(f.casey, id, "2026-12-20 6500 notPaid")
		v, _ := f.readBill(f.casey, id)
		if !v.Schedule.First.Equal(day("2026-12-20")) || v.Schedule.From != nil || v.MadeThrough != nil || v.Next == nil {
			t.Fatalf("Casey reads %+v", v.Bill)
		}
		list, err := f.svc.ListBills(f.ctx, f.casey)
		f.check(err)
		if len(list) != 1 || list[0].Next == nil || !list[0].Next.On.Equal(day("2026-12-20")) {
			t.Fatalf("Casey's list = %+v", list)
		}
		if v, _ := f.readBill(f.jordan, id); !v.Schedule.First.Equal(day("2026-10-20")) || !v.Next.On.Equal(day("2026-11-20")) {
			t.Fatalf("Jordan reads %+v", v.Bill)
		}
	})
	t.Run("amount", func(t *testing.T) {
		f, id := part(t)
		in := phone("2026-12-20")
		in.Expected = 7000
		v, err := f.update(f.casey, id, in)
		f.check(err)
		if *v.Expected != 7000 || !v.Schedule.First.Equal(day("2026-12-20")) {
			t.Fatalf("Casey reads %+v", v.Bill)
		}
		f.wantDues(f.jordan, id, october, "2026-11-20 6500 notPaid")
		if v, _ := f.readBill(f.jordan, id); !v.Schedule.First.Equal(day("2026-10-20")) {
			t.Fatalf("the first date = %s", v.Schedule.First)
		}
		f.moveTo("2026-12-01")
		f.wantDues(f.jordan, id, october, "2026-11-20 6500 overdue", "2026-12-20 7000 notPaid entry 2026-12-20 2026-12 7000")
	})
	t.Run("amount, two private months to come", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-11-20"))
		f.splitBill(b.ID, "2027-01-20")
		in := phone("2027-01-20")
		in.Expected = 7000
		_, err := f.update(f.casey, b.ID, in)
		f.check(err)
		f.moveTo("2027-01-02")
		f.wantDues(f.jordan, b.ID, "2026-11-20 6500 overdue", "2026-12-20 6500 overdue", "2027-01-20 7000 notPaid entry 2027-01-20 2027-01 7000")
	})
	t.Run("day", func(t *testing.T) {
		f, id := part(t)
		_, err := f.update(f.casey, id, phone("2026-12-18"))
		f.check(err)
		f.wantDues(f.casey, id, "2026-12-18 6500 notPaid")
		f.moveTo("2026-12-01")
		f.wantDues(f.jordan, id, october, "2026-11-20 6500 overdue", "2026-12-18 6500 notPaid entry 2026-12-18 2026-12 6500")
	})
	t.Run("repeat", func(t *testing.T) {
		f, id := part(t)
		in := phone("2026-12-20")
		in.Repeat = bills.Yearly
		_, err := f.update(f.casey, id, in)
		f.check(err)
		f.moveTo("2026-12-21")
		f.wantDues(f.casey, id, "2026-12-20 6500 overdue entry 2026-12-20 2026-12 6500", "2027-12-20 6500 notPaid")
		f.wantDues(f.jordan, id, october, "2026-11-20 6500 overdue", "2026-12-20 6500 overdue entry 2026-12-20 2026-12 6500", "2027-12-20 6500 notPaid")
	})
	t.Run("earlier first date", func(t *testing.T) {
		f, id := part(t)
		// The refusal is the same for a day with a due date and one without.
		var said []string
		for _, on := range []string{"2026-11-20", "2026-11-21", "2026-10-20", "2026-09-01"} {
			for _, r := range []bills.Repeat{bills.Monthly, bills.Never} {
				in := phone(on)
				in.Repeat = r
				_, err := f.update(f.casey, id, in)
				if validationField(err) != "firstOn" {
					t.Fatalf("%s %s = %v, want a refusal", on, r, err)
				}
				said = append(said, err.Error())
			}
		}
		if len(slices.Compact(said)) != 1 {
			t.Fatalf("refusals = %q", said)
		}
	})
	t.Run("to never", func(t *testing.T) {
		f, id := part(t)
		in := phone("2026-12-22")
		in.Repeat = bills.Never
		_, err := f.update(f.casey, id, in)
		f.check(err)
		f.wantDues(f.casey, id, "2026-12-22 6500 notPaid")
		f.moveTo("2027-02-01")
		f.wantDues(f.jordan, id, october, "2026-11-20 6500 overdue", "2026-12-22 6500 overdue entry 2026-12-22 2026-12 6500")
		_, err = f.changeDue(f.casey, id, "2026-12-22", accounts.DueInput{On: ptr(day("2026-11-20"))})
		if conflictReason(err) != "" || validationField(err) != "dueOn" {
			t.Fatalf("onto a private due date = %v", err)
		}
	})
	t.Run("a private date of the same month", func(t *testing.T) {
		f := newLinkFixture(t)
		in := plumber("2026-11-18")
		in.Repeat = bills.Monthly
		b := f.addBill(f.jordan, in)
		// November is moved into the month the split starts with.
		f.exec(`update bill_dues set scheduled_on = '2026-12-02', due_on = '2026-12-02' where bill_id = $1`, b.ID)
		f.splitBill(b.ID, "2026-12-18")
		in = plumber("2026-12-02")
		if _, err := f.update(f.casey, b.ID, in); conflictReason(err) != cannotUseDay {
			t.Fatalf("a taken day = %v, want %q", err, cannotUseDay)
		}
		in.Repeat = bills.Monthly
		if _, err := f.update(f.casey, b.ID, in); conflictReason(err) != cannotUseDay {
			t.Fatalf("a taken day each month = %v, want %q", err, cannotUseDay)
		}
		_, err := f.changeDue(f.casey, b.ID, "2026-12-18", accounts.DueInput{Comment: ptr("x")})
		f.check(err)
		if _, err := f.update(f.casey, b.ID, in); conflictReason(err) != cannotUseDay {
			t.Fatalf("a taken day for a stored due date = %v, want %q", err, cannotUseDay)
		}
	})
	t.Run("due date", func(t *testing.T) {
		f, id := part(t)
		for _, on := range []string{"2026-10-20", "2026-11-20"} {
			if _, err := f.changeDue(f.casey, id, on, accounts.DueInput{Comment: ptr("x")}); !isNotFound(err) {
				t.Fatalf("change of %s = %v", on, err)
			}
		}
	})
	t.Run("stop", func(t *testing.T) {
		f, id := part(t)
		f.check(f.svc.StopBill(f.ctx, f.casey, id))
		f.wantDues(f.jordan, id, october, "2026-11-20 6500 notPaid")
		f.moveTo("2027-02-01")
		f.wantDues(f.jordan, id, october, "2026-11-20 6500 overdue")
		f.wantDues(f.casey, id)
	})
	t.Run("stop, then the owner's stop", func(t *testing.T) {
		f, id := part(t)
		f.check(f.svc.StopBill(f.ctx, f.casey, id))
		f.check(f.svc.StopBill(f.ctx, f.jordan, id))
		f.wantDues(f.jordan, id, october)
	})
	t.Run("delete", func(t *testing.T) {
		f, id := part(t)
		if err := f.svc.DeleteBill(f.ctx, f.casey, id); conflictReason(err) != cannotDelete {
			t.Fatalf("with a private payment = %v", err)
		}
		_, err := f.changeDue(f.jordan, id, "2026-10-20", accounts.DueInput{ClearActual: ptr(true)})
		f.check(err)
		if err := f.svc.DeleteBill(f.ctx, f.casey, id); conflictReason(err) != cannotDelete {
			t.Fatalf("with no payment = %v", err)
		}
		f.check(f.svc.DeleteBill(f.ctx, f.jordan, id))
	})
	t.Run("history", func(t *testing.T) {
		f, id := part(t)
		in := phone("2026-12-20")
		in.Expected = 7000
		_, err := f.update(f.casey, id, in)
		f.check(err)
		h := f.billHistory(f.casey, id)
		page, err := f.sp.ListHistory(f.ctx, f.casey, f.group, 0, 100)
		f.check(err)
		if len(h) != 1 {
			t.Fatalf("Casey reads %d changes, want 1", len(h))
		}
		said := string(h[0].Before) + string(h[0].After)
		for _, e := range page.Entries {
			said += string(e.Before) + string(e.After)
		}
		if strings.Contains(said, "2026-10-20") || !strings.Contains(said, "2026-12-20") {
			t.Fatalf("Casey reads %s", said)
		}
	})
}

// TestBillLinksHidden: a payment's description and account are for people who
// see the account or are in the group that splits the due date.
func TestBillLinksHidden(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	in := f.paidFrom(phone("2026-11-10"), f.everyday)
	in.Split = &splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.casey}
	b := f.addBill(f.jordan, in)
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey private")
	_, dues := f.readBill(f.casey, b.ID)
	f.check(f.linkEntry(f.casey, f.tx(caseys, "2026-11-10", -6500, "CASEY MEMO"), dues[0].Entry.ID))
	reads := func(who money.PersonID, want string) {
		t.Helper()
		_, dues := f.readBill(who, b.ID)
		l := dues[0].Links
		if len(l) != 1 || l[0].Amount != -6500 || !l[0].PostedOn.Equal(day("2026-11-10")) || strings.TrimSpace(l[0].Description+" "+l[0].AccountName) != want {
			t.Fatalf("person %d reads %+v, want %q", who, l, want)
		}
		if (l[0].TransactionID != nil) != (who == f.casey) {
			t.Fatalf("person %d reads the transaction's ID: %v", who, l[0].TransactionID)
		}
	}
	reads(f.casey, "CASEY MEMO Casey private")
	reads(f.jordan, "CASEY MEMO Casey private")
	f.endSplit(b.ID)
	f.share(f.everyday, f.riley, accounts.RightsView)
	reads(f.riley, "")
	reads(f.jordan, "CASEY MEMO Casey private")
	f.leave(f.jordan)
	reads(f.jordan, "")
	f.share(caseys, f.riley, accounts.RightsView)
	reads(f.riley, "CASEY MEMO Casey private")
}

// TestBillHistoryOutsideTheGroup: someone who sees a bill after its split ended
// reads no change from while it ran, and nobody reads that an account they
// cannot see was picked.
func TestBillHistoryOutsideTheGroup(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	in := f.paidFrom(phone("2026-12-20"), f.everyday)
	in.Name = "Mobile"
	b := f.addBill(f.jordan, in)
	f.splitBill(b.ID, "2026-12-20")
	in.Name, in.Expected = "Phone", 7100
	in.PaidFrom = nil
	_, err := f.update(f.casey, b.ID, in)
	f.check(err)
	_, err = f.changeDue(f.casey, b.ID, "2026-12-20", accounts.DueInput{Comment: ptr("Shared note")})
	f.check(err)
	f.endSplit(b.ID)
	in.PaidFrom, in.Expected = &f.everyday, 7200
	_, err = f.update(f.jordan, b.ID, in)
	f.check(err)
	f.share(f.everyday, f.riley, accounts.RightsView)

	want := []string{"bill.changed", "bill.added"}
	h := f.billHistory(f.riley, b.ID)
	if got := historyActions(h); !slices.Equal(got, want) {
		t.Fatalf("Riley reads %v, want %v", got, want)
	}
	if got := feedActions(f.feed(f.riley), accounts.FeedBill); !slices.Equal(got, want) {
		t.Fatalf("Riley's whole history has %v, want %v", got, want)
	}
	if got := historyActions(f.billHistory(f.jordan, b.ID)); len(got) != 4 {
		t.Fatalf("Jordan reads %v, want all 4", got)
	}
	f.leave(f.jordan)
	if got := historyActions(f.billHistory(f.jordan, b.ID)); len(got) != 4 {
		t.Fatalf("Jordan, who left, reads %v, want all 4", got)
	}
}

func TestBillHistoryHidesThePick(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	rileys := f.syncedAccount(f.riley, accounts.KindChecking, "Riley checking")
	f.share(rileys, f.jordan, accounts.RightsEdit)
	in := phone("2026-12-20")
	in.Split = &splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.casey}
	b := f.addBill(f.jordan, in)
	in.Split = nil
	_, err := f.update(f.casey, b.ID, f.paidFrom(in, caseys))
	f.check(err)
	f.endSplit(b.ID)
	// Jordan picks Riley's account, and later loses sight of it.
	_, err = f.update(f.jordan, b.ID, f.paidFrom(in, rileys))
	f.check(err)
	if got := historyActions(f.billHistory(f.jordan, b.ID)); !slices.Equal(got, []string{"bill.changed", "bill.added"}) {
		t.Fatalf("Jordan reads %v", got)
	}
	f.share(rileys, f.jordan, "")
	h := f.billHistory(f.jordan, b.ID)
	if got := historyActions(h); !slices.Equal(got, []string{"bill.added"}) {
		t.Fatalf("Jordan reads %v, want no change of an account he cannot see", got)
	}
	if got := feedActions(f.feed(f.jordan), accounts.FeedBill); len(got) != 0 {
		t.Fatalf("Jordan's whole history has %v", got)
	}
	for _, e := range h {
		if strings.Contains(string(e.Before)+string(e.After), "paidFrom") {
			t.Fatalf("Jordan reads %s", e.After)
		}
	}
}

// TestBillDates: a change to a bill that has started keeps its next due date, and
// never makes it overdue. After it nothing is due before the new first date. A
// bill that has not started moves whole.
func TestBillDates(t *testing.T) {
	t.Parallel()
	const m, y, never = bills.Monthly, bills.Yearly, bills.Never
	for name, c := range map[string]struct {
		today        string
		from, to     string
		repeat, next bills.Repeat
		now          string   // the due date still to pay after the change
		later        string   // the day the due dates are read again
		then         []string // those from the change on
	}{
		"started, passed day": {today: "2026-11-15", from: "2026-10-20", to: "2026-11-05", repeat: m, next: m,
			now: "2026-11-20", later: "2027-01-02", then: []string{"2026-11-20", "2026-12-05", "2027-01-05"}},
		"started, before the new first date": {today: "2026-12-26", from: "2026-11-28", to: "2027-01-02", repeat: m, next: m,
			now: "2026-12-28", later: "2027-02-01", then: []string{"2026-12-28", "2027-01-02", "2027-02-02"}},
		"started, first date months later": {today: "2026-12-26", from: "2026-11-28", to: "2027-02-05", repeat: m, next: m,
			now: "2026-12-28", later: "2027-03-01", then: []string{"2026-12-28", "2027-02-05", "2027-03-05"}},
		"started, a day to come before the first date": {today: "2026-11-15", from: "2026-10-20", to: "2026-12-18", repeat: m, next: m,
			now: "2026-11-20", later: "2027-01-02", then: []string{"2026-11-20", "2026-12-18", "2027-01-18"}},
		"started, later this month": {today: "2026-11-15", from: "2026-10-20", to: "2026-11-25", repeat: m, next: m,
			now: "2026-11-25", later: "2026-12-01", then: []string{"2026-11-25", "2026-12-25"}},
		"started, yearly, passed day": {today: "2026-11-15", from: "2025-11-20", to: "2026-11-03", repeat: y, next: y,
			now: "2026-11-20", later: "2027-11-01", then: []string{"2026-11-20", "2027-11-03"}},
		"started, yearly, another month": {today: "2026-11-15", from: "2025-11-20", to: "2026-12-10", repeat: y, next: y,
			now: "2026-12-10", later: "2027-12-01", then: []string{"2026-12-10", "2027-12-10"}},
		"started, yearly, next year": {today: "2026-11-15", from: "2025-11-20", to: "2027-03-10", repeat: y, next: y,
			now: "2026-11-20", later: "2027-03-01", then: []string{"2026-11-20", "2027-03-10"}},
		"started, monthly to yearly": {today: "2026-11-15", from: "2026-10-20", to: "2026-11-25", repeat: m, next: y,
			now: "2026-11-25", later: "2027-11-01", then: []string{"2026-11-25", "2027-11-25"}},
		"started, yearly to monthly, passed day": {today: "2026-11-15", from: "2025-11-20", to: "2026-11-05", repeat: y, next: m,
			now: "2026-11-20", later: "2026-12-01", then: []string{"2026-11-20", "2026-12-05"}},
		"started, to never": {today: "2026-11-15", from: "2026-10-20", to: "2027-01-10", repeat: m, next: never,
			now: "2027-01-10", later: "2027-03-01", then: []string{"2027-01-10"}},

		"not started, another month": {today: "2027-02-10", from: "2027-02-20", to: "2027-03-03", repeat: m, next: m,
			now: "2027-03-03", later: "2027-04-01", then: []string{"2027-03-03", "2027-04-03"}},
		"not started, no due date made yet": {today: "2026-12-26", from: "2027-02-20", to: "2027-03-03", repeat: m, next: m,
			now: "2027-03-03", later: "2027-04-01", then: []string{"2027-03-03", "2027-04-03"}},
		"not started, months later": {today: "2026-12-26", from: "2026-12-28", to: "2027-02-05", repeat: m, next: m,
			now: "2027-02-05", later: "2027-03-01", then: []string{"2027-02-05", "2027-03-05"}},
		"not started, earlier": {today: "2026-11-15", from: "2026-12-20", to: "2026-11-18", repeat: m, next: m,
			now: "2026-11-18", later: "2026-12-01", then: []string{"2026-11-18", "2026-12-18"}},
		"not started, passed day": {today: "2026-11-15", from: "2026-11-20", to: "2026-11-05", repeat: m, next: m,
			now: "2026-11-05", later: "2026-12-01", then: []string{"2026-11-05", "2026-12-05"}},
		"not started, two months back": {today: "2026-11-15", from: "2026-11-20", to: "2026-09-10", repeat: m, next: m,
			now: "2026-09-10", later: "2026-12-01", then: []string{"2026-09-10", "2026-10-10", "2026-11-10", "2026-12-10"}},
		"not started, yearly": {today: "2026-11-15", from: "2026-11-20", to: "2027-03-10", repeat: y, next: y,
			now: "2027-03-10", later: "2028-03-01", then: []string{"2027-03-10", "2028-03-10"}},
		"not started, monthly to yearly": {today: "2026-11-15", from: "2026-11-20", to: "2027-01-10", repeat: m, next: y,
			now: "2027-01-10", later: "2028-01-01", then: []string{"2027-01-10", "2028-01-10"}},
		"not started, from never": {today: "2026-11-15", from: "2026-11-20", to: "2026-12-02", repeat: never, next: m,
			now: "2026-12-02", later: "2027-01-01", then: []string{"2026-12-02", "2027-01-02"}},
		"not started, to never, passed day": {today: "2026-11-15", from: "2026-11-20", to: "2026-11-05", repeat: m, next: never,
			now: "2026-11-05", later: "2027-02-01", then: []string{"2026-11-05"}},
	} {
		for _, kind := range []string{"private", "with a comment", "split"} {
			t.Run(name+", "+kind, func(t *testing.T) {
				f := newLinkFixture(t)
				f.today(c.today)
				in := phone(c.from)
				in.Repeat = c.repeat
				if kind == "split" {
					in = f.shared(in)
				}
				b := f.addBill(f.jordan, in)
				_, dues := f.readBill(f.jordan, b.ID)
				// What was due before today is paid, and stays.
				var past []string
				for _, d := range dues {
					on := d.On.Format(time.DateOnly)
					if on >= c.today {
						if kind == "with a comment" {
							_, err := f.changeDue(f.jordan, b.ID, on, accounts.DueInput{Comment: ptr("Call them")})
							f.check(err)
						}
						continue
					}
					past = append(past, on)
					_, err := f.changeDue(f.jordan, b.ID, on, accounts.DueInput{Actual: cents(6500)})
					f.check(err)
				}
				if (len(past) > 0) != strings.HasPrefix(name, "started") {
					t.Fatalf("past due dates = %v", past)
				}
				in = phone(c.to)
				in.Repeat, in.Expected = c.next, 7000
				v, err := f.update(f.jordan, b.ID, in)
				f.check(err)
				if v.Next == nil || v.Next.On.Format(time.DateOnly) != c.now {
					t.Fatalf("next = %+v, want %s", v.Next, c.now)
				}
				if v.OverdueCount > 0 != (c.now < c.today) {
					t.Fatalf("%d overdue", v.OverdueCount)
				}
				if kind == "with a comment" && v.Next.Comment != "Call them" {
					t.Fatal("the due date lost its comment")
				}
				// The month's end comes, and the due dates are made.
				f.moveTo(c.later)
				_, dues = f.readBill(f.jordan, b.ID)
				var got []string
				for _, d := range dues[len(past):] {
					got = append(got, d.On.Format(time.DateOnly))
					if *d.Expected != 7000 {
						t.Errorf("%s expects %d", d.On.Format(time.DateOnly), *d.Expected)
					}
					// Each due by the end of this month is shared, once.
					if e := d.Entry; kind == "split" && (e == nil || !e.Date.Equal(d.On) || *e.Expected != 7000) {
						t.Errorf("%s has the entry %+v", d.On.Format(time.DateOnly), e)
					}
				}
				if len(got) < len(c.then) || !slices.Equal(got[:len(c.then)], c.then) || c.next == bills.Never && len(got) != 1 {
					t.Fatalf("by %s the due dates = %v, want %v", c.later, got, c.then)
				}
				if n := f.count(`split_entries where deleted_at is null`); kind == "split" && n != int64(len(dues)) {
					t.Fatalf("%d entries for %d due dates", n, len(dues))
				}
			})
		}
	}
}

// TestBillMovesWhole: everything of a bill that has not started keeps its place
// when the first date changes: the due date that a split starts with, and a
// later one with a comment.
func TestBillMovesWhole(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, phone("2026-11-20"))
	f.splitBill(b.ID, "2026-12-20")
	_, err := f.changeDue(f.jordan, b.ID, "2027-01-20", accounts.DueInput{Comment: ptr("New plan")})
	f.check(err)
	v, err := f.update(f.jordan, b.ID, phone("2026-12-22"))
	f.check(err)
	if !v.Split.FromOn.Equal(day("2027-01-22")) {
		t.Fatalf("the split starts %s, want 2027-01-22", v.Split.FromOn.Format(time.DateOnly))
	}
	f.moveTo("2027-02-10")
	f.wantDues(f.jordan, b.ID, "2026-12-22 6500 overdue", "2027-01-22 6500 overdue entry 2027-01-22 2027-01 6500",
		"2027-02-22 6500 notPaid entry 2027-02-22 2027-02 6500")
	if _, dues := f.readBill(f.jordan, b.ID); dues[2].Comment != "New plan" {
		t.Fatalf("the third due date = %+v", dues[2].Due)
	}
}

// TestBillMovesWholeWhenSettled: an entry in a settled month refuses the move.
func TestBillMovesWholeWhenSettled(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.shared(phone("2026-11-20")))
	f.settle("2026-11-01")
	if _, err := f.update(f.jordan, b.ID, phone("2026-12-02")); conflictReason(err) != monthSettled {
		t.Fatalf("move out of a settled month = %v", err)
	}
	f.wantDues(f.jordan, b.ID, "2026-11-20 6500 notPaid entry 2026-11-20 2026-11 6500")
}

// TestBillStartedByAPayment: a due date paid ahead starts the bill, and stays.
func TestBillStartedByAPayment(t *testing.T) {
	t.Parallel()
	for name, paid := range map[string]accounts.DueInput{"actual amount": {Actual: cents(6500)}, "paid another way": {Closed: ptr(true)}} {
		for _, split := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, split %t", name, split), func(t *testing.T) {
				f := newLinkFixture(t)
				in := phone("2026-11-20")
				if split {
					in = f.shared(in)
				}
				b := f.addBill(f.jordan, in)
				_, err := f.changeDue(f.jordan, b.ID, "2026-11-20", paid)
				f.check(err)
				_, err = f.update(f.jordan, b.ID, phone("2027-02-05"))
				f.check(err)
				f.moveTo("2027-02-01")
				_, dues := f.readBill(f.jordan, b.ID)
				var got []string
				for _, d := range dues {
					got = append(got, d.On.Format(time.DateOnly))
				}
				if want := []string{"2026-11-20", "2026-12-20", "2027-02-05"}; !slices.Equal(got, want) {
					t.Fatalf("due dates = %v, want %v", got, want)
				}
			})
		}
	}
}

// TestBillLaterDueDateStays: of a bill that has started, a later due date with a
// comment stays, also before the new first date.
func TestBillLaterDueDateStays(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, phone("2026-10-20"))
	_, err := f.changeDue(f.jordan, b.ID, "2026-12-20", accounts.DueInput{Comment: ptr("New plan")})
	f.check(err)
	_, err = f.update(f.jordan, b.ID, phone("2027-02-05"))
	f.check(err)
	f.moveTo("2027-02-01")
	f.wantDues(f.jordan, b.ID, "2026-10-20 6500 overdue", "2026-11-20 6500 overdue", "2026-12-20 6500 overdue", "2027-02-05 6500 notPaid")
}

// TestBillDateNotStored: the rule holds for a due date that only the schedule
// gives, and for one of a bill whose earlier ones are paid.
func TestBillDateNotStored(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	in := phone("2025-12-20")
	in.Repeat, in.Actual = bills.Yearly, cents(6500)
	b := f.addBill(f.jordan, in)
	in.Actual, in.FirstOn = nil, day("2026-11-03")
	_, err := f.update(f.jordan, b.ID, in)
	f.check(err)
	f.wantDues(f.jordan, b.ID, "2025-12-20 6500/6500 paid", "2026-12-20 6500 notPaid")
	f.moveTo("2027-10-01")
	f.wantDues(f.jordan, b.ID, "2025-12-20 6500/6500 paid", "2026-12-20 6500 overdue", "2027-11-03 6500 notPaid")
}

// TestBillUnusedDayIsNotTaken: a day the upcoming due date does not move to can
// have another due date.
func TestBillUnusedDayIsNotTaken(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.shared(phone("2026-11-20")))
	f.exec(`insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents, actual_cents) values ($1, '2026-11-05', '2026-11-05', 6500, 6500)`, b.ID)
	_, err := f.update(f.jordan, b.ID, phone("2026-11-05"))
	f.check(err)
	f.wantDues(f.jordan, b.ID, "2026-11-05 6500/6500 paid", "2026-11-20 6500 notPaid entry 2026-11-20 2026-11 6500")
}

// TestBillSplitStart: the split of a bill that has started does not start on a
// day its first due date did not move to. That of one that has not starts with
// the new first date.
func TestBillSplitStart(t *testing.T) {
	t.Parallel()
	for first, want := range map[string][2]string{
		"2026-11-05": {"2026-11-20", "2026-11-05"},
		"2026-12-02": {"2026-11-20", "2026-12-02"},
		"2026-11-18": {"2026-11-18", "2026-11-18"},
	} {
		for i, from := range []string{"2026-10-20", "2026-11-20"} {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, phone(from))
			f.splitBill(b.ID, "2026-11-20")
			v, err := f.update(f.jordan, b.ID, phone(first))
			f.check(err)
			if got := v.Split.FromOn.Format(time.DateOnly); got != want[i] {
				t.Errorf("from %s to %s: the split starts %s, want %s", from, first, got, want[i])
			}
		}
	}
}

// TestBillPrivateDateStaysPrivate: a change to the bill never shares a due date
// from before its split. When the bill's date moves into the split, a new due
// date takes the place of a private one that holds nothing.
func TestBillPrivateDateStaysPrivate(t *testing.T) {
	t.Parallel()
	const paid = "2026-10-20 6500/6500 paid"
	note := accounts.DueInput{Comment: ptr("PRIVATE NOTE")}
	for name, c := range map[string]struct {
		to      string
		repeat  bills.Repeat
		holds   *accounts.DueInput // what the private due date of November 20 holds
		refused bool
		later   string // when the due dates are read again
		jordan  []string
		casey   []string
	}{
		"never, before the split": {to: "2026-11-25", repeat: bills.Never, later: "2026-12-26",
			jordan: []string{paid, "2026-11-25 6500 overdue"}, casey: []string{}},
		"never, before the split, with a comment": {to: "2026-11-25", repeat: bills.Never, holds: &note, later: "2026-12-26",
			jordan: []string{paid, "2026-11-25 6500 overdue"}, casey: []string{}},
		"yearly, before the split": {to: "2026-11-25", repeat: bills.Yearly, later: "2027-11-02",
			jordan: []string{paid, "2026-11-25 6500 overdue", "2027-11-25 6500 notPaid entry 2027-11-25 2027-11 6500"},
			casey:  []string{"2027-11-25 6500 notPaid entry 2027-11-25 2027-11 6500"}},
		"yearly, before the split, with a comment": {to: "2026-11-25", repeat: bills.Yearly, holds: &note, later: "2027-11-02",
			jordan: []string{paid, "2026-11-25 6500 overdue", "2027-11-25 6500 notPaid entry 2027-11-25 2027-11 6500"},
			casey:  []string{"2027-11-25 6500 notPaid entry 2027-11-25 2027-11 6500"}},
		"never, in the split": {to: "2026-12-25", repeat: bills.Never, later: "2026-12-02",
			jordan: []string{paid, "2026-12-25 6500 notPaid entry 2026-12-25 2026-12 6500"},
			casey:  []string{"2026-12-25 6500 notPaid entry 2026-12-25 2026-12 6500"}},
		"yearly, in the split": {to: "2026-12-25", repeat: bills.Yearly, later: "2026-12-02",
			jordan: []string{paid, "2026-12-25 6500 notPaid entry 2026-12-25 2026-12 6500"},
			casey:  []string{"2026-12-25 6500 notPaid entry 2026-12-25 2026-12 6500"}},
		"never, on the split's first day":      {to: "2026-12-20", repeat: bills.Never, holds: &note, refused: true},
		"never, in the split, with a comment":  {to: "2026-12-25", repeat: bills.Never, holds: &note, refused: true},
		"never, in the split, with an amount":  {to: "2026-12-25", repeat: bills.Never, holds: &accounts.DueInput{Expected: cents(100)}, refused: true},
		"never, in the split, with a date":     {to: "2026-12-25", repeat: bills.Never, holds: &accounts.DueInput{On: ptr(day("2026-11-22"))}, refused: true},
		"yearly, in the split, with a comment": {to: "2026-12-25", repeat: bills.Yearly, holds: &note, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, phone("2026-10-20"))
			_, err := f.changeDue(f.jordan, b.ID, "2026-10-20", accounts.DueInput{Actual: cents(6500)})
			f.check(err)
			if c.holds != nil {
				_, err := f.changeDue(f.jordan, b.ID, "2026-11-20", *c.holds)
				f.check(err)
			}
			f.splitBill(b.ID, "2026-12-20")
			private := f.scalar(`select id from bill_dues where bill_id = $1 and scheduled_on = '2026-11-20'`, b.ID)
			in := phone(c.to)
			in.Repeat = c.repeat
			v, err := f.update(f.jordan, b.ID, in)
			if c.refused {
				if conflictReason(err) != "The next due date is not split and holds details of its own. Choose a day before the split starts." {
					t.Fatalf("UpdateBill = %v, want a refusal", err)
				}
				if n := f.count(`bill_dues where id = $1 and scheduled_on = '2026-11-20'`, private); n != 1 {
					t.Fatal("the private due date changed")
				}
				return
			}
			f.check(err)
			if got := v.Split.FromOn.Format(time.DateOnly); got != "2026-12-20" {
				t.Fatalf("the split starts %s", got)
			}
			if n := f.count(`bill_dues where id = $1 and scheduled_on >= '2026-12-20'`, private); n != 0 {
				t.Fatal("the private due date is in the split")
			}
			f.moveTo(c.later)
			f.wantDues(f.jordan, b.ID, c.jordan...)
			f.wantDues(f.casey, b.ID, c.casey...)
			if n := f.count(`split_entries where comment <> ''`); n != 0 {
				t.Fatal("the group reads the private comment")
			}
		})
	}
	t.Run("a member's change to never", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-11-20"))
		_, err := f.changeDue(f.jordan, b.ID, "2026-11-20", note)
		f.check(err)
		f.splitBill(b.ID, "2026-12-20")
		in := phone("2026-12-25")
		in.Repeat = bills.Never
		_, err = f.update(f.casey, b.ID, in)
		f.check(err)
		f.wantDues(f.casey, b.ID, "2026-12-25 6500 notPaid")
		f.wantDues(f.jordan, b.ID, "2026-11-20 6500 notPaid", "2026-12-25 6500 notPaid")
	})
	t.Run("the date moves earlier after a member's change to never", func(t *testing.T) {
		for to, from := range map[string]string{"2026-11-18": "2026-12-20", "2026-11-22": "2026-11-22"} {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, phone("2026-11-20"))
			f.splitBill(b.ID, "2026-12-20")
			in := phone("2026-12-25")
			in.Repeat = bills.Never
			_, err := f.update(f.casey, b.ID, in)
			f.check(err)
			in.FirstOn = day(to)
			v, err := f.update(f.jordan, b.ID, in)
			f.check(err)
			if got := v.Split.FromOn.Format(time.DateOnly); got != from {
				t.Errorf("to %s: the split starts %s, want %s", to, got, from)
			}
			if n := f.count(`split_entries where bill_date = '2026-11-20'`); n != 0 {
				t.Errorf("to %s: the private due date is shared", to)
			}
		}
	})
	t.Run("a shared one takes the place", func(t *testing.T) {
		for _, r := range []bills.Repeat{bills.Never, bills.Yearly} {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, phone("2026-10-20"))
			f.splitBill(b.ID, "2026-12-20")
			_, err := f.changeDue(f.casey, b.ID, "2026-12-20", accounts.DueInput{Comment: ptr("New plan")})
			f.check(err)
			in := phone("2026-12-25")
			in.Repeat = r
			_, err = f.update(f.jordan, b.ID, in)
			f.check(err)
			f.wantDues(f.casey, b.ID, "2026-12-25 6500 notPaid")
			if _, dues := f.readBill(f.casey, b.ID); dues[0].Comment != "New plan" {
				t.Fatalf("%s: the shared due date = %+v", r, dues[0].Due)
			}
		}
	})
	t.Run("a one-time bill", func(t *testing.T) {
		for _, comment := range []string{"", "PRIVATE NOTE"} {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, phone("2026-11-20"))
			_, err := f.changeDue(f.jordan, b.ID, "2026-11-20", accounts.DueInput{Comment: &comment})
			f.check(err)
			f.splitBill(b.ID, "2026-12-20")
			in := phone("2026-11-20")
			in.Repeat = bills.Never
			_, err = f.update(f.jordan, b.ID, in)
			f.check(err)
			_, err = f.changeDue(f.jordan, b.ID, "2026-11-20", accounts.DueInput{On: ptr(day("2026-12-25"))})
			if conflictReason(err) == "" {
				t.Fatalf("the due date moves into the split: %v", err)
			}
			in.FirstOn = day("2026-12-25")
			_, err = f.update(f.jordan, b.ID, in)
			if comment != "" {
				if conflictReason(err) == "" {
					t.Fatalf("the bill moves into the split with a comment: %v", err)
				}
				f.wantDues(f.casey, b.ID)
				continue
			}
			f.check(err)
			f.wantDues(f.casey, b.ID, "2026-12-25 6500 notPaid")
		}
	})
	t.Run("a day between two due dates", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-10-20"))
		f.splitBill(b.ID, "2026-11-25")
		if v, _ := f.readBill(f.jordan, b.ID); !v.Split.FromOn.Equal(day("2026-12-20")) {
			t.Fatalf("the split starts %s, want its first due date", v.Split.FromOn.Format(time.DateOnly))
		}
		_, err := f.update(f.jordan, b.ID, phone("2026-11-28"))
		f.check(err)
		f.moveTo("2026-12-01")
		f.wantDues(f.jordan, b.ID, "2026-10-20 6500 overdue", "2026-11-28 6500 overdue", "2026-12-28 6500 notPaid entry 2026-12-28 2026-12 6500")
		f.wantDues(f.casey, b.ID, "2026-12-28 6500 notPaid entry 2026-12-28 2026-12 6500")
	})
}

// TestBillSplitNeedsADueDate: a split starts with a due date of its bill, so one
// that would never share anything is refused.
func TestBillSplitNeedsADueDate(t *testing.T) {
	t.Parallel()
	split := func(f *linkFixture, id int64, from string) error {
		return pgx.BeginFunc(f.ctx, f.db, func(tx pgx.Tx) error {
			f.check(f.sp.LockGroupForLink(f.ctx, tx, f.jordan, f.group))
			b, err := bills.Lock(f.ctx, tx, id)
			f.check(err)
			_, err = f.sp.SetSplit(f.ctx, tx, f.jordan, b, splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan, FromOn: day(from)})
			return err
		})
	}
	refused := func(t *testing.T, f *linkFixture, err error) {
		t.Helper()
		var bad *splits.ValidationError
		if !errors.As(err, &bad) || bad.Field != "fromOn" {
			t.Fatalf("a split with no due date = %v", err)
		}
		if n := f.count(`bill_splits`); n != 0 {
			t.Fatal("the split is stored")
		}
	}
	t.Run("stopped bill", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-10-20"))
		f.check(f.svc.StopBill(f.ctx, f.jordan, b.ID))
		refused(t, f, split(f, b.ID, "2026-11-01"))
		f.check(split(f, b.ID, "2026-10-01"))
	})
	t.Run("one-time bill", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, plumber("2026-11-20"))
		refused(t, f, split(f, b.ID, "2026-11-21"))
		f.check(split(f, b.ID, "2026-11-20"))
	})
	t.Run("new one-time bill", func(t *testing.T) {
		f := newLinkFixture(t)
		in := f.shared(plumber("2026-11-20"))
		in.Split.FromOn = day("2026-12-20")
		_, err := f.svc.CreateBill(f.ctx, f.jordan, in)
		if validationField(err) != "fromOn" {
			t.Fatalf("CreateBill = %v", err)
		}
		if n := f.count(`bills`); n != 0 {
			t.Fatal("the bill is stored")
		}
	})
}

// TestBillSharedDateStaysShared: a change does not take a due date with an entry
// out of the split, when a private one keeps the split from starting earlier.
func TestBillSharedDateStaysShared(t *testing.T) {
	t.Parallel()
	const reason = "This bill has a due date that is not split between that day and the start of the split. Choose a later day."
	setup := func(t *testing.T, private string) (*linkFixture, int64) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-11-20"))
		_, err := f.changeDue(f.jordan, b.ID, "2026-11-20", accounts.DueInput{Actual: cents(6500)})
		f.check(err)
		f.splitBill(b.ID, "2026-12-20")
		f.exec(`update bill_dues set scheduled_on = $2, due_on = $2 where bill_id = $1 and scheduled_on = '2026-11-20'`, b.ID, day(private))
		f.moveTo("2026-12-01")
		return f, b.ID
	}
	for name, c := range map[string]struct {
		private, to string
		repeat      bills.Repeat
	}{
		"never":   {"2026-11-20", "2026-11-15", bills.Never},
		"monthly": {"2026-12-05", "2026-12-03", bills.Monthly},
	} {
		t.Run(name, func(t *testing.T) {
			f, id := setup(t, c.private)
			before := f.groupEntry()
			in := phone(c.to)
			in.Repeat = c.repeat
			if _, err := f.update(f.jordan, id, in); conflictReason(err) != reason {
				t.Fatalf("UpdateBill = %v, want a refusal", err)
			}
			if got := f.groupEntry(); got != before {
				t.Fatalf("entry = %q, was %q", got, before)
			}
		})
	}
	t.Run("never, by its due date", func(t *testing.T) {
		f, id := setup(t, "2026-11-20")
		in := phone("2026-12-22")
		in.Repeat = bills.Never
		_, err := f.update(f.jordan, id, in)
		f.check(err)
		if _, err := f.changeDue(f.jordan, id, "2026-12-22", accounts.DueInput{On: ptr(day("2026-11-15"))}); conflictReason(err) != reason {
			t.Fatalf("UpdateDue = %v, want a refusal", err)
		}
		_, err = f.changeDue(f.jordan, id, "2026-12-22", accounts.DueInput{On: ptr(day("2026-11-25"))})
		f.check(err)
		f.wantDues(f.casey, id, "2026-11-25 6500 overdue entry 2026-11-25 2026-11 6500")
	})
}

// TestBillToNeverLeavesOneDate: a bill that stops repeating has one due date of
// today or later to pay. The others go with their entries.
func TestBillToNeverLeavesOneDate(t *testing.T) {
	t.Parallel()
	// two has unpaid due dates on November 18 and 20, both with an entry, and
	// October's is overdue.
	two := func(t *testing.T, in accounts.BillInput) (*linkFixture, int64, accounts.BillInput) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, f.shared(in))
		_, err := f.changeDue(f.jordan, b.ID, "2026-12-20", accounts.DueInput{On: ptr(day("2026-11-18"))})
		f.check(err)
		if n := f.count(`split_entries where deleted_at is null`); n != 3 {
			t.Fatalf("%d entries, want 3", n)
		}
		in.FirstOn, in.Repeat = day("2026-11-25"), bills.Never
		return f, b.ID, in
	}
	const overdue, one = "2026-10-20 6500 overdue entry 2026-10-20 2026-10 6500", "2026-11-25 6500 notPaid entry 2026-11-25 2026-11 6500"
	t.Run("one stays", func(t *testing.T) {
		f, id, in := two(t, phone("2026-10-20"))
		moves := f.scalar(`select id from split_entries where bill_date = '2026-11-18'`)
		_, err := f.update(f.casey, id, in)
		f.check(err)
		if n := f.count(`split_entries where id = $1 and bill_date = '2026-11-25' and deleted_at is null`, moves); n != 1 {
			t.Fatal("the due date that stays has another entry")
		}
		f.wantDues(f.jordan, id, overdue, one)
		if n := f.count(`split_entries where deleted_at is null`); n != 2 {
			t.Fatalf("%d entries, want 2", n)
		}
	})
	t.Run("closed ones stay", func(t *testing.T) {
		f, id, in := two(t, phone("2026-10-20"))
		_, err := f.changeDue(f.jordan, id, "2026-11-20", accounts.DueInput{Closed: ptr(true)})
		f.check(err)
		_, err = f.update(f.jordan, id, in)
		f.check(err)
		if _, dues := f.readBill(f.jordan, id); len(dues) != 3 || !dues[1].Closed {
			t.Fatalf("due dates = %+v", dues)
		}
	})
	t.Run("one in a settled month", func(t *testing.T) {
		f, id, in := two(t, phone("2026-10-20"))
		// The entry of the 20th counts in December, which is settled.
		f.exec(`update split_entries set month = '2026-12-01' where bill_date = '2026-11-20'`)
		f.settle("2026-12-01")
		if _, err := f.update(f.jordan, id, in); conflictReason(err) != monthSettled {
			t.Fatalf("change to never = %v", err)
		}
	})
	t.Run("one of a group the person is not in", func(t *testing.T) {
		f, id, in := two(t, phone("2026-10-20"))
		f.exec(`update bills set paid_from_account_id = $2 where id = $1`, id, f.everyday)
		f.exec(`update bill_splits set ended_on = '2026-11-15' where bill_id = $1`, id)
		f.share(f.everyday, f.riley, accounts.RightsEdit)
		if _, err := f.update(f.riley, id, f.paidFrom(in, f.everyday)); conflictReason(err) != cannotChangeDue {
			t.Fatalf("change to never = %v", err)
		}
	})
}

// TestBillOneDateWhenSettled: the entry of a bill's one date does not move out of
// a settled month. A new name alone is fine.
func TestBillOneDateWhenSettled(t *testing.T) {
	t.Parallel()
	for _, in := range []accounts.BillInput{phone("2026-11-20"), plumber("2026-11-20")} {
		t.Run(string(in.Repeat), func(t *testing.T) {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, f.shared(in))
			f.settle("2026-11-01")
			before := f.groupEntry()
			to := in
			to.FirstOn, to.Repeat = day("2026-11-25"), bills.Never
			if _, err := f.update(f.jordan, b.ID, to); conflictReason(err) != monthSettled {
				t.Fatalf("change to never = %v", err)
			}
			in.Name = "New name"
			_, err := f.update(f.jordan, b.ID, in)
			f.check(err)
			if got := f.groupEntry(); got != before {
				t.Fatalf("entry = %q, was %q", got, before)
			}
		})
	}
}

// TestBillKeepsItsDay: a member who is shown the last day of a short month, and
// sends it back, does not change the day the bill repeats on, however often it does.
func TestBillKeepsItsDay(t *testing.T) {
	t.Parallel()
	t.Run("amount", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-10-31"))
		f.splitBill(b.ID, "2027-02-28")
		in := phone("2027-02-28")
		in.Expected = 7000
		_, err := f.update(f.casey, b.ID, in)
		f.check(err)
		f.moveTo("2027-03-01")
		f.wantDues(f.casey, b.ID, "2027-02-28 7000 overdue entry 2027-02-28 2027-02 7000", "2027-03-31 7000 notPaid entry 2027-03-31 2027-03 7000")
	})
	t.Run("repeat", func(t *testing.T) {
		f := newLinkFixture(t)
		f.today("2028-02-01")
		in := phone("2028-02-29")
		in.Repeat = bills.Yearly
		b := f.addBill(f.jordan, in)
		f.splitBill(b.ID, "2029-02-28")
		v, _ := f.readBill(f.casey, b.ID)
		if !v.Schedule.First.Equal(day("2029-02-28")) {
			t.Fatalf("Casey is shown %s", v.Schedule.First)
		}
		in.FirstOn, in.Repeat = v.Schedule.First, bills.Monthly
		_, err := f.update(f.casey, b.ID, in)
		f.check(err)
		f.moveTo("2029-03-01")
		f.wantDues(f.jordan, b.ID, "2028-02-29 6500 overdue", "2029-02-28 6500 overdue entry 2029-02-28 2029-02 6500",
			"2029-03-29 6500 notPaid entry 2029-03-29 2029-03 6500")
	})
	// The bill's day is 20, and the first due date Casey sees is a paid one on
	// the 25th.
	t.Run("repeat, a later day", func(t *testing.T) {
		f := newLinkFixture(t)
		in := phone("2026-11-25")
		in.Repeat = bills.Yearly
		b := f.addBill(f.jordan, f.shared(in))
		_, err := f.changeDue(f.jordan, b.ID, "2026-11-25", accounts.DueInput{Actual: cents(6500)})
		f.check(err)
		in.FirstOn = day("2026-10-20")
		_, err = f.update(f.jordan, b.ID, in)
		f.check(err)
		v, _ := f.readBill(f.casey, b.ID)
		if !v.Schedule.First.Equal(day("2026-11-25")) {
			t.Fatalf("Casey is shown %s", v.Schedule.First)
		}
		in.FirstOn, in.Repeat = v.Schedule.First, bills.Monthly
		v, err = f.update(f.casey, b.ID, in)
		f.check(err)
		if v.Next == nil || !v.Next.On.Equal(day("2026-12-20")) {
			t.Fatalf("next = %+v, want 2026-12-20", v.Next)
		}
	})
	t.Run("repeat, a date of its own", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-10-31"))
		f.splitBill(b.ID, "2027-02-28")
		in := phone("2027-02-28")
		in.Repeat = bills.Yearly
		_, err := f.update(f.casey, b.ID, in)
		f.check(err)
		f.moveTo("2027-03-01")
		f.wantDues(f.casey, b.ID, "2027-02-28 6500 overdue entry 2027-02-28 2027-02 6500", "2028-02-29 6500 notPaid")
		// Monthly again, it is due on the 31st.
		in.Repeat = bills.Monthly
		_, err = f.update(f.casey, b.ID, in)
		f.check(err)
		f.moveTo("2027-04-01")
		f.wantDues(f.casey, b.ID, "2027-02-28 6500 overdue entry 2027-02-28 2027-02 6500", "2027-03-31 6500 overdue entry 2027-03-31 2027-03 6500",
			"2027-04-30 6500 notPaid entry 2027-04-30 2027-04 6500")
	})
	// The page sends the next due date with a new repeat, not the first one.
	t.Run("a later due date with a new repeat", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-10-31"))
		f.moveTo("2027-02-10")
		in := phone("2027-02-28")
		for _, in.Repeat = range []bills.Repeat{bills.Yearly, bills.Monthly} {
			v, err := f.update(f.jordan, b.ID, in)
			f.check(err)
			if got := v.Schedule.DueDay(); got != 31 {
				t.Fatalf("%s, its day is %d", in.Repeat, got)
			}
		}
		// The same date with the same repeat is a new date, typed over the one of today.
		in.FirstOn = day("2027-04-30")
		v, err := f.update(f.jordan, b.ID, in)
		f.check(err)
		if got := v.Schedule.DueDay(); got != 30 {
			t.Fatalf("a new date gives the day %d", got)
		}
	})
	t.Run("due once, then monthly again", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-10-31"))
		f.splitBill(b.ID, "2027-02-28")
		in := phone("2027-02-28")
		for _, in.Repeat = range []bills.Repeat{bills.Never, bills.Monthly} {
			_, err := f.update(f.casey, b.ID, in)
			f.check(err)
		}
		f.moveTo("2027-03-01")
		f.wantDues(f.casey, b.ID, "2027-02-28 6500 overdue entry 2027-02-28 2027-02 6500", "2027-03-31 6500 notPaid entry 2027-03-31 2027-03 6500")
	})
	t.Run("a new date gives a new day", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-10-31"))
		f.splitBill(b.ID, "2027-02-28")
		in := phone("2027-02-28")
		in.Repeat = bills.Never
		_, err := f.update(f.casey, b.ID, in)
		f.check(err)
		in.FirstOn = day("2027-02-27")
		_, err = f.update(f.casey, b.ID, in)
		f.check(err)
		in.FirstOn, in.Repeat = day("2027-02-28"), bills.Monthly
		_, err = f.update(f.casey, b.ID, in)
		f.check(err)
		f.moveTo("2027-03-01")
		f.wantDues(f.casey, b.ID, "2027-02-28 6500 overdue entry 2027-02-28 2027-02 6500", "2027-03-28 6500 notPaid entry 2027-03-28 2027-03 6500")
	})
}

// TestBillStaleRevision: a change made from an old view of the bill is refused.
func TestBillStaleRevision(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.shared(phone("2026-11-20")))
	in := phone("2026-11-20")
	in.Expected, in.Revision = 7000, b.Revision
	v, err := f.svc.UpdateBill(f.ctx, f.casey, b.ID, in)
	f.check(err)
	in.Expected = 7100
	if _, err := f.svc.UpdateBill(f.ctx, f.jordan, b.ID, in); conflictReason(err) != "This bill changed. Check it and save again." {
		t.Fatalf("a stale change = %v", err)
	}
	in.Revision = v.Revision
	v, err = f.svc.UpdateBill(f.ctx, f.jordan, b.ID, in)
	f.check(err)
	// The payer's pick counts as a change too.
	in.PaidFrom, in.Revision = &f.everyday, v.Revision
	_, err = f.svc.UpdateBill(f.ctx, f.jordan, b.ID, in)
	f.check(err)
	if _, err := f.svc.UpdateBill(f.ctx, f.jordan, b.ID, in); conflictReason(err) == "" {
		t.Fatalf("a stale change after the pick = %v", err)
	}
	// Someone with no rights is told nothing of it.
	if _, err := f.svc.UpdateBill(f.ctx, f.riley, b.ID, in); !isNotFound(err) {
		t.Fatalf("a stranger's stale change = %v", err)
	}
}

// TestBillSplitWhileWaiting: a split that begins while an operation waits for
// the bill is news for the people in it alone.
func TestBillSplitWhileWaiting(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		who  func(f *linkFixture) money.PersonID
		want func(err error) bool
	}{
		"stranger": {func(f *linkFixture) money.PersonID { return f.riley }, isNotFound},
		"owner":    {func(f *linkFixture) money.PersonID { return f.jordan }, func(err error) bool { return conflictReason(err) != "" }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, phone("2026-11-20"))
			tx, err := f.db.Begin(f.ctx)
			f.check(err)
			defer func() { _ = tx.Rollback(f.ctx) }()
			_, err = tx.Exec(f.ctx, `select 1 from bills where id = $1 for update`, b.ID)
			f.check(err)
			_, err = tx.Exec(f.ctx, `insert into bill_splits (bill_id, group_id, bill_type_id, payer_id, from_on) values ($1, $2, $3, $4, '2026-11-20')`,
				b.ID, f.group, f.electric, int64(f.jordan))
			f.check(err)
			done := make(chan error, 1)
			go func() { done <- f.svc.StopBill(f.ctx, c.who(f), b.ID) }()
			f.waitForLock()
			f.check(tx.Commit(f.ctx))
			if err := <-done; !c.want(err) {
				t.Fatalf("StopBill = %v", err)
			}
		})
	}
}

// TestBillNoSight: a bill does not exist for a person with no right on it, in
// any operation.
func TestBillNoSight(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		split bool
		who   func(f *linkFixture, id int64) money.PersonID
	}{
		"administrator":                   {false, func(*linkFixture, int64) money.PersonID { return 0 }},
		"administrator, split":            {true, func(*linkFixture, int64) money.PersonID { return 0 }},
		"stranger, split":                 {true, func(f *linkFixture, _ int64) money.PersonID { return f.riley }},
		"former member":                   {true, func(f *linkFixture, _ int64) money.PersonID { f.leave(f.casey); return f.casey }},
		"member after the split":          {true, func(f *linkFixture, id int64) money.PersonID { f.endSplit(id); return f.casey }},
		"removed from the account":        {false, func(f *linkFixture, _ int64) money.PersonID { return f.unshared() }},
		"removed from the account, split": {true, func(f *linkFixture, _ int64) money.PersonID { return f.unshared() }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			in := f.paidFrom(phone("2026-11-20"), f.everyday)
			if c.split {
				in = f.shared(in)
			}
			id := f.addBill(f.jordan, in).ID
			who := c.who(f, id)
			_, _, get := f.svc.GetBill(f.ctx, who, id)
			_, update := f.update(who, id, phone("2026-11-25"))
			_, due := f.changeDue(who, id, "2026-11-20", accounts.DueInput{Actual: cents(1)})
			_, history := f.svc.BillHistory(f.ctx, who, id, 0, 50)
			for op, err := range map[string]error{"GetBill": get, "UpdateBill": update, "UpdateDue": due, "BillHistory": history,
				"StopBill": f.svc.StopBill(f.ctx, who, id), "DeleteBill": f.svc.DeleteBill(f.ctx, who, id)} {
				if !errors.Is(err, accounts.ErrNotFound) {
					t.Errorf("%s = %v, want ErrNotFound", op, err)
				}
			}
			list, err := f.svc.ListBills(f.ctx, who)
			if len(list) != 0 || (err != nil) != (who == 0) || err != nil && !isNotFound(err) {
				t.Errorf("ListBills = %d bills, %v", len(list), err)
			}
			if who == 0 {
				if _, err := f.svc.CreateBill(f.ctx, who, phone("2026-11-20")); !isNotFound(err) {
					t.Errorf("CreateBill = %v", err)
				}
			}
			f.wantFirstDue(id, "2026-11-20 6500")
		})
	}
}

// unshared returns Riley, who edited Everyday until its owner took that back.
func (f *linkFixture) unshared() money.PersonID {
	f.share(f.everyday, f.riley, accounts.RightsEdit)
	f.share(f.everyday, f.riley, "")
	return f.riley
}

func (f *linkFixture) wantFirstDue(id int64, want string) {
	f.t.Helper()
	_, dues := f.readBill(f.jordan, id)
	if len(dues) == 0 || fmt.Sprintf("%s %d", dues[0].On.Format(time.DateOnly), *dues[0].Expected) != want {
		f.t.Fatalf("due dates = %+v, want %s", dues, want)
	}
}
