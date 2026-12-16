package accounts_test

import (
	"errors"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

func (f *dueFixture) plans(who money.PersonID, acct int64) []accounts.PromoPlan {
	f.t.Helper()
	p, err := f.svc.PromotionPlans(f.ctx, who, acct)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// sofaDetails are the details of a $3,000.00 sofa bought on 2025-01-15 at 0%
// until 2028-01-15, $50.00 due on the 15th, 26.99% after, paid off 75 days
// before the end.
func sofaDetails() accounts.Details {
	return accounts.Details{DueDay: 15, RateBP: 0, PaymentCents: ptr[money.Cents](5000),
		PromoEndOn: ptr(day("2028-01-15")), PostPromoRateBP: ptr[money.RateBP](2699),
		PurchaseOn: ptr(day("2025-01-15")), PurchaseCents: ptr[money.Cents](300000), PayoffDays: ptr(75)}
}

func TestPromotionPlan(t *testing.T) {
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	sofa := f.manualOf(jordan, accounts.KindPromotion, "Sofa", -150000, "2027-06-15")
	f.check(f.svc.SetDetails(f.ctx, jordan, sofa, sofaDetails()))

	got := f.plans(jordan, sofa)
	if len(got) != 1 {
		t.Fatalf("plans = %+v, want one", got)
	}
	p := got[0]
	if p.AccountID != sofa || p.PromotionID != nil || p.Name != "Sofa" ||
		!p.PurchaseOn.Equal(day("2025-01-15")) || !p.EndOn.Equal(day("2028-01-15")) {
		t.Fatalf("plan = %+v", p)
	}
	if p.PayoffOn == nil || !p.PayoffOn.Equal(day("2027-11-01")) || p.PayoffDays == nil || *p.PayoffDays != 75 {
		t.Fatalf("payoff date = %v, days = %v, want 2027-11-01 and 75", p.PayoffOn, p.PayoffDays)
	}
	// $1,500.00 less $50.00 on Jul 15, Aug 15, Sep 15 and Oct 15.
	if p.Remaining != 150000 || p.PayoffAmount != 130000 || !p.Predicted || !p.NeedsPayoff || p.Ended {
		t.Fatalf("plan amounts = %+v, want 150000 left and 130000 to pay off", p)
	}
	if p.BackInterest == nil || *p.BackInterest != 242910 || p.FromLender {
		t.Fatalf("back-interest = %v, from lender %v, want 242910 estimated", p.BackInterest, p.FromLender)
	}
	if !p.WarnFrom.Equal(day("2027-10-02")) {
		t.Fatalf("warn from = %v, want 2027-10-02", p.WarnFrom)
	}

	d := sofaDetails()
	d.LenderBackInterestCents = ptr[money.Cents](250000)
	f.check(f.svc.SetDetails(f.ctx, jordan, sofa, d))
	p = f.plans(jordan, sofa)[0]
	if p.BackInterest == nil || *p.BackInterest != 250000 || !p.FromLender {
		t.Fatalf("lender's figure: back-interest = %v, from lender %v", p.BackInterest, p.FromLender)
	}
	got2, err := f.svc.Details(f.ctx, jordan, sofa)
	f.check(err)
	if got2.PurchaseOn == nil || !got2.PurchaseOn.Equal(day("2025-01-15")) || got2.PurchaseCents == nil || *got2.PurchaseCents != 300000 ||
		got2.PayoffDays == nil || *got2.PayoffDays != 75 || got2.LenderBackInterestCents == nil || *got2.LenderBackInterestCents != 250000 {
		t.Fatalf("details = %+v", got2)
	}
}

func TestPromotionDetailsRules(t *testing.T) {
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	sofa := f.manualOf(jordan, accounts.KindPromotion, "Sofa", -150000, "2027-06-15")
	for _, c := range []struct {
		field  string
		change func(*accounts.Details)
	}{
		{"payoffDays", func(d *accounts.Details) { d.PurchaseOn, d.PayoffDays = ptr(day("2025-06-01")), ptr(1000) }}, // before the purchase
		{"payoffDays", func(d *accounts.Details) { d.PayoffDays = ptr(0) }},
		{"payoffDays", func(d *accounts.Details) { d.PayoffDays = ptr(1096) }},
		{"purchaseCents", func(d *accounts.Details) { d.PurchaseCents = ptr[money.Cents](0) }},
		{"lenderBackInterestCents", func(d *accounts.Details) { d.LenderBackInterestCents = ptr[money.Cents](0) }},
		{"promoEndOn", func(d *accounts.Details) { d.PurchaseOn = ptr(day("2028-01-15")) }},
	} {
		if err := f.svc.SetDetails(f.ctx, jordan, sofa, with(sofaDetails(), c.change)); validationField(err) != c.field {
			t.Fatalf("want a %s error, got %v", c.field, err)
		}
	}
	loan := f.manualOf(jordan, accounts.KindLoan, "Car", -100000, "2027-06-15")
	in := accounts.Details{DueDay: 10, RateBP: 600, PaymentCents: ptr[money.Cents](10000), TermMonths: ptr(60), PayoffDays: ptr(10)}
	if err := f.svc.SetDetails(f.ctx, jordan, loan, in); validationField(err) != "payoffDays" {
		t.Fatalf("a loan with payoff days: %v", err)
	}
}

func TestPromotionWithoutBalanceStartsFromPurchase(t *testing.T) {
	f := newDueFixture(t, "2027-01-20")
	jordan := f.person("Jordan")
	desk := f.manualOf(jordan, accounts.KindPromotion, "Desk", -100000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, desk, accounts.Details{DueDay: 15, PaymentCents: ptr[money.Cents](10000),
		PromoEndOn: ptr(day("2027-12-01")), PostPromoRateBP: ptr[money.RateBP](2499),
		PurchaseOn: ptr(day("2026-12-01")), PurchaseCents: ptr[money.Cents](100000)}))
	f.exec(`delete from confirmed_balances where account_id = $1`, desk)
	f.payment(desk, jordan, "2026-11-30", -5000) // before the purchase: not counted
	f.payment(desk, jordan, "2027-01-10", -20000)

	p := f.plans(jordan, desk)
	if len(p) != 1 || p[0].Remaining != 80000 || !p[0].Predicted {
		t.Fatalf("plans = %+v, want 80000 left, predicted", p)
	}
	if p[0].PayoffOn != nil || p[0].NeedsPayoff || !p[0].WarnFrom.Equal(day("2027-11-01")) {
		t.Fatalf("without payoff days = %+v, want no payoff and a warning from 30 days before the end", p[0])
	}
}

func TestUpdatePromotion(t *testing.T) {
	f := newDueFixture(t, "2026-12-08")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	card := f.card(jordan, "Card", 10)
	promo, err := f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "Sofa", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-06-15"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 120000})
	f.check(err)
	if promo.PurchaseCents != 120000 || promo.PayoffDays != nil || promo.LenderBackInterestCents != nil {
		t.Fatalf("added = %+v", promo)
	}
	f.check(f.svc.Share(f.ctx, jordan, card, casey, accounts.RightsEdit))
	f.check(f.svc.Share(f.ctx, jordan, card, riley, accounts.RightsView))

	f.check(f.svc.UpdatePromotion(f.ctx, casey, card, promo.ID, accounts.PromotionUpdate{
		PayoffDays: ptr(30), LenderBackInterestCents: ptr[money.Cents](21000)}))
	ps, err := f.svc.Promotions(f.ctx, jordan, card)
	f.check(err)
	if len(ps) != 1 || ps[0].PayoffDays == nil || *ps[0].PayoffDays != 30 || ps[0].LenderBackInterestCents == nil ||
		*ps[0].LenderBackInterestCents != 21000 || ps[0].PurchaseCents != 120000 {
		t.Fatalf("promotions = %+v", ps)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2
		and before->'payoffDays' is null and (after->>'payoffDays')::int = 30 and (after->>'lenderBackInterestCents')::int = 21000
		and actor_id = $3`, card, accounts.ActionPromotionChanged, int64(casey)); n != 1 {
		t.Fatalf("history rows = %d, want one promotion.changed by Casey", n)
	}
	// The same values write nothing.
	f.check(f.svc.UpdatePromotion(f.ctx, casey, card, promo.ID, accounts.PromotionUpdate{PayoffDays: ptr(30)}))
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2`, card, accounts.ActionPromotionChanged); n != 1 {
		t.Fatalf("history rows after no change = %d, want 1", n)
	}
	f.check(f.svc.UpdatePromotion(f.ctx, jordan, card, promo.ID, accounts.PromotionUpdate{ClearPayoffDays: true, ClearLender: true,
		PurchaseCents: ptr[money.Cents](110000)}))
	ps, err = f.svc.Promotions(f.ctx, jordan, card)
	f.check(err)
	if ps[0].PayoffDays != nil || ps[0].LenderBackInterestCents != nil || ps[0].PurchaseCents != 110000 {
		t.Fatalf("cleared = %+v", ps[0])
	}

	if err := f.svc.UpdatePromotion(f.ctx, riley, card, promo.ID, accounts.PromotionUpdate{PayoffDays: ptr(10)}); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights: %v", err)
	}
	// 400 days before 2027-06-15 is before the 2026-06-15 purchase.
	if err := f.svc.UpdatePromotion(f.ctx, casey, card, promo.ID, accounts.PromotionUpdate{PayoffDays: ptr(400)}); validationField(err) != "payoffDays" {
		t.Fatalf("payoff before the purchase: %v", err)
	}
	if err := f.svc.UpdatePromotion(f.ctx, casey, card, promo.ID, accounts.PromotionUpdate{PurchaseCents: ptr[money.Cents](0)}); validationField(err) != "purchaseCents" {
		t.Fatalf("zero purchase: %v", err)
	}
	other := f.card(jordan, "Other", 10)
	if err := f.svc.UpdatePromotion(f.ctx, jordan, other, promo.ID, accounts.PromotionUpdate{PayoffDays: ptr(10)}); !isNotFound(err) {
		t.Fatalf("promotion of another card: %v", err)
	}
}

func TestAddPromotionNeedsPurchase(t *testing.T) {
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	card := f.card(jordan, "Card", 10)
	in := accounts.PromotionInput{Name: "Sofa", PurchaseOn: day("2026-06-15"), EndOn: day("2027-06-15"),
		PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 100000}
	if _, err := f.svc.AddPromotion(f.ctx, jordan, card, in); validationField(err) != "purchaseCents" {
		t.Fatalf("no purchase amount: %v", err)
	}
	in.PurchaseCents, in.PayoffDays = 120000, ptr(400)
	if _, err := f.svc.AddPromotion(f.ctx, jordan, card, in); validationField(err) != "payoffDays" {
		t.Fatalf("payoff before the purchase: %v", err)
	}
	in.PayoffDays, in.LenderBackInterestCents = ptr(30), ptr[money.Cents](21000)
	p, err := f.svc.AddPromotion(f.ctx, jordan, card, in)
	f.check(err)
	if p.PayoffDays == nil || *p.PayoffDays != 30 || p.LenderBackInterestCents == nil || *p.LenderBackInterestCents != 21000 {
		t.Fatalf("added = %+v", p)
	}
	plans := f.plans(jordan, card)
	if len(plans) != 1 || plans[0].PromotionID == nil || *plans[0].PromotionID != p.ID || plans[0].PayoffOn == nil ||
		!plans[0].PayoffOn.Equal(day("2027-05-16")) || !plans[0].FromLender {
		t.Fatalf("card plans = %+v", plans)
	}
}
