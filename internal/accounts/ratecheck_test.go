package accounts_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// rateBase is the shared case of the rate check: payments of 6100 on Oct 31 and
// 6210 on Nov 30, a balance of 2000000 on every day of the period, and a rate
// of 410 from Sep 1.
type rateBase struct {
	payments []accounts.InterestPayment
	rates    []accounts.SavingsRate
	balances []accounts.DayBalance
}

func newRateBase() rateBase {
	return rateBase{
		payments: []accounts.InterestPayment{
			{TransactionID: 1, On: day("2026-10-31"), Amount: 6100},
			{TransactionID: 2, On: day("2026-11-30"), Amount: 6210},
		},
		rates:    []accounts.SavingsRate{{FromOn: day("2026-09-01"), RateBP: 410}},
		balances: dayBalances("2026-10-31", "2026-11-29", 2000000),
	}
}

func (b rateBase) check() accounts.RateCheck {
	return accounts.CheckRate(b.payments, b.rates, b.balances)
}

// dayBalances is a balance on every day from one date to another, both
// included.
func dayBalances(from, through string, cents money.Cents) []accounts.DayBalance {
	var out []accounts.DayBalance
	for d := day(from); !d.After(day(through)); d = d.AddDate(0, 0, 1) {
		out = append(out, accounts.DayBalance{Day: d, Balance: cents})
	}
	return out
}

// withoutDays drops the balances of the given days.
func withoutDays(list []accounts.DayBalance, days ...string) []accounts.DayBalance {
	var out []accounts.DayBalance
next:
	for _, b := range list {
		for _, d := range days {
			if b.Day.Equal(day(d)) {
				continue next
			}
		}
		out = append(out, b)
	}
	return out
}

func TestCheckRate(t *testing.T) {
	t.Parallel()
	got := newRateBase().check()
	want := accounts.RateCheck{Ran: true, TransactionID: 2, InterestOn: day("2026-11-30"), PeriodFrom: day("2026-10-31"),
		RateFrom: day("2026-11-01"), Days: 30, Interest: 6210, BalanceDays: 60000000, ImpliedBP: 385, TypedBP: 410, Differs: true}
	if got != want {
		t.Fatalf("check = %+v, want %+v", got, want)
	}
}

// TestCheckRateMargin: a warning needs more than 10 basis points apart.
func TestCheckRateMargin(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		interest money.Cents
		implied  money.RateBP
		differs  bool
	}{{6440, 400, false}, {6771, 420, false}, {6439, 399, true}, {6772, 421, true}} {
		b := newRateBase()
		b.payments[1].Amount = c.interest
		got := b.check()
		if !got.Ran || got.ImpliedBP != c.implied || got.Differs != c.differs {
			t.Errorf("interest %d: check = %+v, want implied %d, differs %v", c.interest, got, c.implied, c.differs)
		}
	}
}

// TestCheckRateWeightsRatesByDays: 16 days at 410 and 14 at 385 make 398.
func TestCheckRateWeightsRatesByDays(t *testing.T) {
	t.Parallel()
	b := newRateBase()
	b.rates = append(b.rates, accounts.SavingsRate{FromOn: day("2026-11-16"), RateBP: 385})
	got := b.check()
	if !got.Ran || got.TypedBP != 398 || !got.ChangedInPeriod {
		t.Fatalf("check = %+v, want typed 398 and changed in the period", got)
	}
	// A row on the previous payment's day is not a change in the period.
	b = newRateBase()
	b.rates = append(b.rates, accounts.SavingsRate{FromOn: day("2026-10-31"), RateBP: 410})
	if got := b.check(); got.ChangedInPeriod {
		t.Fatalf("row on Oct 31: check = %+v, want no change in the period", got)
	}
}

func TestCheckRateFillsMissingDays(t *testing.T) {
	t.Parallel()
	b := newRateBase()
	b.balances = append(dayBalances("2026-10-31", "2026-11-14", 2000000),
		append(dayBalances("2026-11-15", "2026-11-15", 2100000), dayBalances("2026-11-18", "2026-11-29", 2100000)...)...)
	got := b.check()
	if !got.Ran || got.MissingDays != 2 || got.BalanceDays != 61500000 {
		t.Fatalf("check = %+v, want 2 missing days and 61500000 balance days", got)
	}

	// Without Oct 31, the day takes Oct 30's balance.
	b = newRateBase()
	b.balances = append(dayBalances("2026-10-30", "2026-10-30", 1990000), withoutDays(b.balances, "2026-10-31")...)
	got = b.check()
	if !got.Ran || got.MissingDays != 1 || got.BalanceDays != 60000000-10000 {
		t.Fatalf("Oct 31 from Oct 30: check = %+v", got)
	}

	// With no balance before Nov 1, Oct 31 takes Nov 1's balance.
	b = newRateBase()
	b.balances = append(dayBalances("2026-11-01", "2026-11-01", 2030000), dayBalances("2026-11-02", "2026-11-29", 2000000)...)
	got = b.check()
	if !got.Ran || got.MissingDays != 1 || got.BalanceDays != 60000000+60000 {
		t.Fatalf("Oct 31 from Nov 1: check = %+v", got)
	}
}

func TestCheckRateMissingCutoff(t *testing.T) {
	t.Parallel()
	b := newRateBase()
	b.balances = withoutDays(b.balances, "2026-11-10", "2026-11-11", "2026-11-12")
	if got := b.check(); !got.Ran || got.MissingDays != 3 {
		t.Fatalf("3 missing days: check = %+v, want it to run", got)
	}
	b.balances = withoutDays(b.balances, "2026-11-20")
	if got := b.check(); got.Ran || got.Reason != accounts.CheckMissingBalances || got.MissingDays != 4 {
		t.Fatalf("4 missing days: check = %+v, want %q", got, accounts.CheckMissingBalances)
	}
}

// TestCheckRateSkipsLongPeriod (Review Focus 1): a missed payment would
// double the period, and a stray credit would shorten it. Neither is checked.
func TestCheckRateSkipsLongPeriod(t *testing.T) {
	t.Parallel()
	for _, prev := range []string{"2026-09-30", "2026-11-20"} {
		b := newRateBase()
		b.payments[0].On = day(prev)
		b.balances = dayBalances("2026-09-01", "2026-11-29", 2000000)
		got := b.check()
		if got.Ran || got.Reason != accounts.CheckPeriod || got.TransactionID != 2 {
			t.Errorf("previous payment %s: check = %+v, want %q", prev, got, accounts.CheckPeriod)
		}
	}
	// 20 and 45 days are checked.
	for _, prev := range []string{"2026-11-10", "2026-10-16"} {
		b := newRateBase()
		b.payments[0].On = day(prev)
		b.balances = dayBalances("2026-09-01", "2026-11-29", 2000000)
		if got := b.check(); !got.Ran {
			t.Errorf("previous payment %s: check = %+v, want it to run", prev, got)
		}
	}
}

// TestCheckRateSumsSameDayPayments (Review Focus 2): two credits on one day
// are one payment.
func TestCheckRateSumsSameDayPayments(t *testing.T) {
	t.Parallel()
	b := newRateBase()
	b.payments = []accounts.InterestPayment{
		b.payments[0],
		{TransactionID: 2, On: day("2026-11-30"), Amount: 6000},
		{TransactionID: 3, On: day("2026-11-30"), Amount: 210},
	}
	got := b.check()
	if !got.Ran || got.Interest != 6210 || got.ImpliedBP != 385 || got.Days != 30 || got.TransactionID != 3 {
		t.Fatalf("check = %+v, want 6210 over 30 days", got)
	}
}

func TestCheckRateReasons(t *testing.T) {
	t.Parallel()
	b := newRateBase()
	cases := []struct {
		name   string
		change func(*rateBase)
		reason string
	}{
		{"no payments", func(b *rateBase) { b.payments = nil }, accounts.CheckNoInterest},
		{"one payment", func(b *rateBase) { b.payments = b.payments[1:] }, accounts.CheckNoEarlierPayment},
		{"first rate Nov 5", func(b *rateBase) { b.rates[0].FromOn = day("2026-11-05") }, accounts.CheckNoRate},
		{"zero balances", func(b *rateBase) { b.balances = dayBalances("2026-10-31", "2026-11-29", 0) }, accounts.CheckNoBalance},
	}
	for _, c := range cases {
		b = newRateBase()
		c.change(&b)
		if got := b.check(); got.Ran || got.Reason != c.reason {
			t.Errorf("%s: check = %+v, want %q", c.name, got, c.reason)
		}
	}
	for reason, want := range map[string]string{
		accounts.CheckManual: "manual", accounts.CheckNoInterest: "no-interest", accounts.CheckNoEarlierPayment: "no-earlier-payment",
		accounts.CheckPeriod: "period", accounts.CheckNoRate: "no-rate", accounts.CheckMissingBalances: "missing-balances",
		accounts.CheckNoBalance: "no-balance",
	} {
		if reason != want {
			t.Errorf("reason %q, want %q", reason, want)
		}
	}
}

// rateAccount is a synced savings account of who with the base case: rate
// 410 from Sep 1, interest picked, 6100 on Oct 31 and 6210 on Nov 30, and
// 2000000 on every day of November's period.
func (f *dueFixture) rateAccount(who money.PersonID, name string) (acct, nov int64) {
	f.t.Helper()
	acct = f.syncedAccount(who, accounts.KindSavings, name)
	f.syncedTxDesc(acct, "2026-10-31", 6100, "INTEREST PAID 10/31")
	nov = f.syncedTxDesc(acct, "2026-11-30", 6210, "INTEREST PAID 11/30")
	f.check(f.svc.SetSavingsRate(f.ctx, who, acct, day("2026-09-01"), 410))
	f.check(f.svc.SetInterestPick(f.ctx, who, acct, nov))
	for _, b := range dayBalances("2026-10-31", "2026-11-29", 2000000) {
		f.balance(acct, b.Day.Format("2006-01-02"), b.Balance)
	}
	return acct, nov
}

// rateWarnings returns the rate warnings under the person's Needs attention.
func (f *dueFixture) rateWarnings(who money.PersonID) []accounts.Attention {
	f.t.Helper()
	var out []accounts.Attention
	for _, a := range f.attention(who) {
		if a.Kind == accounts.KindAttentionRate {
			out = append(out, a)
		}
	}
	return out
}

func TestRateWarning(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan, riley := f.person("Jordan"), f.person("Riley")
	sav, nov := f.rateAccount(jordan, "High-Yield Savings")
	f.check(f.svc.Share(f.ctx, jordan, sav, riley, accounts.RightsView))

	// A promotion warning (ends Jan 10, so it warns from Dec 11) and a
	// connection error.
	card := f.card(jordan, "Card", 10)
	_, err := f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "Sofa", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-01-10"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 120000})
	f.check(err)
	f.exec(`insert into connection_errors (connection_id, code, message, at) values ($1, 'bridge', 'The bank did not answer.', '2026-12-15T00:00:00Z')`,
		f.conns[jordan])

	all := f.attention(jordan)
	if len(all) != 3 || all[0].Kind != accounts.KindAttentionPromotion || all[1].Kind != accounts.KindAttentionRate || all[2].Kind != "error" {
		t.Fatalf("Jordan's needs attention = %+v, want promotion, rate, error", all)
	}
	for _, who := range []money.PersonID{jordan, riley} {
		w := f.rateWarnings(who)
		if len(w) != 1 {
			t.Fatalf("rate warnings of %d = %+v, want one", who, w)
		}
		r := w[0]
		if r.AccountID == nil || *r.AccountID != sav || r.AccountName != "High-Yield Savings" || r.TransactionID == nil || *r.TransactionID != nov ||
			r.InterestOn == nil || !r.InterestOn.Equal(day("2026-11-30")) || r.RateFrom == nil || !r.RateFrom.Equal(day("2026-11-01")) ||
			r.ImpliedBP != 385 || r.TypedBP != 410 || !r.At.Equal(day("2026-11-30")) || r.CanEdit != (who == jordan) {
			t.Fatalf("rate warning of %d = %+v", who, r)
		}
	}
	s, err := f.svc.SavingsFor(f.ctx, riley, sav, 0)
	f.check(err)
	if !s.Check.Ran || !s.Check.Differs || s.Check.ImpliedBP != 385 || s.Check.TransactionID != nov {
		t.Fatalf("savings check = %+v", s.Check)
	}

	// A manual account with the same marks gets none.
	man := f.manualOf(jordan, accounts.KindSavings, "Manual Savings", 2000000, "2026-10-01")
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, man, day("2026-09-01"), 410))
	for _, p := range []struct {
		on     string
		amount money.Cents
	}{{"2026-10-31", 6100}, {"2026-11-30", 6210}} {
		e, err := f.svc.AddEntry(f.ctx, jordan, man, accounts.EntryInput{PostedOn: day(p.on), Amount: p.amount, Description: "Interest"})
		f.check(err)
		f.check(f.svc.MarkInterest(f.ctx, jordan, e.ID, true))
	}
	ms, err := f.svc.SavingsFor(f.ctx, jordan, man, 0)
	f.check(err)
	if ms.Check.Ran || ms.Check.Reason != accounts.CheckManual {
		t.Fatalf("manual check = %+v, want %q", ms.Check, accounts.CheckManual)
	}

	// A hidden account gets none.
	hid, _ := f.rateAccount(jordan, "Hidden Savings")
	_, err = f.svc.UpdateAccount(f.ctx, jordan, hid, accounts.AccountUpdate{Hidden: ptr(true)})
	f.check(err)
	if w := f.rateWarnings(jordan); len(w) != 1 || *w[0].AccountID != sav {
		t.Fatalf("Jordan's rate warnings = %+v, want only %d", w, sav)
	}
}

func TestRateWarningClears(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan, riley := f.person("Jordan"), f.person("Riley")
	sav, nov := f.rateAccount(jordan, "High-Yield Savings")
	f.check(f.svc.Share(f.ctx, jordan, sav, riley, accounts.RightsView))

	// A rate row covering the period clears it.
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, sav, day("2026-11-01"), 385))
	if w := f.rateWarnings(jordan); len(w) != 0 {
		t.Fatalf("after the new rate: %+v", w)
	}
	f.check(f.svc.RemoveSavingsRate(f.ctx, jordan, sav, day("2026-11-01")))
	if w := f.rateWarnings(jordan); len(w) != 1 {
		t.Fatalf("after removing the new rate: %+v", w)
	}

	// Dismissing is personal.
	f.check(f.svc.DismissRateWarning(f.ctx, riley, sav, nov))
	f.check(f.svc.DismissRateWarning(f.ctx, riley, sav, nov))
	if w := f.rateWarnings(riley); len(w) != 0 {
		t.Fatalf("Riley's warnings after dismissing = %+v", w)
	}
	if w := f.rateWarnings(jordan); len(w) != 1 {
		t.Fatalf("Jordan's warnings after Riley dismissed = %+v", w)
	}

	// December's payment is checked again.
	f.today("2027-01-02")
	for _, b := range dayBalances("2026-11-30", "2026-12-30", 2000000) {
		f.balance(sav, b.Day.Format("2006-01-02"), b.Balance)
	}
	dec := f.syncedTxDesc(sav, "2026-12-31", 6417, "INTEREST PAID 12/31")
	w := f.rateWarnings(riley)
	if len(w) != 1 || *w[0].TransactionID != dec || !w[0].InterestOn.Equal(day("2026-12-31")) || !w[0].RateFrom.Equal(day("2026-12-01")) ||
		w[0].TypedBP != 410 || w[0].ImpliedBP != 385 {
		t.Fatalf("Riley's warnings in January = %+v", w)
	}

	// A transaction from another account is not found.
	other, otherNov := f.rateAccount(jordan, "Other Savings")
	if err := f.svc.DismissRateWarning(f.ctx, riley, sav, otherNov); !isNotFound(err) {
		t.Fatalf("dismiss another account's payment: %v", err)
	}
	// Without view rights it is not found either.
	if err := f.svc.DismissRateWarning(f.ctx, riley, other, otherNov); !isNotFound(err) {
		t.Fatalf("dismiss on an account Riley cannot see: %v", err)
	}
}
