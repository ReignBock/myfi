package accounts_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// allowed names what the struct can, of booleans, allows.
func allowed(can any) string {
	v := reflect.ValueOf(can)
	var out []string
	for i := range v.NumField() {
		if v.Field(i).Bool() {
			out = append(out, v.Type().Field(i).Name)
		}
	}
	return strings.Join(out, " ")
}

// TestBillActions: what each person can do with a bill, from their rights and
// the bill's state.
func TestBillActions(t *testing.T) {
	t.Parallel()
	const everything = "Change PickPaidFrom Stop Delete Split MoveToAccount History"
	loan := func(f *linkFixture) int64 { _, bill := f.splitHomeLoan(); return bill }
	private := func(f *linkFixture) int64 {
		return f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday)).ID
	}
	split := func(f *linkFixture) int64 {
		return f.addBill(f.jordan, f.shared(f.paidFrom(phone("2026-11-20"), f.everyday))).ID
	}
	for name, c := range map[string]struct {
		bill  func(f *linkFixture) int64
		who   string
		share accounts.Rights // Riley's, on Everyday
		want  string
		due   string // on the first due date
	}{
		"a private bill":              {private, "Jordan", "", everything, "Change Handle Remove"},
		"its paying account's viewer": {private, "Riley", accounts.RightsView, "History", ""},
		"its paying account's editor": {private, "Riley", accounts.RightsEdit, "Change PickPaidFrom Stop Delete MoveToAccount History", "Change Handle Remove"},
		"a split bill's payer":        {split, "Jordan", "", "Change PickPaidFrom Stop Split EndSplit MoveToAccount AutoConfirm History", "Change Percentages Payer Handle Remove"},
		"another member":              {split, "Casey", "", "Change Stop Split EndSplit MoveToAccount AutoConfirm History", "Change Percentages Payer Handle Remove"},
		"outside the group":           {split, "Riley", accounts.RightsEdit, "", ""},
		"a stopped bill": {func(f *linkFixture) int64 {
			b := f.addBill(f.jordan, phone("2026-11-10"))
			f.check(f.svc.StopBill(f.ctx, f.jordan, b.ID))
			return b.ID
		}, "Jordan", "", "Delete Split History", "Change Handle Remove"},
		"a paid bill": {func(f *linkFixture) int64 {
			in := phone("2026-11-10")
			in.Actual = ptr[money.Cents](6500)
			return f.addBill(f.jordan, in).ID
		}, "Jordan", "", "Change PickPaidFrom Stop Split MoveToAccount History", "Change Handle"},
		"a split bill due once": {func(f *linkFixture) int64 { return f.addBill(f.jordan, f.shared(plumber("2026-11-20"))).ID }, "Casey", "",
			"Change Stop Delete Split EndSplit MoveToAccount History", "Change Percentages Payer Handle"},
		"a settled month": {func(f *linkFixture) int64 {
			in := f.shared(phone("2026-10-20"))
			in.Actual = ptr[money.Cents](6500)
			id := f.addBill(f.jordan, in).ID
			f.settle("2026-10-01")
			return id
		}, "Casey", "", "Change Stop Split EndSplit MoveToAccount AutoConfirm History", ""},
		"a loan's payment": {func(f *linkFixture) int64 { return f.billOf(f.homeLoan()) }, "Jordan", "", "Split AutoConfirm History", ""},
		"a card's payment": {func(f *linkFixture) int64 { return f.billOf(f.visa()) }, "Jordan", "", "AutoConfirm History", ""},
		"a loan's in another currency": {func(f *linkFixture) int64 {
			loan := f.homeLoan()
			f.exec(`update accounts set currency = 'EUR' where id = $1`, loan)
			return f.billOf(loan)
		}, "Jordan", "", "AutoConfirm History", ""},
		"in another currency": {func(f *linkFixture) int64 {
			f.exec(`update accounts set currency = 'EUR' where id = $1`, f.everyday)
			return f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday)).ID
		}, "Jordan", "", "Change PickPaidFrom Stop Delete MoveToAccount History", "Change Handle Remove"},
		"a split loan's payer":  {loan, "Jordan", "", "PickPaidFrom Split EndSplit AutoConfirm History", "Percentages Payer"},
		"a split loan's member": {loan, "Casey", "", "Split EndSplit History", "Percentages Payer"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			id := c.bill(f)
			if c.share != "" {
				f.share(f.everyday, f.riley, c.share)
			}
			who := map[string]money.PersonID{"Jordan": f.jordan, "Casey": f.casey, "Riley": f.riley}[c.who]
			v, dues := f.readBill(who, id)
			if got := allowed(v.Can); got != c.want {
				t.Errorf("can %q, want %q", got, c.want)
			}
			got := ""
			if len(dues) > 0 {
				got = allowed(dues[0].Can)
			}
			if got != c.due {
				t.Errorf("on the due date can %q, want %q", got, c.due)
			}
		})
	}
}

// TestBillDueActionsAfterSplit: an entry kept by a group the owner has left is
// not theirs to change.
func TestBillDueActionsAfterSplit(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	in := f.shared(phone("2026-11-10"))
	in.Actual = ptr[money.Cents](6500)
	id := f.addBill(f.jordan, in).ID
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, id))
	if _, dues := f.readBill(f.jordan, id); allowed(dues[0].Can) != "Change Percentages Payer Handle" || allowed(dues[1].Can) != "Change Handle Remove" {
		t.Fatalf("a member can %+v, %+v", dues[0].Can, dues[1].Can)
	}
	f.leave(f.jordan)
	_, dues := f.readBill(f.jordan, id)
	if allowed(dues[0].Can) != "" || allowed(dues[1].Can) != "Change Handle Remove" {
		t.Fatalf("after leaving can %+v, %+v", dues[0].Can, dues[1].Can)
	}
	var refused *accounts.ConflictError
	if _, err := f.changeDue(f.jordan, id, "2026-11-10", accounts.DueInput{Comment: ptr("late")}); !errors.As(err, &refused) {
		t.Fatalf("change = %v", err)
	}
}

// TestBillTotals: what is left to pay counts each due date once, less what is
// paid of it.
func TestBillTotals(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	check := func(who money.PersonID, id int64, overdue, month money.Cents) {
		t.Helper()
		v, _ := f.readBill(who, id)
		if v.Overdue != overdue || v.LeftThisMonth != month {
			t.Errorf("%s: overdue %d and left this month %d, want %d and %d", v.Name, v.Overdue, v.LeftThisMonth, overdue, month)
		}
	}
	late := f.addBill(f.jordan, phone("2026-09-20")).ID // September and October overdue
	check(f.jordan, late, 13000, 19500)
	f.must(f.changeDue(f.jordan, late, "2026-10-20", accounts.DueInput{Expected: ptr[money.Cents](7000)}))
	check(f.jordan, late, 13500, 20000)
	f.must(f.changeDue(f.jordan, late, "2026-09-20", accounts.DueInput{Closed: ptr(true)}))
	check(f.jordan, late, 7000, 13500)
	check(f.jordan, f.addBill(f.jordan, phone("2026-12-01")).ID, 0, 0)

	loan := f.homeLoan()
	bill := f.billOf(loan)
	f.pay(loan, "2026-12-05", 85000)
	check(f.jordan, bill, 0, 100000)
	_, dues := f.readBill(f.jordan, bill)
	if d := dues[0]; d.AmountDue == nil || d.AmountDue.Paid != 85000 || d.Left != 100000 || len(d.Links) != 1 || d.Links[0].Amount != -85000 {
		t.Fatalf("a part payment = %+v", d)
	}
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	for _, who := range []money.PersonID{f.jordan, f.casey} {
		check(who, bill, 0, 100000)
		if _, dues := f.readBill(who, bill); dues[0].AmountDue != nil || len(dues[0].Links) != 1 {
			t.Fatalf("a split part payment = %+v", dues[0])
		}
	}
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, bill, &f.everyday))
	f.share(f.everyday, f.riley, accounts.RightsView)
	check(f.riley, bill, 0, 100000)
	if _, dues := f.readBill(f.riley, bill); len(dues[0].Links) != 0 {
		t.Fatalf("Riley reads the payment = %+v", dues[0])
	}
}

// TestBillLast: how the newest paid due date of a bill was paid, and how much.
func TestBillLast(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	check := func(who money.PersonID, id int64, want string) {
		t.Helper()
		v, _ := f.readBill(who, id)
		got := "none"
		if v.Last != nil {
			got = string(v.Last.Status)
			if c := v.Last.PaidAmount(); c != nil {
				got += fmt.Sprintf(" %d", *c)
			}
		}
		if got != want {
			t.Errorf("%s was last %s, want %s", v.Name, got, want)
		}
	}
	monthly := f.addBill(f.jordan, phone("2026-09-20")).ID
	check(f.jordan, monthly, "none")
	f.must(f.changeDue(f.jordan, monthly, "2026-09-20", accounts.DueInput{Actual: ptr[money.Cents](6100)}))
	check(f.jordan, monthly, "paid 6100")
	f.must(f.changeDue(f.jordan, monthly, "2026-10-20", accounts.DueInput{Closed: ptr(true)}))
	check(f.jordan, monthly, "closed")

	once := f.addBill(f.jordan, plumber("2026-11-10")).ID
	f.must(f.changeDue(f.jordan, once, "2026-11-10", accounts.DueInput{Closed: ptr(true)}))
	check(f.jordan, once, "closed")

	in := f.shared(f.paidFrom(phone("2026-11-10"), f.everyday))
	in.Actual = ptr[money.Cents](6500)
	shared := f.addBill(f.jordan, in).ID
	check(f.casey, shared, "paid 6500")
	f.share(f.everyday, f.riley, accounts.RightsView)
	check(f.riley, shared, "paid 6500")
}

// TestBillOwnerName: whose default paying account a bill falls back to, for
// someone else who can pick its account.
func TestBillOwnerName(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	check := func(who money.PersonID, id int64, want string) {
		t.Helper()
		if v, _ := f.readBill(who, id); v.OwnerName != want {
			t.Errorf("%d reads the owner %q of %s, want %q", who, v.OwnerName, v.Name, want)
		}
	}
	private := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday)).ID
	f.share(f.everyday, f.riley, accounts.RightsView)
	check(f.jordan, private, "")
	check(f.riley, private, "")
	f.share(f.everyday, f.riley, accounts.RightsEdit)
	check(f.riley, private, "Jordan")
	shared := f.addBill(f.jordan, f.shared(f.paidFrom(phone("2026-11-20"), f.everyday))).ID
	check(f.casey, shared, "")
	check(f.riley, shared, "")
}

// TestBillPeople: a bill names the people of its split and entries, those who
// left the group too, and nobody to someone who sees it without names.
func TestBillPeople(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	names := func(who money.PersonID, id int64) string {
		v, _ := f.readBill(who, id)
		var out []string
		for _, p := range v.People {
			out = append(out, p.Name)
		}
		return strings.Join(out, " ")
	}
	in := f.shared(f.paidFrom(phone("2026-11-10"), f.everyday))
	in.Actual = ptr[money.Cents](6500)
	id := f.addBill(f.jordan, in).ID
	f.share(f.everyday, f.riley, accounts.RightsEdit)
	if got := names(f.jordan, id); got != "Jordan Casey" {
		t.Errorf("Jordan reads %q", got)
	}
	if got := names(f.riley, id); got != "" {
		t.Errorf("Riley reads %q", got)
	}
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, id))
	f.leave(f.casey)
	if got := names(f.jordan, id); got != "Jordan Casey" {
		t.Errorf("after the split Jordan reads %q", got)
	}
	if got := names(f.riley, id); got != "" {
		t.Errorf("after the split Riley reads %q", got)
	}
}

// TestEntryTargets: an entry opens its bill, or its transaction, only for people
// who see that.
func TestEntryTargets(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	in := f.shared(phone("2026-11-10"))
	in.Actual = ptr[money.Cents](6500)
	bill := f.addBill(f.jordan, in).ID
	tx := f.dinner()
	dinner := f.splitTx(f.jordan, tx, f.halves("2026-11-01"))
	entry := f.entryAt(bill, "2026-11-10")
	targets := func(who money.PersonID) string {
		t.Helper()
		got, err := f.svc.EntryTargets(f.ctx, who, []int64{entry.ID, dinner.ID})
		f.check(err)
		text := func(id *int64) string {
			if id == nil {
				return "-"
			}
			return fmt.Sprint(*id)
		}
		a, b := got[entry.ID], got[dinner.ID]
		return strings.Join([]string{text(a.BillID), text(a.TransactionID), text(b.BillID), text(b.TransactionID), text(b.AccountID)}, " ")
	}
	if got, want := targets(f.jordan), fmt.Sprintf("%d - - %d %d", bill, tx, f.everyday); got != want {
		t.Errorf("Jordan opens %s, want %s", got, want)
	}
	if got, want := targets(f.casey), fmt.Sprintf("%d - - - -", bill); got != want {
		t.Errorf("Casey opens %s, want %s", got, want)
	}
	f.share(f.everyday, f.casey, accounts.RightsView)
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	if got, want := targets(f.casey), fmt.Sprintf("- - - %d %d", tx, f.everyday); got != want {
		t.Errorf("after the split Casey opens %s, want %s", got, want)
	}
	f.exec(`update accounts set hidden = true where id = $1`, f.everyday)
	if got, want := targets(f.casey), "- - - - -"; got != want {
		t.Errorf("once Everyday is hidden Casey opens %s, want %s", got, want)
	}
	if got, want := targets(f.jordan), fmt.Sprintf("%d - - %d %d", bill, tx, f.everyday); got != want {
		t.Errorf("once Everyday is hidden Jordan opens %s, want %s", got, want)
	}
}

// TestHistoryPeople: the names behind a bill's history.
func TestHistoryPeople(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	id := f.addBill(f.jordan, f.shared(phone("2026-11-20"))).ID
	got, err := f.svc.HistoryPeople(f.ctx, f.billHistory(f.jordan, id))
	f.check(err)
	if len(got) != 2 || got[f.jordan] != "Jordan" || got[f.casey] != "Casey" {
		t.Fatalf("people = %v", got)
	}
}

// TestBillForbidden: rights too low on a bill are told apart from those on an
// account.
func TestBillForbidden(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	id := f.addBill(f.jordan, f.shared(f.paidFrom(phone("2026-11-20"), f.everyday))).ID
	if err := f.svc.SetSplitPaidFrom(f.ctx, f.casey, id, nil); !errors.Is(err, accounts.ErrBillForbidden) || !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("a member who does not pay = %v", err)
	}
	f.share(f.everyday, f.riley, accounts.RightsEdit)
	if err := f.svc.StopBill(f.ctx, f.riley, id); !errors.Is(err, accounts.ErrBillForbidden) {
		t.Fatalf("an outsider = %v", err)
	}
}

// TestBillCardPayoffDue: a card's payment and a payoff inside it can be due on one
// date, and are told apart.
func TestBillCardPayoffDue(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2027-01-05")
	f.days(f.jordan, 1)
	card := f.card(f.jordan, "Card", 10)
	_, err := f.svc.AddPromotion(f.ctx, f.jordan, card, accounts.PromotionInput{Name: "Laptop", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-04-20"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 50000, PurchaseCents: 120000, PayoffDays: ptr(10)})
	f.check(err)
	f.balance(card, "2027-04-01", -60000)
	f.moveTo("2027-04-03")
	_, dues := f.readBill(f.jordan, f.billOf(card))
	var got []string
	for _, d := range dues {
		if d.On.Equal(day("2027-04-10")) {
			got = append(got, d.AmountDue.PromotionName)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"", "Laptop"}) {
		t.Fatalf("due on Apr 10 = %q of %+v", got, dues)
	}
}
