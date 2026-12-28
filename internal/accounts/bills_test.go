package accounts_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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

// phone is a $65 monthly bill due from first.
func phone(first string) accounts.BillInput {
	return accounts.BillInput{Name: "Phone", Expected: 6500, FirstOn: day(first), Repeat: bills.Monthly}
}

// plumber is a $200 bill due once.
func plumber(on string) accounts.BillInput {
	return accounts.BillInput{Name: "Plumber", Expected: 20000, FirstOn: day(on), Repeat: bills.Never}
}

// shared splits in with House as Electric, 60/40, paid by Jordan.
func (f *linkFixture) shared(in accounts.BillInput) accounts.BillInput {
	in.Split = &splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan}
	return in
}

func (f *linkFixture) paidFrom(in accounts.BillInput, account int64) accounts.BillInput {
	in.PaidFrom = &account
	return in
}

func (f *linkFixture) addBill(who money.PersonID, in accounts.BillInput) accounts.BillView {
	f.t.Helper()
	v, err := f.svc.CreateBill(f.ctx, who, in)
	f.check(err)
	return v
}

func (f *linkFixture) readBill(who money.PersonID, id int64) (accounts.BillView, []accounts.BillDue) {
	f.t.Helper()
	v, dues, err := f.svc.GetBill(f.ctx, who, id)
	f.check(err)
	return v, dues
}

// wantDues checks the due dates who sees, each as "date expected status", with
// the actual amount after a slash and the entry's amounts and month after it.
func (f *linkFixture) wantDues(who money.PersonID, id int64, want ...string) {
	f.t.Helper()
	_, dues := f.readBill(who, id)
	got := []string{}
	for _, d := range dues {
		text := d.On.Format(time.DateOnly) + " "
		if d.Expected != nil {
			text += fmt.Sprint(*d.Expected)
		}
		if d.Actual != nil {
			text += fmt.Sprintf("/%d", *d.Actual)
		}
		text += " " + string(d.Status)
		if e := d.Entry; e != nil {
			text += " entry " + e.Date.Format(time.DateOnly) + " " + e.Month.String()
			if e.Expected != nil {
				text += fmt.Sprintf(" %d", *e.Expected)
			}
			if e.Actual != nil {
				text += fmt.Sprintf("/%d", *e.Actual)
			}
		}
		got = append(got, text)
	}
	if !slices.Equal(got, want) {
		f.t.Fatalf("due dates =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (f *linkFixture) changeDue(who money.PersonID, id int64, on string, in accounts.DueInput) (accounts.BillDue, error) {
	return f.svc.UpdateDue(f.ctx, who, id, day(on), in)
}

// update changes a bill as someone who has its latest revision.
func (f *linkFixture) update(who money.PersonID, id int64, in accounts.BillInput) (accounts.BillView, error) {
	f.t.Helper()
	in.Revision = f.scalar(`select revision from bills where id = $1`, id)
	return f.svc.UpdateBill(f.ctx, who, id, in)
}

// endSplit ends the bill's running split, as Jordan.
func (f *linkFixture) endSplit(id int64) {
	f.t.Helper()
	f.check(pgx.BeginFunc(f.ctx, f.db, func(tx pgx.Tx) error {
		b, _, err := splits.LockBill(f.ctx, tx, id)
		if err != nil {
			return err
		}
		return f.sp.EndSplit(f.ctx, tx, f.jordan, b)
	}))
}

// splitBill splits the bill with House from from on, as Jordan.
func (f *linkFixture) splitBill(id int64, from string) {
	f.t.Helper()
	f.check(pgx.BeginFunc(f.ctx, f.db, func(tx pgx.Tx) error {
		if err := f.sp.LockGroupForLink(f.ctx, tx, f.jordan, f.group); err != nil {
			return err
		}
		b, err := bills.Lock(f.ctx, tx, id)
		if err != nil {
			return err
		}
		_, err = f.sp.SetSplit(f.ctx, tx, f.jordan, b, splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan, FromOn: day(from)})
		return err
	}))
	_, err := f.sp.GenerateDue(f.ctx)
	f.check(err)
}

// TestBillRights has a case for each line of the table of who sees and changes
// a bill.
func TestBillRights(t *testing.T) {
	all := accounts.BillRights{See: true, Edit: true, EditSplit: true, End: true}
	for name, c := range map[string]struct {
		split bool
		// share is the right the person has on the account the bill is paid
		// from. Without one they see nothing of it.
		share  accounts.Rights
		who    string
		rights accounts.BillRights
		read   error
		change error
	}{
		"owner":                                  {who: "Jordan", rights: all},
		"owner of a split bill":                  {split: true, who: "Jordan", rights: all},
		"account viewer":                         {share: accounts.RightsView, who: "Riley", rights: accounts.BillRights{See: true}, change: accounts.ErrForbidden},
		"account editor":                         {share: accounts.RightsEdit, who: "Riley", rights: accounts.BillRights{See: true, Edit: true, End: true}},
		"group member":                           {split: true, who: "Casey", rights: all},
		"outsider who views the paying account":  {split: true, share: accounts.RightsView, who: "Riley", rights: accounts.BillRights{See: true, Anonymous: true}, change: accounts.ErrForbidden},
		"outsider who edits the paying account":  {split: true, share: accounts.RightsEdit, who: "Riley", rights: accounts.BillRights{See: true, Anonymous: true}, change: accounts.ErrForbidden},
		"stranger":                               {who: "Riley", read: accounts.ErrNotFound, change: accounts.ErrNotFound},
		"stranger to a split bill":               {split: true, who: "Riley", read: accounts.ErrNotFound, change: accounts.ErrNotFound},
		"group member of a bill no longer split": {who: "Casey", read: accounts.ErrNotFound, change: accounts.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			who := map[string]money.PersonID{"Jordan": f.jordan, "Casey": f.casey, "Riley": f.riley}[c.who]
			in := f.paidFrom(phone("2026-11-20"), f.everyday)
			b := f.addBill(f.jordan, f.shared(in))
			if !c.split {
				f.endSplit(b.ID)
			}
			if c.share != "" {
				f.share(f.everyday, who, c.share)
			}

			v, dues, err := f.svc.GetBill(f.ctx, who, b.ID)
			if !errors.Is(err, c.read) || v.Rights != c.rights {
				t.Fatalf("GetBill = %+v, %v, want rights %+v and %v", v.Rights, err, c.rights, c.read)
			}
			list, err := f.svc.ListBills(f.ctx, who)
			f.check(err)
			if (len(list) == 1) != c.rights.See {
				t.Fatalf("ListBills has %d bills, want the bill only when it is seen", len(list))
			}
			if c.rights.See && !c.rights.Anonymous && (v.Name != "Phone" || len(dues) != 1 || v.Owner != f.jordan || (v.Split != nil) != c.split) {
				t.Fatalf("bill = %+v with %d due dates", v, len(dues))
			}
			if c.rights.Anonymous {
				wantAnonymous(t, v, dues, f.everyday)
			}

			// A person who does not see the paying account is shown none.
			in.PaidFrom = v.PaidFrom
			in.Name = "Phones"
			if _, err := f.update(who, b.ID, in); !errors.Is(err, c.change) {
				t.Fatalf("UpdateBill = %v, want %v", err, c.change)
			}
			if _, err := f.changeDue(who, b.ID, "2026-11-20", accounts.DueInput{Expected: cents(7000)}); !errors.Is(err, c.change) {
				t.Fatalf("UpdateDue = %v, want %v", err, c.change)
			}
			if err := f.svc.StopBill(f.ctx, who, b.ID); !errors.Is(err, c.change) {
				t.Fatalf("StopBill = %v, want %v", err, c.change)
			}
			wantHistory := c.read
			if c.rights.Anonymous {
				wantHistory = accounts.ErrForbidden
			}
			if _, err := f.svc.BillHistory(f.ctx, who, b.ID, 0, 50); !errors.Is(err, wantHistory) {
				t.Fatalf("BillHistory = %v, want %v", err, wantHistory)
			}
			if err := f.svc.DeleteBill(f.ctx, who, b.ID); !errors.Is(err, c.change) {
				t.Fatalf("DeleteBill = %v, want %v", err, c.change)
			}
		})
	}
}

// wantAnonymous checks that a split bill shows its date and amount and nothing
// that names it or the group.
func wantAnonymous(t *testing.T, v accounts.BillView, dues []accounts.BillDue, account int64) {
	t.Helper()
	want := bills.Bill{ID: v.ID, Name: "Split bill", Expected: v.Expected, PaidFrom: v.PaidFrom}
	if v.Bill != want || *v.Expected != 6500 || *v.PaidFrom != account || v.PaidFromName != "Everyday" || v.Split != nil || v.GroupName != "" {
		t.Fatalf("bill = %+v, want no names", v)
	}
	if len(dues) != 1 {
		t.Fatalf("%d due dates, want 1", len(dues))
	}
	d := dues[0]
	if d.ID != 0 || d.Comment != "" || d.Links != nil || d.Entry != nil || !d.On.Equal(day("2026-11-20")) || *d.Expected != 6500 || d.Status != accounts.BillNotPaid {
		t.Fatalf("due date = %+v, want its date and amount alone", d)
	}
}

// TestBillOwnerOutsideTheGroup: an owner who left the group keeps the bill, but
// not the split.
func TestBillOwnerOutsideTheGroup(t *testing.T) {
	f := newLinkFixture(t)
	in := phone("2026-12-20")
	in.Split = &splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.casey}
	b := f.addBill(f.jordan, in)
	f.exec(`delete from group_members where group_id = $1 and person_id = $2`, f.group, int64(f.jordan))
	v, _ := f.readBill(f.jordan, b.ID)
	if v.Rights != (accounts.BillRights{See: true, Edit: true, End: true}) {
		t.Fatalf("rights = %+v", v.Rights)
	}
	in.Split, in.Expected = nil, 7000
	if _, err := f.update(f.jordan, b.ID, in); err != nil {
		t.Fatal(err)
	}
	if _, err := f.changeDue(f.jordan, b.ID, "2026-12-20", accounts.DueInput{Portions: []money.Portion{{Person: f.casey, BP: 10000}}}); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("portions = %v, want ErrForbidden", err)
	}
}

func TestBillChecks(t *testing.T) {
	f := newLinkFixture(t)
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	viewed := f.syncedAccount(f.casey, accounts.KindChecking, "Viewed")
	f.share(viewed, f.jordan, accounts.RightsView)
	b := f.addBill(f.jordan, phone("2026-11-20"))
	for name, c := range map[string]struct {
		change func(*accounts.BillInput)
		field  string
	}{
		"no name":              {func(in *accounts.BillInput) { in.Name = "  " }, "name"},
		"name of 81":           {func(in *accounts.BillInput) { in.Name = strings.Repeat("é", 81) }, "name"},
		"name of 80":           {func(in *accounts.BillInput) { in.Name = strings.Repeat("é", 80) }, ""},
		"name of 1":            {func(in *accounts.BillInput) { in.Name = " P " }, ""},
		"no amount":            {func(in *accounts.BillInput) { in.Expected = 0 }, "expectedCents"},
		"1 cent":               {func(in *accounts.BillInput) { in.Expected = 1 }, ""},
		"largest amount":       {func(in *accounts.BillInput) { in.Expected = 99999999999 }, ""},
		"larger amount":        {func(in *accounts.BillInput) { in.Expected = 100000000000 }, "expectedCents"},
		"no date":              {func(in *accounts.BillInput) { in.FirstOn = time.Time{} }, "firstOn"},
		"mistyped year":        {func(in *accounts.BillInput) { in.FirstOn = day("2062-11-20") }, "firstOn"},
		"unknown repeat":       {func(in *accounts.BillInput) { in.Repeat = "weekly" }, "repeat"},
		"another's account":    {func(in *accounts.BillInput) { in.PaidFrom = &caseys }, "paidFromAccountId"},
		"account only to view": {func(in *accounts.BillInput) { in.PaidFrom = &viewed }, "paidFromAccountId"},
	} {
		t.Run(name, func(t *testing.T) {
			in := phone("2026-11-20")
			c.change(&in)
			_, create := f.svc.CreateBill(f.ctx, f.jordan, in)
			_, update := f.update(f.jordan, b.ID, in)
			for what, err := range map[string]error{"create": create, "update": update} {
				if validationField(err) != c.field || (err == nil) != (c.field == "") {
					t.Errorf("%s = %v, want field %q", what, err, c.field)
				}
			}
		})
	}
	in := phone("2026-11-20")
	in.Actual = cents(0)
	if _, err := f.svc.CreateBill(f.ctx, f.jordan, in); validationField(err) != "actualCents" {
		t.Fatalf("no actual amount = %v", err)
	}
	in.Actual = cents(6500)
	if _, err := f.update(f.jordan, b.ID, in); validationField(err) != "actualCents" {
		t.Fatalf("actual amount on a change = %v", err)
	}
	if _, err := f.update(f.jordan, b.ID, f.shared(phone("2026-11-20"))); validationField(err) != "split" {
		t.Fatalf("split on a change = %v", err)
	}
	if _, err := f.svc.CreateBill(f.ctx, 0, phone("2026-11-20")); !isNotFound(err) {
		t.Fatalf("no person = %v", err)
	}
}

// TestBillPaidFromCard: a private bill can be paid from any account its owner
// can edit, a card too. A split's own pick takes checking and savings alone.
func TestBillPaidFromCard(t *testing.T) {
	f := newLinkFixture(t)
	card := f.syncedAccount(f.jordan, accounts.KindCard, "Visa")
	b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), card))
	if b.PaidFrom == nil || *b.PaidFrom != card || b.PaidFromName != "Visa" {
		t.Fatalf("bill = %+v", b)
	}
	if _, err := f.svc.CreateBill(f.ctx, f.jordan, f.shared(f.paidFrom(phone("2026-11-20"), card))); validationField(err) != "paidFromAccountId" {
		t.Fatalf("split paid from a card = %v", err)
	}
}

func TestBillCreate(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, phone("2026-10-31"))
	if b.OverdueCount != 1 || b.Next == nil || !b.Next.On.Equal(day("2026-10-31")) || b.Kind != "bill" {
		t.Fatalf("bill = %+v", b)
	}
	f.wantDues(f.jordan, b.ID, "2026-10-31 6500 overdue", "2026-11-30 6500 notPaid")

	in := f.shared(plumber("2026-11-10"))
	in.Actual = cents(21000)
	b = f.addBill(f.jordan, in)
	if b.Next != nil || b.GroupName != "House" || b.Split.Payer != f.jordan || !b.Split.FromOn.Equal(day("2026-11-10")) {
		t.Fatalf("bill = %+v", b)
	}
	f.wantDues(f.casey, b.ID, "2026-11-10 20000/21000 paid entry 2026-11-10 2026-11 20000/21000")

	// Riley is not in House.
	if _, err := f.svc.CreateBill(f.ctx, f.riley, f.shared(phone("2026-11-20"))); !isNotFound(err) {
		t.Fatalf("split with another's group = %v", err)
	}
	if n := f.count(`bills where owner_id = $1`, int64(f.riley)); n != 0 {
		t.Fatal("the refused bill is stored")
	}
}

// TestBillNextDueDate: with nothing left to pay this month, the next due date
// is the one the schedule gives, however far ahead.
func TestBillNextDueDate(t *testing.T) {
	f := newLinkFixture(t)
	in := phone("2026-11-20")
	in.Repeat, in.Actual = bills.Yearly, cents(6500)
	b := f.addBill(f.jordan, in)
	f.wantDues(f.jordan, b.ID, "2026-11-20 6500/6500 paid", "2027-11-20 6500 notPaid")
	if b.Next == nil || !b.Next.On.Equal(day("2027-11-20")) {
		t.Fatalf("next = %+v", b.Next)
	}
}

func TestBillListOrder(t *testing.T) {
	f := newLinkFixture(t)
	paid := plumber("2026-11-01")
	paid.Name, paid.Actual = "Dentist", cents(9000)
	f.addBill(f.jordan, paid)
	f.addBill(f.jordan, phone("2026-11-20"))
	f.addBill(f.jordan, plumber("2026-11-02"))
	list, err := f.svc.ListBills(f.ctx, f.jordan)
	f.check(err)
	var got []string
	for _, b := range list {
		got = append(got, b.Name)
	}
	if want := []string{"Plumber", "Phone", "Dentist"}; !slices.Equal(got, want) {
		t.Fatalf("bills = %v, want %v", got, want)
	}
}

// TestBillChangeReachesThisMonth: a new amount and day reach the unpaid due
// date of today or later and its entry in place, inside its own month. Earlier
// ones, paid ones, and an amount or date a person changed stay.
func TestBillChangeReachesThisMonth(t *testing.T) {
	change := phone("2026-10-25")
	change.Name, change.Expected = "Phones", 7000
	const october = "2026-10-20 6500 overdue entry 2026-10-20 2026-10 6500"
	for name, c := range map[string]struct {
		private bool
		touch   *accounts.DueInput
		want    []string
	}{
		"split":             {want: []string{october, "2026-11-25 7000 notPaid entry 2026-11-25 2026-11 7000"}},
		"split, own amount": {touch: &accounts.DueInput{Expected: cents(6900)}, want: []string{october, "2026-11-25 6900 notPaid entry 2026-11-25 2026-11 6900"}},
		"split, own date":   {touch: &accounts.DueInput{On: ptr(day("2026-11-22"))}, want: []string{october, "2026-11-22 7000 notPaid entry 2026-11-22 2026-11 7000"}},
		"split, paid": {touch: &accounts.DueInput{Actual: cents(6400)}, want: []string{october, "2026-11-20 6500/6400 paid entry 2026-11-20 2026-11 6500/6400",
			"2026-12-25 7000 notPaid"}},
		"private":              {private: true, want: []string{"2026-10-20 6500 overdue", "2026-11-25 7000 notPaid"}},
		"private, own comment": {private: true, touch: &accounts.DueInput{Comment: ptr("Call them")}, want: []string{"2026-10-20 6500 overdue", "2026-11-25 7000 notPaid"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			in := phone("2026-10-20")
			if !c.private {
				in = f.shared(in)
			}
			b := f.addBill(f.jordan, in)
			if c.touch != nil {
				_, err := f.changeDue(f.jordan, b.ID, "2026-11-20", *c.touch)
				f.check(err)
			}
			entries := f.count(`split_entries`)
			_, err := f.update(f.jordan, b.ID, change)
			f.check(err)
			f.moveTo("2026-11-15")
			f.wantDues(f.jordan, b.ID, c.want...)
			if n := f.count(`split_entries`); n != entries {
				t.Fatalf("%d entries, want the %d there were", n, entries)
			}
			// An entry of an earlier due date keeps the name it was made with.
			_, dues := f.readBill(f.jordan, b.ID)
			if e := dues[0].Entry; e != nil && e.Payee != "Phone" {
				t.Fatalf("October's entry is %q", e.Payee)
			}
			if e := dues[1].Entry; e != nil && c.touch == nil && e.Payee != "Phones" {
				t.Fatalf("November's entry is %q", e.Payee)
			}
			// December follows the bill whatever November kept.
			f.moveTo("2026-12-01")
			_, dues = f.readBill(f.jordan, b.ID)
			last := dues[len(dues)-1]
			if !last.On.Equal(day("2026-12-25")) || *last.Expected != 7000 || (last.Entry == nil) != c.private {
				t.Fatalf("December = %+v", last)
			}
		})
	}
}

// TestBillChangeOneTime: the one due date of a bill that does not repeat moves
// with its entry, and a paid one keeps its date.
func TestBillChangeOneTime(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.shared(plumber("2026-11-10")))
	in := plumber("2026-11-25")
	in.Name, in.Expected = "Drain", 25000
	_, err := f.update(f.casey, b.ID, in)
	f.check(err)
	f.wantDues(f.casey, b.ID, "2026-11-25 25000 notPaid entry 2026-11-25 2026-11 25000")
	if _, dues := f.readBill(f.casey, b.ID); dues[0].Entry.Payee != "Drain" {
		t.Fatalf("entry = %+v", dues[0].Entry)
	}

	_, err = f.changeDue(f.casey, b.ID, "2026-11-25", accounts.DueInput{Actual: cents(24000)})
	f.check(err)
	in.FirstOn = day("2026-11-28")
	if _, err := f.update(f.casey, b.ID, in); conflictReason(err) != "This bill is already paid. Change the date on its due date instead." {
		t.Fatalf("new date of a paid bill = %v", err)
	}
	// The due date itself takes a corrected date, and the bill goes with it.
	due, err := f.changeDue(f.casey, b.ID, "2026-11-25", accounts.DueInput{On: ptr(day("2026-11-08"))})
	f.check(err)
	if !due.ScheduledOn.Equal(day("2026-11-08")) || due.Status != accounts.BillPaid {
		t.Fatalf("due date = %+v", due)
	}
	f.wantDues(f.casey, b.ID, "2026-11-08 25000/24000 paid entry 2026-11-08 2026-11 25000/24000")
	if v, _ := f.readBill(f.casey, b.ID); !v.Schedule.First.Equal(day("2026-11-08")) {
		t.Fatalf("bill = %+v", v)
	}
}

// TestBillDateTaken: a bill that repeated has its old due dates, and its one
// date cannot join them.
func TestBillDateTaken(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, phone("2026-11-10"))
	in := phone("2026-12-10")
	in.Repeat = bills.Never
	_, err := f.update(f.jordan, b.ID, in)
	f.check(err)
	f.moveTo("2026-12-05")
	in.FirstOn = day("2026-11-10")
	if _, err := f.update(f.jordan, b.ID, in); conflictReason(err) != "This bill has another due date on that day. Choose another day." {
		t.Fatalf("taken date = %v", err)
	}
	if _, err := f.changeDue(f.jordan, b.ID, "2026-12-10", accounts.DueInput{On: ptr(day("2026-11-10"))}); conflictReason(err) == "" {
		t.Fatalf("taken date = %v", err)
	}
}

// TestBillMovesItsSplitStart: a split starts with the first due date it covers,
// also when that moves to an earlier day. A due date that was private stays so.
func TestBillMovesItsSplitStart(t *testing.T) {
	t.Run("one-time", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, f.shared(plumber("2026-12-20")))
		_, err := f.update(f.jordan, b.ID, plumber("2026-11-18"))
		f.check(err)
		f.wantDues(f.casey, b.ID, "2026-11-18 20000 notPaid entry 2026-11-18 2026-11 20000")
	})
	t.Run("one-time, by its due date", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, f.shared(plumber("2026-12-20")))
		_, err := f.changeDue(f.casey, b.ID, "2026-12-20", accounts.DueInput{On: ptr(day("2026-11-18"))})
		f.check(err)
		f.wantDues(f.casey, b.ID, "2026-11-18 20000 notPaid entry 2026-11-18 2026-11 20000")
	})
	t.Run("monthly", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-11-20"))
		f.splitBill(b.ID, "2026-12-20")
		_, err := f.update(f.jordan, b.ID, phone("2026-11-18"))
		f.check(err)
		f.moveTo("2026-12-01")
		f.wantDues(f.jordan, b.ID, "2026-11-18 6500 overdue", "2026-12-18 6500 notPaid entry 2026-12-18 2026-12 6500")
		f.wantDues(f.casey, b.ID, "2026-12-18 6500 notPaid entry 2026-12-18 2026-12 6500")
	})
	t.Run("not over a private one", func(t *testing.T) {
		f := newLinkFixture(t)
		b := f.addBill(f.jordan, phone("2026-11-10"))
		f.splitBill(b.ID, "2026-11-12")
		_, err := f.update(f.jordan, b.ID, phone("2026-11-05"))
		f.check(err)
		f.moveTo("2026-12-01")
		f.wantDues(f.jordan, b.ID, "2026-11-10 6500 overdue", "2026-12-05 6500 notPaid entry 2026-12-05 2026-12 6500")
	})
}

// TestBillPaidFrom: while a group splits a bill its payer alone picks the
// account, and only people who see it are shown it. The owner's own pick
// applies again when the split ends.
func TestBillPaidFrom(t *testing.T) {
	f := newLinkFixture(t)
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	in := f.paidFrom(phone("2026-11-20"), f.everyday)
	in.Split = &splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.casey}
	b := f.addBill(f.jordan, in)
	if b.PaidFrom != nil {
		t.Fatalf("paid from %d, want no pick of Casey's", *b.PaidFrom)
	}
	in.Split = nil
	if _, err := f.update(f.jordan, b.ID, in); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("pick by the owner = %v, want ErrForbidden", err)
	}
	in.PaidFrom = &caseys
	v, err := f.update(f.casey, b.ID, in)
	f.check(err)
	if v.PaidFrom == nil || *v.PaidFrom != caseys || v.PaidFromName != "Casey checking" {
		t.Fatalf("bill = %+v", v)
	}
	// Jordan sees no account, and a save with none keeps Casey's.
	if v, _ := f.readBill(f.jordan, b.ID); v.PaidFrom != nil || v.PaidFromName != "" {
		t.Fatalf("Jordan sees %+v", v)
	}
	in.PaidFrom = nil
	_, err = f.update(f.jordan, b.ID, in)
	f.check(err)
	if v, _ := f.readBill(f.casey, b.ID); v.PaidFrom == nil || *v.PaidFrom != caseys {
		t.Fatalf("Casey's pick = %+v", v)
	}
	f.endSplit(b.ID)
	if v, _ := f.readBill(f.jordan, b.ID); v.PaidFrom == nil || *v.PaidFrom != f.everyday {
		t.Fatalf("after the split = %+v", v)
	}
	_, err = f.update(f.jordan, b.ID, in)
	f.check(err)
	if v, _ := f.readBill(f.jordan, b.ID); v.PaidFrom != nil {
		t.Fatalf("after the owner cleared it = %+v", v)
	}
}

func TestBillDueActualAmount(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.shared(phone("2026-11-10")))
	due, err := f.changeDue(f.casey, b.ID, "2026-11-10", accounts.DueInput{Actual: cents(6400), Comment: ptr(" Cash ")})
	f.check(err)
	if due.Status != accounts.BillPaid || due.Comment != "Cash" || actual(*due.Entry) != 6400 || due.Entry.Comment != "Cash" {
		t.Fatalf("due date = %+v, entry %+v", due, due.Entry)
	}
	due, err = f.changeDue(f.casey, b.ID, "2026-11-10", accounts.DueInput{ClearActual: ptr(true)})
	f.check(err)
	if due.Status != accounts.BillOverdue || due.Entry.Actual != nil || due.Comment != "Cash" {
		t.Fatalf("due date = %+v, entry %+v", due, due.Entry)
	}

	pay := f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO")
	f.check(f.svc.LinkToBill(f.ctx, f.jordan, pay, f.group, due.Entry.ID))
	for name, in := range map[string]accounts.DueInput{
		"typed": {Actual: cents(6400)}, "cleared": {ClearActual: ptr(true)},
	} {
		if _, err := f.changeDue(f.jordan, b.ID, "2026-11-10", in); conflictReason(err) != "This bill's amount comes from its linked transactions." {
			t.Fatalf("%s while linked = %v", name, err)
		}
	}
	if _, err := f.changeDue(f.jordan, b.ID, "2026-11-10", accounts.DueInput{Closed: ptr(true)}); conflictReason(err) == "" {
		t.Fatalf("paid another way while linked = %v", err)
	}
	_, err = f.changeDue(f.jordan, b.ID, "2026-11-10", accounts.DueInput{Actual: cents(6500), Comment: ptr("")})
	f.check(err)

	// Casey reads the payment, but cannot open its transaction.
	for who, id := range map[money.PersonID]*int64{f.jordan: &pay, f.casey: nil} {
		_, dues := f.readBill(who, b.ID)
		l := dues[0].Links
		if len(l) != 1 || l[0].Description != "PHONE CO" || l[0].Amount != -6500 || l[0].AccountName != "Everyday" || (l[0].TransactionID == nil) != (id == nil) {
			t.Fatalf("links = %+v", l)
		}
	}
}

func TestBillDuePaidAnotherWay(t *testing.T) {
	f := newLinkFixture(t)
	split := f.addBill(f.jordan, f.shared(phone("2026-11-10")))
	private := f.addBill(f.jordan, phone("2026-11-10"))
	due, err := f.changeDue(f.casey, split.ID, "2026-11-10", accounts.DueInput{Closed: ptr(true)})
	f.check(err)
	if due.Status != accounts.BillClosed || actual(*due.Entry) != 6500 {
		t.Fatalf("split due date = %+v, entry %+v", due, due.Entry)
	}
	if n := f.count(`bill_dues where closed_at is not null and closed_by = $1`, int64(f.casey)); n != 1 {
		t.Fatal("who closed it is not stored")
	}
	due, err = f.changeDue(f.casey, split.ID, "2026-11-10", accounts.DueInput{Closed: ptr(false)})
	f.check(err)
	if due.Status != accounts.BillOverdue || due.Actual != nil || due.Entry.Actual != nil {
		t.Fatalf("opened again = %+v, entry %+v", due, due.Entry)
	}
	due, err = f.changeDue(f.jordan, private.ID, "2026-11-10", accounts.DueInput{Closed: ptr(true)})
	f.check(err)
	if due.Status != accounts.BillClosed || due.Actual != nil || due.Entry != nil {
		t.Fatalf("private due date = %+v", due)
	}
}

func TestBillDueChecks(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, phone("2026-11-20"))
	for name, c := range map[string]struct {
		in    accounts.DueInput
		field string
	}{
		"expected of 0":      {accounts.DueInput{Expected: cents(0)}, "expectedCents"},
		"actual of 0":        {accounts.DueInput{Actual: cents(0)}, "actualCents"},
		"actual and clear":   {accounts.DueInput{Actual: cents(1), ClearActual: ptr(true)}, "actualCents"},
		"mistyped year":      {accounts.DueInput{On: ptr(day("2062-11-20"))}, "dueOn"},
		"comment too long":   {accounts.DueInput{Comment: ptr(strings.Repeat("a", 501))}, "comment"},
		"comment of 500":     {accounts.DueInput{Comment: ptr(strings.Repeat("a", 500))}, ""},
		"clear, not set":     {accounts.DueInput{Actual: cents(1), ClearActual: ptr(false)}, ""},
		"one date by itself": {accounts.DueInput{On: ptr(day("2026-11-23"))}, ""},
	} {
		if _, err := f.changeDue(f.jordan, b.ID, "2026-11-20", c.in); validationField(err) != c.field || (err == nil) != (c.field == "") {
			t.Errorf("%s = %v, want field %q", name, err, c.field)
		}
	}
	if _, err := f.changeDue(f.jordan, b.ID, "2026-11-21", accounts.DueInput{Comment: ptr("x")}); !isNotFound(err) {
		t.Fatalf("a date with nothing due = %v", err)
	}
	// Only this month's date changed, and one still to come can change too.
	due, err := f.changeDue(f.jordan, b.ID, "2027-02-20", accounts.DueInput{Expected: cents(7000)})
	f.check(err)
	if due.ID == 0 || *due.Expected != 7000 {
		t.Fatalf("due date = %+v", due)
	}
	if v, _ := f.readBill(f.jordan, b.ID); *v.Expected != 6500 || !v.Schedule.First.Equal(day("2026-11-20")) {
		t.Fatalf("bill = %+v", v)
	}
}

// TestBillDuePortions: one entry takes its own percentages, and the split keeps
// its own.
func TestBillDuePortions(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.shared(phone("2026-11-20")))
	half := []money.Portion{{Person: f.jordan, BP: 5000}, {Person: f.casey, BP: 5000}}
	due, err := f.changeDue(f.casey, b.ID, "2026-11-20", accounts.DueInput{Portions: half})
	f.check(err)
	v, _ := f.readBill(f.casey, b.ID)
	if !slices.Equal(due.Entry.Portions, half) || v.Split.Portions[0].BP != 6000 {
		t.Fatalf("entry %+v, split %+v", due.Entry.Portions, v.Split.Portions)
	}
	if _, err := f.changeDue(f.casey, b.ID, "2026-11-20", accounts.DueInput{Portions: half[:1]}); validationField(err) != "portions" {
		t.Fatalf("half of it = %v", err)
	}
	if _, err := f.changeDue(f.casey, b.ID, "2026-12-20", accounts.DueInput{Portions: half}); conflictReason(err) == "" {
		t.Fatalf("a due date with no entry = %v", err)
	}
}

// TestBillInSettledMonth: a settled month keeps its entry, and a new name for
// the bill does not reach it.
func TestBillInSettledMonth(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.shared(plumber("2026-11-10")))
	_, err := f.changeDue(f.jordan, b.ID, "2026-11-10", accounts.DueInput{Actual: cents(20000)})
	f.check(err)
	f.exec(`insert into settled_months (group_id, month, settled_at, settled_by, transfers) values ($1, '2026-11-01', now(), $2, '[]')`, f.group, int64(f.jordan))
	if _, err := f.changeDue(f.jordan, b.ID, "2026-11-10", accounts.DueInput{Actual: cents(1)}); conflictReason(err) != "This bill's month is settled. Reopen the month to change it." {
		t.Fatalf("change in a settled month = %v", err)
	}
	in := plumber("2026-11-10")
	in.Name = "Drain"
	_, err = f.update(f.jordan, b.ID, in)
	f.check(err)
	if v, dues := f.readBill(f.jordan, b.ID); v.Name != "Drain" || dues[0].Entry.Payee != "Plumber" {
		t.Fatalf("bill %q, entry %q", v.Name, dues[0].Entry.Payee)
	}
}

func TestBillStop(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.shared(phone("2026-09-20")))
	_, err := f.changeDue(f.jordan, b.ID, "2026-09-20", accounts.DueInput{Actual: cents(6500)})
	f.check(err)
	_, err = f.changeDue(f.jordan, b.ID, "2026-11-20", accounts.DueInput{Comment: ptr("Last one"), Expected: cents(100)})
	f.check(err)
	f.check(f.svc.StopBill(f.ctx, f.casey, b.ID))
	left := []string{"2026-09-20 6500/6500 paid entry 2026-09-20 2026-09 6500/6500", "2026-10-20 6500 overdue entry 2026-10-20 2026-10 6500"}
	f.wantDues(f.jordan, b.ID, left...)
	f.moveTo("2027-02-01")
	f.wantDues(f.jordan, b.ID, left...)
	history := len(f.billHistory(f.jordan, b.ID))
	f.check(f.svc.StopBill(f.ctx, f.jordan, b.ID))
	if n := len(f.billHistory(f.jordan, b.ID)); n != history {
		t.Fatal("stopping it again is recorded")
	}
	if _, err := f.update(f.jordan, b.ID, phone("2026-09-20")); conflictReason(err) == "" {
		t.Fatalf("change of a stopped bill = %v", err)
	}
	// What is overdue can still be paid.
	_, err = f.changeDue(f.jordan, b.ID, "2026-10-20", accounts.DueInput{Actual: cents(6500)})
	f.check(err)
}

// TestBillStopKeepsMissedDates: a date that passed before its due date was made
// is overdue after a stop.
func TestBillStopKeepsMissedDates(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, phone("2026-11-10"))
	f.today("2027-01-05")
	f.check(f.svc.StopBill(f.ctx, f.jordan, b.ID))
	f.wantDues(f.jordan, b.ID, "2026-11-10 6500 overdue", "2026-12-10 6500 overdue")
	if n := f.count(`bill_dues where bill_id = $1`, b.ID); n != 2 {
		t.Fatalf("%d due dates stored, want 2", n)
	}
}

// TestBillStopOneTime: a stop takes the due date still to come, with its entry,
// and the bill leaves the list. An overdue or paid one stays.
func TestBillStopOneTime(t *testing.T) {
	for name, c := range map[string]struct {
		on    string
		split bool
		paid  bool
		left  int
	}{
		"to come":        {on: "2026-11-20"},
		"to come, split": {on: "2026-11-20", split: true},
		"today":          {on: "2026-11-15"},
		"overdue":        {on: "2026-11-14", left: 1},
		"overdue, split": {on: "2026-11-14", split: true, left: 1},
		"paid ahead":     {on: "2026-11-20", paid: true, left: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			in := plumber(c.on)
			if c.split {
				in = f.shared(in)
			}
			if c.paid {
				in.Actual = cents(20000)
			}
			b := f.addBill(f.jordan, in)
			f.check(f.svc.StopBill(f.ctx, f.jordan, b.ID))
			f.moveTo("2026-12-20")
			_, dues := f.readBill(f.jordan, b.ID)
			list, err := f.svc.ListBills(f.ctx, f.jordan)
			f.check(err)
			if len(dues) != c.left || len(list) != c.left {
				t.Fatalf("%d due dates and %d bills listed, want %d", len(dues), len(list), c.left)
			}
			if n := f.count(`split_entries where deleted_at is null`); (n == 1) != (c.split && c.left == 1) {
				t.Fatalf("%d entries", n)
			}
		})
	}
}

// TestBillDeletedByItsEntry: a one-time bill whose shared entry was deleted on
// Splits is not in the list.
func TestBillDeletedByItsEntry(t *testing.T) {
	f := newLinkFixture(t)
	e := f.bill(f.jordan, "2026-11-10", 12000)
	list, err := f.svc.ListBills(f.ctx, f.jordan)
	f.check(err)
	if len(list) != 1 {
		t.Fatalf("%d bills, want 1", len(list))
	}
	f.check(f.sp.DeleteBill(f.ctx, f.jordan, f.group, e.ID))
	list2, err := f.svc.ListBills(f.ctx, f.jordan)
	f.check(err)
	if len(list2) != 0 {
		t.Fatalf("%d bills, want none", len(list2))
	}
	f.check(f.svc.DeleteBill(f.ctx, f.jordan, list[0].ID))
	if n := f.count(`bills`); n != 0 {
		t.Fatal("the bill is still stored")
	}
}

func TestBillDelete(t *testing.T) {
	for name, c := range map[string]struct {
		split  string // the split's first date
		touch  *accounts.DueInput
		link   bool
		reason string
	}{
		"nothing on it":    {},
		"comment":          {touch: &accounts.DueInput{Comment: ptr("x")}},
		"split to come":    {split: "2026-12-20"},
		"actual amount":    {touch: &accounts.DueInput{Actual: cents(1)}, reason: "This bill has a payment, so it cannot be deleted. Stop it instead."},
		"paid another way": {touch: &accounts.DueInput{Closed: ptr(true)}, reason: "This bill has a payment, so it cannot be deleted. Stop it instead."},
		"payment":          {split: "2026-11-20", link: true, reason: "This bill has a payment, so it cannot be deleted. Stop it instead."},
		"split entry":      {split: "2026-11-20", reason: "This bill has a month shared with a group, so it cannot be deleted. Stop it instead."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			b := f.addBill(f.jordan, phone("2026-11-20"))
			if c.split != "" {
				f.splitBill(b.ID, c.split)
			}
			if c.touch != nil {
				_, err := f.changeDue(f.jordan, b.ID, "2026-11-20", *c.touch)
				f.check(err)
			}
			if c.link {
				entry := f.scalar(`select id from split_entries`)
				f.check(f.svc.LinkToBill(f.ctx, f.jordan, f.tx(f.everyday, "2026-11-14", -6500, "PHONE CO"), f.group, entry))
			}
			err := f.svc.DeleteBill(f.ctx, f.jordan, b.ID)
			if conflictReason(err) != c.reason || (err == nil) != (c.reason == "") {
				t.Fatalf("DeleteBill = %v, want %q", err, c.reason)
			}
			_, _, err = f.svc.GetBill(f.ctx, f.jordan, b.ID)
			if isNotFound(err) != (c.reason == "") {
				t.Fatalf("GetBill after it = %v", err)
			}
			if c.reason != "" {
				return
			}
			removed := slices.Contains(f.groupKinds(), splits.KindSharedRemoved)
			if n := f.count(`bills`) + f.count(`bill_dues`) + f.count(`bill_splits`) + f.count(`bill_history`); n != 0 || removed != (c.split != "") {
				t.Fatalf("%d rows left, removal in the group's history %v", n, removed)
			}
		})
	}
}

// TestBillMemberSeesFromTheSplitOn: a group member reads no due date before the
// split's first, and cannot change one.
func TestBillMemberSeesFromTheSplitOn(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, phone("2026-09-20"))
	f.splitBill(b.ID, "2026-11-20")
	f.wantDues(f.jordan, b.ID, "2026-09-20 6500 overdue", "2026-10-20 6500 overdue", "2026-11-20 6500 notPaid entry 2026-11-20 2026-11 6500")
	f.wantDues(f.casey, b.ID, "2026-11-20 6500 notPaid entry 2026-11-20 2026-11 6500")
	if v, _ := f.readBill(f.casey, b.ID); v.OverdueCount != 0 || !v.Next.On.Equal(day("2026-11-20")) {
		t.Fatalf("Casey sees %d overdue, next %+v", v.OverdueCount, v.Next)
	}
	if _, err := f.changeDue(f.casey, b.ID, "2026-10-20", accounts.DueInput{Actual: cents(1)}); !isNotFound(err) {
		t.Fatalf("change before the split = %v", err)
	}
	// Someone who sees the account of the bill, after the split, does not see
	// who shared it.
	f.exec(`update bills set paid_from_account_id = $1`, f.everyday)
	f.share(f.everyday, f.riley, accounts.RightsView)
	_, err := f.changeDue(f.jordan, b.ID, "2026-11-20", accounts.DueInput{Actual: cents(6500)})
	f.check(err)
	f.endSplit(b.ID)
	if _, dues := f.readBill(f.riley, b.ID); len(dues) != 4 || dues[2].Entry != nil {
		t.Fatalf("Riley sees %+v", dues)
	}
}

func (f *linkFixture) billHistory(who money.PersonID, id int64) []accounts.HistoryEntry {
	f.t.Helper()
	h, err := f.svc.BillHistory(f.ctx, who, id, 0, 100)
	f.check(err)
	return h
}

// groupKinds returns the kinds in House's history of changes to bills, newest
// first.
func (f *linkFixture) groupKinds() []string {
	f.t.Helper()
	h, err := f.sp.ListHistory(f.ctx, f.jordan, f.group, 0, 100)
	f.check(err)
	var out []string
	for _, e := range h.Entries {
		if strings.HasPrefix(e.Kind, "bill.") {
			out = append(out, e.Kind)
		}
	}
	return out
}

// TestBillHistory: a change made before the split is in the bill's history
// alone. One made while split is in the group's too, without the account.
func TestBillHistory(t *testing.T) {
	f := newLinkFixture(t)
	in := f.paidFrom(phone("2026-12-20"), f.everyday)
	b := f.addBill(f.jordan, in)
	in.Expected = 6600
	_, err := f.update(f.jordan, b.ID, in)
	f.check(err)
	if got := f.groupKinds(); len(got) != 0 {
		t.Fatalf("the group's history has %v from before the split", got)
	}
	f.splitBill(b.ID, "2026-12-20")
	change := phone("2026-12-20")
	change.Expected = 6700
	_, err = f.update(f.casey, b.ID, change)
	f.check(err)
	_, err = f.changeDue(f.casey, b.ID, "2026-12-20", accounts.DueInput{Comment: ptr("New plan")})
	f.check(err)
	// A save that changes nothing leaves no record. The payer's pick of an
	// account is in the history of the account's panel alone.
	_, err = f.update(f.casey, b.ID, change)
	f.check(err)
	change.PaidFrom = &f.everyday
	_, err = f.update(f.jordan, b.ID, change)
	f.check(err)

	if got, want := historyActions(f.billHistory(f.jordan, b.ID)), []string{"bill.due", "bill.changed", "bill.changed", "bill.added"}; !slices.Equal(got, want) {
		t.Fatalf("Jordan reads %v, want %v", got, want)
	}
	casey := f.billHistory(f.casey, b.ID)
	if got, want := historyActions(casey), []string{"bill.due", "bill.changed"}; !slices.Equal(got, want) {
		t.Fatalf("Casey reads %v, want %v", got, want)
	}
	if got, want := f.groupKinds(), []string{"bill.due", "bill.changed"}; !slices.Equal(got, want) {
		t.Fatalf("the group's history has %v, want %v", got, want)
	}
	page, err := f.sp.ListHistory(f.ctx, f.casey, f.group, 0, 100)
	f.check(err)
	for _, e := range page.Entries {
		if strings.Contains(string(e.Before)+string(e.After), "paidFrom") {
			t.Fatalf("the group's history names the account: %s", e.After)
		}
	}
	var rec struct{ ExpectedCents, PaidFromAccountID int64 }
	f.check(json.Unmarshal(casey[1].After, &rec))
	if rec.ExpectedCents != 6700 || rec.PaidFromAccountID != 0 {
		t.Fatalf("Casey reads %s", casey[1].After)
	}
}

// TestBillHistoryWhileShared: a change to a due date with an entry shows once
// in the group's history, as the change of its entry.
func TestBillHistoryWhileShared(t *testing.T) {
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.shared(phone("2026-11-20")))
	_, err := f.changeDue(f.casey, b.ID, "2026-11-20", accounts.DueInput{Actual: cents(6500)})
	f.check(err)
	if got, want := f.groupKinds(), []string{"bill.updated", "bill.created", "bill.added"}; !slices.Equal(got, want) {
		t.Fatalf("the group's history has %v, want %v", got, want)
	}
	if got, want := historyActions(f.billHistory(f.casey, b.ID)), []string{"bill.due", "bill.added"}; !slices.Equal(got, want) {
		t.Fatalf("the bill's history has %v, want %v", got, want)
	}
	// A viewer of the account, once the split ended, reads no group in it.
	f.exec(`update bills set paid_from_account_id = $1`, f.everyday)
	f.share(f.everyday, f.riley, accounts.RightsView)
	f.endSplit(b.ID)
	for _, e := range f.billHistory(f.riley, b.ID) {
		if strings.Contains(string(e.Before)+string(e.After), "split") {
			t.Fatalf("Riley reads the split: %s", e.After)
		}
	}
}

// TestBillFeedCurrency: a change of a bill says which currency its amounts are in.
func TestBillFeedCurrency(t *testing.T) {
	f := newLinkFixture(t)
	euros := f.syncedAccount(f.jordan, accounts.KindChecking, "Euros")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	want := map[string]string{"In euros": "EUR", "In dollars": "USD", "No account": "USD", "Was split": "USD"}
	for name, account := range map[string]*int64{"In euros": &euros, "In dollars": &f.everyday, "No account": nil, "Was split": &f.everyday} {
		in := phone("2026-11-20")
		in.Name, in.PaidFrom = name, account
		id := f.addBill(f.jordan, in).ID
		if name == "Was split" {
			f.split(f.jordan, id, f.halves("2026-11-20"))
			f.exec(`update bills set paid_from_account_id = $2 where id = $1`, id, euros)
		}
	}
	got := map[string]string{}
	for _, e := range f.feed(f.jordan).Entries {
		if e.Source == accounts.FeedBill {
			got[e.BillName] = e.Currency
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("currencies = %v, want %v", got, want)
	}
}

// TestBillFeed: the whole history has each change to a bill once, for the people
// who see the bill.
func TestBillFeed(t *testing.T) {
	f := newLinkFixture(t)
	f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday))
	split := phone("2026-12-20")
	split.Name = "Water"
	f.addBill(f.jordan, f.shared(split))
	f.share(f.everyday, f.riley, accounts.RightsView)
	for who, want := range map[money.PersonID][2][]string{
		f.jordan: {{"bill.added"}, {"bill.added"}},
		f.casey:  {nil, {"bill.added"}},
		f.riley:  {{"bill.added"}, nil},
	} {
		p := f.feed(who)
		var group []string
		for _, a := range feedActions(p, accounts.FeedGroup) {
			if strings.HasPrefix(a, "bill.") {
				group = append(group, a)
			}
		}
		if own := feedActions(p, accounts.FeedBill); !slices.Equal(own, want[0]) || !slices.Equal(group, want[1]) {
			t.Fatalf("person %d reads %v of bills and %v of the group, want %v", who, own, group, want)
		}
		for _, e := range p.Entries {
			if e.Source == accounts.FeedBill && e.BillName != "Phone" {
				t.Fatalf("entry = %+v", e)
			}
		}
	}
}
