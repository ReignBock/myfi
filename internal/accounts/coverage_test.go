package accounts_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// samplePayoffs are the sample's three payoffs, in order.
func samplePayoffs() []accounts.CoveragePayoff {
	return []accounts.CoveragePayoff{
		{Key: "p1", Name: "Couch promo", On: day("2027-03-12"), Amount: 384000},
		{Key: "p2", Name: "Appliance promo", On: day("2027-08-03"), Amount: 920000},
		{Key: "p3", Name: "Furnace promo", On: day("2028-01-20"), Amount: 661000},
	}
}

// result is the part of a payoff the check decides, for comparing.
func result(p accounts.CoveragePayoff) string {
	return fmt.Sprintf("%s covered=%v left=%d short=%d predicted=%v", p.Name, p.Covered, p.Left, p.Short, p.ResultPredicted)
}

// wantSample checks a coverage against the sample. predicted is
// every result's flag: a card promotion's payoff amount takes off the
// payments due before it, so it is predicted.
func wantSample(t *testing.T, c accounts.Coverage, predicted bool) {
	t.Helper()
	want := []string{
		"Couch promo covered=true left=1461012 short=0 predicted=%[1]v",
		"Appliance promo covered=true left=541012 short=0 predicted=%[1]v",
		"Furnace promo covered=false left=0 short=119988 predicted=%[1]v",
	}
	if !c.Ran || c.Savings != 1845012 || c.SavingsPredicted || len(c.Payoffs) != len(want) {
		t.Fatalf("coverage = %+v, want the sample's three payoffs", c)
	}
	for i, p := range c.Payoffs {
		if w := fmt.Sprintf(want[i], predicted); result(p) != w {
			t.Errorf("payoff %d = %s, want %s", i, result(p), w)
		}
	}
	if c.Total != 1965000 || c.TotalShort != 119988 || c.ShortCount != 1 {
		t.Fatalf("total %d, short %d in %d, want 1965000 and 119988 in 1", c.Total, c.TotalShort, c.ShortCount)
	}
}

func TestCoverageOf(t *testing.T) {
	t.Parallel()
	wantSample(t, accounts.CoverageOf(1845012, false, samplePayoffs()), false)

	// A payoff after a short one is short by its own full amount.
	desk := append(samplePayoffs(), accounts.CoveragePayoff{Key: "a9", Name: "Desk promo", On: day("2028-03-01"), Amount: 50000})
	c := accounts.CoverageOf(1845012, false, desk)
	if d := c.Payoffs[3]; d.Covered || d.Short != 50000 || d.Left != 0 {
		t.Fatalf("desk = %+v, want 50000 short", d)
	}
	if c.Total != 2015000 || c.TotalShort != 169988 || c.ShortCount != 2 {
		t.Fatalf("total %d, short %d in %d, want 2015000 and 169988 in 2", c.Total, c.TotalShort, c.ShortCount)
	}

	// A predicted amount makes its own result and every later one predicted.
	predicted := samplePayoffs()
	predicted[1].Predicted = true
	c = accounts.CoverageOf(1845012, false, predicted)
	if c.Payoffs[0].ResultPredicted || !c.Payoffs[1].ResultPredicted || !c.Payoffs[2].ResultPredicted {
		t.Fatalf("predicted = %v %v %v, want false true true",
			c.Payoffs[0].ResultPredicted, c.Payoffs[1].ResultPredicted, c.Payoffs[2].ResultPredicted)
	}

	// Predicted savings make every result predicted.
	c = accounts.CoverageOf(1845012, true, samplePayoffs())
	if !c.SavingsPredicted || !c.Payoffs[0].ResultPredicted || !c.Payoffs[2].ResultPredicted {
		t.Fatalf("predicted savings = %+v, want every result predicted", c)
	}

	// An amount not known is listed, takes nothing, and is neither. Every
	// later result is predicted: it assumes the unknown payoff costs nothing.
	unknown := samplePayoffs()
	unknown = append(unknown[:2:2], accounts.CoveragePayoff{Key: "a7", Name: "Bike promo", On: day("2027-10-01"), AmountUnknown: true}, unknown[2])
	c = accounts.CoverageOf(1845012, false, unknown)
	if a := c.Payoffs[1]; !a.Covered || a.ResultPredicted {
		t.Fatalf("appliance before the unknown amount = %+v, want covered, not predicted", a)
	}
	if b := c.Payoffs[2]; b.Covered || b.Short != 0 || b.Left != 0 || b.ResultPredicted {
		t.Fatalf("unknown = %+v, want neither covered nor short", b)
	}
	if f := c.Payoffs[3]; f.Short != 119988 || !f.ResultPredicted {
		t.Fatalf("furnace after the unknown amount = %+v, want 119988 short, predicted", f)
	}
	if c.Total != 1965000 || c.TotalShort != 119988 || c.ShortCount != 1 {
		t.Fatalf("with an unknown amount: total %d, short %d in %d", c.Total, c.TotalShort, c.ShortCount)
	}

	// The total short is predicted when any amount up to the last short
	// payoff is predicted or not known, or the savings are predicted.
	if !c.TotalShortPredicted {
		t.Fatal("an unknown amount before the furnace: total short not predicted")
	}
	if c = accounts.CoverageOf(1845012, false, samplePayoffs()); c.TotalShortPredicted {
		t.Fatal("confirmed amounts: total short predicted")
	}
	if c = accounts.CoverageOf(1845012, true, samplePayoffs()); !c.TotalShortPredicted {
		t.Fatal("predicted savings: total short not predicted")
	}
	// Furnace short on a confirmed amount, then the Desk short on a
	// predicted one: the furnace's result is not predicted, the total is.
	deskPredicted := append(samplePayoffs(), accounts.CoveragePayoff{Key: "a9", Name: "Desk promo", On: day("2028-03-01"), Amount: 50000, Predicted: true})
	c = accounts.CoverageOf(1845012, false, deskPredicted)
	if c.Payoffs[2].ResultPredicted || !c.TotalShortPredicted {
		t.Fatalf("predicted desk: furnace predicted %v, total predicted %v, want false true", c.Payoffs[2].ResultPredicted, c.TotalShortPredicted)
	}
	// An amount not known after the last short payoff leaves the total alone.
	after := append(samplePayoffs(), accounts.CoveragePayoff{Key: "a8", Name: "Lamp promo", On: day("2028-02-01"), AmountUnknown: true})
	c = accounts.CoverageOf(1845012, false, after)
	if c.ShortCount != 1 || c.TotalShortPredicted {
		t.Fatalf("unknown after the last short: %d short, total predicted %v, want 1, false", c.ShortCount, c.TotalShortPredicted)
	}
	// Nothing short: never predicted.
	if c = accounts.CoverageOf(1845012, true, samplePayoffs()[:1]); c.ShortCount != 0 || c.TotalShortPredicted {
		t.Fatalf("covered: %d short, total predicted %v", c.ShortCount, c.TotalShortPredicted)
	}

	// Savings below 0 start at 0.
	c = accounts.CoverageOf(-5000, false, samplePayoffs()[:1])
	if p := c.Payoffs[0]; c.Savings != -5000 || p.Covered || p.Short != 384000 {
		t.Fatalf("negative savings = %+v, want the couch 384000 short", c)
	}
}

func TestCoverageOrder(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.manualOf(jordan, accounts.KindSavings, "Savings", 100000, "2027-01-01")
	// Both cards pay off on Mar 12: account name first, case ignored, then
	// promotion name.
	beta := f.card(jordan, "beta store card", 10)
	alpha := f.card(jordan, "Alpha Card", 10)
	for _, c := range []struct {
		card int64
		name string
	}{{beta, "Lamp"}, {alpha, "Rug"}, {alpha, "Chair"}} {
		_, err := f.svc.AddPromotion(f.ctx, jordan, c.card, accounts.PromotionInput{Name: c.name, PurchaseOn: day("2026-06-15"),
			EndOn: day("2027-03-22"), PaymentCents: 1000, PostPromoRateBP: 2699, Balance: 50000, PurchaseCents: 60000, PayoffDays: ptr(10)})
		f.check(err)
	}
	c := f.coverage(jordan)
	var got []string
	for _, p := range c.Payoffs {
		got = append(got, p.AccountName+"/"+p.Name)
	}
	if want := "Alpha Card/Chair, Alpha Card/Rug, beta store card/Lamp"; strings.Join(got, ", ") != want {
		t.Fatalf("order = %v, want %s", got, want)
	}
}

func (f *dueFixture) coverage(who money.PersonID) accounts.Coverage {
	f.t.Helper()
	c, err := f.svc.SavingsCoverage(f.ctx, who)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

// sampleCard makes Jordan's card, due on the 10th, with the sample's three
// promotions, each paid off 10 days before its end at $100.00 a month. On
// 2027-01-05 each balance is its payoff amount plus the payments due before
// its payoff date: 3, 7 and 13 of them.
func (f *dueFixture) sampleCard(who money.PersonID) int64 {
	f.t.Helper()
	card := f.card(who, "Store card", 10)
	for _, p := range []struct {
		name    string
		end     string
		balance money.Cents
	}{
		{"Couch promo", "2027-03-22", 384000 + 3*10000},
		{"Appliance promo", "2027-08-13", 920000 + 7*10000},
		{"Furnace promo", "2028-01-30", 661000 + 13*10000},
	} {
		_, err := f.svc.AddPromotion(f.ctx, who, card, accounts.PromotionInput{Name: p.name, PurchaseOn: day("2026-06-15"),
			EndOn: day(p.end), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: p.balance, PurchaseCents: 1500000, PayoffDays: ptr(10)})
		f.check(err)
	}
	return card
}

func TestSavingsCoverage(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	card := f.sampleCard(jordan)
	if c := f.coverage(jordan); c.Ran || len(c.Payoffs) != 0 {
		t.Fatalf("without savings = %+v, want not run", c)
	}

	f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	hidden := f.manualOf(jordan, accounts.KindSavings, "Hidden savings", 500000, "2027-01-01")
	f.exec(`update accounts set hidden = true where id = $1`, hidden)
	euro := f.manualOf(jordan, accounts.KindSavings, "Euro savings", 500000, "2027-01-01")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euro)

	rainy := f.manualOf(jordan, accounts.KindSavings, "Rainy day", 0, "2027-01-01")
	c := f.coverage(jordan)
	wantSample(t, c, true)
	// The savings counted, by name: not the hidden one or the euro one.
	if got := c.SavingsAccounts; len(got) != 2 || got[0].Name != "Rainy day" || got[0].ID != rainy || got[1].Name != "Savings" {
		t.Errorf("savings accounts = %+v, want Rainy day then Savings", got)
	}
	for i, p := range c.Payoffs {
		if p.AccountID != card || p.AccountName != "Store card" || p.PromotionID == nil ||
			p.Key != fmt.Sprintf("p%d", *p.PromotionID) || p.AmountUnknown || !p.Predicted {
			t.Errorf("payoff %d = %+v", i, p)
		}
	}
	if !c.Payoffs[2].On.Equal(day("2028-01-20")) || c.Payoffs[2].Amount != 661000 {
		t.Fatalf("furnace = %+v, want 661000 on 2028-01-20", c.Payoffs[2])
	}
}

// A promotion in another currency is left out: US dollars are the only
// currency in totals.
func TestCoverageLeavesOutOtherCurrencies(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	f.sampleCard(jordan)
	euroCard := f.card(jordan, "Euro card", 10)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euroCard)
	_, err := f.svc.AddPromotion(f.ctx, jordan, euroCard, accounts.PromotionInput{Name: "Bike promo", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-05-22"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 300000, PurchaseCents: 400000, PayoffDays: ptr(10)})
	f.check(err)
	euroSofa := f.manualOf(jordan, accounts.KindPromotion, "Euro sofa", -150000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, euroSofa, sofaDetails()))
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euroSofa)
	wantSample(t, f.coverage(jordan), true)
}

func TestCoverageLeavesOut(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.manualOf(jordan, accounts.KindSavings, "Savings", 1000000, "2027-01-01")
	// Paid off: nothing left.
	paid := f.manualOf(jordan, accounts.KindPromotion, "Paid", 0, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, paid, sofaDetails()))
	// $200.00 left at $100.00 on Jan 15 and Feb 15, paid off Mar 2.
	cleared := f.manualOf(jordan, accounts.KindPromotion, "Cleared", -20000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, cleared, with(sofaDetails(), func(d *accounts.Details) {
		d.PaymentCents, d.PromoEndOn, d.PayoffDays = ptr[money.Cents](10000), ptr(day("2027-03-12")), ptr(10)
	})))
	// A card promotion whose payoff item (Apr 5) is marked handled.
	card, promo := f.laptopCard(jordan)
	// Without payoff days: the end date and the predicted balance then.
	// $1,500.00 less $50.00 on each 15th before Jan 15, 2028.
	sofa := f.manualOf(jordan, accounts.KindPromotion, "Sofa", -150000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, sofa, with(sofaDetails(), func(d *accounts.Details) { d.PayoffDays = nil })))

	names := func(c accounts.Coverage) []string {
		var out []string
		for _, p := range c.Payoffs {
			out = append(out, p.Name)
		}
		return out
	}
	if got := names(f.coverage(jordan)); strings.Join(got, ",") != "Laptop,Sofa" {
		t.Fatalf("payoffs = %v, want Laptop and Sofa", got)
	}
	f.today("2027-04-07")
	// The cleared promotion was paid as planned.
	f.payment(cleared, jordan, "2027-01-14", -10000)
	f.payment(cleared, jordan, "2027-02-14", -10000)
	f.check(f.svc.MarkHandled(f.ctx, jordan, card, day("2027-04-05"), accounts.DueItem{Payoff: true, PromotionID: &promo.ID}))
	c := f.coverage(jordan)
	if len(c.Payoffs) != 1 {
		t.Fatalf("payoffs = %v, want only Sofa", names(c))
	}
	s := c.Payoffs[0]
	if s.AccountID != sofa || s.PromotionID != nil || s.Key != fmt.Sprintf("a%d", sofa) || s.Name != "Sofa" ||
		!s.On.Equal(day("2028-01-15")) || !s.Predicted || !s.Covered {
		t.Fatalf("sofa = %+v, want the end date, predicted", s)
	}
	// The plan's amount at the end date, less the predicted payments.
	plan := f.plans(jordan, sofa)[0]
	if s.Amount != plan.PayoffAmount+plan.Overdue || s.Amount <= 0 || s.Amount >= 150000 {
		t.Fatalf("sofa amount = %d, want the plan's %d", s.Amount, plan.PayoffAmount+plan.Overdue)
	}
}

// Money in transit (Review Focus 4): Jordan moves savings out to pay the
// Furnace off before the payment posts. The check shows a shortfall until
// the payoff item is marked handled.
func TestHandledPayoffLeavesCoverage(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	savings := f.manualOf(jordan, accounts.KindSavings, "Savings", 1000000, "2027-01-01")
	furnace := f.manualOf(jordan, accounts.KindPromotion, "Furnace promo", -661000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, furnace, with(sofaDetails(), func(d *accounts.Details) {
		d.PaymentCents, d.PromoEndOn, d.PayoffDays = ptr[money.Cents](10000), ptr(day("2027-01-30")), ptr(10)
	})))
	if c := f.coverage(jordan); len(c.Payoffs) != 1 || !c.Payoffs[0].Covered {
		t.Fatalf("before = %+v, want the furnace covered", c)
	}
	f.today("2027-01-21")
	f.check(f.svc.Confirm(f.ctx, jordan, savings, nil, day("2027-01-21"), 400000))
	c := f.coverage(jordan)
	if len(c.Payoffs) != 1 || c.Payoffs[0].Covered || c.ShortCount != 1 || c.TotalShort <= 0 {
		t.Fatalf("after moving the money = %+v, want the furnace short", c)
	}
	f.check(f.svc.MarkHandled(f.ctx, jordan, furnace, day("2027-01-20"), accounts.DueItem{Payoff: true}))
	if c := f.coverage(jordan); !c.Ran || len(c.Payoffs) != 0 || c.ShortCount != 0 || c.Savings != 400000 {
		t.Fatalf("once handled = %+v, want no payoffs", c)
	}
}

// Two viewers, two answers (Review Focus 5): Jordan shares savings with
// Casey; Casey's own promotion is in Casey's check and not in Jordan's.
func TestCoverageUsesWhatTheViewerSees(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	savings := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	f.check(f.svc.Share(f.ctx, jordan, savings, casey, accounts.RightsView))
	card := f.sampleCard(jordan)
	// Jordan's hidden card still counts for Jordan: it still has a cutoff.
	f.exec(`update accounts set hidden = true where id = $1`, card)
	desk := f.manualOf(casey, accounts.KindPromotion, "Desk promo", -50000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, casey, desk, with(sofaDetails(), func(d *accounts.Details) {
		d.PaymentCents, d.PromoEndOn, d.PayoffDays = ptr[money.Cents](1000), ptr(day("2028-03-11")), ptr(10)
	})))

	wantSample(t, f.coverage(jordan), true)
	c := f.coverage(casey)
	if !c.Ran || c.Savings != 1845012 || len(c.Payoffs) != 1 || c.Payoffs[0].AccountID != desk || !c.Payoffs[0].Covered {
		t.Fatalf("Casey's coverage = %+v, want only the desk, covered", c)
	}
}

// shortfalls returns the shortfall warnings under the person's Needs
// attention.
func (f *dueFixture) shortfalls(who money.PersonID) []accounts.Attention {
	f.t.Helper()
	var out []accounts.Attention
	for _, a := range f.attention(who) {
		if a.Kind == accounts.KindAttentionShortfall {
			out = append(out, a)
		}
	}
	return out
}

// addPromotion adds a promotion paid off 10 days before its end at $100.00
// a month to a card.
func (f *dueFixture) addPromotion(who money.PersonID, card int64, name, end string, balance money.Cents) {
	f.t.Helper()
	_, err := f.svc.AddPromotion(f.ctx, who, card, accounts.PromotionInput{Name: name, PurchaseOn: day("2026-06-15"),
		EndOn: day(end), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: balance, PurchaseCents: 1500000, PayoffDays: ptr(10)})
	f.check(err)
}

// payoffAmount returns the coverage check's amount of the named payoff.
func (f *dueFixture) payoffAmount(who money.PersonID, name string) money.Cents {
	f.t.Helper()
	for _, p := range f.coverage(who).Payoffs {
		if p.Name == name {
			return p.Amount
		}
	}
	f.t.Fatalf("no payoff %s", name)
	return 0
}

func TestShortfallWarning(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	card := f.sampleCard(jordan)
	// The savings are synced, with a rate warning, and hold the sample's
	// balance.
	sav, _ := f.rateAccount(jordan, "High-Yield Savings")
	f.balance(sav, "2027-01-04", 1845012)
	// The Couch promo warns from Feb 10.
	f.today("2027-02-10")

	var kinds []string
	for _, a := range f.attention(jordan) {
		kinds = append(kinds, a.Kind)
	}
	if got := strings.Join(kinds, ","); got != "promotion,shortfall,rate,predictions" {
		t.Fatalf("kinds = %s, want promotion,shortfall,rate,predictions", got)
	}
	s := f.shortfalls(jordan)[0]
	if s.AccountID == nil || *s.AccountID != card || s.AccountName != "Store card" || s.PromotionID == nil ||
		s.Message != "Furnace promo" || s.Amount != 119988 || s.PayoffOn == nil || !s.PayoffOn.Equal(day("2028-01-20")) ||
		!s.At.Equal(day("2028-01-20")) || s.TotalShort != 119988 || s.ShortCount != 1 || !s.Predicted || !s.TotalShortPredicted {
		t.Fatalf("shortfall = %+v", s)
	}

	// The Desk promo, paid off Mar 1, 2028, is short by all of its $500.00.
	f.addPromotion(jordan, card, "Desk promo", "2028-03-11", 50000+12*10000)
	if a := f.payoffAmount(jordan, "Desk promo"); a != 50000 {
		t.Fatalf("desk payoff = %d, want 50000", a)
	}
	got := f.shortfalls(jordan)
	if len(got) != 1 || got[0].Message != "Furnace promo" || got[0].Amount != 119988 || got[0].TotalShort != 169988 || got[0].ShortCount != 2 {
		t.Fatalf("with the desk = %+v, want one item, 169988 short in 2", got)
	}

	// Savings that cover every payoff leave no warning.
	f.balance(sav, "2027-02-10", 1845012+169988)
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("covered = %+v, want none", got)
	}
}

func TestShortfallDismiss(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	card := f.sampleCard(jordan)
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	savings := func(c money.Cents) { f.check(f.svc.Confirm(f.ctx, jordan, sav, nil, day("2027-01-05"), c)) }
	shown := func(want bool) {
		t.Helper()
		if got := len(f.shortfalls(jordan)) == 1; got != want {
			t.Fatalf("shortfall shown = %v, want %v", got, want)
		}
	}

	shown(true)
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	shown(false)
	// A smaller shortfall stays hidden.
	savings(1865000)
	shown(false)
	// A cent more than the dismissed total shows it again.
	savings(1845011)
	shown(true)
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	shown(false)

	// The same total, now short on the Desk promo instead: shown again.
	f.addPromotion(jordan, card, "Desk promo", "2028-03-11", 119988+14*10000)
	if a := f.payoffAmount(jordan, "Desk promo"); a != 119988 {
		t.Fatalf("desk payoff = %d, want 119988", a)
	}
	savings(1965000)
	got := f.shortfalls(jordan)
	if len(got) != 1 || got[0].Message != "Desk promo" || got[0].TotalShort != 119988 {
		t.Fatalf("desk short = %+v, want the desk, 119988 short", got)
	}

	// Without a shortfall there is nothing to dismiss.
	savings(3000000)
	var conflict *accounts.ConflictError
	if err := f.svc.DismissShortfallWarning(f.ctx, jordan); !errors.As(err, &conflict) || conflict.Reason != "Savings cover every payoff." {
		t.Fatalf("dismiss without a shortfall: %v", err)
	}
}

// Once savings cover every payoff, a read clears the dismissal, so a later
// shortfall shows again, even a smaller one on the same payoff. The coverage
// list's read clears it too; a read while short does not.
func TestShortfallDismissClearsOnceCovered(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.sampleCard(jordan)
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	savings := func(c money.Cents) { f.check(f.svc.Confirm(f.ctx, jordan, sav, nil, day("2027-01-05"), c)) }

	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("dismissed = %+v, want none", got)
	}
	savings(1965000)
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("covered = %+v, want none", got)
	}
	// $500.00 short on the Furnace promo, less than the dismissed $1,199.88.
	savings(1965000 - 50000)
	if got := f.shortfalls(jordan); len(got) != 1 || got[0].Message != "Furnace promo" || got[0].TotalShort != 50000 {
		t.Fatalf("short again after a covered read = %+v, want the furnace 50000 short", got)
	}

	// The same through the coverage list.
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	savings(1965000)
	if c, err := f.svc.SavingsCoverage(f.ctx, jordan); err != nil || c.ShortCount != 0 {
		t.Fatalf("coverage = %+v, %v, want nothing short", c, err)
	}
	savings(1965000 - 40000)
	if got := f.shortfalls(jordan); len(got) != 1 || got[0].TotalShort != 40000 {
		t.Fatalf("short again after a covered coverage read = %+v, want 40000 short", got)
	}

	// A read while short keeps the dismissal.
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	savings(1965000 - 30000)
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("smaller while still short = %+v, want none", got)
	}
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("read again while short = %+v, want none", got)
	}
}

// Two viewers, two answers (Review Focus 5): Riley, view only, dismisses the
// shortfall for Riley alone.
func TestShortfallDismissIsPersonal(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan, riley := f.person("Jordan"), f.person("Riley")
	card := f.sampleCard(jordan)
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	f.check(f.svc.Share(f.ctx, jordan, card, riley, accounts.RightsView))
	f.check(f.svc.Share(f.ctx, jordan, sav, riley, accounts.RightsView))
	// Riley's warning opens the savings account shared with Riley, which
	// shows the coverage list.
	if got := f.shortfalls(riley); len(got) != 1 || got[0].SavingsAccountID == nil || *got[0].SavingsAccountID != sav {
		t.Fatalf("Riley's shortfalls = %+v, want one opening savings %d", got, sav)
	}
	f.check(f.svc.DismissShortfallWarning(f.ctx, riley))
	if got := f.shortfalls(riley); len(got) != 0 {
		t.Fatalf("Riley after dismissing = %+v, want none", got)
	}
	if got := f.shortfalls(jordan); len(got) != 1 || got[0].TotalShort != 119988 {
		t.Fatalf("Jordan after Riley dismissed = %+v, want the shortfall", got)
	}
}

func TestNoShortfallWithoutSavings(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.sampleCard(jordan)
	f.today("2027-02-10")
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("shortfalls = %+v, want none", got)
	}
	w := f.warnings(jordan)
	if len(w) != 1 || w[0].Message != "Couch promo" || w[0].Amount != 384000 || w[0].SavingsChecked || w[0].SavingsShort != 0 {
		t.Fatalf("warnings = %+v, want the couch, not checked", w)
	}
	var conflict *accounts.ConflictError
	if err := f.svc.DismissShortfallWarning(f.ctx, jordan); !errors.As(err, &conflict) {
		t.Fatalf("dismiss without savings: %v", err)
	}
}

func TestPayoffWarningSaysWhetherSavingsCover(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.sampleCard(jordan)
	f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	f.today("2027-02-10")
	if w := f.warnings(jordan); len(w) != 1 || w[0].Message != "Couch promo" || !w[0].SavingsChecked || w[0].SavingsShort != 0 {
		t.Fatalf("couch warning = %+v, want savings cover it", w)
	}

	// The Furnace promo alone, 30 days before its payoff, with savings
	// $1,199.88 short of it.
	f = newDueFixture(t, "2027-12-21")
	jordan = f.person("Jordan")
	card := f.card(jordan, "Store card", 10)
	f.addPromotion(jordan, card, "Furnace promo", "2028-01-30", 661000+10000)
	f.manualOf(jordan, accounts.KindSavings, "Savings", 661000-119988, "2027-12-01")
	if w := f.warnings(jordan); len(w) != 1 || w[0].Message != "Furnace promo" || w[0].Amount != 661000 ||
		!w[0].SavingsChecked || w[0].SavingsShort != 119988 {
		t.Fatalf("furnace warning = %+v, want savings 119988 short", w)
	}
}

// The 30-day warning of a payoff the check does not count has no savings note:
// an amount not known, and a promotion not in US dollars.
func TestPayoffWarningWithoutSavingsNote(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	f.manualOf(jordan, accounts.KindSavings, "Savings", 1000000, "2027-06-01")
	sofa := f.sofa(jordan, func(d *accounts.Details) { d.PurchaseCents = nil })
	f.exec(`delete from confirmed_balances where account_id = $1`, sofa)
	f.today("2027-10-02")
	w := f.warnings(jordan)
	if len(w) != 1 || !w[0].AmountUnknown || w[0].SavingsChecked || w[0].SavingsShort != 0 {
		t.Fatalf("unknown amount = %+v, want one warning, not checked", w)
	}

	f = newDueFixture(t, "2027-01-05")
	jordan = f.person("Jordan")
	f.manualOf(jordan, accounts.KindSavings, "Savings", 1000000, "2027-01-01")
	euroCard := f.card(jordan, "Euro card", 10)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euroCard)
	f.addPromotion(jordan, euroCard, "Bike promo", "2027-03-01", 300000)
	f.today("2027-02-10")
	w = f.warnings(jordan)
	if len(w) != 1 || w[0].Message != "Bike promo" || w[0].AmountUnknown || w[0].SavingsChecked || w[0].SavingsShort != 0 {
		t.Fatalf("euro promotion = %+v, want one warning, not checked", w)
	}
}

// A failed dismissal cleanup is logged; the read still answers.
func TestFailedDismissalCleanupKeepsTheWarnings(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.sampleCard(jordan)
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	f.check(f.svc.Confirm(f.ctx, jordan, sav, nil, day("2027-01-05"), 1965000))
	f.exec(`create function refuse_delete() returns trigger language plpgsql as $$ begin raise exception 'refused'; end $$`)
	f.exec(`create trigger refuse before delete on shortfall_dismissals for each row execute function refuse_delete()`)
	f.today("2027-02-10")

	w := f.warnings(jordan)
	if len(w) != 1 || w[0].Message != "Couch promo" {
		t.Fatalf("warnings = %+v, want the couch", w)
	}
	if c, err := f.svc.SavingsCoverage(f.ctx, jordan); err != nil || !c.Ran || c.ShortCount != 0 {
		t.Fatalf("coverage = %+v, %v, want covered", c, err)
	}
}
