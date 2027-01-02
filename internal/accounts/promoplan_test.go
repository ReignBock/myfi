package accounts_test

import (
	"errors"
	"strings"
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
	t.Parallel()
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
	// $1,500.00 less $50.00 on Jun 15, which is overdue, Jul 15, Aug 15, Sep 15 and Oct 15.
	if p.Remaining != 150000 || p.PayoffAmount != 125000 || p.RemainingPredicted || !p.PayoffPredicted || !p.NeedsPayoff || p.Ended {
		t.Fatalf("plan amounts = %+v, want 150000 left and 125000 to pay off", p)
	}
	if p.BackInterest == nil || *p.BackInterest != 242910 {
		t.Fatalf("back-interest = %v, want 242910 estimated", p.BackInterest)
	}
	if !p.WarnFrom.Equal(day("2027-10-02")) {
		t.Fatalf("warn from = %v, want 2027-10-02", p.WarnFrom)
	}

	got2, err := f.svc.Details(f.ctx, jordan, sofa)
	f.check(err)
	if got2.PurchaseOn == nil || !got2.PurchaseOn.Equal(day("2025-01-15")) || got2.PurchaseCents == nil || *got2.PurchaseCents != 300000 ||
		got2.PayoffDays == nil || *got2.PayoffDays != 75 {
		t.Fatalf("details = %+v", got2)
	}
}

func TestPromotionDetailsRules(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	sofa := f.manualOf(jordan, accounts.KindPromotion, "Sofa", -150000, "2027-06-15")
	for _, c := range []struct {
		field  string
		change func(*accounts.Details)
	}{
		// Before the purchase.
		{"payoffDays", func(d *accounts.Details) {
			d.PurchaseOn, d.PayoffDays = ptr(day("2025-06-01")), ptr(1000)
		}},
		{"payoffDays", func(d *accounts.Details) { d.PayoffDays = ptr(0) }},
		{"payoffDays", func(d *accounts.Details) { d.PayoffDays = ptr(1096) }},
		{"purchaseCents", func(d *accounts.Details) { d.PurchaseCents = ptr[money.Cents](0) }},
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
	t.Parallel()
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
	if len(p) != 1 || p[0].Remaining != 80000 || !p[0].RemainingPredicted || !p[0].PayoffPredicted {
		t.Fatalf("plans = %+v, want 80000 left, predicted", p)
	}
	if p[0].PayoffOn != nil || p[0].NeedsPayoff || !p[0].WarnFrom.Equal(day("2027-11-01")) {
		t.Fatalf("without payoff days = %+v, want no payoff and a warning from 30 days before the end", p[0])
	}
}

func TestUpdatePromotion(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	card := f.card(jordan, "Card", 10)
	promo, err := f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "Sofa", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-06-15"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 120000})
	f.check(err)
	if promo.PurchaseCents != 120000 || promo.PayoffDays != nil {
		t.Fatalf("added = %+v", promo)
	}
	f.check(f.svc.Share(f.ctx, jordan, card, casey, accounts.RightsEdit))
	f.check(f.svc.Share(f.ctx, jordan, card, riley, accounts.RightsView))

	f.check(f.svc.UpdatePromotion(f.ctx, casey, card, promo.ID, accounts.PromotionUpdate{
		PayoffDays: ptr(30)}))
	ps, err := f.svc.Promotions(f.ctx, jordan, card)
	f.check(err)
	if len(ps) != 1 || ps[0].PayoffDays == nil || *ps[0].PayoffDays != 30 || ps[0].PurchaseCents != 120000 {
		t.Fatalf("promotions = %+v", ps)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2
		and before->'payoffDays' is null and (after->>'payoffDays')::int = 30
		and actor_id = $3`, card, accounts.ActionPromotionChanged, int64(casey)); n != 1 {
		t.Fatalf("history rows = %d, want one promotion.changed by Casey", n)
	}
	// The same values write nothing.
	f.check(f.svc.UpdatePromotion(f.ctx, casey, card, promo.ID, accounts.PromotionUpdate{PayoffDays: ptr(30)}))
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2`, card, accounts.ActionPromotionChanged); n != 1 {
		t.Fatalf("history rows after no change = %d, want 1", n)
	}
	f.check(f.svc.UpdatePromotion(f.ctx, jordan, card, promo.ID, accounts.PromotionUpdate{ClearPayoffDays: true,
		PurchaseCents: ptr[money.Cents](110000)}))
	ps, err = f.svc.Promotions(f.ctx, jordan, card)
	f.check(err)
	if ps[0].PayoffDays != nil || ps[0].PurchaseCents != 110000 {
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
	t.Parallel()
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
	in.PayoffDays = ptr(30)
	p, err := f.svc.AddPromotion(f.ctx, jordan, card, in)
	f.check(err)
	if p.PayoffDays == nil || *p.PayoffDays != 30 {
		t.Fatalf("added = %+v", p)
	}
	plans := f.plans(jordan, card)
	if len(plans) != 1 || plans[0].PromotionID == nil || *plans[0].PromotionID != p.ID || plans[0].PayoffOn == nil ||
		!plans[0].PayoffOn.Equal(day("2027-05-16")) || plans[0].BackInterest == nil {
		t.Fatalf("card plans = %+v", plans)
	}
}

func (f *dueFixture) attention(who money.PersonID) []accounts.Attention {
	f.t.Helper()
	a, err := f.svc.NeedsAttention(f.ctx, who)
	if err != nil {
		f.t.Fatal(err)
	}
	return a.Items
}

// warnings returns the promotion warnings under the person's Needs attention.
func (f *dueFixture) warnings(who money.PersonID) []accounts.Attention {
	f.t.Helper()
	var out []accounts.Attention
	for _, a := range f.attention(who) {
		if a.Kind == accounts.KindAttentionPromotion {
			out = append(out, a)
		}
	}
	return out
}

// sofa makes Jordan's sofa promotion account: $1,500.00 owed on 2027-06-15,
// with the sofa details changed by change.
func (f *dueFixture) sofa(who money.PersonID, change func(*accounts.Details)) int64 {
	f.t.Helper()
	sofa := f.manualOf(who, accounts.KindPromotion, "Sofa", -150000, "2027-06-15")
	f.check(f.svc.SetDetails(f.ctx, who, sofa, with(sofaDetails(), change)))
	return sofa
}

func TestWarningStartsThirtyDaysBefore(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	sofa := f.sofa(jordan, func(*accounts.Details) {})
	for _, on := range []string{"2027-07-10", "2027-08-10", "2027-09-10"} {
		f.payment(sofa, jordan, on, -5000)
	}
	conn := f.scalar(`insert into simplefin_connections (person_id, access_url_enc, sync_minute) values ($1, '\x00', 5) returning id`, int64(jordan))
	f.exec(`insert into connection_errors (connection_id, code, message, at) values ($1, 'bridge', 'The bank did not answer.', '2027-09-30T00:00:00Z')`, conn)

	f.today("2027-10-01")
	if w := f.warnings(jordan); len(w) != 0 {
		t.Fatalf("warnings on Oct 1 = %+v, want none", w)
	}
	f.today("2027-10-02")
	all := f.attention(jordan)
	if len(all) < 2 || all[0].Kind != accounts.KindAttentionPromotion || all[1].Kind != "error" {
		t.Fatalf("needs attention = %+v, want the warning before the error", all)
	}
	w := all[0]
	if w.AccountID == nil || *w.AccountID != sofa || w.PromotionID != nil || w.AccountName != "Sofa" || w.Message != "Sofa" ||
		w.Amount != 130000 || w.Overdue != 5000 || w.AmountUnknown || w.PayoffOn == nil || !w.PayoffOn.Equal(day("2027-11-01")) ||
		w.EndOn == nil || !w.EndOn.Equal(day("2028-01-15")) || w.BackInterest == nil || *w.BackInterest != 242910 ||
		w.Ended || !w.Predicted || !w.At.Equal(day("2027-10-02")) {
		t.Fatalf("warning = %+v", w)
	}
}

// TestWarningSkipsAnAccountThatFails: one account whose plan cannot be
// worked out (here a stored purchase date after the end date, which back-
// interest refuses) is left out of Needs attention; the other warnings stay.
func TestWarningSkipsAnAccountThatFails(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	broken := f.sofa(jordan, func(*accounts.Details) {})
	f.exec(`update accounts set name = 'Chair' where id = $1`, broken)
	f.exec(`update account_details set purchase_on = '2029-01-01' where account_id = $1`, broken)
	sofa := f.sofa(jordan, func(*accounts.Details) {})

	f.today("2027-11-02")
	w := f.warnings(jordan)
	if len(w) != 1 || w[0].AccountID == nil || *w[0].AccountID != sofa {
		t.Fatalf("warnings = %+v, want only the sofa's", w)
	}
}

func TestWarningWithoutPayoffDaysUsesEndDate(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	sofa := f.sofa(jordan, func(d *accounts.Details) { d.PayoffDays = nil })

	f.today("2027-12-15")
	if w := f.warnings(jordan); len(w) != 0 {
		t.Fatalf("warnings on Dec 15 = %+v, want none", w)
	}
	f.today("2027-12-16")
	w := f.warnings(jordan)
	p := f.plans(jordan, sofa)[0]
	if len(w) != 1 || w[0].PayoffOn != nil || w[0].Amount != p.Remaining || p.Remaining == 0 ||
		!w[0].At.Equal(day("2027-12-16")) {
		t.Fatalf("warnings = %+v, plan %+v, want one for the remaining balance", w, p)
	}
}

func TestWarningWithoutPayoffDaysIgnoresPredictedPayments(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-11-20")
	jordan := f.person("Jordan")
	// $600.00 owed, $300.00 due Dec 15 and Jan 15, ending Jan 20 with no
	// payoff days: Dec 15 is paid, and Jan 15 would clear it before the end.
	tv := f.manualOf(jordan, accounts.KindPromotion, "TV", -60000, "2027-11-20")
	f.check(f.svc.SetDetails(f.ctx, jordan, tv, with(sofaDetails(), func(d *accounts.Details) {
		d.PaymentCents, d.PayoffDays, d.PromoEndOn = ptr[money.Cents](30000), nil, ptr(day("2028-01-20"))
	})))
	f.payment(tv, jordan, "2027-12-10", -30000)
	f.today("2027-12-21")
	p := f.plans(jordan, tv)[0]
	w := f.warnings(jordan)
	if p.PayoffAmount != 0 || p.Remaining != 30000 || len(w) != 1 || w[0].Amount != 30000 {
		t.Fatalf("plan = %+v, warnings = %+v, want a warning for the 30000 still owed", p, w)
	}
}

func TestNoWarningWhenPaymentsClearIt(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-09-20")
	jordan := f.person("Jordan")
	// $900.00 left, $300.00 due Oct 15, Nov 15 and Dec 15, paid off Dec 16.
	tv := f.manualOf(jordan, accounts.KindPromotion, "TV", -90000, "2027-09-20")
	f.check(f.svc.SetDetails(f.ctx, jordan, tv, with(sofaDetails(), func(d *accounts.Details) {
		d.PaymentCents, d.PayoffDays = ptr[money.Cents](30000), ptr(30)
	})))
	f.payment(tv, jordan, "2027-10-14", -30000)
	f.payment(tv, jordan, "2027-11-14", -30000)
	for _, today := range []string{"2027-11-16", "2027-12-01"} {
		f.today(today)
		if w := f.warnings(jordan); len(w) != 0 {
			t.Fatalf("warnings on %s = %+v, want none", today, w)
		}
	}
	f.payment(tv, jordan, "2027-12-14", -30000)
	f.today("2027-12-15")
	if w := f.warnings(jordan); len(w) != 0 {
		t.Fatalf("warnings when paid = %+v, want none", w)
	}
}

func TestWarningAfterPayoffDateBeforeEnd(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	sofa := f.sofa(jordan, func(*accounts.Details) {})

	f.today("2027-11-10")
	w := f.warnings(jordan)
	p := f.plans(jordan, sofa)[0]
	if len(w) != 1 || w[0].Ended || w[0].Amount != 150000 || w[0].Overdue != 25000 || p.PayoffAmount != 125000 {
		t.Fatalf("warnings = %+v, plan %+v, want 150000 with 5 overdue payments of 5000, not ended", w, p)
	}
	if err := f.svc.DismissPromotionWarning(f.ctx, jordan, sofa, nil); !conflict(err) {
		t.Fatalf("dismiss after the payoff date, before the end: %v", err)
	}
}

func TestEndedPromotionWarning(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-06-20")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	sofa := f.sofa(jordan, func(*accounts.Details) {})
	f.check(f.svc.Share(f.ctx, jordan, sofa, casey, accounts.RightsView))

	for _, today := range []string{"2027-12-01", "2028-01-15"} {
		f.today(today)
		err := f.svc.DismissPromotionWarning(f.ctx, jordan, sofa, nil)
		var c *accounts.ConflictError
		if !errors.As(err, &c) || c.Reason != "This warning stays until the promotion ends." {
			t.Fatalf("dismiss on %s: %v", today, err)
		}
	}
	f.today("2028-01-16")
	w := f.warnings(jordan)
	if len(w) != 1 || !w[0].Ended || w[0].Amount == 0 || w[0].BackInterest == nil || *w[0].BackInterest != 242910 {
		t.Fatalf("ended warnings = %+v", w)
	}
	f.check(f.svc.DismissPromotionWarning(f.ctx, jordan, sofa, nil))
	f.check(f.svc.DismissPromotionWarning(f.ctx, jordan, sofa, nil)) // again: no error
	if w := f.warnings(jordan); len(w) != 0 {
		t.Fatalf("Jordan's warnings after dismissing = %+v", w)
	}
	if w := f.warnings(casey); len(w) != 1 {
		t.Fatalf("Casey's warnings = %+v, want the warning still", w)
	}
	// A later end date brings the warning back for Jordan, who dismissed it
	// under the old one.
	f.check(f.svc.SetDetails(f.ctx, jordan, sofa, with(sofaDetails(), func(d *accounts.Details) {
		d.PromoEndOn = ptr(day("2028-02-15"))
	})))
	if w := f.warnings(jordan); len(w) != 1 || w[0].Ended {
		t.Fatalf("Jordan's warnings after the end date moved = %+v, want the warning back", w)
	}
	if err := f.svc.DismissPromotionWarning(f.ctx, jordan, sofa, nil); !conflict(err) {
		t.Fatalf("dismiss before the new end date: %v", err)
	}
	f.check(f.svc.Confirm(f.ctx, jordan, sofa, nil, day("2028-01-16"), 0))
	if w := f.warnings(casey); len(w) != 0 {
		t.Fatalf("Casey's warnings at a zero balance = %+v", w)
	}
	other := f.card(jordan, "Card", 10)
	if err := f.svc.DismissPromotionWarning(f.ctx, jordan, other, nil); !isNotFound(err) {
		t.Fatalf("dismiss on a card without a promotion: %v", err)
	}
	riley := f.person("Riley")
	if err := f.svc.DismissPromotionWarning(f.ctx, riley, sofa, nil); !isNotFound(err) {
		t.Fatalf("dismiss without rights: %v", err)
	}
}

func TestWarningIsSharedAndDismissIsPersonal(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	card := f.card(jordan, "Card", 10)
	promo, err := f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "Sofa", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-06-15"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 120000})
	f.check(err)
	f.check(f.svc.Share(f.ctx, jordan, card, casey, accounts.RightsEdit))
	f.check(f.svc.Share(f.ctx, jordan, card, riley, accounts.RightsView))
	f.check(f.svc.UpdatePromotion(f.ctx, casey, card, promo.ID, accounts.PromotionUpdate{PayoffDays: ptr(30)}))
	if err := f.svc.UpdatePromotion(f.ctx, riley, card, promo.ID, accounts.PromotionUpdate{PayoffDays: ptr(10)}); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("Riley changes payoff days: %v", err)
	}

	// Payoff May 16, so the warning starts Apr 16.
	f.today("2027-04-16")
	for _, who := range []money.PersonID{jordan, casey, riley} {
		w := f.warnings(who)
		if len(w) != 1 || w[0].PromotionID == nil || *w[0].PromotionID != promo.ID || w[0].AccountName != "Card" ||
			w[0].Message != "Sofa" || w[0].Amount <= 0 || w[0].PayoffOn == nil || !w[0].PayoffOn.Equal(day("2027-05-16")) {
			t.Fatalf("warnings of %d = %+v", who, w)
		}
	}
	if err := f.svc.DismissPromotionWarning(f.ctx, riley, card, &promo.ID); !conflict(err) {
		t.Fatalf("Riley dismisses before the end: %v", err)
	}
	f.today("2027-06-16")
	f.check(f.svc.DismissPromotionWarning(f.ctx, riley, card, &promo.ID))
	if w := f.warnings(riley); len(w) != 0 {
		t.Fatalf("Riley's warnings after dismissing = %+v", w)
	}
	for _, who := range []money.PersonID{jordan, casey} {
		if w := f.warnings(who); len(w) != 1 || !w[0].Ended {
			t.Fatalf("warnings of %d = %+v, want the ended warning", who, w)
		}
	}
	missing := promo.ID + 1000
	if err := f.svc.DismissPromotionWarning(f.ctx, riley, card, &missing); !isNotFound(err) {
		t.Fatalf("dismiss a promotion not on the card: %v", err)
	}
}

func TestWarningWithUnknownBalance(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	// Without a purchase amount or a confirmed balance there is no figure.
	sofa := f.sofa(jordan, func(d *accounts.Details) { d.PurchaseCents = nil })
	f.exec(`delete from confirmed_balances where account_id = $1`, sofa)

	f.today("2027-10-02")
	p := f.plans(jordan, sofa)[0]
	if !p.AmountUnknown || p.Remaining != 0 || !p.NeedsPayoff {
		t.Fatalf("plan = %+v, want an unknown amount that still needs a payoff", p)
	}
	w := f.warnings(jordan)
	if len(w) != 1 || !w[0].AmountUnknown || w[0].Amount != 0 {
		t.Fatalf("warnings = %+v, want one with the amount unknown", w)
	}

	// A promotion inside a card with neither a balance nor a purchase amount.
	card := f.card(jordan, "Card", 10)
	promo, err := f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "Desk", PurchaseOn: day("2027-01-15"),
		EndOn: day("2027-10-20"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 120000})
	f.check(err)
	f.exec(`delete from confirmed_balances where promotion_id = $1`, promo.ID)
	f.exec(`update promotions set purchase_cents = null where id = $1`, promo.ID)
	w = f.warnings(jordan)
	// It ends Oct 20, before the sofa's payoff date, so it comes first.
	if len(w) != 2 || w[0].PromotionID == nil || *w[0].PromotionID != promo.ID || !w[0].AmountUnknown || w[0].Amount != 0 {
		t.Fatalf("warnings = %+v, want the desk's with the amount unknown", w)
	}
}

func conflict(err error) bool {
	_, ok := isConflict(err)
	return ok
}

// A warning without payoff days shows the remaining balance, so it carries
// that figure's flag: exact for a balance confirmed today even when a
// regular payment falls before the end, predicted once a payment is
// predicted into it.
func TestWarningWithoutPayoffDaysFlagsTheRemainingBalance(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-12-21")
	jordan := f.person("Jordan")
	// Ends Jan 20, so the Jan 15 payment falls before the end.
	sofa := f.manualOf(jordan, accounts.KindPromotion, "Sofa", -150000, "2027-12-21")
	f.check(f.svc.SetDetails(f.ctx, jordan, sofa, with(sofaDetails(), func(d *accounts.Details) {
		d.PayoffDays, d.PromoEndOn = nil, ptr(day("2028-01-20"))
	})))

	p := f.plans(jordan, sofa)[0]
	if p.Remaining != 150000 || p.RemainingPredicted || p.PayoffAmount != 145000 || !p.PayoffPredicted {
		t.Fatalf("plan = %+v, want an exact 150000 and a predicted 145000", p)
	}
	w := f.warnings(jordan)
	if len(w) != 1 || w[0].Amount != 150000 || w[0].Predicted {
		t.Fatalf("warnings = %+v, want the exact remaining balance", w)
	}

	f.today("2028-01-21")
	p = f.plans(jordan, sofa)[0]
	w = f.warnings(jordan)
	if !p.RemainingPredicted || len(w) != 1 || w[0].Amount != p.Remaining || !w[0].Predicted {
		t.Fatalf("plan = %+v, warnings = %+v, want a predicted remaining balance", p, w)
	}
}

// laptopCard is a card due on the 10th with a $500.00 laptop promotion
// inside it, $100.00 a month, ending 2027-04-20 and paid off 15 days before:
// a $200.00 payoff due 2027-04-05.
func (f *dueFixture) laptopCard(who money.PersonID) (card int64, promo accounts.Promotion) {
	f.t.Helper()
	f.days(who, 1)
	card = f.card(who, "Card", 10)
	promo, err := f.svc.AddPromotion(f.ctx, who, card, accounts.PromotionInput{Name: "Laptop", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-04-20"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 50000, PurchaseCents: 120000, PayoffDays: ptr(15)})
	f.check(err)
	f.balance(card, "2027-03-01", -80000)
	f.balance(card, "2027-04-01", -60000)
	f.payment(card, who, "2027-03-05", -60000)
	return card, promo
}

// A routine card payment can cover a payoff item, since payments go to the
// oldest item first, so coverage alone never pays a card promotion off: the
// warning stays and the plan is not paid.
func TestCoveringCardPaymentKeepsThePromotionWarning(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	card, _ := f.laptopCard(jordan)
	// A card payment on Apr 2, meant for Apr 10, covers the Apr 5 payoff item.
	f.payment(card, jordan, "2027-04-02", -20000)
	f.today("2027-04-03")
	if d := f.dueOn(payoffItems(f.dueFor(jordan, card)), "2027-04-05"); !d.Covered {
		t.Fatalf("payoff item = %+v, want covered", d)
	}
	if w := f.warnings(jordan); len(w) != 1 || w[0].Amount != 20000 {
		t.Fatalf("warnings = %+v, want the 20000 payoff", w)
	}
	if p := f.plans(jordan, card)[0]; p.PayoffPaid || p.PayoffAmount != 20000 || !p.NeedsPayoff {
		t.Fatalf("plan = %+v, want 20000 to pay off", p)
	}
	// After the payoff date it still owes something and is not paid.
	f.today("2027-04-12")
	if w := f.warnings(jordan); len(w) != 1 || w[0].Amount == 0 {
		t.Fatalf("warnings after the payoff date = %+v, want one", w)
	}
	if p := f.plans(jordan, card)[0]; p.PayoffPaid || p.Remaining == 0 || !p.NeedsPayoff {
		t.Fatalf("plan after the payoff date = %+v, want a balance left", p)
	}
}

// A payoff item marked handled pays the promotion off too. A balance
// confirmed on or after the payoff date overrides that.
func TestHandledCardPayoffPaysThePromotionOff(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	card, promo := f.laptopCard(jordan)
	f.today("2027-04-07")
	if w := f.warnings(jordan); len(w) != 1 {
		t.Fatalf("warnings before handled = %+v, want one", w)
	}
	f.check(f.svc.MarkHandled(f.ctx, jordan, card, day("2027-04-05"), accounts.DueItem{Payoff: true, PromotionID: &promo.ID}))
	if w := f.warnings(jordan); len(w) != 0 {
		t.Fatalf("warnings once handled = %+v, want none", w)
	}
	if p := f.plans(jordan, card)[0]; !p.PayoffPaid || p.Remaining != 0 {
		t.Fatalf("plan once handled = %+v, want 0 owed", p)
	}
	// The lender still shows $50.00 on Apr 7: the warning comes back.
	f.check(f.svc.Confirm(f.ctx, jordan, card, &promo.ID, day("2027-04-07"), -5000))
	p := f.plans(jordan, card)[0]
	w := f.warnings(jordan)
	if p.PayoffPaid || p.Remaining != 5000 || len(w) != 1 || w[0].Amount != 5000 {
		t.Fatalf("plan = %+v, warnings = %+v, want the confirmed 5000", p, w)
	}
}

// Removing a promotion account deletes its dismissals with the rest of its
// data.
func TestRemoveAccountDeletesDismissals(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	sofa := f.sofa(jordan, func(*accounts.Details) {})
	f.today("2028-01-16")
	f.check(f.svc.DismissPromotionWarning(f.ctx, jordan, sofa, nil))
	f.check(f.svc.RemoveAccount(f.ctx, jordan, sofa))
	if n := f.scalar(`select count(*) from promotion_dismissals where account_id = $1`, sofa); n != 0 {
		t.Fatalf("dismissals left = %d, want 0", n)
	}
}

func TestAddPromotionFromTransaction(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	card := f.card(jordan, "Card", 10)
	other := f.card(jordan, "Other card", 10)
	sofa := f.syncedTxDesc(card, "2026-06-15", -120000, "  FURNITURE BARN #12  ")
	refund := f.syncedTxDesc(card, "2026-06-20", 5000, "Refund")
	elsewhere := f.syncedTxDesc(other, "2026-06-15", -120000, "Elsewhere")
	in := accounts.PromotionInput{TransactionID: &sofa, EndOn: day("2027-06-15"), PaymentCents: 10000,
		PostPromoRateBP: 2699, Balance: 100000}
	p, err := f.svc.AddPromotion(f.ctx, jordan, card, in)
	f.check(err)
	if p.Name != "FURNITURE BARN #12" || !p.PurchaseOn.Equal(day("2026-06-15")) || p.PurchaseCents != 120000 ||
		p.TransactionID == nil || *p.TransactionID != sofa {
		t.Fatalf("from the transaction: %+v", p)
	}
	ps, err := f.svc.Promotions(f.ctx, jordan, card)
	if err != nil || len(ps) != 1 || ps[0].TransactionID == nil || *ps[0].TransactionID != sofa {
		t.Fatalf("listed = %+v, %v", ps, err)
	}
	if _, err := f.svc.AddPromotion(f.ctx, jordan, card, in); conflictReason(err) == "" {
		t.Fatalf("already a promotion: %v", err)
	}
	in.TransactionID = &refund
	if _, err := f.svc.AddPromotion(f.ctx, jordan, card, in); validationField(err) != "transactionId" {
		t.Fatalf("not a charge: %v", err)
	}
	in.TransactionID = &elsewhere
	if _, err := f.svc.AddPromotion(f.ctx, jordan, card, in); validationField(err) != "transactionId" {
		t.Fatalf("another account's transaction: %v", err)
	}
	named := f.syncedTxDesc(card, "2026-07-01", -30000, "TV STORE")
	in.TransactionID, in.Name = &named, "Television"
	p, err = f.svc.AddPromotion(f.ctx, jordan, card, in)
	f.check(err)
	if p.Name != "Television" || p.PurchaseCents != 30000 {
		t.Fatalf("a given name wins: %+v", p)
	}
}

func TestPromotionPaymentMayBeZero(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	card := f.card(jordan, "Card", 10)
	in := accounts.PromotionInput{Name: "Sofa", PurchaseOn: day("2026-06-15"), EndOn: day("2027-06-15"),
		PaymentCents: 0, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 100000}
	p, err := f.svc.AddPromotion(f.ctx, jordan, card, in)
	f.check(err)
	if p.PaymentCents != 0 {
		t.Fatalf("added = %+v", p)
	}
	in.PaymentCents = -1
	if _, err := f.svc.AddPromotion(f.ctx, jordan, card, in); validationField(err) != "paymentCents" {
		t.Fatalf("negative payment: %v", err)
	}
	acct := f.promoAccount(jordan, "Store 0%", "2027-06-01", 50000)
	zero := money.Cents(0)
	d, err := f.svc.Details(f.ctx, jordan, acct)
	f.check(err)
	d.PaymentCents = &zero
	f.check(f.svc.SetDetails(f.ctx, jordan, acct, *d))
	loan := f.loan(jordan, "Loan", 10, 1000)
	ld, err := f.svc.Details(f.ctx, jordan, loan)
	f.check(err)
	ld.PaymentCents = &zero
	if err := f.svc.SetDetails(f.ctx, jordan, loan, *ld); validationField(err) != "paymentCents" {
		t.Fatalf("a loan's payment is more than 0: %v", err)
	}
}

func TestRenamePromotion(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	card := f.card(jordan, "Card", 10)
	promo, err := f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "FURNITURE BARN #212",
		PurchaseOn: day("2026-06-15"), EndOn: day("2027-06-15"), PaymentCents: 10000, PostPromoRateBP: 2699,
		Balance: 100000, PurchaseCents: 120000})
	f.check(err)
	f.check(f.svc.UpdatePromotion(f.ctx, jordan, card, promo.ID, accounts.PromotionUpdate{Name: ptr("  Living room sofa ")}))
	ps, err := f.svc.Promotions(f.ctx, jordan, card)
	f.check(err)
	if ps[0].Name != "Living room sofa" || ps[0].PurchaseCents != 120000 {
		t.Fatalf("renamed = %+v", ps[0])
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2
		and before->>'name' = 'FURNITURE BARN #212' and after->>'name' = 'Living room sofa'`,
		card, accounts.ActionPromotionChanged); n != 1 {
		t.Fatalf("history rows = %d, want one rename", n)
	}
	for _, bad := range []string{" ", strings.Repeat("x", 61)} {
		if err := f.svc.UpdatePromotion(f.ctx, jordan, card, promo.ID, accounts.PromotionUpdate{Name: ptr(bad)}); validationField(err) != "name" {
			t.Fatalf("name %q: %v", bad, err)
		}
	}
}

// TestPromotionOrPaymentNotBoth: a charge that pays another account is not
// a purchase, so it cannot become a promotion, and a charge a promotion
// was made from cannot become a payment.
func TestPromotionOrPaymentNotBoth(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	card := f.card(jordan, "Card", 10)
	store := f.card(jordan, "Store card", 15)
	paying := f.syncedTxDesc(card, "2026-11-23", -8999, "STORE CARD PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, jordan, paying, store, nil))
	in := accounts.PromotionInput{TransactionID: &paying, EndOn: day("2027-06-15"), PaymentCents: 1000,
		PostPromoRateBP: 2699, Balance: 8999}
	if _, err := f.svc.AddPromotion(f.ctx, jordan, card, in); validationField(err) != "transactionId" {
		t.Fatalf("a payment made a promotion: %v", err)
	}
	sofa := f.syncedTxDesc(card, "2026-06-15", -120000, "FURNITURE BARN")
	in.TransactionID, in.Balance = &sofa, 100000
	_, err := f.svc.AddPromotion(f.ctx, jordan, card, in)
	f.check(err)
	if err := f.svc.LinkPayment(f.ctx, jordan, sofa, store, nil); validationField(err) != "transactionId" {
		t.Fatalf("a promotion linked as a payment: %v", err)
	}
}
