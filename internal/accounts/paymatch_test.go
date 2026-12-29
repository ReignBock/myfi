package accounts_test

import (
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// salary adds pay of $2,500 on the 1st and 15th into Jordan's Everyday, or
// on another schedule when change is given. Its dates stay on weekends.
func (f *linkFixture) salary(change func(*accounts.PaySourceInput)) accounts.PaySource {
	f.t.Helper()
	in := accounts.PaySourceInput{Name: "Salary", Amount: 250000, Schedule: "semimonthly", Day1: 5, Day2: 20, StartOn: day("2026-11-05"), ClosedDay: "keep"}
	if change != nil {
		change(&in)
	}
	p, err := f.svc.AddPaySource(f.ctx, f.jordan, f.everyday, in)
	f.check(err)
	return p
}

func (f *linkFixture) isPay(tx int64, on string) {
	f.t.Helper()
	m := f.matchOf(f.jordan, f.everyday, tx)
	if m == nil || !m.Pay || !m.ExpectedOn.Equal(day(on)) || m.Description != "Salary" || m.State != accounts.MatchDone || !m.Undoable || m.AmountOffer {
		f.t.Fatalf("match = %+v, want Salary on %s", m, on)
	}
}

func (f *linkFixture) notPay(tx int64) {
	f.t.Helper()
	if m := f.matchOf(f.jordan, f.everyday, tx); m != nil {
		f.t.Fatalf("match = %+v, want none", m)
	}
}

func TestDepositMatchesPayOnItsOwn(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-23")
	early := f.tx(f.everyday, "2026-12-04", 250000, "ACME PAYROLL")
	p := f.salary(nil)
	// A deposit already there matches when the pay is added.
	f.isPay(early, "2026-12-05")
	late := f.tx(f.everyday, "2026-12-22", 240000, "ACME PAYROLL")
	f.suggestRun(f.jordan)
	f.isPay(late, "2026-12-20")
	if m := f.matchOf(f.jordan, f.everyday, late); !m.Automatic || m.Difference != -10000 {
		t.Fatalf("match = %+v", m)
	}
	if f.count(`transactions where id = $1 and budget_bill`, late) != 0 || f.count(`suggestions`) != 0 {
		t.Fatal("a deposit is a budget bill, or kept a suggestion")
	}
	for _, tr := range f.transactions(f.jordan, f.everyday) {
		if tr.ID == late && (len(tr.Links) != 1 || tr.Links[0].Kind != "pay" || tr.Links[0].TargetName != "Salary") {
			t.Fatalf("links = %+v", tr.Links)
		}
	}
	h := f.history(f.everyday)
	if last := h[len(h)-1]; last.Action != accounts.ActionPayMatched || last.ActorID != nil {
		t.Fatalf("history = %+v", last)
	}

	// Undone, it is a suggestion and never matches by itself again.
	f.check(f.svc.Unlink(f.ctx, f.jordan, late))
	f.suggestRun(f.jordan)
	f.notPay(late)
	s := f.only(f.jordan, late)
	if s.TargetKind != accounts.TargetPay || s.TargetID != p.ID || s.TargetName != "Salary" || !s.TargetOn.Equal(day("2026-12-20")) || *s.TargetAmount != 250000 {
		t.Fatalf("suggestion = %+v", s)
	}
	f.check(f.svc.Accept(f.ctx, f.jordan, s.ID))
	f.isPay(late, "2026-12-20")
	if m := f.matchOf(f.jordan, f.everyday, late); m.Automatic {
		t.Fatal("an accepted match is automatic")
	}

	// The match outlives its pay source, and undoing it brings nothing back.
	f.check(f.svc.RemovePaySource(f.ctx, f.jordan, p.ID))
	f.isPay(late, "2026-12-20")
	f.check(f.svc.Unlink(f.ctx, f.jordan, late))
	if n := f.count(`transactions where source = 'expected'`); n != 0 {
		t.Fatalf("%d expected transactions after undoing a pay match", n)
	}
}

func TestUnclearDepositsAsk(t *testing.T) {
	t.Parallel()
	cases := map[string]func(f *linkFixture) int64{
		"two deposits fit": func(f *linkFixture) int64 {
			f.tx(f.everyday, "2026-12-19", 250000, "TRANSFER")
			return f.tx(f.everyday, "2026-12-21", 250000, "ACME PAYROLL")
		},
		"two pays fit": func(f *linkFixture) int64 {
			_, err := f.svc.AddPaySource(f.ctx, f.jordan, f.everyday, accounts.PaySourceInput{Name: "Second job", Amount: 240000,
				Schedule: "monthly", Day1: 21, StartOn: day("2026-11-21")})
			f.check(err)
			return f.tx(f.everyday, "2026-12-21", 250000, "ACME PAYROLL")
		},
		"may be a transfer": func(f *linkFixture) int64 {
			savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
			f.tx(savings, "2026-12-20", -250000, "To checking")
			return f.tx(f.everyday, "2026-12-21", 250000, "From savings")
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			f.today("2026-12-23")
			f.salary(nil)
			tx := setup(f)
			f.suggestRun(f.jordan)
			f.notPay(tx)
			if !slices.ContainsFunc(f.suggestions(f.jordan), func(s accounts.Suggestion) bool {
				return s.TransactionID == tx && s.TargetKind == accounts.TargetPay
			}) {
				t.Fatal("no suggestion")
			}
		})
	}
	// A deposit someone typed asks too.
	hand := newLinkFixture(t)
	hand.today("2026-12-23")
	acct := hand.manualOf(hand.jordan, accounts.KindChecking, "Cash account", 0, "2026-12-01")
	_, err := hand.svc.AddPaySource(hand.ctx, hand.jordan, acct, pay("Tips"))
	hand.check(err)
	hand.entry(acct, "2026-12-02", 250000, "Envelope")
	if got := hand.suggestions(hand.jordan); len(got) != 1 || got[0].TargetKind != accounts.TargetPay || got[0].TargetName != "Tips" {
		t.Fatalf("suggestions for a typed deposit = %+v", got)
	}

	// Too far from the date or the amount fits nothing.
	f := newLinkFixture(t)
	f.today("2026-12-28")
	f.salary(nil)
	far := f.tx(f.everyday, "2026-12-28", 250000, "ACME PAYROLL")
	small := f.tx(f.everyday, "2026-12-20", 199999, "ACME PAYROLL")
	f.suggestRun(f.jordan)
	f.notPay(far)
	f.notPay(small)
	if got := f.suggestions(f.jordan); len(got) != 0 {
		t.Fatalf("suggestions = %+v", got)
	}
}

func TestWeeklyPayMatchesEachNearDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-23")
	a := f.tx(f.everyday, "2026-12-04", 250000, "PAY")
	b := f.tx(f.everyday, "2026-12-11", 250000, "PAY")
	c := f.tx(f.everyday, "2026-12-19", 250000, "PAY")
	f.salary(func(in *accounts.PaySourceInput) {
		in.Schedule, in.Day1, in.Day2, in.StartOn = "weekly", 0, 0, day("2026-12-04")
	})
	f.isPay(a, "2026-12-04")
	f.isPay(b, "2026-12-11")
	f.isPay(c, "2026-12-18")
}

// upcomingIn returns what the Jan 1 finance day shows as in: what arrived,
// what is still expected, and the balance.
func (f *linkFixture) upcomingIn() (in, expected, balance money.Cents) {
	f.t.Helper()
	p := f.panelDay(f.financeDay(f.jordan, "2027-01-01"), f.jordan)
	return p.Summary.In, p.Upcoming.PayTotal, p.Upcoming.Balance.Balance
}

func TestLatePayCountsForAWeek(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	f.today("2026-12-19")
	f.balance(f.everyday, "2026-12-19", 100000)
	p := f.salary(nil)
	late := func() []accounts.LatePay { return f.panelDay(f.financeDay(f.jordan, ""), f.jordan).LatePay }
	for _, c := range []struct {
		today    string
		expected money.Cents
		asks     bool
	}{{"2026-12-20", 250000, false}, {"2026-12-21", 250000, true}, {"2026-12-27", 250000, true}, {"2026-12-28", 0, true}} {
		f.today(c.today)
		in, expected, balance := f.upcomingIn()
		if in != 0 || expected != c.expected || balance != 100000+c.expected {
			t.Fatalf("on %s: in %d, expected %d, balance %d", c.today, in, expected, balance)
		}
		if got := late(); (len(got) == 1) != c.asks || c.asks && (!got[0].On.Equal(day("2026-12-20")) || got[0].Expected != (c.expected > 0)) {
			t.Fatalf("on %s: late = %+v", c.today, got)
		}
	}

	// A deposit nobody confirmed is in the balance, so the pay is not counted
	// again, and it is offered. So is one of another amount, which counts on
	// its own.
	f.today("2026-12-23")
	odd := f.tx(f.everyday, "2026-12-21", 90000, "Refund")
	one := f.tx(f.everyday, "2026-12-21", 250000, "ACME PAYROLL")
	f.tx(f.everyday, "2026-12-22", 249000, "Gift")
	if in, expected, _ := f.upcomingIn(); in != 90000+250000+249000 || expected != 0 {
		t.Fatalf("in %d, expected %d", in, expected)
	}
	got := late()
	if len(got) != 1 || got[0].Expected || len(got[0].Deposits) != 3 || got[0].Deposits[0].ID != one || got[0].Deposits[2].ID != odd {
		t.Fatalf("late = %+v", got)
	}

	answer := func(on string, tx *int64) error {
		return f.svc.AnswerPay(f.ctx, f.jordan, p.ID, accounts.PayAnswer{On: day(on), TransactionID: tx})
	}
	if err := answer("2026-12-21", nil); validationField(err) != "on" {
		t.Fatalf("a day without pay = %v", err)
	}
	if err := answer("2027-01-05", nil); validationField(err) != "on" {
		t.Fatalf("pay still to come = %v", err)
	}
	if err := f.svc.AnswerPay(f.ctx, f.riley, p.ID, accounts.PayAnswer{On: day("2026-12-20")}); !isNotFound(err) {
		t.Fatalf("a stranger's answer = %v", err)
	}
	// The person may pick any deposit, whatever its amount.
	f.check(answer("2026-12-20", &odd))
	f.isPay(odd, "2026-12-20")
	if len(late()) != 0 {
		t.Fatal("answered pay still asks")
	}
	if _, ok := isConflict(answer("2026-12-20", nil)); !ok {
		t.Fatal("a matched date took a second answer")
	}
}

func TestPayNotComing(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	f.today("2026-12-22")
	f.balance(f.everyday, "2026-12-22", 100000)
	p := f.salary(nil)
	f.check(f.svc.AnswerPay(f.ctx, f.jordan, p.ID, accounts.PayAnswer{On: day("2026-12-20")}))
	if in, expected, balance := f.upcomingIn(); in != 0 || expected != 0 || balance != 100000 {
		t.Fatalf("in %d, expected %d, balance %d", in, expected, balance)
	}
	if late := f.panelDay(f.financeDay(f.jordan, ""), f.jordan).LatePay; len(late) != 0 {
		t.Fatalf("late = %+v", late)
	}
	if _, ok := isConflict(f.svc.AnswerPay(f.ctx, f.jordan, p.ID, accounts.PayAnswer{On: day("2026-12-20")})); !ok {
		t.Fatal("a second not coming was taken")
	}
	// It arrives after all: myFi asks, and accepting it closes the date.
	tx := f.tx(f.everyday, "2026-12-22", 250000, "ACME PAYROLL")
	f.suggestRun(f.jordan)
	f.notPay(tx)
	f.check(f.svc.Accept(f.ctx, f.jordan, f.only(f.jordan, tx).ID))
	f.isPay(tx, "2026-12-20")
	if n := f.count(`pay_missed`); n != 0 {
		t.Fatalf("%d missed dates left", n)
	}
}

// TestPayCountsTowardItsOwnFinanceDay: pay due on a finance day stays with it
// when the deposit arrives a day before or after.
func TestPayCountsTowardItsOwnFinanceDay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	f.today("2027-01-04")
	f.salary(func(in *accounts.PaySourceInput) { in.Day1, in.Day2, in.StartOn = 1, 15, day("2026-12-01") })
	f.tx(f.everyday, "2026-12-14", 250000, "PAY")
	f.tx(f.everyday, "2027-01-02", 250100, "PAY")
	f.suggestRun(f.jordan)
	for on, want := range map[string]money.Cents{"2026-12-15": 250000, "2027-01-01": 250100, "2027-01-15": 0} {
		if got := f.panelDay(f.financeDay(f.jordan, on), f.jordan); got.Summary.In != want {
			t.Fatalf("in on %s = %d, want %d", on, got.Summary.In, want)
		}
	}
}

// TestMovedPaydayIsNotLate: changing the pay day after a deposit matched
// closes the new date too.
func TestMovedPaydayIsNotLate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	f.today("2026-12-23")
	f.tx(f.everyday, "2026-12-20", 250000, "PAY")
	p := f.salary(nil)
	_, err := f.svc.UpdatePaySource(f.ctx, f.jordan, p.ID, accounts.PaySourceInput{Name: "Salary", Amount: 250000, Schedule: "semimonthly",
		Day1: 6, Day2: 21, StartOn: day("2026-11-06")})
	f.check(err)
	if _, expected, _ := f.upcomingIn(); expected != 0 {
		t.Fatalf("expected %d", expected)
	}
}
