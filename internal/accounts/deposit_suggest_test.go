package accounts_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// suggested returns the deposit suggestions under the person's Needs attention, each as its
// kind, the deposit it gives, the deposit now, the promotions it covers and the From account.
func (f *dueFixture) suggested(who money.PersonID) []string {
	f.t.Helper()
	out := []string{}
	for _, a := range f.attention(who) {
		if a.Kind != accounts.KindAttentionDepositRaise && a.Kind != accounts.KindAttentionDepositCorrect {
			continue
		}
		if a.Level != accounts.LevelWarning || a.AccountID == nil || a.AccountName != "Rainy day" {
			f.t.Fatalf("suggestion = %+v, want a warning about Rainy day", a)
		}
		var from int64
		if a.FromAccountID != nil {
			from = *a.FromAccountID
		}
		out = append(out, suggestion(a.Kind, a.Amount, a.Expected, a.Count, from))
	}
	return out
}

func suggestion(kind string, amount, now money.Cents, count int, from int64) string {
	return fmt.Sprintf("%s %d, now %d, covers %d, from %d", kind, amount, now, count, from)
}

func raiseTo(amount, now money.Cents, count int, from int64) string {
	return suggestion(accounts.KindAttentionDepositRaise, amount, now, count, from)
}

func correctTo(amount, now money.Cents, from int64) string {
	return suggestion(accounts.KindAttentionDepositCorrect, amount, now, 0, from)
}

func (f *dueFixture) wantSuggested(when string, who money.PersonID, want ...string) {
	f.t.Helper()
	if got := f.suggested(who); strings.Join(got, "\n") != strings.Join(want, "\n") {
		f.t.Fatalf("%s: suggestions =\n%s\nwant\n%s", when, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// wantShortfall checks the total of the shortfall warning, 0 for none.
func (f *dueFixture) wantShortfall(when string, who money.PersonID, want money.Cents) {
	f.t.Helper()
	got := f.shortfalls(who)
	if want == 0 && len(got) != 0 || want != 0 && (len(got) != 1 || got[0].TotalShort != want) {
		f.t.Fatalf("%s: shortfalls = %+v, want %d in all", when, got, want)
	}
}

func (f *dueFixture) wantNoSuggestion(who money.PersonID, savings int64, kind string) {
	f.t.Helper()
	var conflict *accounts.ConflictError
	if err := f.svc.DismissDepositSuggestion(f.ctx, who, savings, kind); !errors.As(err, &conflict) {
		f.t.Fatalf("dismiss %s that is not there: %v", kind, err)
	}
}

// raiseFixture is a deposit fixture on January 10. The deposit of this period arrived, and
// Rainy day holds $1,200.00. It pays off the Desk, $1,000.00 on January 20, and the Lamp,
// $900.00 on February 20. The Lamp is $100.00 short.
type raiseFixture struct {
	*depositFixture
	desk, lamp int64
}

func newRaiseFixture(t *testing.T) *raiseFixture {
	t.Helper()
	f := &raiseFixture{depositFixture: newDepositFixture(t)}
	f.today("2027-01-10")
	f.arrives("2027-01-02", 20000)
	f.balance(f.savings, "2027-01-10", 120000)
	f.desk = f.promotion(f.jordan, "Desk", "2027-01-20", 100000)
	f.lamp = f.promotion(f.jordan, "Lamp", "2027-02-20", 91000) // $10.00 of it on January 20
	return f
}

func (f *raiseFixture) holds(balance money.Cents) {
	f.t.Helper()
	f.exec(`update account_balances set balance_cents = $2 where account_id = $1`, f.savings, int64(balance))
}

func TestRaiseDeposit(t *testing.T) {
	t.Parallel()
	run := func(name string, fn func(t *testing.T, f *raiseFixture)) {
		t.Run(name, func(t *testing.T) { t.Parallel(); fn(t, newRaiseFixture(t)) })
	}
	run("accepted", func(t *testing.T, f *raiseFixture) {
		f.wantSuggested("short", f.jordan, raiseTo(23500, 20000, 2, f.wallet))
		f.wantShortfall("short", f.jordan, 0)
		f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings, 23500, f.wallet))
		if c := f.cover(f.jordan, f.savings); c.ShortCount != 0 || !c.Payoffs[0].Covered || !c.Payoffs[1].Covered {
			t.Fatalf("cover = %+v, want both covered", c)
		}
		f.wantSuggested("accepted", f.jordan)
		f.wantShortfall("accepted", f.jordan, 0)
		f.wantNoSuggestion(f.jordan, f.savings, accounts.KindAttentionDepositRaise)
	})
	run("dismissed", func(_ *testing.T, f *raiseFixture) {
		dismiss := func() {
			f.t.Helper()
			f.check(f.svc.DismissDepositSuggestion(f.ctx, f.jordan, f.savings, accounts.KindAttentionDepositRaise))
			f.wantSuggested("dismissed", f.jordan)
			f.wantShortfall("dismissed", f.jordan, 0)
		}
		dismiss()
		f.holds(122000)
		f.wantSuggested("less short", f.jordan)
		f.holds(119999)
		f.wantSuggested("a cent more short", f.jordan, raiseTo(23500, 20000, 2, f.wallet))
		f.holds(120000)
		dismiss()
		// A read with nothing short clears it, from either screen.
		f.holds(140000)
		f.wantSuggested("covered", f.jordan)
		f.holds(122000)
		f.wantSuggested("short again", f.jordan, raiseTo(23000, 20000, 2, f.wallet))
		dismiss()
		f.holds(140000)
		f.coverage(f.jordan)
		f.holds(122000)
		f.wantSuggested("short again after the cover check", f.jordan, raiseTo(23000, 20000, 2, f.wallet))
	})
	run("no finance day before the payoff", func(t *testing.T, f *raiseFixture) {
		// The Chair takes all $1,200.00 and is $300.00 short, so the deposits pay for the rest.
		f.promotion(f.jordan, "Chair", "2027-01-12", 150000)
		f.wantShortfall("with the chair", f.jordan, 30000)
		f.wantSuggested("with the chair", f.jordan, raiseTo(100000, 20000, 2, f.wallet))
		f.check(f.svc.DismissShortfallWarning(f.ctx, f.jordan))
		f.wantShortfall("dismissed", f.jordan, 0)
		if short := f.scalar(`select short_cents from shortfall_dismissals`); short != 30000 {
			t.Fatalf("dismissed %d, want the chair's 30000", short)
		}
		// Without finance days nobody gets a raise, so the warning has all three.
		f.days(f.jordan)
		f.wantSuggested("without finance days", f.jordan)
		f.wantShortfall("without finance days", f.jordan, 30000+100000+90000)
	})
	run("only a raise", func(t *testing.T, f *raiseFixture) {
		var conflict *accounts.ConflictError
		if err := f.svc.DismissShortfallWarning(f.ctx, f.jordan); !errors.As(err, &conflict) {
			t.Fatalf("dismiss a shortfall that a raise stands for: %v", err)
		}
	})
	run("someone else", func(t *testing.T, f *raiseFixture) {
		f.days(f.casey, 1, 15)
		f.wantSuggested("Casey", f.casey)
		f.wantShortfall("Casey does not see the lamp", f.casey, 0)
		f.share(f.lamp, f.casey, accounts.RightsView)
		f.wantSuggested("Casey sees the lamp", f.casey)
		f.wantShortfall("Casey sees the lamp", f.casey, 10000)
		f.wantNoSuggestion(f.casey, f.savings, accounts.KindAttentionDepositRaise)
		if err := f.svc.DismissDepositSuggestion(f.ctx, f.riley, f.savings, accounts.KindAttentionDepositRaise); !errors.Is(err, accounts.ErrNotFound) {
			t.Fatalf("Riley dismisses on an account not seen: %v", err)
		}
	})
	run("no deposit", func(t *testing.T, f *raiseFixture) {
		f.check(f.svc.RemoveSavingsDeposit(f.ctx, f.jordan, f.savings))
		f.share(f.savings, f.riley, accounts.RightsView)
		f.days(f.riley, 1, 15)
		f.addBill(f.jordan, f.paidFrom(phone("2027-02-10"), f.savings))
		f.wantSuggested("Casey has no finance days", f.casey)
		f.wantSuggested("Riley can only view", f.riley)
		// The Desk leaves $200.00, and the phone takes $65.00 of it. So the Lamp is $765.00
		// short: over three of Jordan's finance days, and over one of Casey's.
		f.days(f.casey, 5)
		f.wantSuggested("Jordan", f.jordan, raiseTo(25500, 0, 2, 0))
		f.wantSuggested("Casey", f.casey, raiseTo(76500, 0, 2, 0))
		for _, a := range f.attention(f.casey) {
			if s := fmt.Sprintf("%+v", a); strings.Contains(s, "Lamp") || strings.Contains(s, "Desk") || strings.Contains(s, "Phone") {
				t.Fatalf("Casey reads %s", s)
			}
		}
		f.check(f.svc.DismissDepositSuggestion(f.ctx, f.jordan, f.savings, accounts.KindAttentionDepositRaise))
		f.wantSuggested("Jordan dismissed", f.jordan)
		f.wantSuggested("Casey after Jordan dismissed", f.casey, raiseTo(76500, 0, 2, 0))
		f.check(f.svc.SetSavingsDeposit(f.ctx, f.casey, f.savings, 76500, f.checking(f.casey, "Casey's")))
		if c := f.cover(f.jordan, f.savings); c.ShortCount != 0 {
			t.Fatalf("cover = %+v, want nothing short", c)
		}
		f.wantSuggested("Casey accepted", f.casey)
		f.wantSuggested("Jordan after Casey accepted", f.jordan)
	})
	run("more than a deposit can be", func(t *testing.T, f *raiseFixture) {
		for _, name := range []string{"Boat", "Barn"} {
			f.promotion(f.jordan, name, "2027-01-15", money.MaxBillCents)
		}
		f.wantSuggested("too much", f.jordan)
		if got := f.shortfalls(f.jordan); len(got) != 1 || got[0].ShortCount != 4 {
			t.Fatalf("shortfalls = %+v, want all four", got)
		}
		f.wantNoSuggestion(f.jordan, f.savings, accounts.KindAttentionDepositRaise)
	})
	// Casey has the deposit and does not see what fails. Finance day refuses to answer
	// someone who does.
	caseys := func(f *raiseFixture) (from int64) {
		f.days(f.casey, 1, 15)
		from = f.checking(f.casey, "Casey's")
		f.check(f.svc.SetSavingsDeposit(f.ctx, f.casey, f.savings, 20000, from))
		f.share(f.lamp, f.casey, accounts.RightsView)
		return from
	}
	run("a plan that fails", func(_ *testing.T, f *raiseFixture) {
		caseys(f)
		f.check(f.svc.DismissDepositSuggestion(f.ctx, f.casey, f.savings, accounts.KindAttentionDepositRaise))
		f.breakPlan(f.desk)
		f.wantSuggested("the desk fails", f.casey)
		f.holds(0)
		f.wantSuggested("the lamp is short", f.casey)
		f.wantShortfall("the lamp is short", f.casey, 30000)
		f.coverage(f.casey)
		f.fixPlan(f.desk)
		f.holds(120000)
		f.wantSuggested("still dismissed", f.casey)
	})
	run("a plan of another account fails", func(_ *testing.T, f *raiseFixture) {
		from := caseys(f)
		vacation := f.dueFixture.savings(f.jordan, "Vacation")
		bed := f.promotion(f.jordan, "Bed", "2027-02-20", 5000)
		for promotion, savings := range map[int64]int64{f.desk: f.savings, f.lamp: f.savings, bed: vacation} {
			f.check(f.svc.SetPayoffAccount(f.ctx, f.jordan, promotion, nil, &savings))
		}
		f.breakPlan(bed)
		f.wantSuggested("the bed fails", f.casey, raiseTo(23500, 20000, 2, from))
	})
}

func TestCorrectDeposit(t *testing.T) {
	t.Parallel()
	// The three finished periods on January 16 begin on these days.
	starts := []string{"2026-12-01", "2026-12-15", "2027-01-01"}
	run := func(name, setOn string, in [3]money.Cents, fn func(f *depositFixture)) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDepositFixture(t)
			f.exec(`update savings_deposits set set_on = $1`, day(setOn))
			for i, amount := range in {
				if amount > 0 {
					f.arrives(starts[i], amount)
				}
			}
			fn(f)
		})
	}
	same := [3]money.Cents{15000, 15000, 15000}
	tooMuch := money.MaxBillCents + 1
	none := func(f *depositFixture) {
		f.t.Helper()
		f.wantSuggested("none", f.jordan)
		f.wantNoSuggestion(f.jordan, f.savings, accounts.KindAttentionDepositCorrect)
	}
	run("three the same", "2026-12-01", same, func(f *depositFixture) {
		f.days(f.casey, 1, 15)
		f.wantSuggested("three the same", f.jordan, correctTo(15000, 20000, f.wallet))
		f.wantSuggested("the deposit is not Casey's", f.casey)
		f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings, 15000, f.wallet))
		f.wantSuggested("accepted", f.jordan)
	})
	run("two since it was set", "2026-12-02", same, none)
	run("two periods", "2026-12-01", [3]money.Cents{0, 15000, 15000}, none)
	run("a cent apart", "2026-12-01", [3]money.Cents{15000, 15000, 15001}, none)
	run("nothing came in", "2026-12-01", [3]money.Cents{}, none)
	run("the deposit itself", "2026-12-01", [3]money.Cents{20000, 20000, 20000}, none)
	run("more than a deposit can be", "2026-12-01", [3]money.Cents{tooMuch, tooMuch, tooMuch}, none)

	run("raised today", "2026-12-01", same, func(f *depositFixture) {
		f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings, 23500, f.wallet))
		f.wantSuggested("raised today", f.jordan)
		for _, on := range []string{"2027-01-20", "2027-02-01", "2027-02-15", "2027-03-01"} {
			f.today(on)
			f.arrives(on, 15000)
			f.wantSuggested(on, f.jordan)
		}
		f.today("2027-03-14")
		f.wantSuggested("the last day of the third", f.jordan)
		f.today("2027-03-15")
		f.wantSuggested("three since", f.jordan, correctTo(15000, 23500, f.wallet))
	})

	run("dismissed", "2026-12-01", same, func(f *depositFixture) {
		dismiss := func() {
			f.t.Helper()
			f.check(f.svc.DismissDepositSuggestion(f.ctx, f.jordan, f.savings, accounts.KindAttentionDepositCorrect))
			f.wantSuggested("dismissed", f.jordan)
		}
		arrives := func(on, until string, amount money.Cents) { f.arrives(on, amount); f.today(until) }
		dismiss()
		arrives("2027-01-20", "2027-02-01", 15000)
		f.coverage(f.jordan) // it looks for no correction, so it clears none
		f.wantSuggested("a period later", f.jordan)
		// Nobody reads Needs attention until all three periods have another amount.
		arrives("2027-02-01", "2027-02-15", 16000)
		arrives("2027-02-15", "2027-03-01", 16000)
		arrives("2027-03-01", "2027-03-15", 16000)
		f.wantSuggested("another amount", f.jordan, correctTo(16000, 20000, f.wallet))
		dismiss()
		// A read with nothing to correct clears it.
		arrives("2027-03-15", "2027-04-01", 17000)
		f.wantSuggested("nothing to correct", f.jordan)
		arrives("2027-04-01", "2027-04-15", 16000)
		arrives("2027-04-15", "2027-05-01", 16000)
		arrives("2027-05-01", "2027-05-15", 16000)
		f.wantSuggested("found again", f.jordan, correctTo(16000, 20000, f.wallet))
	})

	run("no deposit", "2026-12-01", [3]money.Cents{}, func(f *depositFixture) {
		f.check(f.svc.RemoveSavingsDeposit(f.ctx, f.jordan, f.savings))
		f.days(f.casey, 1, 15)
		f.share(f.savings, f.riley, accounts.RightsView)
		f.days(f.riley, 1, 15)
		for _, on := range []string{"2026-12-01", "2026-12-02", "2026-12-15", "2026-12-16", "2027-01-01"} {
			f.check(f.svc.LinkTransfer(f.ctx, f.jordan, f.tx(f.everyday, on, -7500, "TO SAVINGS"), f.arrives(on, 7500)))
		}
		last := f.arrives("2027-01-02", 7500)
		f.wantSuggested("one is in no transfer", f.jordan, correctTo(15000, 0, 0))
		out := f.tx(f.everyday, "2027-01-02", -7500, "TO SAVINGS")
		f.check(f.svc.LinkTransfer(f.ctx, f.jordan, out, last))
		f.wantSuggested("all from Everyday", f.jordan, correctTo(15000, 0, f.everyday))
		f.wantSuggested("Casey does not see Everyday", f.casey, correctTo(15000, 0, 0))
		f.wantSuggested("Riley can only view", f.riley)
		f.hide(f.jordan, f.everyday, true)
		f.wantSuggested("Everyday is hidden", f.jordan, correctTo(15000, 0, 0))
		f.hide(f.jordan, f.everyday, false)
		f.exec(`update transactions set account_id = $2 where id = $1`, out, f.syncedAccount(f.jordan, accounts.KindChecking, "Other"))
		f.wantSuggested("one is from another account", f.jordan, correctTo(15000, 0, 0))
	})
}

// TestNoCorrectionWhenTheCheckFails: a raise could stand before the correction. Casey has the
// deposit and does not see the promotions.
func TestNoCorrectionWhenTheCheckFails(t *testing.T) {
	t.Parallel()
	f := newDepositFixture(t)
	f.days(f.casey, 1, 15)
	from := f.checking(f.casey, "Casey's")
	f.check(f.svc.SetSavingsDeposit(f.ctx, f.casey, f.savings, 20000, from))
	f.exec(`update savings_deposits set set_on = '2026-12-01'`)
	for _, on := range []string{"2026-12-01", "2026-12-15", "2027-01-01"} {
		f.arrives(on, 15000)
	}
	f.balance(f.savings, "2027-01-16", 200000)
	vacation := f.dueFixture.savings(f.jordan, "Vacation")
	desk, chair := f.promotion(f.jordan, "Desk", "2027-02-20", 50000), f.promotion(f.jordan, "Chair", "2027-02-20", 50000)
	f.check(f.svc.SetPayoffAccount(f.ctx, f.jordan, desk, nil, &f.savings))
	f.check(f.svc.SetPayoffAccount(f.ctx, f.jordan, chair, nil, &vacation))
	f.exec(`update account_details set paid_from_account_id = $2 where account_id = $1`, chair, f.savings)
	correct := correctTo(15000, 20000, from)
	f.wantSuggested("nothing fails", f.casey, correct)
	for what, promotion := range map[string]int64{"a plan": desk, "the money out": chair} {
		f.breakPlan(promotion)
		f.wantSuggested(what+" fails", f.casey)
		f.fixPlan(promotion)
		f.wantSuggested(what+" is there again", f.casey, correct)
	}
}

// TestOneDepositSuggestion: a raise stands for its account, also once it is dismissed.
func TestOneDepositSuggestion(t *testing.T) {
	t.Parallel()
	f := newRaiseFixture(t)
	f.exec(`update savings_deposits set set_on = '2026-11-15'`)
	for _, on := range []string{"2026-11-15", "2026-12-01", "2026-12-15"} {
		f.arrives(on, 15000)
	}
	f.holds(140000)
	f.wantSuggested("covered", f.jordan, correctTo(15000, 20000, f.wallet))
	f.check(f.svc.DismissDepositSuggestion(f.ctx, f.jordan, f.savings, accounts.KindAttentionDepositCorrect))
	f.holds(120000)
	f.wantSuggested("both fit", f.jordan, raiseTo(23500, 20000, 2, f.wallet))
	f.wantNoSuggestion(f.jordan, f.savings, accounts.KindAttentionDepositCorrect)
	f.check(f.svc.DismissDepositSuggestion(f.ctx, f.jordan, f.savings, accounts.KindAttentionDepositRaise))
	f.wantSuggested("the raise is dismissed", f.jordan)
	f.holds(140000)
	f.wantSuggested("the correction is still dismissed", f.jordan)
}
