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

// billOps calls every operation of a bill as who, on the due date on, and returns
// the errors by operation. loan is one that who can edit.
func (f *linkFixture) billOps(who money.PersonID, bill, loan, tx int64, on string) map[string]error {
	_, change := f.update(who, bill, phone(on))
	_, due := f.changeDue(who, bill, on, accounts.DueInput{Comment: ptr("late")})
	_, portions := f.changeDue(who, bill, on, accounts.DueInput{Split: splits.EntryChange{Portions: f.halves(on).Portions}})
	_, handled := f.changeDue(who, bill, on, accounts.DueInput{Closed: ptr(true)})
	_, split := f.svc.SplitBill(f.ctx, who, bill, f.halves(on))
	_, end := f.svc.EndBillSplit(f.ctx, who, bill)
	_, move := f.svc.MoveBillToAccount(f.ctx, who, bill, loan)
	_, history := f.svc.BillHistory(f.ctx, who, bill, 0, 10)
	_, auto := f.svc.AutoConfirmOf(f.ctx, who, accounts.AutoBill, bill)
	return map[string]error{"change": change, "due": due, "portions": portions, "handled": handled, "split": split, "end": end, "move": move,
		"history": history, "auto-confirm": auto,
		"stop":   f.svc.StopBill(f.ctx, who, bill),
		"delete": f.svc.DeleteBill(f.ctx, who, bill),
		"pick":   f.svc.SetSplitPaidFrom(f.ctx, who, bill, nil),
		"switch": f.svc.SetAutoConfirm(f.ctx, who, accounts.AutoBill, bill, true),
		"link":   f.svc.LinkToDue(f.ctx, who, tx, bill, day(on))}
}

// TestSplitBillTellsNoKind: no answer tells someone who sees only that an account
// pays a split bill whether that bill is the payment of a loan.
func TestSplitBillTellsNoKind(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	_, ofLoan := f.splitHomeLoan()
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, ofLoan, &f.everyday))
	entered := f.addBill(f.jordan, f.shared(f.paidFrom(phone("2026-12-15"), f.everyday))).ID
	f.share(f.everyday, f.riley, accounts.RightsEdit)
	theirs := f.loan(f.riley, "Car loan", 1, 20000)
	tx := f.tx(f.everyday, "2026-12-09", -6500, "PHONE CO")
	one, two := f.billOps(f.riley, entered, theirs, tx, "2026-12-15"), f.billOps(f.riley, ofLoan, theirs, tx, "2026-12-15")
	for op, err := range one {
		if err == nil || two[op] == nil || err.Error() != two[op].Error() {
			t.Errorf("%s: an entered bill answers %v, a loan's %v", op, err, two[op])
		}
	}
	if !errors.Is(two["change"], accounts.ErrBillForbidden) || !errors.Is(two["link"], accounts.ErrForbidden) {
		t.Errorf("change = %v, link = %v", two["change"], two["link"])
	}
}

// TestEntryTargetHiddenName: an entry does not open a bill whose name the person
// may not see now.
func TestEntryTargetHiddenName(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	in := f.shared(f.paidFrom(phone("2026-11-10"), f.everyday))
	in.Actual = ptr[money.Cents](6500)
	bill := f.addBill(f.jordan, in).ID
	entry := f.entryAt(bill, "2026-11-10")
	f.split(f.jordan, bill, f.cabin("2026-12-10", f.jordan, f.riley))
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, bill, &f.everyday))
	f.share(f.everyday, f.casey, accounts.RightsView)
	if v, _ := f.readBill(f.casey, bill); !v.Rights.Anonymous {
		t.Fatalf("Casey sees %+v", v)
	}
	for who, opens := range map[money.PersonID]bool{f.jordan: true, f.casey: false} {
		got, err := f.svc.EntryTargets(f.ctx, who, []int64{entry.ID})
		f.check(err)
		if (got[entry.ID].BillID != nil) != opens {
			t.Errorf("%d opens %+v", who, got[entry.ID])
		}
	}
}

// TestBillFlagsMatchOperations: a person is offered what an operation then does,
// and nothing that it refuses.
func TestBillFlagsMatchOperations(t *testing.T) {
	t.Parallel()
	type person struct {
		name  string
		share accounts.Rights // on Everyday, or for a loan or card on that
	}
	jordan, casey := person{name: "Jordan"}, person{name: "Casey"}
	private := func(in func(f *linkFixture) accounts.BillInput) func(f *linkFixture) int64 {
		return func(f *linkFixture) int64 { return f.addBill(f.jordan, f.paidFrom(in(f), f.everyday)).ID }
	}
	monthly := func(on string) func(f *linkFixture) int64 {
		return private(func(*linkFixture) accounts.BillInput { return phone(on) })
	}
	split := func(on string) func(f *linkFixture) int64 {
		return private(func(f *linkFixture) accounts.BillInput { return f.shared(phone(on)) })
	}
	paid := func(shared bool) func(f *linkFixture) int64 {
		return private(func(f *linkFixture) accounts.BillInput {
			in := phone("2026-11-10")
			in.Actual = ptr[money.Cents](6500)
			if shared {
				in = f.shared(in)
			}
			return in
		})
	}
	stopped := func(bill func(f *linkFixture) int64) func(f *linkFixture) int64 {
		return func(f *linkFixture) int64 {
			id := bill(f)
			f.check(f.svc.StopBill(f.ctx, f.jordan, id))
			return id
		}
	}
	lateLoan := func(f *linkFixture) int64 { return f.billOf(f.oldLoan(nil)) }
	for name, c := range map[string]struct {
		bill func(f *linkFixture) int64
		who  []person
	}{
		"private": {monthly("2026-10-20"), []person{jordan, casey, {"Riley", accounts.RightsView}, {"Riley", accounts.RightsEdit}}},
		"linked": {func(f *linkFixture) int64 {
			id := monthly("2026-11-10")(f)
			f.linkDue(f.jordan, f.tx(f.everyday, "2026-11-10", -6500, "PHONE CO"), id, "2026-11-10")
			return id
		}, []person{jordan}},
		"paid":                          {paid(false), []person{jordan}},
		"split":                         {split("2026-10-20"), []person{jordan, casey, {"Riley", accounts.RightsEdit}}},
		"split, stopped":                {stopped(split("2026-11-10")), []person{jordan, casey}},
		"stopped":                       {stopped(monthly("2026-11-10")), []person{jordan, {"Riley", accounts.RightsEdit}}},
		"stopped with nothing left due": {stopped(monthly("2026-11-20")), []person{jordan}},
		"stopped with a month of a group": {func(f *linkFixture) int64 {
			id := paid(true)(f)
			f.must(f.svc.EndBillSplit(f.ctx, f.jordan, id))
			f.check(f.svc.StopBill(f.ctx, f.jordan, id))
			return id
		}, []person{jordan}},
		"stopped with a month of a group left": {func(f *linkFixture) int64 {
			id := paid(true)(f)
			f.must(f.svc.EndBillSplit(f.ctx, f.jordan, id))
			f.check(f.svc.StopBill(f.ctx, f.jordan, id))
			f.leave(f.jordan)
			return id
		}, []person{jordan}},
		"in another currency": {func(f *linkFixture) int64 {
			id := monthly("2026-11-20")(f)
			f.exec(`update accounts set currency = 'EUR' where id = $1`, f.everyday)
			return id
		}, []person{jordan, {"Riley", accounts.RightsEdit}}},
		"split, the owner's account now in another currency": {func(f *linkFixture) int64 {
			id := split("2026-11-20")(f)
			f.exec(`update accounts set currency = 'EUR' where id = $1`, f.everyday)
			return id
		}, []person{jordan, casey}},
		"due once": {private(func(f *linkFixture) accounts.BillInput { return f.shared(plumber("2026-11-20")) }), []person{jordan, casey}},
		"settled":  {func(f *linkFixture) int64 { id := split("2026-10-20")(f); f.settle("2026-10-01"); return id }, []person{jordan, casey}},
		"a loan":   {lateLoan, []person{jordan, {"Riley", accounts.RightsView}, {"Riley", accounts.RightsEdit}}},
		"a loan with a paid month": {func(f *linkFixture) int64 {
			return f.billOf(f.oldLoan(map[string]money.Cents{"2026-09-10": mortgagePayment}))
		}, []person{jordan}},
		"a split loan": {func(f *linkFixture) int64 {
			id := lateLoan(f)
			f.split(f.jordan, id, f.halves("2026-11-15"))
			return id
		}, []person{jordan, casey, {"Riley", accounts.RightsEdit}}},
		"a split loan, now in another currency": {func(f *linkFixture) int64 {
			loan := f.oldLoan(nil)
			id := f.billOf(loan)
			f.split(f.jordan, id, f.halves("2026-11-15"))
			f.exec(`update accounts set currency = 'EUR' where id = $1`, loan)
			return id
		}, []person{jordan, casey}},
		"a loan paid off": {func(f *linkFixture) int64 {
			f.moveTo("2026-12-10")
			loan := f.syncedAccount(f.jordan, accounts.KindLoan, "Car loan")
			f.exec(`update accounts set created_at = '2026-11-20T00:00:00Z' where id = $1`, loan)
			f.balance(loan, "2026-11-20", 0)
			f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
			return f.billOf(loan)
		}, []person{jordan}},
		"a card": {func(f *linkFixture) int64 {
			card := f.visa()
			f.balance(card, "2026-09-15", -50000)
			return f.billOf(card)
		}, []person{jordan, {"Riley", accounts.RightsEdit}}},
	} {
		for _, p := range c.who {
			t.Run(name+"/"+p.name+string(p.share), func(t *testing.T) {
				var f *linkFixture
				var who money.PersonID
				var id, account int64
				start := func() (accounts.BillView, []accounts.BillDue) {
					f = newLinkFixture(t)
					id = c.bill(f)
					account = f.scalar(`select coalesce(account_id, 0) from bills where id = $1`, id)
					who = map[string]money.PersonID{"Jordan": f.jordan, "Casey": f.casey, "Riley": f.riley}[p.name]
					if p.share != "" && account != 0 {
						f.share(account, f.riley, p.share)
					} else if p.share != "" {
						f.share(f.everyday, f.riley, p.share)
					}
					v, dues, err := f.svc.GetBill(f.ctx, who, id)
					if err != nil && !errors.Is(err, accounts.ErrNotFound) {
						t.Fatal(err)
					}
					return v, dues
				}
				v, dues := start()
				type op struct {
					does string
					call func(v accounts.BillView, dues []accounts.BillDue) error
				}
				ops := []op{
					{"Change", func(v accounts.BillView, _ []accounts.BillDue) error {
						_, err := f.update(who, id, accounts.BillInput{Name: "Mobile", Expected: 6600, FirstOn: v.Schedule.First, Repeat: v.Schedule.Repeat, PaidFrom: v.PaidFrom})
						return err
					}},
					{"PickPaidFrom", func(v accounts.BillView, _ []accounts.BillDue) error {
						if f.count(`bill_splits where bill_id = $1 and ended_on is null`, id) > 0 {
							return f.svc.SetSplitPaidFrom(f.ctx, who, id, nil)
						}
						_, err := f.update(who, id, accounts.BillInput{Name: "Phone", Expected: 6500, FirstOn: v.Schedule.First, Repeat: v.Schedule.Repeat})
						return err
					}},
					{"Stop", func(v accounts.BillView, _ []accounts.BillDue) error {
						if v.Schedule.StoppedOn != nil {
							return errors.New("nothing to stop")
						}
						return f.svc.StopBill(f.ctx, who, id)
					}},
					{"Delete", func(accounts.BillView, []accounts.BillDue) error { return f.svc.DeleteBill(f.ctx, who, id) }},
					{"Split", func(_ accounts.BillView, dues []accounts.BillDue) error {
						starts := []time.Time{day("2026-09-01")}
						for _, d := range dues {
							starts = append(starts, d.ScheduledOn)
						}
						in, err := f.halves("2026-11-15"), error(nil)
						if f.count(`group_members where group_id = $1 and person_id = $2`, f.group, int64(who)) == 0 {
							in = f.cabin("2026-11-15", who)
						}
						for _, in.FromOn = range starts {
							if _, err = f.svc.SplitBill(f.ctx, who, id, in); err == nil {
								return nil
							}
						}
						return err
					}},
					{"EndSplit", func(accounts.BillView, []accounts.BillDue) error {
						_, err := f.svc.EndBillSplit(f.ctx, who, id)
						return err
					}},
					{"MoveToAccount", func(accounts.BillView, []accounts.BillDue) error {
						// A bill names the loans it can go on as, and no other.
						for _, euros := range []bool{true, false} {
							loan := f.loan(who, fmt.Sprintf("Their loan, in euros %v", euros), 1, 6500)
							if euros {
								f.exec(`update accounts set currency = 'EUR' where id = $1`, loan)
							}
							v, _, _ := f.svc.GetBill(f.ctx, who, id)
							named := slices.ContainsFunc(v.MoveTo, func(a accounts.Account) bool { return a.ID == loan })
							_, err := f.svc.MoveBillToAccount(f.ctx, who, id, loan)
							if (err == nil) != named {
								t.Errorf("a loan, in euros %v, is named: %v, and the operation answers %v", euros, named, err)
							}
							if err == nil || !euros {
								return err
							}
						}
						return nil
					}},
					{"AutoConfirm", func(accounts.BillView, []accounts.BillDue) error {
						if account != 0 {
							return f.svc.SetAutoConfirm(f.ctx, who, accounts.AutoAccount, account, false)
						}
						return f.svc.SetAutoConfirm(f.ctx, who, accounts.AutoBill, id, false)
					}},
					{"History", func(accounts.BillView, []accounts.BillDue) error {
						_, err := f.svc.BillHistory(f.ctx, who, id, 0, 10)
						return err
					}},
				}
				// After one that is refused, or changes nothing that the others ask
				// about, the next goes on with the same bill.
				gentle := []string{"AutoConfirm", "History", "Due", "Percentages"}
				fresh, at := true, ""
				check := func(does string, offered bool, call func(v accounts.BillView, dues []accounts.BillDue) error) {
					t.Helper()
					if !fresh {
						v, dues = start()
					}
					fresh = !offered || slices.Contains(gentle, does)
					if err := call(v, dues); (err == nil) != offered {
						t.Errorf("%s is offered: %v, and the operation answers %v", at+does, offered, err)
					}
				}
				can := strings.Fields(allowed(v.Can))
				for _, o := range ops {
					check(o.does, slices.Contains(can, o.does), o.call)
				}
				for _, d := range dues[:min(2, len(dues))] {
					on := d.ScheduledOn.Format(time.DateOnly)
					at = on + " "
					can := strings.Fields(allowed(d.Can))
					check("Due", slices.Contains(can, "Change"), func(accounts.BillView, []accounts.BillDue) error {
						_, err := f.changeDue(who, id, on, accounts.DueInput{Comment: ptr("late")})
						return err
					})
					check("Percentages", slices.Contains(can, "Percentages"), func(accounts.BillView, []accounts.BillDue) error {
						_, err := f.changeDue(who, id, on, accounts.DueInput{Split: splits.EntryChange{Portions: f.halves(on).Portions}})
						return err
					})
					if account != 0 && d.Status == accounts.BillPaid {
						// MarkHandled takes it, but it is not offered: the payment would
						// then count nowhere, and nothing takes the mark back.
						if slices.Contains(can, "Handle") {
							t.Errorf("%sHandle is offered on a paid date", at)
						}
						continue
					}
					check("Handle", slices.Contains(can, "Handle"), func(accounts.BillView, []accounts.BillDue) error {
						if account != 0 {
							return f.svc.MarkHandled(f.ctx, who, account, d.On, accounts.DueItem{})
						}
						_, err := f.changeDue(who, id, on, accounts.DueInput{Closed: ptr(true)})
						return err
					})
				}
			})
		}
	}
}

// TestBillHistoryOfLeftGroup: an owner who has left a group reads the names it had
// while they were in it, and nothing of what came after.
func TestBillHistoryOfLeftGroup(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := f.addBill(f.jordan, f.shared(phone("2026-11-20"))).ID
	f.must(f.sp.RenameGroup(f.ctx, f.jordan, f.group, "Old house"))
	f.must(f.changeDue(f.jordan, bill, "2026-11-20", accounts.DueInput{Actual: ptr[money.Cents](6500)}))
	all := splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.casey, FromOn: day("2026-11-20"), Portions: []money.Portion{{Person: f.jordan}, {Person: f.casey, BP: 10000}}}
	f.split(f.casey, bill, all)
	f.exec(`update bill_type_portions set bp = case person_id when $2 then 0 else 10000 end where bill_type_id = $1`, f.electric, int64(f.jordan))
	f.settleMonth(2026, time.November)
	f.must(f.sp.RemoveMember(f.ctx, f.casey, f.group, f.jordan))
	f.must(f.sp.RenameGroup(f.ctx, f.casey, f.group, "Secret"))
	f.must(f.update(f.casey, bill, accounts.BillInput{Name: "Mobile", Expected: 6500, FirstOn: day("2026-11-20"), Repeat: bills.Monthly}))
	splitsOf := func(who money.PersonID) []string {
		var out []string
		for _, e := range f.billHistory(who, bill) {
			var r struct{ Split json.RawMessage }
			f.check(json.Unmarshal(e.After, &r))
			out = append(out, string(r.Split))
		}
		return out
	}
	want := []string{`{}`, `{"groupName":"Old house","billTypeName":"Electric"}`, `{"groupName":"Old house","billTypeName":"Electric"}`,
		`{"groupName":"House","billTypeName":"Electric"}`}
	if got := splitsOf(f.jordan); !slices.Equal(got, want) {
		t.Errorf("Jordan reads %q, want %q", got, want)
	}
	if got := splitsOf(f.casey); len(got) != 4 || !strings.Contains(got[0], "Secret") || !strings.Contains(got[3], "House") {
		t.Errorf("Casey reads %q", got)
	}
}

// TestCountedPayments: one payment that covers two due dates of a card is on both,
// and what is left takes each part off once.
func TestCountedPayments(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	card := f.visa()
	f.exec(`update accounts set created_at = '2026-09-01T00:00:00Z' where id = $1`, card)
	f.balance(card, "2026-09-15", -10000)
	f.balance(card, "2026-10-15", -20000)
	f.pay(card, "2026-10-16", 15000)
	_, dues := f.readBill(f.jordan, f.billOf(card))
	var got []string
	for _, d := range dues {
		text := fmt.Sprintf("%s left %d", d.On.Format(time.DateOnly), d.Left)
		for _, l := range d.Links {
			text += fmt.Sprintf(" paid %d", -l.Amount)
		}
		got = append(got, text)
	}
	want := []string{"2026-09-20 left 0 paid 10000", "2026-10-20 left 15000 paid 5000", "2026-11-20 left 20000"}
	if !slices.Equal(got, want) {
		t.Fatalf("due = %q, want %q", got, want)
	}
}

// TestCardPayoffHandle: a payoff inside a card can be marked Paid another way once
// it is past, paid or not, and the card's own payment only while it is overdue.
func TestCardPayoffHandle(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2027-01-05")
	f.days(f.jordan, 1)
	card := f.card(f.jordan, "Card", 10)
	promo, err := f.svc.AddPromotion(f.ctx, f.jordan, card, accounts.PromotionInput{Name: "Laptop", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-04-20"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 50000, PurchaseCents: 120000, PayoffDays: ptr(10)})
	f.check(err)
	f.balance(card, "2027-04-01", -60000)
	want := func(want ...string) {
		t.Helper()
		_, dues := f.readBill(f.jordan, f.billOf(card))
		var got []string
		for _, d := range dues {
			if d.On.Equal(day("2027-04-10")) {
				got = append(got, fmt.Sprintf("payoff %v %s %v", d.Payoff, d.Status, d.Can.Handle))
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("due on Apr 10 = %q, want %q", got, want)
		}
	}
	f.moveTo("2027-04-10")
	want("payoff false notPaid false", "payoff true notPaid false")
	f.moveTo("2027-04-12")
	want("payoff false overdue true", "payoff true overdue true")
	f.pay(card, "2027-04-05", 100000)
	want("payoff false paid false", "payoff true paid true")
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, card, day("2027-04-10"), accounts.DueItem{Payoff: true, PromotionID: &promo.ID}))
	want("payoff false paid false", "payoff true closed true")
	f.check(f.svc.UnmarkHandled(f.ctx, f.jordan, card, day("2027-04-10"), accounts.DueItem{Payoff: true, PromotionID: &promo.ID}))
	want("payoff false paid false", "payoff true paid true")
}
