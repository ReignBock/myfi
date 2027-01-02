package accounts_test

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// stepFixture is a link fixture on January 16, 2027. Everyday holds $1,000.00 and the
// synced savings account Rainy Day $500.00. Jordan's finance days are the 1st and the
// 15th, and $200.00 goes from Everyday into Rainy Day on each.
type stepFixture struct {
	*linkFixture
	rainy int64
}

func newStepFixture(t *testing.T) *stepFixture {
	t.Helper()
	f := &stepFixture{linkFixture: newLinkFixture(t)}
	f.today("2027-01-16")
	f.days(f.jordan, 1, 15)
	f.rainy = f.syncedAccount(f.jordan, accounts.KindSavings, "Rainy Day")
	f.balance(f.everyday, "2027-01-16", 100000)
	f.balance(f.rainy, "2027-01-16", 50000)
	f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.rainy, 20000, f.everyday))
	return f
}

// step is the step of the deposit with what is left of it.
func (f *stepFixture) step(left money.Cents, done, ticked bool) []accounts.DepositStep {
	return []accounts.DepositStep{{AccountID: f.rainy, AccountName: "Rainy Day", FromAccountID: f.everyday, FromName: "Everyday",
		Amount: 20000, Left: left, Done: done, Ticked: ticked}}
}

func wantSteps(t *testing.T, when string, got, want []accounts.DepositStep) {
	t.Helper()
	if got == nil || !slices.Equal(got, want) {
		t.Fatalf("%s: steps = %+v, want %+v", when, got, want)
	}
}

// wantPoint checks the balance of a line of the look-ahead on a day.
func wantPoint(t *testing.T, what string, line []budget.Point, on string, want money.Cents) {
	t.Helper()
	if got := pointAt(t, line, on).Balance; got != want {
		t.Fatalf("%s on %s = %d, want %d", what, on, got, want)
	}
}

// depositMoves returns the savings deposits among the items of a look-ahead on one account.
func depositMoves(p accounts.PanelDay, acct int64) []budget.Item {
	var out []budget.Item
	for _, group := range p.LookAheadItems {
		for _, it := range group {
			if it.Kind == budget.ItemDeposit && it.AccountID == acct {
				out = append(out, it)
			}
		}
	}
	return out
}

func TestFinanceDayDeposit(t *testing.T) {
	t.Parallel()
	f := newStepFixture(t)
	f.days(f.casey, 1, 15)
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.share(f.rainy, f.casey, accounts.RightsEdit)
	panel := func(who money.PersonID) accounts.PanelDay {
		t.Helper()
		return f.panelDay(f.financeDay(who, ""), f.jordan, f.casey)
	}

	p := panel(f.jordan)
	wantSteps(t, "nothing arrived", p.Deposits, f.step(20000, false, false))
	for i, pt := range p.LookAhead.Points {
		if moved := money.Cents(20000 * (i + 1)); pt.Balance != 150000 || pt.Cause != "" || pt.Expected ||
			p.LookAhead.ByAccount[f.everyday][i].Balance != 100000-moved || p.LookAhead.ByAccount[f.rainy][i].Balance != 50000+moved {
			t.Fatalf("point %d = %+v, Everyday %+v, Rainy Day %+v", i, pt, p.LookAhead.ByAccount[f.everyday][i], p.LookAhead.ByAccount[f.rainy][i])
		}
	}
	if p.LookAhead.Lowest.Balance != 150000 {
		t.Fatalf("lowest = %+v", p.LookAhead.Lowest)
	}
	out := depositMoves(p, f.everyday)
	if len(out) != len(p.LookAhead.Points) || !out[0].On.Equal(day("2027-01-16")) || !out[1].On.Equal(day("2027-02-01")) ||
		out[0].Expected || !out[1].Expected || out[0].Label != "Savings deposit to Rainy Day" || out[0].RefID != f.rainy {
		t.Fatalf("moves = %+v", out)
	}
	if p.After != (accounts.AfterDay{Balance: 130000}) {
		t.Fatalf("after = %+v, want 130000", p.After)
	}

	// Casey shares both accounts, and the deposit is Jordan's.
	c := panel(f.casey)
	wantSteps(t, "Casey", c.Deposits, []accounts.DepositStep{})
	if c.After.Balance != 150000 || len(depositMoves(c, f.everyday))+len(depositMoves(c, f.rainy)) != 0 {
		t.Fatalf("Casey: after = %+v, items %+v", c.After, c.LookAheadItems[0])
	}

	f.tx(f.rainy, "2027-01-16", 5000, "TRANSFER")
	p = panel(f.jordan)
	wantSteps(t, "a part arrived", p.Deposits, f.step(15000, false, false))
	wantPoint(t, "Everyday", p.LookAhead.ByAccount[f.everyday], "2027-01-16", 85000)
	wantPoint(t, "Everyday", p.LookAhead.ByAccount[f.everyday], "2027-02-01", 65000)
	if p.After.Balance != 135000 {
		t.Fatalf("a part arrived: after = %+v, want 135000", p.After)
	}

	f.check(f.svc.TickSavingsDeposit(f.ctx, f.jordan, f.rainy, true))
	p = panel(f.jordan)
	wantSteps(t, "ticked", p.Deposits, f.step(0, true, true))
	wantPoint(t, "Everyday", p.LookAhead.ByAccount[f.everyday], "2027-01-16", 100000)
	wantPoint(t, "Everyday", p.LookAhead.ByAccount[f.everyday], "2027-02-01", 80000)
	if p.After.Balance != 150000 {
		t.Fatalf("ticked: after = %+v, want 150000", p.After)
	}

	f.check(f.svc.TickSavingsDeposit(f.ctx, f.jordan, f.rainy, false))
	f.tx(f.rainy, "2027-01-16", 15000, "TRANSFER")
	arrived := f.step(0, true, false)
	arrived[0].Arrived = true
	wantSteps(t, "all arrived", panel(f.jordan).Deposits, arrived)
	f.check(f.svc.TickSavingsDeposit(f.ctx, f.jordan, f.rainy, true))
	arrived[0].Ticked = true
	wantSteps(t, "all arrived, ticked", panel(f.jordan).Deposits, arrived)
	wantSteps(t, "upcoming after all arrived", f.panelDay(f.financeDay(f.jordan, "2027-02-01"), f.jordan, f.casey).Deposits, f.step(20000, false, false))
}

// TestFinanceDayDepositOrder: the steps are in the order of the account names.
func TestFinanceDayDepositOrder(t *testing.T) {
	t.Parallel()
	f := newStepFixture(t)
	f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings(f.jordan, "vacation"), 3000, f.everyday))
	f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings(f.jordan, "Car"), 1000, f.everyday))
	var names []string
	p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	for _, d := range p.Deposits {
		names = append(names, d.AccountName)
	}
	if !slices.Equal(names, []string{"Car", "Rainy Day", "vacation"}) || p.After.Balance != 100000+50000+2*100000-24000 {
		t.Fatalf("steps = %v, after = %+v", names, p.After)
	}
}

// TestDepositBetweenPanels: the step is in the panel of the From account, and the money
// arrives in the panel of the savings account.
func TestDepositBetweenPanels(t *testing.T) {
	t.Parallel()
	f := newStepFixture(t)
	f.days(f.casey, 1, 15)
	f.share(f.rainy, f.casey, accounts.RightsEdit)
	want := func(when string, p accounts.PanelDay, steps []accounts.DepositStep, today, next, after money.Cents) {
		t.Helper()
		wantSteps(t, when, p.Deposits, steps)
		wantPoint(t, when, p.LookAhead.Points, "2027-01-16", today)
		wantPoint(t, when, p.LookAhead.Points, "2027-02-01", next)
		if p.After.Balance != after {
			t.Fatalf("%s: after = %+v, want %d", when, p.After, after)
		}
	}
	none := []accounts.DepositStep{}
	fd := f.financeDay(f.jordan, "")
	want("From", f.panelDay(fd, f.jordan), f.step(20000, false, false), 80000, 60000, 80000)
	want("savings", f.panelDay(fd, f.jordan, f.casey), none, 70000, 90000, 50000)
	want("Casey", f.panelDay(f.financeDay(f.casey, ""), f.jordan, f.casey), none, 50000, 50000, 50000)

	// While either account is hidden the deposit moves nothing.
	f.hide(f.jordan, f.rainy, true)
	want("savings hidden", f.panelDay(f.financeDay(f.jordan, ""), f.jordan), none, 100000, 100000, 100000)
	f.hide(f.jordan, f.rainy, false)
	f.hide(f.jordan, f.everyday, true)
	want("From hidden", f.panelDay(f.financeDay(f.jordan, ""), f.jordan, f.casey), none, 50000, 50000, 50000)
}

// TestDepositOnItsWay: a typed transfer has left the From account, and reaches the savings
// account once, as the other side the bank has yet to report.
func TestDepositOnItsWay(t *testing.T) {
	t.Parallel()
	f := newDepositFixture(t)
	f.share(f.savings, f.casey, "")
	f.balance(f.savings, "2027-01-15", 50000)
	f.typed("2027-01-16")
	p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if len(p.Deposits) != 1 || !p.Deposits[0].Done || p.Deposits[0].Left != 0 {
		t.Fatalf("steps = %+v, want one that is done", p.Deposits)
	}
	wantPoint(t, "Wallet", p.LookAhead.ByAccount[f.wallet], "2027-01-16", 80000)
	wantPoint(t, "Rainy day", p.LookAhead.ByAccount[f.savings], "2027-01-16", 70000)
	wantPoint(t, "Wallet", p.LookAhead.ByAccount[f.wallet], "2027-02-01", 60000)
	wantPoint(t, "Rainy day", p.LookAhead.ByAccount[f.savings], "2027-02-01", 90000)
	if p.After.Balance != p.LookAhead.Points[0].Balance {
		t.Fatalf("after = %+v, want all of %+v", p.After, p.LookAhead.Points[0])
	}
}

func TestUpcomingFinanceDayDeposit(t *testing.T) {
	t.Parallel()
	f := newStepFixture(t)
	f.tx(f.rainy, "2027-01-16", 5000, "TRANSFER")
	f.check(f.svc.TickSavingsDeposit(f.ctx, f.jordan, f.rainy, true))
	p := f.panelDay(f.financeDay(f.jordan, "2027-02-01"), f.jordan)
	wantSteps(t, "upcoming", p.Deposits, f.step(20000, false, false))
	if u := p.Upcoming; u.ToPay != 20000 || u.Expected || u.Balance.Balance != 150000 {
		t.Fatalf("upcoming = %+v, want 20000 to pay", u)
	}
	wantSteps(t, "past", f.panelDay(f.financeDay(f.jordan, "2027-01-01"), f.jordan).Deposits, []accounts.DepositStep{})
}

func TestOverviewDeposit(t *testing.T) {
	t.Parallel()
	f := newStepFixture(t)
	f.days(f.casey, 1, 15)
	want := func(when string, who money.PersonID, v accounts.View, steps []accounts.DepositStep, cash, left money.Cents) {
		t.Helper()
		o := f.overview(who, v)
		wantSteps(t, when, o.Deposits, steps)
		if o.Cash != cash || o.LeftAfter != left || o.LeftAfterPredicted {
			t.Fatalf("%s: cash %d, left after %d, want %d and %d", when, o.Cash, o.LeftAfter, cash, left)
		}
	}
	none := []accounts.DepositStep{}
	want("mine", f.jordan, accounts.ViewMine, f.step(20000, false, false), 150000, 130000)
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	want("Casey", f.casey, accounts.ViewOurs, none, 100000, 100000)
	f.tx(f.rainy, "2027-01-16", 5000, "TRANSFER")
	want("a part arrived", f.jordan, accounts.ViewOurs, f.step(15000, false, false), 150000, 135000)
	f.check(f.svc.TickSavingsDeposit(f.ctx, f.jordan, f.rainy, true))
	want("ticked", f.jordan, accounts.ViewOurs, f.step(0, true, true), 150000, 150000)

	// A deposit from Casey's checking account, which is not among Jordan's own.
	wallet := f.checking(f.casey, "Wallet")
	f.share(wallet, f.jordan, accounts.RightsView)
	f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.rainy, 20000, wallet))
	steps := []accounts.DepositStep{{AccountID: f.rainy, AccountName: "Rainy Day", FromAccountID: wallet, FromName: "Wallet", Amount: 20000, Left: 15000}}
	want("another's account, mine", f.jordan, accounts.ViewMine, none, 150000, 150000)
	want("another's account, ours", f.jordan, accounts.ViewOurs, steps, 250000, 235000)

	f.exec(`delete from finance_days where person_id = $1`, int64(f.jordan))
	want("no finance days", f.jordan, accounts.ViewOurs, none, 250000, 250000)
}

// placed is where a payment of an account shows on a finance day: the panel, and the
// account it leaves.
type placed struct {
	members string
	account int64
}

// placesOf returns where the look-ahead takes the items of an account or a bill on a day,
// and the panels that list it in step 3.
func placesOf(fd accounts.FinanceDay, match func(kind string, ref, bill int64) bool, on time.Time) (ahead []placed, listed []string) {
	for _, p := range fd.Panels {
		members := ""
		for _, n := range p.MemberNames {
			members += n[:1]
		}
		for _, group := range p.LookAheadItems {
			for _, it := range group {
				if it.On.Equal(on) && match(it.Kind, it.RefID, it.BillID) {
					ahead = append(ahead, placed{members, it.AccountID})
				}
			}
		}
		for _, it := range p.ToPay {
			var bill int64
			if it.BillID != nil {
				bill = *it.BillID
			}
			if it.On.Equal(on) && match(it.RefKind, it.RefID, bill) {
				listed = append(listed, members)
			}
		}
	}
	return ahead, listed
}

func (f *linkFixture) wantPlaces(when string, who money.PersonID, match func(kind string, ref, bill int64) bool, on string, ahead []placed, listed ...string) {
	f.t.Helper()
	fd := f.financeDay(who, "")
	agree(f.t, fd)
	gotAhead, gotListed := placesOf(fd, match, day(on))
	if !reflect.DeepEqual(gotAhead, ahead) || !slices.Equal(gotListed, listed) {
		f.t.Fatalf("%s on %s: look-ahead %+v, step 3 %v; want %+v and %v", when, on, gotAhead, gotListed, ahead, listed)
	}
}

// dueOf matches the amounts due of an account.
func dueOf(acct int64) func(string, int64, int64) bool {
	return func(kind string, ref, _ int64) bool { return kind == budget.ItemDue && ref == acct }
}

func TestPayoffLeavesItsPayoffAccount(t *testing.T) {
	t.Parallel()
	// The desk is paid $50.00 on the 20th from Everyday, and paid off on a day.
	setup := func(t *testing.T, payoff string) (f *linkFixture, rainy, desk int64) {
		f = newLinkFixture(t)
		f.moveTo("2027-01-16")
		f.days(f.jordan, 1, 15)
		f.days(f.casey, 1, 15)
		rainy = f.savings(f.jordan, "Rainy Day")
		desk = f.manualOf(f.jordan, accounts.KindPromotion, "Desk", -60000, "2027-01-10")
		f.enter(desk, detailsFrom(f.everyday, accounts.Details{DueDay: 20, PaymentCents: cents(5000), PromoEndOn: ptr(day(payoff).AddDate(0, 0, 5)),
			PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(5)}))
		return f, rainy, desk
	}
	t.Run("one panel", func(t *testing.T) {
		t.Parallel()
		f, rainy, desk := setup(t, "2027-03-25")
		f.wantPlaces("payment", f.jordan, dueOf(desk), "2027-01-20", []placed{{"J", f.everyday}}, "J")
		f.wantPlaces("later payment", f.jordan, dueOf(desk), "2027-02-20", []placed{{"J", f.everyday}})
		f.wantPlaces("payoff", f.jordan, dueOf(desk), "2027-03-25", []placed{{"J", rainy}})
	})
	t.Run("two panels", func(t *testing.T) {
		t.Parallel()
		f, rainy, desk := setup(t, "2027-01-28")
		f.share(rainy, f.casey, accounts.RightsEdit)
		f.wantPlaces("payment", f.jordan, dueOf(desk), "2027-01-20", []placed{{"J", f.everyday}}, "J")
		f.wantPlaces("payoff", f.jordan, dueOf(desk), "2027-01-28", []placed{{"JC", rainy}}, "JC")
		// $50.00 from Everyday, which holds nothing, and $550.00 from Rainy Day's $1,000.00.
		fd := f.financeDay(f.jordan, "")
		if mine, both := f.panelDay(fd, f.jordan).After.Balance, f.panelDay(fd, f.jordan, f.casey).After.Balance; mine != -5000 || both != 45000 {
			t.Fatalf("after = %d and %d, want -5000 and 45000", mine, both)
		}
		f.wantPlaces("Casey does not see the desk", f.casey, dueOf(desk), "2027-01-28", nil)

		// Casey sees the desk and not the account that pays it off.
		f.share(rainy, f.casey, "")
		f.share(desk, f.casey, accounts.RightsView)
		f.wantPlaces("shared desk, Jordan", f.jordan, dueOf(desk), "2027-01-28", []placed{{"J", rainy}}, "J")
		f.wantPlaces("shared desk, Casey", f.casey, dueOf(desk), "2027-01-28", []placed{{"JC", 0}}, "JC")
	})
	t.Run("upcoming", func(t *testing.T) {
		t.Parallel()
		f, rainy, _ := setup(t, "2027-02-10")
		f.share(rainy, f.casey, accounts.RightsEdit)
		fd := f.financeDay(f.jordan, "2027-02-01")
		mine, both := f.panelDay(fd, f.jordan), f.panelDay(fd, f.jordan, f.casey)
		if len(mine.ToPay) != 0 || len(both.ToPay) != 1 || !both.ToPay[0].Due.Payoff || both.Upcoming.ToPay != 55000 || mine.Upcoming.ToPay != 0 {
			t.Fatalf("to pay = %+v and %+v", payRows(mine.ToPay), payRows(both.ToPay))
		}
	})
	t.Run("inside a card", func(t *testing.T) {
		t.Parallel()
		f, rainy, _ := setup(t, "2027-03-25")
		f.share(rainy, f.casey, accounts.RightsEdit)
		card := f.card(f.jordan, "Store card", 10)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, card, detailsFrom(f.everyday, accounts.Details{DueDay: 10, RateBP: 2499, MinPaymentCents: cents(3500)})))
		f.balance(card, "2027-01-15", -80000)
		f.addPromotion(f.jordan, card, "Couch", "2027-02-06", 50000)
		f.wantPlaces("payoff", f.jordan, dueOf(card), "2027-01-27", []placed{{"JC", rainy}}, "JC")
		f.wantPlaces("card payment", f.jordan, dueOf(card), "2027-02-10", []placed{{"J", f.everyday}})
	})
}

// TestSharedPayoffLeavesItsPayoffAccount: a payoff that a group splits leaves the payoff
// account when its payer sees that account.
func TestSharedPayoffLeavesItsPayoffAccount(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T, payer func(f *linkFixture) money.PersonID) (f *linkFixture, rainy int64, desk func(string, int64, int64) bool) {
		f = newLinkFixture(t)
		f.moveTo("2027-01-10")
		f.days(f.jordan, 1, 15)
		f.days(f.casey, 1, 15)
		f.days(f.riley, 1, 15)
		rainy = f.savings(f.jordan, "Rainy Day")
		promo := f.manualOf(f.jordan, accounts.KindPromotion, "Desk", -60000, "2027-01-10")
		f.enter(promo, detailsFrom(f.everyday, accounts.Details{DueDay: 20, PaymentCents: cents(5000), PromoEndOn: ptr(day("2027-01-31")),
			PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}))
		bill := f.billOf(promo)
		f.split(f.jordan, bill, splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: payer(f), FromOn: day("2027-01-20"),
			Portions: []money.Portion{{Person: f.jordan, BP: 5000}, {Person: f.casey, BP: 5000}}})
		f.moveTo("2027-01-16")
		return f, rainy, func(kind string, _, id int64) bool {
			return (kind == budget.ItemBill || kind == budget.ItemShare) && id == bill
		}
	}
	jordan := func(f *linkFixture) money.PersonID { return f.jordan }
	t.Run("one panel", func(t *testing.T) {
		t.Parallel()
		f, rainy, desk := setup(t, jordan)
		f.exec(`update bill_splits set paid_from_account_id = $1`, f.everyday)
		f.wantPlaces("payment", f.jordan, desk, "2027-01-20", []placed{{"J", f.everyday}}, "J")
		f.wantPlaces("payoff", f.jordan, desk, "2027-01-28", []placed{{"J", rainy}}, "J")
		// A part paid from Everyday leaves the rest to Rainy Day.
		promo := f.scalar(`select account_id from bills where account_id is not null`)
		f.pay(promo, "2027-01-16", 5000)
		f.pay(promo, "2027-01-16", 10000)
		f.wantPlaces("rest of the payoff", f.jordan, desk, "2027-01-28", []placed{{"J", rainy}}, "J")
		wantPoint(t, "Rainy Day", f.panelDay(f.financeDay(f.jordan, ""), f.jordan).LookAhead.ByAccount[rainy], "2027-02-01", 55000)
	})
	t.Run("two panels", func(t *testing.T) {
		t.Parallel()
		f, rainy, desk := setup(t, jordan)
		f.exec(`update bill_splits set paid_from_account_id = $1`, f.everyday)
		f.share(rainy, f.casey, accounts.RightsView)
		f.wantPlaces("Jordan", f.jordan, desk, "2027-01-28", []placed{{"JC", rainy}}, "JC")
		f.wantPlaces("Casey", f.casey, desk, "2027-01-28", []placed{{"JC", rainy}}, "JC")
		f.wantPlaces("Casey's share of a payment", f.casey, desk, "2027-01-20", []placed{{"C", 0}}, "C")
	})
	t.Run("a viewer outside the group", func(t *testing.T) {
		t.Parallel()
		f, rainy, _ := setup(t, jordan)
		f.share(rainy, f.riley, accounts.RightsView)
		p := f.panelDay(f.financeDay(f.riley, ""), f.jordan, f.riley)
		if got := payRows(p.ToPay); !slices.Equal(got, []payRow{{Kind: accounts.PayBill, On: "2027-01-28", Name: accounts.LabelSplitBill, Amount: 55000, Expected: true}}) {
			t.Fatalf("to pay = %+v, want the payoff without a name", got)
		}
		wantPoint(t, "Rainy Day", p.LookAhead.ByAccount[rainy], "2027-02-01", 45000)
	})
	t.Run("a payment for a viewer outside the group", func(t *testing.T) {
		t.Parallel()
		f, rainy, _ := setup(t, jordan)
		f.share(rainy, f.riley, accounts.RightsView)
		promo := f.scalar(`select account_id from bills where account_id is not null`)
		// A part of the payment of January 20 leaves Rainy Day, which nobody picked for it.
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, rainy, promo, accounts.EntryInput{PostedOn: day("2027-01-16"), Amount: -2000, Description: "Desk"}))
		p := f.panelDay(f.financeDay(f.riley, ""), f.jordan, f.riley)
		if got := payRows(p.ToPay); len(got) != 1 || got[0].On != "2027-01-28" {
			t.Fatalf("to pay = %+v, want the payoff alone", got)
		}
	})
	t.Run("a viewer who does not see it", func(t *testing.T) {
		t.Parallel()
		f, _, desk := setup(t, jordan)
		f.wantPlaces("Casey's share", f.casey, desk, "2027-01-28", []placed{{"C", 0}}, "C")
	})
	t.Run("a payer who does not see it", func(t *testing.T) {
		t.Parallel()
		f, rainy, desk := setup(t, func(f *linkFixture) money.PersonID { return f.casey })
		wallet := f.checking(f.casey, "Wallet")
		f.exec(`update bill_splits set paid_from_account_id = $1`, wallet)
		f.wantPlaces("Casey pays", f.casey, desk, "2027-01-28", []placed{{"C", wallet}}, "C")
		f.wantPlaces("Jordan's share", f.jordan, desk, "2027-01-28", []placed{{"J", f.everyday}}, "J")
		f.share(rainy, f.casey, accounts.RightsView)
		f.wantPlaces("Casey sees it", f.casey, desk, "2027-01-28", []placed{{"JC", rainy}}, "JC")
		f.wantPlaces("Casey sees it, Jordan", f.jordan, desk, "2027-01-28", []placed{{"JC", rainy}}, "JC")
	})
}

// typedAhead is a deposit fixture whose Rainy day holds $500.00 and only Jordan sees.
func typedAhead(t *testing.T) *depositFixture {
	t.Helper()
	f := newDepositFixture(t)
	f.share(f.savings, f.casey, "")
	f.balance(f.savings, "2027-01-15", 50000)
	return f
}

// typeAhead adds a transfer out of Wallet, as typed there.
func (f *depositFixture) typeAhead(on string, amount money.Cents) {
	f.t.Helper()
	f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, f.wallet, f.savings, accounts.EntryInput{PostedOn: day(on), Amount: -amount, Description: "To savings"}))
}

// wantMoves checks the items of a look-ahead on an account through a day, each as
// "date kind amount".
func wantMoves(t *testing.T, when string, p accounts.PanelDay, acct int64, through string, want ...string) {
	t.Helper()
	var got []string
	for _, group := range p.LookAheadItems {
		for _, it := range group {
			if it.AccountID == acct && !it.On.After(day(through)) {
				got = append(got, fmt.Sprintf("%s %s %d", it.On.Format(time.DateOnly), it.Kind, it.Amount))
			}
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s: items = %v, want %v", when, got, want)
	}
}

// TestTypedForALaterDay: a transfer into the savings account that is typed for a later day
// of this period stands for that much of the deposit, on both accounts.
func TestTypedForALaterDay(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name            string
		typed           money.Cents
		wallet, savings []string
	}{
		{"all of it", 20000,
			[]string{"2027-01-20 deposit -20000", "2027-02-01 deposit -20000"},
			[]string{"2027-01-20 expected 20000", "2027-02-01 deposit 20000"}},
		{"a part", 15000,
			[]string{"2027-01-16 deposit -5000", "2027-01-20 deposit -15000", "2027-02-01 deposit -20000"},
			[]string{"2027-01-16 deposit 5000", "2027-01-20 expected 15000", "2027-02-01 deposit 20000"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := typedAhead(t)
			read := func() accounts.PanelDay { return f.panelDay(f.financeDay(f.jordan, ""), f.jordan) }
			before := read()
			f.typeAhead("2027-01-20", c.typed)
			p := read()
			wantMoves(t, "Wallet", p, f.wallet, "2027-02-01", c.wallet...)
			wantMoves(t, "Rainy day", p, f.savings, "2027-02-01", c.savings...)
			for _, acct := range []int64{f.wallet, f.savings} {
				for i, pt := range p.LookAhead.ByAccount[acct] {
					if want := before.LookAhead.ByAccount[acct][i]; i > 0 && pt.Balance != want.Balance {
						t.Fatalf("account %d on %s holds %d, want %d as without the typed one", acct, pt.On.Format(time.DateOnly), pt.Balance, want.Balance)
					}
				}
			}
			for i, pt := range p.LookAhead.Points {
				if pt.Balance != before.LookAhead.Points[i].Balance {
					t.Fatalf("combined point %d = %+v, want %+v", i, pt, before.LookAhead.Points[i])
				}
			}
			if p.After.Balance != 130000 || before.After.Balance != 130000 {
				t.Fatalf("after = %+v, and %+v without the typed one, want 130000", p.After, before.After)
			}
			wantSteps(t, "typed", p.Deposits, before.Deposits)
			if o := f.overview(f.jordan, accounts.ViewMine); o.LeftAfter != o.Cash-20000 {
				t.Fatalf("overview: %d of %d left", o.LeftAfter, o.Cash)
			}
		})
	}
}

// TestTypedInTheSavingsAccount: the bank's side of a transfer typed in the savings account is
// expected money out of the From account, which Finance day lists. It leaves once.
func TestTypedInTheSavingsAccount(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name            string
		typed, after    money.Cents
		everyday, saved []string
	}{
		{"all of it", 20000, 180000,
			[]string{"2027-01-20 expected -20000", "2027-02-01 deposit -20000"},
			[]string{"2027-01-20 deposit 20000", "2027-02-01 deposit 20000"}},
		{"a part", 15000, 180000,
			[]string{"2027-01-16 deposit -5000", "2027-01-20 expected -15000", "2027-02-01 deposit -20000"},
			[]string{"2027-01-16 deposit 5000", "2027-01-20 deposit 15000", "2027-02-01 deposit 20000"}},
		{"more", 30000, 170000,
			[]string{"2027-01-20 expected -30000", "2027-02-01 deposit -20000"},
			[]string{"2027-01-20 deposit 30000", "2027-02-01 deposit 20000"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newLinkFixture(t)
			f.today("2027-01-16")
			f.days(f.jordan, 1, 15)
			f.balance(f.everyday, "2027-01-16", 100000)
			jar := f.savings(f.jordan, "Jar")
			f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, jar, 20000, f.everyday))
			typed := func(on string) {
				f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, jar, f.everyday, accounts.EntryInput{PostedOn: day(on), Amount: c.typed, Description: "From checking"}))
			}
			typed("2027-01-20")
			fd := f.financeDay(f.jordan, "")
			agree(t, fd)
			p := f.panelDay(fd, f.jordan)
			wantMoves(t, "Everyday", p, f.everyday, "2027-02-01", c.everyday...)
			wantMoves(t, "Jar", p, jar, "2027-02-01", c.saved...)
			if p.After.Balance != c.after {
				t.Fatalf("after = %+v, want %d", p.After, c.after)
			}

			typed("2027-02-05")
			if u := f.panelDay(f.financeDay(f.jordan, "2027-02-01"), f.jordan).Upcoming; u.ToPay != max(20000, c.typed) {
				t.Fatalf("upcoming = %+v, want %d to pay", u, max(20000, c.typed))
			}
		})
	}
}

// TestTypedTransferThatRepeats: each date of a transfer that repeats stands for the deposit
// of its own period. A plain expected deposit stands for none.
func TestTypedTransferThatRepeats(t *testing.T) {
	t.Parallel()
	f := typedAhead(t)
	f.typeAhead("2027-01-20", 20000)
	side := f.scalar(`select id from transactions where other_side_id is not null`)
	f.must(f.svc.UpdateEntry(f.ctx, f.jordan, side, accounts.EntryInput{PostedOn: day("2027-01-20"), Amount: 20000, Description: "To savings", Repeat: accounts.RepeatMonthly}))
	f.expected(f.savings, "2027-02-03", 7000, "Gift", accounts.RepeatNone)
	p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	wantMoves(t, "Wallet", p, f.wallet, "2027-03-01", "2027-01-20 deposit -20000", "2027-02-01 deposit -20000",
		"2027-02-20 deposit -20000", "2027-03-01 deposit -20000")
	wantMoves(t, "Rainy day", p, f.savings, "2027-03-01", "2027-01-20 expected 20000", "2027-02-01 deposit 20000",
		"2027-02-03 expected 7000", "2027-02-20 expected 20000", "2027-03-01 deposit 20000")
}

// TestTypedFromAnAccountNotSeen: a transfer from an account that the viewer does not see
// stands for the deposit too, and nothing shows of that account.
func TestTypedFromAnAccountNotSeen(t *testing.T) {
	t.Parallel()
	f := newStepFixture(t)
	f.share(f.rainy, f.casey, accounts.RightsEdit)
	hidden := f.checking(f.casey, "Casey's wallet")
	f.must(f.svc.AddEntryBetween(f.ctx, f.casey, hidden, f.rainy, accounts.EntryInput{PostedOn: day("2027-01-20"), Amount: -20000, Description: "To savings"}))
	fd := f.financeDay(f.jordan, "")
	mine, both := f.panelDay(fd, f.jordan), f.panelDay(fd, f.jordan, f.casey)
	wantMoves(t, "Everyday", mine, f.everyday, "2027-02-01", "2027-02-01 deposit -20000")
	wantMoves(t, "Rainy Day", both, f.rainy, "2027-02-01", "2027-01-20 expected 20000", "2027-02-01 deposit 20000")
	for _, p := range fd.Panels {
		wantMoves(t, "Casey's wallet", p, hidden, "2028-01-16")
	}
	wantSteps(t, "From", mine.Deposits, f.step(20000, false, false))
	if mine.After.Balance != 80000 || both.After.Balance != 50000 {
		t.Fatalf("after = %+v and %+v, want 80000 and 50000", mine.After, both.After)
	}
}

// TestTypedForToday: a transfer on its way has lowered what is still to set aside, and does
// not lower the move again.
func TestTypedForToday(t *testing.T) {
	t.Parallel()
	f := typedAhead(t)
	f.typeAhead("2027-01-16", 15000)
	p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	wantMoves(t, "Wallet", p, f.wallet, "2027-02-01", "2027-01-16 deposit -5000", "2027-02-01 deposit -20000")
	wantMoves(t, "Rainy day", p, f.savings, "2027-02-01", "2027-01-16 expected 15000", "2027-01-16 deposit 5000", "2027-02-01 deposit 20000")
}

// TestTypedAheadWithoutADeposit: money out that a person typed for a later day leaves on that
// day, once, for everyone who sees the account. So does a transfer, also when the bank's
// record of its other side comes before that day.
func TestTypedAheadWithoutADeposit(t *testing.T) {
	t.Parallel()
	f := typedAhead(t)
	f.check(f.svc.RemoveSavingsDeposit(f.ctx, f.jordan, f.savings))
	f.days(f.casey, 1, 15)
	for _, acct := range []int64{f.wallet, f.savings} {
		f.share(acct, f.casey, accounts.RightsView)
	}
	want := func(when string, savings ...string) {
		t.Helper()
		for _, who := range []money.PersonID{f.jordan, f.casey} {
			p := f.panelDay(f.financeDay(who, ""), f.jordan, f.casey)
			wantMoves(t, when, p, f.wallet, "2027-02-01", "2027-01-20 expected -15000", "2027-01-25 expected -4000")
			wantMoves(t, when, p, f.savings, "2027-02-01", savings...)
			wantPoint(t, when, p.LookAhead.ByAccount[f.wallet], "2027-02-01", 81000)
			wantPoint(t, when, p.LookAhead.ByAccount[f.savings], "2027-02-01", 65000)
			wantPoint(t, when, p.LookAhead.Points, "2027-02-01", 146000)
		}
	}
	f.typeAhead("2027-01-20", 15000)
	f.entry(f.wallet, "2027-01-25", -4000, "Shoes")
	want("typed", "2027-01-20 expected 15000")
	f.arrives("2027-01-16", 15000)
	f.balance(f.savings, "2027-01-16", 65000)
	want("the bank's record comes early")
}

// TestTypedAheadInsideAPanel: a transfer between two accounts of a panel does not change its
// total, so it is never the cause of its low point.
func TestTypedAheadInsideAPanel(t *testing.T) {
	t.Parallel()
	for _, deposit := range []bool{true, false} {
		f := typedAhead(t)
		if !deposit {
			f.check(f.svc.RemoveSavingsDeposit(f.ctx, f.jordan, f.savings))
		}
		f.typeAhead("2027-01-20", 20000)
		f.entry(f.wallet, "2027-01-20", -4000, "Shoes")
		if low := f.panelDay(f.financeDay(f.jordan, ""), f.jordan).LookAhead.Lowest; !low.On.Equal(day("2027-01-20")) || low.Cause != "Shoes" || low.Balance != 146000 {
			t.Fatalf("deposit %v: lowest = %+v, want 146000 on January 20 after the shoes", deposit, low)
		}
	}
}

// TestTypedBetweenManualAccounts: both sides of a transfer typed between two manual accounts
// move on its day, and it stands for the deposit of that period.
func TestTypedBetweenManualAccounts(t *testing.T) {
	t.Parallel()
	f := newDepositFixture(t)
	f.check(f.svc.RemoveSavingsDeposit(f.ctx, f.jordan, f.savings))
	jar := f.manualOf(f.jordan, accounts.KindSavings, "Jar", 50000, "2027-01-01")
	f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, jar, 20000, f.wallet))
	f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, f.wallet, jar, accounts.EntryInput{PostedOn: day("2027-01-20"), Amount: -15000, Description: "To the jar"}))
	p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	wantMoves(t, "Wallet", p, f.wallet, "2027-02-01", "2027-01-16 deposit -5000", "2027-01-20 expected -15000", "2027-02-01 deposit -20000")
	wantMoves(t, "Jar", p, jar, "2027-02-01", "2027-01-16 deposit 5000", "2027-01-20 expected 15000", "2027-02-01 deposit 20000")
	if want := p.LookAhead.Points[0].Balance - 20000; p.After.Balance != want {
		t.Fatalf("after = %+v, want %d", p.After, want)
	}
}

// TestTypedSideOfAnotherPanel: the side of a typed transfer that the bank has yet to report
// leaves a third account, in the panel of that account.
func TestTypedSideOfAnotherPanel(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2027-01-16")
	f.days(f.jordan, 1, 15)
	wallet := f.checking(f.jordan, "Wallet")
	jar := f.manualOf(f.jordan, accounts.KindSavings, "Jar", 50000, "2027-01-01")
	f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, jar, 20000, wallet))
	f.balance(f.everyday, "2027-01-16", 100000)
	f.share(f.everyday, f.casey, accounts.RightsView)
	f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, jar, f.everyday, accounts.EntryInput{PostedOn: day("2027-01-20"), Amount: 20000, Description: "From everyday"}))
	fd := f.financeDay(f.jordan, "")
	mine, both := f.panelDay(fd, f.jordan), f.panelDay(fd, f.jordan, f.casey)
	wantMoves(t, "Wallet", mine, wallet, "2027-02-01", "2027-02-01 deposit -20000")
	wantMoves(t, "Jar", mine, jar, "2027-02-01", "2027-01-20 deposit 20000", "2027-02-01 deposit 20000")
	wantMoves(t, "Everyday", both, f.everyday, "2027-02-01", "2027-01-20 expected -20000")
	wantSteps(t, "Wallet", mine.Deposits, []accounts.DepositStep{{AccountID: jar, AccountName: "Jar", FromAccountID: wallet, FromName: "Wallet", Amount: 20000, Left: 20000}})
	wantPoint(t, "mine", mine.LookAhead.Points, "2027-02-01", mine.LookAhead.Points[0].Balance+20000)
	wantPoint(t, "both", both.LookAhead.Points, "2027-02-01", 80000)
}

// TestAfterTakesOffWhatIsTypedAhead: After this finance day and Balance after allocation take
// off what a person typed for a later day, each dollar once.
func TestAfterTakesOffWhatIsTypedAhead(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*depositFixture, int64) {
		f := typedAhead(t)
		f.check(f.svc.Confirm(f.ctx, f.jordan, f.wallet, nil, day("2027-01-16"), 200000))
		card := f.card(f.jordan, "Visa", 28)
		f.balance(card, "2027-01-15", -30000)
		return f, card
	}
	after := func(f *depositFixture, when string, want money.Cents, members ...money.PersonID) {
		f.t.Helper()
		if got := f.panelDay(f.financeDay(f.jordan, ""), append(members, f.jordan)...).After; got.Balance != want {
			f.t.Fatalf("%s: after = %+v, want %d", when, got, want)
		}
	}
	allocation := func(f *depositFixture, when string, want money.Cents) {
		f.t.Helper()
		if got := f.overview(f.jordan, accounts.ViewOurs).LeftAfter; got != want {
			f.t.Fatalf("%s: balance after allocation = %d, want %d", when, got, want)
		}
	}
	typed := func(f *depositFixture, to int64, on string, amount money.Cents) {
		f.t.Helper()
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, f.wallet, to, accounts.EntryInput{PostedOn: day(on), Amount: -amount, Description: "Payment"}))
	}
	t.Run("a card payment", func(t *testing.T) {
		t.Parallel()
		f, card := setup(t)
		f.tick(true)
		after(f, "due", 220000)
		allocation(f, "due", 220000)
		typed(f, card, "2027-01-25", 10000)
		after(f, "a part is typed", 220000)
		allocation(f, "a part is typed", 220000)
		typed(f, card, "2027-01-25", 20000)
		after(f, "typed", 220000)
		allocation(f, "typed", 220000)
		f.entry(f.wallet, "2027-01-31", -4000, "Shoes")
		f.entry(f.wallet, "2027-02-01", -5000, "The next finance day")
		after(f, "more is typed", 216000)
	})
	t.Run("a card that is not due yet", func(t *testing.T) {
		t.Parallel()
		f := typedAhead(t)
		f.tick(true)
		f.check(f.svc.Confirm(f.ctx, f.jordan, f.wallet, nil, day("2027-01-16"), 200000))
		typed(f, f.card(f.jordan, "Visa", 28), "2027-01-25", 30000)
		after(f, "typed", 220000)
	})
	t.Run("the deposit", func(t *testing.T) {
		t.Parallel()
		f, _ := setup(t)
		after(f, "to set aside", 200000)
		f.typeAhead("2027-01-20", 25000)
		after(f, "typed in the panel", 200000)
		f.share(f.savings, f.casey, accounts.RightsEdit) // Rainy day leaves the panel, with its $500.00
		after(f, "typed to another panel, with $50.00 more", 145000)
		f.tick(true)
		after(f, "ticked, and still to leave", 145000)
	})
	t.Run("a payoff that another account pays too late", func(t *testing.T) {
		t.Parallel()
		f, _ := setup(t)
		f.tick(true)
		desk := f.promotion(f.jordan, "Desk", "2027-01-20", 100000)
		after(f, "due", 120000)
		typed(f, desk, "2027-02-25", 100000)
		after(f, "typed", 120000)
	})
}
