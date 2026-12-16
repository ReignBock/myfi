package accounts_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// mockupPayoffs are the approved mockup's three payoffs, in order.
func mockupPayoffs() []accounts.CoveragePayoff {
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

// wantMockup checks a coverage against the approved mockup. predicted is
// every result's flag: a card promotion's payoff amount takes off the
// payments due before it, so it is predicted.
func wantMockup(t *testing.T, c accounts.Coverage, predicted bool) {
	t.Helper()
	want := []string{
		"Couch promo covered=true left=1461012 short=0 predicted=%[1]v",
		"Appliance promo covered=true left=541012 short=0 predicted=%[1]v",
		"Furnace promo covered=false left=0 short=119988 predicted=%[1]v",
	}
	if !c.Ran || c.Savings != 1845012 || c.SavingsPredicted || len(c.Payoffs) != len(want) {
		t.Fatalf("coverage = %+v, want the mockup's three payoffs", c)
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
	wantMockup(t, accounts.CoverageOf(1845012, false, mockupPayoffs()), false)

	// A payoff after a short one is short by its own full amount.
	desk := append(mockupPayoffs(), accounts.CoveragePayoff{Key: "a9", Name: "Desk promo", On: day("2028-03-01"), Amount: 50000})
	c := accounts.CoverageOf(1845012, false, desk)
	if d := c.Payoffs[3]; d.Covered || d.Short != 50000 || d.Left != 0 {
		t.Fatalf("desk = %+v, want 50000 short", d)
	}
	if c.Total != 2015000 || c.TotalShort != 169988 || c.ShortCount != 2 {
		t.Fatalf("total %d, short %d in %d, want 2015000 and 169988 in 2", c.Total, c.TotalShort, c.ShortCount)
	}

	// A predicted amount makes its own result and every later one predicted.
	predicted := mockupPayoffs()
	predicted[1].Predicted = true
	c = accounts.CoverageOf(1845012, false, predicted)
	if c.Payoffs[0].ResultPredicted || !c.Payoffs[1].ResultPredicted || !c.Payoffs[2].ResultPredicted {
		t.Fatalf("predicted = %v %v %v, want false true true",
			c.Payoffs[0].ResultPredicted, c.Payoffs[1].ResultPredicted, c.Payoffs[2].ResultPredicted)
	}

	// Predicted savings make every result predicted.
	c = accounts.CoverageOf(1845012, true, mockupPayoffs())
	if !c.SavingsPredicted || !c.Payoffs[0].ResultPredicted || !c.Payoffs[2].ResultPredicted {
		t.Fatalf("predicted savings = %+v, want every result predicted", c)
	}

	// An amount not known is listed, takes nothing, and is neither.
	unknown := mockupPayoffs()
	unknown = append(unknown[:2:2], accounts.CoveragePayoff{Key: "a7", Name: "Bike promo", On: day("2027-10-01"), AmountUnknown: true}, unknown[2])
	c = accounts.CoverageOf(1845012, false, unknown)
	if b := c.Payoffs[2]; b.Covered || b.Short != 0 || b.Left != 0 || b.ResultPredicted {
		t.Fatalf("unknown = %+v, want neither covered nor short", b)
	}
	if f := c.Payoffs[3]; f.Short != 119988 || f.ResultPredicted {
		t.Fatalf("furnace after the unknown amount = %+v, want 119988 short", f)
	}
	if c.Total != 1965000 || c.TotalShort != 119988 || c.ShortCount != 1 {
		t.Fatalf("with an unknown amount: total %d, short %d in %d", c.Total, c.TotalShort, c.ShortCount)
	}

	// Savings below 0 start at 0.
	c = accounts.CoverageOf(-5000, false, mockupPayoffs()[:1])
	if p := c.Payoffs[0]; c.Savings != -5000 || p.Covered || p.Short != 384000 {
		t.Fatalf("negative savings = %+v, want the couch 384000 short", c)
	}
}

func TestCoverageOrder(t *testing.T) {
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

// mockupCard makes Jordan's card, due on the 10th, with the mockup's three
// promotions, each paid off 10 days before its end at $100.00 a month. On
// 2027-01-05 each balance is its payoff amount plus the payments due before
// its payoff date: 3, 7 and 13 of them.
func (f *dueFixture) mockupCard(who money.PersonID) int64 {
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
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	card := f.mockupCard(jordan)
	if c := f.coverage(jordan); c.Ran || len(c.Payoffs) != 0 {
		t.Fatalf("without savings = %+v, want not run", c)
	}

	f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	hidden := f.manualOf(jordan, accounts.KindSavings, "Hidden savings", 500000, "2027-01-01")
	f.exec(`update accounts set hidden = true where id = $1`, hidden)
	euro := f.manualOf(jordan, accounts.KindSavings, "Euro savings", 500000, "2027-01-01")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euro)

	c := f.coverage(jordan)
	wantMockup(t, c, true)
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

func TestCoverageLeavesOut(t *testing.T) {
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
	if s.Amount != plan.PayoffAmount || s.Amount <= 0 || s.Amount >= 150000 {
		t.Fatalf("sofa amount = %d, want the plan's %d", s.Amount, plan.PayoffAmount)
	}
}

// Money in transit (Review Focus 4): Jordan moves savings out to pay the
// Furnace off before the payment posts. The check shows a shortfall until
// the payoff item is marked handled.
func TestHandledPayoffLeavesCoverage(t *testing.T) {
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
	f := newDueFixture(t, "2027-01-05")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	savings := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	f.check(f.svc.Share(f.ctx, jordan, savings, casey, accounts.RightsView))
	card := f.mockupCard(jordan)
	// Jordan's hidden card still counts for Jordan: it still has a cutoff.
	f.exec(`update accounts set hidden = true where id = $1`, card)
	desk := f.manualOf(casey, accounts.KindPromotion, "Desk promo", -50000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, casey, desk, with(sofaDetails(), func(d *accounts.Details) {
		d.PaymentCents, d.PromoEndOn, d.PayoffDays = ptr[money.Cents](1000), ptr(day("2028-03-11")), ptr(10)
	})))

	wantMockup(t, f.coverage(jordan), true)
	c := f.coverage(casey)
	if !c.Ran || c.Savings != 1845012 || len(c.Payoffs) != 1 || c.Payoffs[0].AccountID != desk || !c.Payoffs[0].Covered {
		t.Fatalf("Casey's coverage = %+v, want only the desk, covered", c)
	}
}
